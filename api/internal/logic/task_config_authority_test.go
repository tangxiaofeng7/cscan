package logic

import (
	"context"
	"encoding/json"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// The request owns target/name/orgId/workers. A client config, template or
// profile must not override them or smuggle scheduler fields.
func TestOverlayTaskConfigStripsReservedKeys(t *testing.T) {
	dst := map[string]interface{}{"keep": 1, "target": "192.0.2.1"}
	src := map[string]interface{}{
		"target": "10.0.0.0/8", "name": "smuggled", "orgId": "507f1f77bcf86cd799439011",
		"workers": []interface{}{"edge"}, "batchSize": float64(1), "subTaskCount": float64(1),
		"domainscan": map[string]interface{}{"enable": true}, "customField": "x",
	}
	overlayTaskConfig(dst, src)
	require.Equal(t, map[string]interface{}{
		"keep": 1, "target": "192.0.2.1",
		"domainscan": map[string]interface{}{"enable": true}, "customField": "x",
	}, dst)
}

func TestOverlayTaskConfigJSONIgnoresInvalidAndEmpty(t *testing.T) {
	dst := map[string]interface{}{}
	overlayTaskConfigJSON(dst, "")
	overlayTaskConfigJSON(dst, "{not json")
	overlayTaskConfigJSON(dst, "null")
	require.Empty(t, dst)
	overlayTaskConfigJSON(dst, `{"portscan":{"enable":true},"target":"x"}`)
	require.Equal(t, map[string]interface{}{"portscan": map[string]interface{}{"enable": true}}, dst)
}

func newTaskCreateFixture(t *testing.T) (context.Context, *svc.ServiceContext, *model.Organization, *model.Organization) {
	t.Helper()
	db := testdb.Open(t)
	s := &svc.ServiceContext{
		MongoDB:           db,
		OrganizationModel: model.NewOrganizationModel(db),
		ProfileModel:      model.NewTaskProfileModel(db),
	}
	org := &model.Organization{Name: "unit", Status: model.StatusEnable}
	require.NoError(t, s.OrganizationModel.Insert(context.Background(), org))
	disabled := &model.Organization{Name: "retired", Status: model.StatusDisable}
	require.NoError(t, s.OrganizationModel.Insert(context.Background(), disabled))
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, "synthetic")
	return ctx, s, org, disabled
}

const draftScanConfig = `{"domainscan":{"enable":true,"subfinder":true}}`

func TestMainTaskCreateRejectsInvalidOrganization(t *testing.T) {
	ctx, s, org, disabled := newTaskCreateFixture(t)
	l := NewMainTaskCreateLogic(ctx, s)
	for _, tc := range []struct {
		name, orgId, wantMsg string
	}{
		{"malformed id", "../507f", "组织不可用"},
		{"unknown id", "507f1f77bcf86cd799439011", "组织不可用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := l.MainTaskCreate(&types.MainTaskCreateReq{
				SaveAsDraft: true, Name: "draft", Target: "example.com", OrgId: tc.orgId, Config: draftScanConfig,
			})
			require.NoError(t, err)
			require.Equal(t, 400, resp.Code)
			require.Contains(t, resp.Msg, tc.wantMsg)
		})
	}
	// Disabled organizations are rejected for every task, not only drafts.
	resp, err := l.MainTaskCreate(&types.MainTaskCreateReq{
		Name: "live", Target: "example.com", OrgId: disabled.Id.Hex(), Config: draftScanConfig,
	})
	require.NoError(t, err)
	require.Equal(t, 400, resp.Code)

	// A valid organization is accepted and recorded in both the task and its config.
	resp, err = l.MainTaskCreate(&types.MainTaskCreateReq{
		SaveAsDraft: true, Name: "draft", Target: "example.com", OrgId: org.Id.Hex(), Config: draftScanConfig,
	})
	require.NoError(t, err)
	require.Equal(t, 0, resp.Code, resp.Msg)
	task, err := s.GetMainTaskModel().FindById(ctx, resp.Id)
	require.NoError(t, err)
	require.Equal(t, org.Id.Hex(), task.OrgId)
	var cfg map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(task.Config), &cfg))
	require.Equal(t, org.Id.Hex(), cfg["orgId"])
}

