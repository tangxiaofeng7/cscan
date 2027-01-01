package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/handler/onlineapi"
	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type importReply string

func (body importReply) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

func importFixture(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db := testdb.Open(t)
	ctx := t.Context()
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	original := http.DefaultTransport
	t.Cleanup(func() {
		http.DefaultTransport = original
		s.QueryCache.Stop()
	})
	if _, err := db.Collection("api_config").InsertOne(ctx, bson.M{
		"platform": "hunter", "status": "enable", "key": "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

type importReceipt struct {
	Estimated                                                                                   bool
	Remaining                                                                                   int
	TaskId, Status, ErrorMsg, EndTime                                                           string
	Total, Completed, Imported, Skipped, Failed, Repaired, FailedPage, TotalPages, TotalFetched int
}

type importSequence struct {
	page, stop, status int
	body               string
	err                error
}

func (seq *importSequence) RoundTrip(r *http.Request) (*http.Response, error) {
	seq.page++
	if seq.page == seq.stop {
		if seq.err != nil {
			return nil, seq.err
		}
		return &http.Response{StatusCode: seq.status, Body: io.NopCloser(strings.NewReader(seq.body))}, nil
	}
	if seq.page > 3 {
		return nil, io.EOF
	}
	return importPage(2*seq.page-1, 2).RoundTrip(r)
}

func importPage(start, size int) importReply {
	var rows []string
	for i := start; i < start+size && i <= 5; i++ {
		rows = append(rows, fmt.Sprintf(`{"url":"192.0.2.%d","port":80}`, i))
	}
	return importReply(`{"code":200,"data":{"total":5,"arr":[` + strings.Join(rows, ",") + `]}}`)
}

func TestOnlineImportInterruptedMongo(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		fault        importSequence
	}{
		{"quota", "配额", importSequence{status: 200, body: `{"code":40204,"message":"private-fixture"}`}},
		{"server", "HTTP 500", importSequence{status: 500, body: "private-fixture"}},
		{"disconnect", "请求失败", importSequence{err: io.EOF}},
		{"timeout", "超时", importSequence{err: context.DeadlineExceeded}},
	} {
		for _, page := range []int{1, 2, 3} {
			t.Run(fmt.Sprintf("%s/page%d", tc.name, page), func(t *testing.T) {
				s := importFixture(t)
				fault := tc.fault
				fault.stop = page
				http.DefaultTransport = &fault
				req := map[string]any{"platform": "hunter", "pageSize": 2, "maxPages": 3, "query": "fixture", "expectedTotal": 5}
				r := runImport(t, s, req)
				want := "partial"
				if page == 1 {
					want = "failed"
				}
				saved := (page - 1) * 2
				if r.Status != want || r.Total != 5 || r.TotalPages != page-1 || r.FailedPage != page ||
					r.TotalFetched != saved || r.Imported != saved || r.Remaining != 5-saved ||
					!strings.Contains(r.ErrorMsg, tc.reason) || strings.Contains(r.ErrorMsg, "private-fixture") || fault.page != page {
					t.Errorf("wrong interruption receipt: %+v", r)
				}
				http.DefaultTransport = importPage(1, 5)
				req["pageSize"] = 100
				r = runImport(t, s, req)
				if r.Status != "completed" || r.TotalFetched != 5 || r.Remaining != 0 || r.Imported != 5-saved || r.Skipped != saved {
					t.Errorf("retry: %+v", r)
				}
				n, err := s.MongoDB.Collection("asset_history").CountDocuments(t.Context(), bson.M{})
				if err != nil || n != 5 {
					t.Errorf("history after retry = %d, %v", n, err)
				}
			})
		}
	}
}

func TestOnlineImportIncompletePageMongo(t *testing.T) {
	for _, tc := range []struct {
		platform, body, want, reason string
		size                         int
	}{
		{"hunter", string(importPage(1, 1)), "partial", "不足", 2},
		{"hunter", string(importPage(1, 2)), "partial", "页数", 2},
		{"hunter", `{"code":200,"data":{"total":5,"arr":[]}}`, "failed", "不足", 2},
		{"hunter", `{"code":200,"data":{}}`, "failed", "缺少", 2},
		{"hunter", `{"code":200,"data":{"total":0,"arr":[{"url":"192.0.2.1","port":80}]}}`, "partial", "不一致", 2},
		{"quake", `{"code":0}`, "failed", "缺少", 2},
		{"quake", `{"code":0,"data":"wrong type"}`, "failed", "解析", 2},
		{"fofa", `{"error":false}`, "failed", "缺少", 2},
		{"quake", `{"code":0,"data":{}}`, "failed", "配额", 2},
		{"quake", `{"code":"q3005","message":"private-fixture","data":{}}`, "failed", "配额", 2},
		{"quake", `{"code":0,"data":[],"meta":{"pagination":{"total":5}}}`, "failed", "不足", 2},
		{"fofa", `{"error":true,"errmsg":"[820031] private-fixture"}`, "failed", "配额", 2},
		{"fofa", `{"error":false,"size":1,"results":[["malformed"]]}`, "failed", "解析", 2},
		{"hunter", `{"code":200,"data":{"total":0,"arr":[]}}`, "completed", "", 2},
	} {
		t.Run(tc.platform+"/"+tc.reason, func(t *testing.T) {
			s := importFixture(t)
			if _, err := s.MongoDB.Collection("api_config").UpdateOne(t.Context(), bson.M{}, bson.M{"$set": bson.M{"platform": tc.platform}}); err != nil {
				t.Fatal(err)
			}
			http.DefaultTransport = importReply(tc.body)
			r := runImport(t, s, types.OnlineImportAllReq{Platform: tc.platform, Query: "fixture", PageSize: tc.size, MaxPages: 1})
			if r.Status != tc.want || !strings.Contains(r.ErrorMsg, tc.reason) || strings.Contains(r.ErrorMsg, "private-fixture") {
				t.Errorf("incomplete page receipt: %+v", r)
			}
		})
	}
}

func importTotalReceipts(t *testing.T, platform, body string) (importReceipt, *types.OnlineSearchResp, error) {
	t.Helper()
	s := importFixture(t)
	if _, err := s.MongoDB.Collection("api_config").UpdateOne(t.Context(), bson.M{}, bson.M{"$set": bson.M{"platform": platform}}); err != nil {
		t.Fatal(err)
	}
	http.DefaultTransport = importReply(body)
	r := runImport(t, s, types.OnlineImportAllReq{
		Platform: platform, Query: "fixture", PageSize: 2, MaxPages: 1, ExpectedTotal: 5,
	})
	cronErr := createAndPushSpaceEngineTask(t.Context(), s, nil, &CronExecuteMessage{
		CronTaskId: "fixture", Platform: platform, Query: "fixture",
	})
	preview, err := logic.NewOnlineAPILogic(t.Context(), s).Search(&types.OnlineSearchReq{
		Platform: platform, Query: "fixture", Page: 1, PageSize: 2,
	})
	if err != nil || preview == nil {
		t.Fatalf("missing preview receipt: %v", err)
	}
	return r, preview, cronErr
}

func TestOnlineImportTotalEvidenceMongo(t *testing.T) {
	for _, tc := range []struct{ platform, name, body string }{
		{"hunter", "missing", `{"code":200,"data":{"arr":[]}}`},
		{"hunter", "null", `{"code":200,"data":{"total":null,"arr":[]}}`},
		{"hunter", "negative", `{"code":200,"data":{"total":-1,"arr":[]}}`},
		{"quake", "missing", `{"code":0,"data":[]}`},
		{"quake", "null", `{"code":0,"data":[],"meta":{"pagination":{"total":null}}}`},
		{"quake", "negative", `{"code":0,"data":[],"meta":{"pagination":{"total":-1}}}`},
	} {
		t.Run(tc.platform+"/"+tc.name, func(t *testing.T) {
			r, preview, err := importTotalReceipts(t, tc.platform, tc.body)
			if r.Status != "failed" || r.FailedPage != 1 || !r.Estimated || r.Total != 5 || r.Remaining != 5 ||
				r.Completed != 0 || r.TotalFetched != 0 || !strings.Contains(r.ErrorMsg, "总数") {
				t.Errorf("missing total accepted: %+v", r)
			}
			if err == nil || !strings.Contains(err.Error(), "第 1 页") || !strings.Contains(err.Error(), "总数") {
				t.Errorf("cron accepted missing total: %v", err)
			}
			if preview.Code == 0 || !strings.Contains(preview.Msg, "总数") {
				t.Errorf("preview accepted missing total: %+v", preview)
			}
		})
	}
}

func TestOnlineImportConfirmedZeroMongo(t *testing.T) {
	for _, tc := range []struct{ platform, body string }{
		{"hunter", `{"code":200,"data":{"total":0,"arr":[]}}`},
		{"quake", `{"code":0,"data":[],"meta":{"pagination":{"total":0}}}`},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			r, preview, err := importTotalReceipts(t, tc.platform, tc.body)
			if r.Status != "completed" || r.Estimated || r.Total != 0 || r.Remaining != 0 || r.ErrorMsg != "" {
				t.Errorf("confirmed zero did not replace estimate: %+v", r)
			}
			if err != nil {
				t.Errorf("cron rejected confirmed zero: %v", err)
			}
			if preview.Code != 0 || preview.Total != 0 {
				t.Errorf("preview rejected confirmed zero: %+v", preview)
			}
		})
	}
}

