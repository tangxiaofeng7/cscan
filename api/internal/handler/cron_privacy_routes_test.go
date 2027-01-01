package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredCronReadPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.CronTaskModel = model.NewCronTaskModel(a.s.MongoDB)
	menus := []string{model.MenuCronTask, "/space-engine/cron-task"}
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: menus},
		{Name: "cron-reader", MenuPaths: menus},
		{Name: "cron-limited", MenuPaths: []string{"/dashboard"}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	_, admin := a.account(t, "cron-admin", model.RoleAdmin)
	_, reader := a.account(t, "cron-reader", "cron-reader")
	_, denied := a.account(t, "cron-limited", "cron-limited")

	// 直接存入停用的合成记录。仅检查管理读取，不创建调度或执行任务。
	const marker = "private-cron-fixture-"
	type fixture struct {
		name, kind, config, target, query string
		restricted                        bool
	}
	records := map[string]fixture{
		"ordinary-scan": {
			name: "普通记录", kind: "scan", target: "local-label", config: `{"display":"ordinary"}`,
		},
		"ordinary-space": {
			name: "普通查询", kind: "space_engine", query: "local-record-label",
		},
		"hidden-name": {
			name: "apiKey=" + marker + "name", kind: "scan", restricted: true,
		},
		"hidden-config": {
			name: "旧配置", kind: "scan", restricted: true,
			config: `{"fields":[{"key":"password","value":"` + marker + `config"}]}`,
		},
		"hidden-query": {
			name: "旧查询", kind: "space_engine", query: "token=" + marker + "query", restricted: true,
		},
		"hidden-target": {
			name: "旧目标", kind: "scan", target: "password=" + marker + "target", restricted: true,
		},
		"hidden-preview": {
			// 前 100 字节只有值，没有说明其敏感性的键，必须先判断完整原文。
			name: "旧摘要", kind: "scan", restricted: true,
			target: `{"value":"` + marker + `preview","note":"` + strings.Repeat("x", 100) + `","key":"apiKey"}`,
		},
	}
	coll := a.s.MongoDB.Collection("cron_task")
	for id, record := range records {
		doc := model.CronTask{
			Id: primitive.NewObjectID(), CronTaskId: id, Name: record.name,
			TaskType: record.kind, Status: model.StatusDisable,
			Target: record.target, Config: record.config, Query: record.query,
		}
		if record.kind == "scan" {
			doc.TargetMode, doc.ConfigSource = "manual", "custom"
		} else {
			doc.Platform, doc.MaxResults = "fixture", 7
		}
		_, err := coll.InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cursor, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(ctx, &rows))
		return rows
	}
	before := snapshot(t)
	require.Equal(t, len(records), len(before))

	type item struct {
		ID, Name, TaskType, Status, Config, Target, TargetShort, Query string
		TargetMode, ConfigSource, Platform                             string
		MaxResults                                                     int
		Restricted                                                     bool
		NameRevision, EditRevision                                     json.RawMessage
	}
	checkItem := func(t *testing.T, row item, detail bool) {
		t.Helper()
		want, found := records[row.ID]
		require.True(t, found, "unrecognized plan returned")
		require.Equal(t, want.restricted, row.Restricted, row.ID)
		if want.restricted {
			require.True(t, row.NameRevision == nil && row.EditRevision == nil, "restricted record returned a revision")
			require.Equal(t, "[redacted]", row.Name)
			require.Empty(t, row.Config+row.Query+row.Target+row.TargetShort)
			current, err := a.s.CronTaskModel.FindRecordForEdit(ctx, row.ID)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Empty(t, current.EditRevision())
			return
		}
		require.Equal(t, want.name, row.Name)
		require.Equal(t, want.kind, row.TaskType)
		require.Equal(t, model.StatusDisable, row.Status)
		if want.kind == "scan" {
			require.Equal(t, want.target, row.Target)
			require.Equal(t, "manual", row.TargetMode)
			require.Equal(t, "custom", row.ConfigSource)
			if detail {
				require.Equal(t, want.config, row.Config)
			} else {
				require.Empty(t, row.Config)
				require.Equal(t, want.target, row.TargetShort)
			}
		} else {
			require.Equal(t, want.query, row.Query)
			require.Equal(t, "fixture", row.Platform)
			require.Equal(t, 7, row.MaxResults)
		}
		if detail {
			current, err := a.s.CronTaskModel.FindRecordForEdit(ctx, row.ID)
			require.NoError(t, err)
			require.NotNil(t, current)
			var revision string
			require.NoError(t, json.Unmarshal(row.EditRevision, &revision))
			require.NotEmpty(t, revision)
			require.Equal(t, current.EditRevision(), revision)
			if want.kind == "scan" {
				require.NoError(t, json.Unmarshal(row.NameRevision, &revision))
				require.NotEmpty(t, revision)
				require.Equal(t, current.Record.NameRevision(), revision)
			}
		}
	}

	for _, operation := range []string{"list", "detail"} {
		t.Run(operation, func(t *testing.T) {
			path := "/api/v1/task/cron/" + operation
			detail := operation == "detail"
			check := func(token, id string, status, code int) {
				t.Helper()
				body := bson.M{"page": 1, "pageSize": 20}
				if detail {
					body = bson.M{"id": id}
				}
				var raw json.RawMessage
				// check 同时校验正式路由的 HTTP 状态、业务码及 no-store。
				a.check(t, token, http.MethodPost, path, body, status, code, &raw)
				require.False(t, bytes.Contains(raw, []byte(marker)), "private field returned on %s", path)
				require.True(t, reflect.DeepEqual(before, snapshot(t)), "read changed stored records")
				if code != 0 {
					for recordID := range records {
						require.False(t, bytes.Contains(raw, []byte(recordID)))
					}
				} else if detail {
					var reply struct{ Data item }
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.Equal(t, id, reply.Data.ID)
					checkItem(t, reply.Data, true)
				} else {
					var reply struct {
						Data struct {
							List  []item
							Total int
						}
					}
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.Equal(t, len(records), reply.Data.Total)
					require.Equal(t, len(records), len(reply.Data.List))
					seen := map[string]bool{}
					for _, row := range reply.Data.List {
						require.False(t, seen[row.ID])
						seen[row.ID] = true
						checkItem(t, row, false)
					}
				}
				t.Logf("POST %s http=%d business=%d", path, status, code)
			}
			check("", "hidden-preview", 401, 401)
			check(denied, "hidden-preview", 403, 403)
			for _, token := range []string{admin, reader} {
				if !detail {
					check(token, "", 200, 0)
					for keyword, count := range map[string]int{marker: 0, "旧": 0, "普通": 2} {
						var page struct {
							Data struct {
								List  []item
								Total int
							}
						}
						a.check(t, token, http.MethodPost, path, bson.M{
							"page": 2, "pageSize": 1, "keyword": keyword,
						}, 200, 0, &page)
						require.Equal(t, count, page.Data.Total)
						require.Len(t, page.Data.List, count/2)
					}
					require.True(t, reflect.DeepEqual(before, snapshot(t)))
					continue
				}
				for id := range records {
					check(token, id, 200, 0)
				}
			}
		})
	}
}