func TestMainTaskCreateRejectsMalformedConfig(t *testing.T) {
	ctx, s, _, _ := newTaskCreateFixture(t)
	l := NewMainTaskCreateLogic(ctx, s)
	for _, raw := range []string{`{"domainscan":`, `[1,2]`, `"text"`} {
		resp, err := l.MainTaskCreate(&types.MainTaskCreateReq{
			SaveAsDraft: true, Name: "draft", Target: "example.com", Config: raw,
		})
		require.NoError(t, err, raw)
		require.Equal(t, 400, resp.Code, raw)
		require.Contains(t, resp.Msg, "JSON", raw)
	}
	total, err := s.GetMainTaskModel().Count(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, total)
}

func TestMainTaskCreateRequestFieldsOverrideConfig(t *testing.T) {
	ctx, s, org, _ := newTaskCreateFixture(t)
	l := NewMainTaskCreateLogic(ctx, s)
	// The config tries to swap the validated target, the organization, the workers and the batch plan.
	raw := `{"domainscan":{"enable":true},"target":"10.0.0.0/8","orgId":"attacker","workers":["rogue"],` +
		`"batchSize":1,"subTaskCount":1,"name":"renamed"}`
	resp, err := l.MainTaskCreate(&types.MainTaskCreateReq{
		SaveAsDraft: true, Name: "draft", Target: "example.com", OrgId: org.Id.Hex(),
		Workers: []string{"edge-1"}, Config: raw,
	})
	require.NoError(t, err)
	require.Equal(t, 0, resp.Code, resp.Msg)
	task, err := s.GetMainTaskModel().FindById(ctx, resp.Id)
	require.NoError(t, err)
	var cfg map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(task.Config), &cfg))
	require.Equal(t, "example.com", cfg["target"])
	require.Equal(t, "draft", cfg["name"])
	require.Equal(t, org.Id.Hex(), cfg["orgId"])
	require.Equal(t, []interface{}{"edge-1"}, cfg["workers"])
	for _, key := range []string{"batchSize", "subTaskCount"} {
		require.NotContains(t, cfg, key)
	}
}

// Switching the profile of a draft must keep the task-level fields of the stored config.
func TestMainTaskUpdateKeepsTaskFieldsWhenSwitchingProfile(t *testing.T) {
	ctx, s, org, _ := newTaskCreateFixture(t)
	profile := &model.TaskProfile{Name: "ports-only", Config: `{"portscan":{"enable":true},"orgId":"from-profile","target":"from-profile"}`}
	require.NoError(t, s.ProfileModel.Insert(context.Background(), profile))

	draft := &model.MainTask{
		TaskId: "draft-1", Name: "draft", Target: "example.com", OrgId: org.Id.Hex(), Status: model.TaskStatusCreated,
		Config: `{"target":"example.com","orgId":"` + org.Id.Hex() + `","workers":["edge-1"],"customField":"x","domainscan":{"enable":true}}`,
	}
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, draft))

	resp, err := NewMainTaskUpdateLogic(ctx, s).MainTaskUpdate(&types.MainTaskUpdateReq{
		Id: draft.Id.Hex(), ProfileId: profile.Id.Hex(), DraftRevision: &draft.DraftRevision,
	})
	require.NoError(t, err)
	require.Equal(t, 0, resp.Code, resp.Msg)

	updated, err := s.GetMainTaskModel().FindById(ctx, draft.Id.Hex())
	require.NoError(t, err)
	var cfg map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(updated.Config), &cfg))
	require.Equal(t, org.Id.Hex(), cfg["orgId"])
	require.Equal(t, []interface{}{"edge-1"}, cfg["workers"])
	require.Equal(t, "example.com", cfg["target"])
	require.Equal(t, "x", cfg["customField"])
	require.Equal(t, map[string]interface{}{"enable": true}, cfg["portscan"])
	require.Equal(t, map[string]interface{}{"enable": true}, cfg["domainscan"])
}