func runImport(t *testing.T, s *svc.ServiceContext, input any) importReceipt {
	t.Helper()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	call := func(handler http.HandlerFunc, body any, dest any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		handler(w, req)
		if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
	handler := onlineapi.OnlineImportAllHandler(s)
	if _, ok := input.(types.OnlineImportReq); ok {
		handler = onlineapi.OnlineImportHandler(s)
	}
	var submit types.OnlineImportTaskSubmitResp
	call(handler, input, &submit)
	if submit.Code != 0 || submit.TaskId == "" {
		t.Fatalf("submit: %+v", submit)
	}
	query := types.OnlineImportTaskProgressReq{TaskId: submit.TaskId}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		var p importReceipt
		call(onlineapi.OnlineImportProgressHandler(s), query, &p)
		if p.Status != "running" {
			var r importReceipt
			call(onlineapi.OnlineImportResultHandler(s), query, &r)
			if p != r || r.EndTime == "" || r.TaskId != submit.TaskId {
				t.Errorf("inconsistent terminal receipts: progress=%+v result=%+v", p, r)
			}
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("import did not finish")
	return importReceipt{}
}

func TestOnlineImportCronFailureMongo(t *testing.T) {
	for _, tc := range []struct {
		platform string
		fault    importSequence
	}{
		{"hunter", importSequence{stop: 2, err: io.EOF}},
		{"hunter", importSequence{stop: 1, status: 200, body: `{"code":200,"data":{}}`}},
		{"fofa", importSequence{stop: 1, status: 200, body: `{"error":false}`}},
		{"hunter", importSequence{stop: 2, status: 200, body: `{"code":200,"data":{"total":5,"arr":[]}}`}},
		{"quake", importSequence{stop: 1, status: 200, body: `{"code":0,"data":{}}`}},
		{"fofa", importSequence{stop: 1, status: 200, body: `{"error":false,"size":1,"results":[["bad"]]}`}},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			s := importFixture(t)
			if _, err := s.MongoDB.Collection("api_config").UpdateOne(t.Context(), bson.M{}, bson.M{"$set": bson.M{"platform": tc.platform}}); err != nil {
				t.Fatal(err)
			}
			http.DefaultTransport = &tc.fault
			err := createAndPushSpaceEngineTask(t.Context(), s, nil, &CronExecuteMessage{
				CronTaskId: "fixture", Platform: tc.platform, Query: "fixture",
			})
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("第 %d 页", tc.fault.stop)) {
				t.Errorf("cron incomplete: %v", err)
			}
		})
	}
}

