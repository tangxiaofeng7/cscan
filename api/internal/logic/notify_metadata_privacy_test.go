package logic

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestNotifyMetadataPrivacyRejectsInputMongo(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*types.NotifyConfigSaveReq)
	}{
		{"name", func(r *types.NotifyConfigSaveReq) { r.Name = "通知 cscan_pat_private-fixture" }},
		{"provider", func(r *types.NotifyConfigSaveReq) { r.Provider = "cscan_mcp_private-fixture" }},
		{"template", func(r *types.NotifyConfigSaveReq) {
			r.MessageTemplate = "通知\nAuthorization: Bearer private-fixture"
		}},
		{"URL user info", func(r *types.NotifyConfigSaveReq) { r.WebURL = "https://user:private-fixture@display.invalid" }},
		{"URL token", func(r *types.NotifyConfigSaveReq) { r.WebURL = "https://display.invalid/app?token=private-fixture" }},
		{"fingerprint", func(r *types.NotifyConfigSaveReq) {
			r.HighRiskFilter = &types.HighRiskFilter{HighRiskFingerprints: []string{"正常", "apiKey=private-fixture"}}
		}},
		{"severity", func(r *types.NotifyConfigSaveReq) {
			r.HighRiskFilter = &types.HighRiskFilter{HighRiskPocSeverities: []string{"high", "token=private-fixture"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-metadata-store")
			coll := s.MongoDB.Collection("notify_config")
			save := NewNotifyConfigSaveLogic(ctx, s)
			req := types.NotifyConfigSaveReq{Name: "通知", Provider: "smtp", Status: model.StatusDisable, Config: "{}"}
			tc.edit(&req)
			resp, err := save.NotifyConfigSave(&req)
			require.NoError(t, err)
			require.Equal(t, 400, resp.Code)
			require.NotContains(t, resp.Msg, "private-fixture")
			count, err := coll.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}
}

func TestNotifyMetadataPrivacyHistoricalMongo(t *testing.T) {
	for _, tc := range []struct {
		name, provider string
		locked         bool
	}{
		{"readable", "smtp", false},
		{"locked", "smtp", true},
		{"private provider", "cscan_mcp_private-fixture", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			store := model.NewNotifyConfigStore(s.MongoDB, "fixture-historical-metadata")
			doc := &model.NotifyConfig{
				Name: "团队 cscan_pat_private-fixture", Provider: tc.provider,
				Status: model.StatusEnable, Config: `{"password":"private-fixture"}`,
				MessageTemplate: "通知\nBearer private-fixture",
				WebURL:          "https://user:private-fixture@display.invalid",
				HighRiskFilter: &model.HighRiskFilter{
					HighRiskFingerprints:  []string{"正常", "apiKey=private-fixture"},
					HighRiskPocSeverities: []string{"high", "token=private-fixture"},
				},
			}
			require.NoError(t, store.Insert(ctx, doc))
			s.NotifyConfigModel = store
			if tc.locked {
				s.NotifyConfigModel = model.NewNotifyConfigModel(s.MongoDB)
			}
			raw := func() bson.Raw {
				t.Helper()
				record, err := s.MongoDB.Collection("notify_config").FindOne(ctx, bson.M{"_id": doc.Id}).Raw()
				require.NoError(t, err)
				return record
			}
			list := func() types.NotifyConfig {
				t.Helper()
				result, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
				require.NoError(t, err)
				require.Zero(t, result.Code)
				encoded, err := json.Marshal(result)
				require.NoError(t, err)
				require.False(t, bytes.Contains(encoded, []byte("private-fixture")), "list exposed a stored credential")
				require.Len(t, result.List, 1)
				row := result.List[0]
				require.Equal(t, doc.Id.Hex(), row.Id)
				require.NotEmpty(t, row.Revision)
				require.Equal(t, tc.locked, row.CredentialsUnavailable)
				return row
			}
			before := raw()
			row := list()
			require.Equal(t, model.StatusEnable, row.Status)
			require.True(t, bytes.Equal(before, raw()), "list changed the stored record")

			// Match the status-only request built from the visible row by the console.
			edit := &types.NotifyConfigSaveReq{
				Id: row.Id, Revision: row.Revision, Provider: row.Provider, Name: row.Name,
				MessageTemplate: row.MessageTemplate, WebURL: row.WebURL,
				Status: model.StatusEnable, KeepConfig: true, Config: "{}",
			}
			save := NewNotifyConfigSaveLogic(ctx, s)
			refused, err := save.NotifyConfigSave(edit)
			require.NoError(t, err)
			require.NotZero(t, refused.Code)
			require.True(t, bytes.Equal(before, raw()))
			edit.Status = model.StatusDisable
			resp, err := save.NotifyConfigSave(edit)
			require.NoError(t, err)
			require.Zero(t, resp.Code)
			after := raw()
			require.Equal(t, model.StatusDisable, after.Lookup("status").StringValue())
			for _, key := range []string{"name", "provider", "message_template", "web_url", "high_risk_filter", "config", "sealed_config"} {
				require.True(t, before.Lookup(key).Equal(after.Lookup(key)), "disable changed %s", key)
			}
			disabled := list()
			require.Equal(t, model.StatusDisable, disabled.Status)
			require.NotEqual(t, row.Revision, disabled.Revision)
			edit.Status, edit.Revision = model.StatusEnable, disabled.Revision
			refused, err = save.NotifyConfigSave(edit)
			require.NoError(t, err)
			require.NotZero(t, refused.Code)
			require.True(t, bytes.Equal(after, raw()))
		})
	}
}

func TestNotifyMetadataPrivacyTestForm(t *testing.T) {
	for _, req := range []types.NotifyConfigTestReq{
		{Provider: "mock", Config: "{}", MessageTemplate: "authorization: Bearer private-fixture"},
		{Provider: "cscan_pat_private-fixture", Config: "{}"},
	} {
		resp, err := NewNotifyConfigTestLogic(t.Context(), nil).NotifyConfigTest(&req)
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
		require.NotContains(t, resp.Msg, "private-fixture")
	}
}

func TestNotifyPrivateRevisionMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	doc := &model.NotifyConfig{Provider: "smtp", Name: "fixture", Config: "{}", Status: model.StatusEnable}
	require.NoError(t, s.NotifyConfigModel.Insert(ctx, doc))
	record := bson.M{"_id": doc.Id}
	collection := s.MongoDB.Collection("notify_config")
	read := func(revision string) types.NotifyConfig {
		t.Helper()
		_, err := collection.UpdateOne(ctx, record, bson.M{"$set": bson.M{"revision": revision}})
		require.NoError(t, err)
		result, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Len(t, result.List, 1)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		require.False(t, bytes.Contains(encoded, []byte("private-fixture")))
		require.NotEmpty(t, result.List[0].Revision)
		return result.List[0]
	}
	first := read("token=private-fixture-one")
	second := read("token=private-fixture-two")
	require.NotEqual(t, first.Revision, second.Revision)
	stop := &types.NotifyConfigSaveReq{
		Id: first.Id, Revision: first.Revision, Name: first.Name, Provider: first.Provider,
		KeepConfig: true, Config: "{}", Status: model.StatusDisable,
	}
	save := NewNotifyConfigSaveLogic(ctx, s)
	conflict, err := save.NotifyConfigSave(stop)
	require.NoError(t, err)
	require.Equal(t, 409, conflict.Code)
	stop.Revision = second.Revision
	resp, err := save.NotifyConfigSave(stop)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	row, err := s.NotifyConfigModel.FindById(ctx, doc.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, model.StatusDisable, row.Status)
	require.NotContains(t, row.EditRevision(), "private-fixture")
}

func TestNotifyPrivateFilterStatusMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	store := model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	s.NotifyConfigModel = store
	doc := &model.NotifyConfig{
		Provider: "mock", Name: "fixture", Config: "{}", Status: model.StatusEnable,
		HighRiskFilter: &model.HighRiskFilter{HighRiskFingerprints: []string{"token=private-fixture"}},
	}
	require.NoError(t, store.Insert(ctx, doc))
	req := &types.NotifyConfigSaveReq{
		Id: doc.Id.Hex(), Name: doc.Name, Provider: doc.Provider, Revision: doc.EditRevision(),
		KeepConfig: true, Config: "{}", Status: model.StatusDisable,
	}
	save := NewNotifyConfigSaveLogic(ctx, s)
	resp, err := save.NotifyConfigSave(req)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	disabled, err := store.FindById(ctx, req.Id)
	require.NoError(t, err)
	require.Equal(t, model.StatusDisable, disabled.Status)
	require.Equal(t, doc.HighRiskFilter, disabled.HighRiskFilter)

	req.Status, req.Revision = model.StatusEnable, disabled.EditRevision()
	resp, err = save.NotifyConfigSave(req)
	require.NoError(t, err)
	require.Equal(t, 400, resp.Code)
	unchanged, err := store.FindById(ctx, req.Id)
	require.NoError(t, err)
	require.Equal(t, disabled.EditRevision(), unchanged.EditRevision())
	require.Equal(t, model.StatusDisable, unchanged.Status)
	req.HighRiskFilter = &types.HighRiskFilter{HighRiskFingerprints: []string{"示例"}}
	resp, err = save.NotifyConfigSave(req)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
}

func TestNotifyMetadataPrivacyMultilineMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-multiline-metadata")
	req := types.NotifyConfigSaveReq{
		Name: "团队 A", Provider: "smtp", Status: model.StatusDisable, Config: "{}",
		MessageTemplate: "任务完成\r\n\n请查看报告", WebURL: "https://display.invalid:8443/console/",
		HighRiskFilter: &types.HighRiskFilter{
			HighRiskFingerprints:  []string{"示例", "Nginx"},
			HighRiskPocSeverities: []string{"高危", "medium"},
		},
	}
	save := NewNotifyConfigSaveLogic(ctx, s)
	resp, err := save.NotifyConfigSave(&req)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	result, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
	require.NoError(t, err)
	require.Zero(t, result.Code)
	require.Len(t, result.List, 1)
	row := result.List[0]
	require.Equal(t, req.Name, row.Name)
	require.Equal(t, req.Provider, row.Provider)
	require.Equal(t, req.MessageTemplate, row.MessageTemplate)
	require.Equal(t, req.WebURL, row.WebURL)
	require.NotNil(t, row.HighRiskFilter)
	require.Equal(t, req.HighRiskFilter.HighRiskFingerprints, row.HighRiskFilter.HighRiskFingerprints)
	require.Equal(t, []string{"high", "medium"}, row.HighRiskFilter.HighRiskPocSeverities)

	req.Id, req.Revision, req.KeepConfig = row.Id, row.Revision, true
	req.MessageTemplate = "通知\ntoken=private-fixture"
	resp, err = save.NotifyConfigSave(&req)
	require.NoError(t, err)
	require.Equal(t, 400, resp.Code)
	require.NotContains(t, resp.Msg, "private-fixture")
	unchanged, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
	require.NoError(t, err)
	require.Equal(t, result, unchanged)
}
