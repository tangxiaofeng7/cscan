package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/scheduler"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestReverifyInvalidatesStatusCounts(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("reopened record", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer s.QueryCache.Stop()
		s.QueryCache.Set("vul_stat", &types.VulStatResp{Fixed: 1})
		s.QueryCache.Set("dashboard_summary", &types.DashboardSummaryResp{VulnOpen: 0})
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetVulModel()
		mt.ClearMockResponses()
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}))

		body, err := json.Marshal(types.WorkerVulReverifyReq{
			VulnId: primitive.NewObjectID().Hex(), TaskID: "fixture", Conclusion: model.ReverifyConclusionStillVuln,
			Evidence: &model.TaskPhaseSummary{
				Phase: "poc", Status: model.TaskPhaseComplete,
				Coverage:                model.TaskPhaseCoverage{Input: 1, Attempted: 1, Succeeded: 1},
				VulnerabilityConclusion: model.VulnerabilityConclusionFindings, Vulnerabilities: 1,
			},
		})
		require.NoError(mt, err)
		w := httptest.NewRecorder()
		WorkerVulReverifyHandler(s)(w, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
		var reply types.WorkerVulReverifyResp
		require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &reply))
		require.True(mt, reply.Success)
		require.False(mt, s.QueryCache.Exists("vul_stat"))
		require.False(mt, s.QueryCache.Exists("dashboard_summary"))
	})
}

func TestReverifyEvidenceMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(context.Background())
	db := client.Database("reverify_" + primitive.NewObjectID().Hex())
	defer db.Drop(context.Background())
	s := &svc.ServiceContext{MongoDB: db}
	handle := WorkerVulReverifyHandler(s)
	v := s.GetVulModel()
	start := time.Now().Add(-time.Minute)
	submit := func(t *testing.T, payload map[string]any) types.WorkerVulReverifyResp {
		t.Helper()
		raw, err := json.Marshal(payload)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		handle(w, httptest.NewRequestWithContext(ctx, "POST", "/", bytes.NewReader(raw)))
		var reply types.WorkerVulReverifyResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		require.NotContains(t, w.Body.String(), "private")
		return reply
	}
	send := func(t *testing.T, id primitive.ObjectID, conclusion string, evidence any) {
		t.Helper()
		payload := map[string]any{"vulnId": id.Hex(), "conclusion": conclusion, "reviewer": "test"}
		if evidence != nil {
			payload["evidence"] = evidence
		} else {
			payload["message"] = "legacy-claim"
		}
		reply := submit(t, payload)
		require.Zero(t, reply.Code)
		require.True(t, reply.Success)
	}
	complete := model.TaskPhaseSummary{
		Phase: "poc", Status: model.TaskPhaseComplete,
		Coverage:                model.TaskPhaseCoverage{Input: 1, Attempted: 1, Succeeded: 1},
		VulnerabilityConclusion: model.VulnerabilityConclusionNoFindings,
	}
	coll := db.Collection("vul")
	for _, tc := range []struct {
		name, conclusion, stamp string
		remove                  bool
		code                    int
	}{
		{"removed complete", "fixed", "", true, 409},
		{"removed unconfirmed", "inconclusive", "", true, 409},
		{"invalid date", "fixed", "private", false, 400},
		{"unknown outcome", "private", "", false, 400},
		{"stale complete", "fixed", start.Format(time.RFC3339), false, 409},
		{"stale unconfirmed", "inconclusive", start.Format(time.RFC3339), false, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			before := bson.M{"_id": id, "reverify_at": primitive.NewDateTimeFromTime(time.Now()), "status": "open", "reverify_status": "done"}
			_, err := coll.InsertOne(ctx, before)
			require.NoError(t, err)
			if tc.remove {
				_, err = coll.DeleteOne(ctx, bson.M{"_id": id})
				require.NoError(t, err)
			}
			body := map[string]any{"vulnId": id.Hex(), "conclusion": tc.conclusion, "reverifyAt": tc.stamp}
			if tc.conclusion == "fixed" {
				body["evidence"] = complete
			}
			reply := submit(t, body)
			require.Equal(t, tc.code, reply.Code)
			require.False(t, reply.Success)
			require.NotEmpty(t, reply.Msg)
			var after bson.M
			err = coll.FindOne(ctx, bson.M{"_id": id}).Decode(&after)
			if tc.remove {
				require.Equal(t, mongo.ErrNoDocuments, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
	t.Run("invalid record", func(t *testing.T) {
		reply := submit(t, map[string]any{"vulnId": "private", "conclusion": "fixed", "evidence": complete})
		require.Equal(t, 400, reply.Code)
		require.False(t, reply.Success)
	})
	for _, tc := range []struct {
		name, conclusion string
		mutate           func(*model.TaskPhaseSummary)
	}{
		{"legacy", "fixed", nil},
		{"untested", "reachable_untested", nil},
		{"unreachable", "unreachable", nil},
		{"failed", "fixed", func(p *model.TaskPhaseSummary) { p.Status = "FAILED" }},
		{"partial", "fixed", func(p *model.TaskPhaseSummary) { p.Status = "PARTIAL" }},
		{"timeout", "fixed", func(p *model.TaskPhaseSummary) { p.Coverage.TimedOut = 1 }},
		{"unattempted", "fixed", func(p *model.TaskPhaseSummary) { p.Coverage.Attempted = 0 }},
		{"contradiction", "fixed", func(p *model.TaskPhaseSummary) { p.Vulnerabilities = 1 }},
		{"warning", "fixed", func(p *model.TaskPhaseSummary) { p.ReasonCodes = []string{"parse_error"} }},
		{"wrong phase", "fixed", func(p *model.TaskPhaseSummary) { p.Phase = "other" }},
		{"stale finding", "still_vuln", func(p *model.TaskPhaseSummary) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var evidence any
			if tc.mutate != nil {
				p := complete
				tc.mutate(&p)
				evidence = p
			}
			for _, status := range []string{"open", "ignored", "fixed"} {
				id := primitive.NewObjectID()
				before := bson.M{"_id": id, "status": status, "last_verified_at": primitive.NewDateTimeFromTime(start),
					"disposition": bson.M{"reason": "manual"}, "resolution_events": bson.A{}}
				if status == "fixed" {
					before["fixed_at"] = primitive.NewDateTimeFromTime(start.Add(-time.Hour))
					before["fix_confirm_source"] = "manual"
				}
				_, err := db.Collection("vul").InsertOne(ctx, before)
				require.NoError(t, err)
				send(t, id, tc.conclusion, evidence)
				var after bson.M
				require.NoError(t, db.Collection("vul").FindOne(ctx, bson.M{"_id": id}).Decode(&after))
				for _, key := range []string{"status", "fixed_at", "fix_confirm_source", "last_verified_at", "disposition", "resolution_events"} {
					require.Equal(t, before[key], after[key], key)
				}
				require.Equal(t, true, after["verify_pending"])
				require.Equal(t, "failed", after["reverify_status"])
				require.NotEqual(t, "fixed", after["reverify_conclusion"])
				require.NotEmpty(t, after["reverify_message"])
				require.NotEqual(t, "legacy-claim", after["reverify_message"])
			}
		})
	}
	count, err := v.CountFixEvents(ctx, start, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.Zero(t, count)

	id := primitive.NewObjectID()
	_, err = db.Collection("vul").InsertOne(ctx, bson.M{"_id": id, "status": "open"})
	require.NoError(t, err)
	send(t, id, "fixed", complete)
	send(t, id, "fixed", complete)
	count, err = v.CountFixEvents(ctx, start, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	complete.VulnerabilityConclusion, complete.Vulnerabilities = model.VulnerabilityConclusionFindings, 1
	send(t, id, "still_vuln", complete)
	var reopened model.Vul
	require.NoError(t, db.Collection("vul").FindOne(ctx, bson.M{"_id": id}).Decode(&reopened))
	require.Equal(t, "open", reopened.Status)
	require.False(t, reopened.VerifyPending)
	require.Len(t, reopened.ResolutionEvents, 2)

	// 只有内存队列和空记录，没有消费端或目标。手工构造交错到达的回执。
	cache := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer rc.Close()
	s.RedisClient = rc
	s.Scheduler = scheduler.NewScheduler(rc)
	require.NoError(t, cache.Set("cscan:worker:fixture", `{"workerName":"fixture","updateTime":"`+time.Now().Format("2006-01-02 15:04:05")+`"}`))
	startReview := func(t *testing.T, id string) string {
		t.Helper()
		res, err := logic.NewVulReverifyLogic(ctx, s).VulReverify(&types.VulReverifyReq{Ids: []string{id}})
		require.NoError(t, err)
		require.Zero(t, res.Code)
		require.Len(t, res.TaskIds, 1)
		return res.TaskIds[0]
	}
	negative := complete
	negative.VulnerabilityConclusion, negative.Vulnerabilities = model.VulnerabilityConclusionNoFindings, 0
	receipt := func(t *testing.T, id, task string, code int) {
		t.Helper()
		res := submit(t, map[string]any{"vulnId": id, "taskId": task, "reviewer": "untrusted", "conclusion": "fixed", "evidence": negative, "reverifyAt": time.Now().Format(time.RFC3339)})
		require.Equal(t, code, res.Code)
		require.Equal(t, code == 0, res.Success)
	}
	read := func(t *testing.T, id string) *model.Vul {
		t.Helper()
		doc, err := v.FindById(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, doc)
		return doc
	}
	t.Run("older receipt cannot consume newer attempt", func(t *testing.T) {
		rec := &model.Vul{Status: model.VulStatusOpen}
		require.NoError(t, v.Insert(ctx, rec))
		id := rec.Id.Hex()
		old := startReview(t, id)
		current := startReview(t, id)
		before := read(t, id)
		receipt(t, id, old, 409)
		receipt(t, id, "", 409)
		require.Equal(t, before, read(t, id))
		receipt(t, id, current, 0)
		done := read(t, id)
		require.Equal(t, "system", done.ReverifyBy)
		require.Equal(t, "fixed", done.Status)
		require.Len(t, done.ResolutionEvents, 1)
		receipt(t, id, current, 409)
		require.Equal(t, done, read(t, id))
	})
	t.Run("new manual remark wins even at unchanged status", func(t *testing.T) {
		rec := &model.Vul{Status: model.VulStatusOpen}
		require.NoError(t, v.Insert(ctx, rec))
		id := rec.Id.Hex()
		dispose := func(note string) {
			n, err := v.RecordDisposition(ctx, []string{id}, model.VulStatusFalsePositive, model.RiskDisposition{Remark: note}, time.Now())
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		}
		dispose("private first")
		task := startReview(t, id)
		dispose("private second")
		before := read(t, id)
		receipt(t, id, task, 409)
		after := read(t, id)
		require.Equal(t, before.Status, after.Status)
		require.Equal(t, before.Disposition, after.Disposition)
		require.Equal(t, before.ResolutionEvents, after.ResolutionEvents)
		require.Equal(t, before.FixedAt, after.FixedAt)
		require.Equal(t, "failed", after.ReverifyStatus)
		require.True(t, after.VerifyPending)
		require.Equal(t, "inconclusive", after.ReverifyConclusion)
	})
	t.Run("legacy unbound receipt cannot erase manual decision", func(t *testing.T) {
		rec := &model.Vul{Status: model.VulStatusIgnored, Disposition: &model.RiskDisposition{Remark: "private"}}
		require.NoError(t, v.Insert(ctx, rec))
		before := read(t, rec.Id.Hex())
		receipt(t, rec.Id.Hex(), "", 409)
		require.Equal(t, before, read(t, rec.Id.Hex()))
	})
	t.Run("reservation conflict protects newer decision", func(t *testing.T) {
		rec := &model.Vul{Status: model.VulStatusOpen}
		require.NoError(t, v.Insert(ctx, rec))
		require.Equal(t, model.ErrReverifyConflict, v.MarkReverifyStarted(ctx, rec, "", "test"))
		_, err := v.MarkIgnored(ctx, []string{rec.Id.Hex()})
		require.NoError(t, err)
		require.Equal(t, model.ErrReverifyConflict, v.MarkReverifyStarted(ctx, rec, "stale", "test"))
		doc := read(t, rec.Id.Hex())
		require.Equal(t, model.VulStatusIgnored, doc.Status)
		require.Empty(t, doc.ReverifyStatus)
	})
	t.Run("excluded attempt leaves pending review", func(t *testing.T) {
		rec := &model.Vul{Status: model.VulStatusIgnored, Disposition: &model.RiskDisposition{Remark: "private"}}
		require.NoError(t, v.Insert(ctx, rec))
		id := rec.Id.Hex()
		task := startReview(t, id)
		receipt := submit(t, map[string]any{"vulnId": id, "taskId": task, "reviewer": "untrusted", "conclusion": "inconclusive",
			"evidence": model.TaskPhaseSummary{Phase: "poc", Status: model.TaskPhaseFailed, ReasonCodes: []string{"exclusions_unavailable"}}})
		require.True(t, receipt.Success)
		doc := read(t, id)
		require.Equal(t, "failed", doc.ReverifyStatus)
		require.Equal(t, "排除配置无法确认，未执行复验", doc.ReverifyMessage)
		require.Equal(t, "system", doc.ReverifyBy)
		require.True(t, doc.VerifyPending)
		require.Equal(t, rec.Disposition, doc.Disposition)
		require.Equal(t, rec.Status, doc.Status)
	})
	t.Run("unavailable queue closes only its request", func(t *testing.T) {
		broken := miniredis.RunT(t)
		broken.SetError("queue unavailable")
		bad := redis.NewClient(&redis.Options{Addr: broken.Addr(), MaxRetries: -1})
		defer bad.Close()
		s.Scheduler = scheduler.NewScheduler(bad)
		rec := &model.Vul{Status: model.VulStatusIgnored, Disposition: &model.RiskDisposition{Remark: "private"}}
		require.NoError(t, v.Insert(ctx, rec))
		id := rec.Id.Hex()
		res, err := logic.NewVulReverifyLogic(ctx, s).VulReverify(&types.VulReverifyReq{Ids: []string{id}})
		require.NoError(t, err)
		require.NotZero(t, res.Code)
		require.Empty(t, res.TaskIds)
		after := read(t, id)
		require.Equal(t, "failed", after.ReverifyStatus)
		require.True(t, after.VerifyPending)
		require.Equal(t, rec.Disposition, after.Disposition)
		require.Equal(t, rec.Status, after.Status)
	})
}