func TestOnlineImportStorageFailureMongo(t *testing.T) {
	for _, coll := range []string{"asset", "asset_history", "asset_target_meta"} {
		for _, method := range []string{"current", "all"} {
			t.Run(coll+"/"+method, func(t *testing.T) {
				s := importFixture(t)
				db, ctx := s.MongoDB, t.Context()
				field := "host"
				if coll == "asset_target_meta" {
					field = "target_value"
				}
				const rejected = "192.0.2.11"
				if err := db.CreateCollection(ctx, coll, options.CreateCollection().SetValidator(
					bson.M{field: bson.M{"$ne": rejected}},
				)); err != nil {
					t.Fatal(err)
				}
				http.DefaultTransport = importReply(`{"code":200,"data":{"total":2,"arr":[{"url":"192.0.2.10","port":80},{"url":"192.0.2.11","port":80,"web_title":"original"}]}}`)
				var req any = types.OnlineImportAllReq{Platform: "hunter", Query: "fixture", PageSize: 100, MaxPages: 1}
				if method == "current" {
					req = types.OnlineImportReq{Platform: "hunter", Assets: []types.OnlineSearchResult{
						{Host: "192.0.2.10", Port: 80}, {Host: rejected, Port: 80, Title: "original"},
					}}
				}
				first := runImport(t, s, req)
				if first.Status != "partial" || first.Imported != 1 || first.Failed != 1 || first.Completed != 2 ||
					first.Total != 2 || first.Skipped != 0 || !strings.Contains(first.ErrorMsg, "保存") || strings.Contains(first.ErrorMsg, rejected) {
					t.Errorf("storage rejection misreported: %+v", first)
				}
				if err := db.RunCommand(ctx, bson.D{{Key: "collMod", Value: coll}, {Key: "validator", Value: bson.M{}}}).Err(); err != nil {
					t.Fatal(err)
				}
				if coll != "asset" {
					if _, err := db.Collection("asset").UpdateOne(ctx, bson.M{"host": rejected}, bson.M{"$set": bson.M{"title": "edited"}}); err != nil {
						t.Fatal(err)
					}
				}
				retry := runImport(t, s, req)
				if retry.Status != "completed" || retry.Skipped != 1 || retry.Failed != 0 || retry.Imported+retry.Repaired != 1 ||
					(coll == "asset") != (retry.Imported == 1) {
					t.Errorf("repair misreported: %+v", retry)
				}
				for _, name := range []string{"asset", "asset_history", "asset_target_meta"} {
					n, err := db.Collection(name).CountDocuments(ctx, bson.M{})
					if err != nil || n != 2 {
						t.Errorf("%s after retry: count=%d, err=%v", name, n, err)
					}
				}
				row, err := s.GetAssetModel().FindByHostPort(ctx, rejected, 80)
				if err != nil || row == nil || row.PendingImport != nil || (coll != "asset" && row.Title != "edited") {
					t.Fatalf("unexpected asset after repair: %+v, %v", row, err)
				}
				history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, row.Id.Hex(), 0)
				if err != nil || len(history) != 1 || history[0].Title != "original" {
					t.Errorf("first history not preserved: %+v, %v", history, err)
				}
			})
		}
	}
}

func TestOnlineImportPreservesExistingMongo(t *testing.T) {
	for _, method := range []string{"current", "all", "cron"} {
		t.Run(method, func(t *testing.T) {
			s := importFixture(t)
			ctx := t.Context()
			l := logic.NewOnlineAPILogic(ctx, s)
			assets := s.GetAssetModel()
			targets := s.GetAssetTargetMetaModel()
			raw := func(collection string, id any) bson.Raw {
				t.Helper()
				row, err := s.MongoDB.Collection(collection).FindOne(ctx, bson.M{"_id": id}).Raw()
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			existing := map[primitive.ObjectID]bson.Raw{}
			meta := map[string]bson.Raw{}
			var rows []types.OnlineSearchResult
			var page []map[string]any
			for i, source := range []string{"scan", "import", "manual", ""} {
				host := fmt.Sprintf("192.0.2.%d", i+1)
				rows = append(rows, types.OnlineSearchResult{Host: host, IP: "192.0.2.99", Port: 80, Title: "incoming", Server: "changed"})
				page = append(page, map[string]any{"url": host, "ip": "192.0.2.99", "port": 80, "web_title": "incoming",
					"component": []map[string]string{{"name": "changed"}}})
				if source == "" {
					continue
				}
				row := &model.Asset{
					Host: host, Port: 80, Authority: host + ":80", Title: "saved", Server: "saved",
					Source: source, TaskId: "owner", Memo: "keep", Labels: []string{"maintained"},
					Ip: model.IP{IpV4: []model.IPV4{{IPName: host}, {IPName: "192.0.2.88"}}, IpV6: []model.IPV6{{IPName: "2001:db8::1"}}},
				}
				if err := assets.Insert(ctx, row); err != nil {
					t.Fatal(err)
				}
				if err := targets.EnsureForAsset(ctx, host, "", row.Labels); err != nil {
					t.Fatal(err)
				}
				id := model.EncodeTargetID(model.AssetTargetTypeIP, host)
				meta[id] = raw("asset_target_meta", id)
				existing[row.Id] = raw("asset", row.Id)
			}
			payload, err := json.Marshal(map[string]any{"code": 200, "data": map[string]any{"total": len(page), "arr": page}})
			if err != nil {
				t.Fatal(err)
			}
			http.DefaultTransport = importReply(payload)
			taskID := ""
			for pass, want := range []int{1, 0} {
				if method == "cron" {
					taskID = "fixture-plan"
					var logs bytes.Buffer
					previous := logx.Reset()
					logx.SetWriter(logx.NewWriter(&logs))
					err := createAndPushSpaceEngineTask(ctx, s, nil, &CronExecuteMessage{
						CronTaskId: taskID, Platform: "hunter", Query: "fixture", MaxResults: len(rows),
					})
					logx.SetWriter(previous)
					if err != nil || !strings.Contains(logs.String(), fmt.Sprintf("fetched=4, imported=%d,", want)) {
						t.Errorf("cron pass %d count mismatch: %v, %s", pass, err, logs.String())
					}
				} else {
					owner := context.WithValue(ctx, middleware.UserIdKey, primitive.NewObjectID().Hex())
					state := logic.SubmitImportTask(owner, "hunter", method, len(rows))
					if method == "all" {
						resp, err := l.ImportAll(&types.OnlineImportAllReq{Platform: "hunter", Query: "fixture", PageSize: 100}, state)
						if err != nil || resp.Code != 0 || resp.TotalImport != want {
							t.Fatalf("all: %+v, %v", resp, err)
						}
					} else {
						resp, err := l.Import(&types.OnlineImportReq{Platform: "hunter", Assets: rows}, state)
						if err != nil || resp.Code != 0 {
							t.Fatalf("current: %+v, %v", resp, err)
						}
					}
					if state.Imported != want || state.Skipped != len(rows)-want || state.Completed != len(rows) {
						t.Errorf("pass %d: imported=%d skipped=%d completed=%d", pass, state.Imported, state.Skipped, state.Completed)
					}
				}
				for id, saved := range existing {
					if !bytes.Equal(raw("asset", id), saved) {
						t.Errorf("pass %d changed skipped asset %s", pass, id.Hex())
					}
				}
				for id, saved := range meta {
					if !bytes.Equal(raw("asset_target_meta", id), saved) {
						t.Errorf("pass %d changed skipped target %s", pass, id)
					}
				}
				newRow, err := assets.FindByHostPort(ctx, rows[3].Host, 80)
				if err != nil || newRow == nil || newRow.FirstSeenTime.IsZero() || !newRow.IsNewAsset || newRow.Title != "incoming" {
					t.Fatalf("missing initial fields: %+v, %v", newRow, err)
				}
				existing[newRow.Id] = raw("asset", newRow.Id)
				newTarget := model.EncodeTargetID(model.AssetTargetTypeIP, newRow.Host)
				meta[newTarget] = raw("asset_target_meta", newTarget)
				history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, newRow.Id.Hex(), 0)
				if err != nil || len(history) != 1 || history[0].TaskId != taskID || history[0].Title != newRow.Title {
					t.Errorf("first history mismatch: %+v, %v", history, err)
				}
				for name, count := range map[string]int64{"asset": 4, "asset_target_meta": 4, "asset_history": 1} {
					if n, err := s.MongoDB.Collection(name).CountDocuments(ctx, bson.M{}); err != nil || n != count {
						t.Errorf("pass %d %s count = %d, err = %v", pass, name, n, err)
					}
				}
			}
		})
	}
}
