package poc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTemplateSyncPreservesLibraryMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx := t.Context()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(context.Background())
	send := func(t *testing.T, s *svc.ServiceContext, force bool, content ...string) types.NucleiTemplateSyncResp {
		t.Helper()
		body := types.NucleiTemplateSyncReq{Force: force}
		for _, raw := range content {
			body.Templates = append(body.Templates, types.NucleiTemplateUploadItem{Path: "metadata.yaml", Content: raw})
		}
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(ctx, "POST", "/", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		NucleiTemplateSyncHandler(s)(w, req)
		var resp types.NucleiTemplateSyncResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		return resp
	}
	const existing = "id: existing\ninfo:\n  name: updated\n"
	const added = "id: added\ninfo:\n  name: new\n"
	for _, tc := range []struct {
		name                  string
		force                 bool
		content               []string
		code, success, failed int
	}{
		{"legacy clear", true, []string{"invalid", "broken"}, 400, 0, 2},
		{"legacy clear with content", true, []string{existing}, 400, 0, 1},
		{"invalid", false, []string{"", "invalid", "id: [", "id: missing", "info:\n  id: existing\n  name: nested"}, 400, 0, 5},
		{"storage failure", false, []string{"id: blocked\ninfo:\n  name: rejected"}, 500, 0, 1},
		{"partial", false, []string{added, "invalid"}, 206, 1, 1},
		{"complete", false, []string{existing}, 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := client.Database("sync_" + primitive.NewObjectID().Hex())
			defer db.Drop(context.Background())
			require.NoError(t, db.CreateCollection(ctx, "nuclei_template", options.CreateCollection().SetValidator(bson.M{
				"template_id": bson.M{"$ne": "blocked"},
			})))
			s := &svc.ServiceContext{MongoDB: db, NucleiTemplateModel: model.NewNucleiTemplateModel(db)}
			records := db.Collection("nuclei_template")
			for _, key := range []string{"untouched", "existing"} {
				_, err := records.InsertOne(ctx, bson.M{
					"template_id": key, "name": key, "enabled": false, "protocol": "fixture", "product": "", "severity": "info",
				})
				require.NoError(t, err)
			}
			filter := bson.M{"template_id": "untouched"}
			before, err := records.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			resp := send(t, s, tc.force, tc.content...)
			after, err := records.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
			require.Equal(t, tc.code, resp.Code, resp.Msg)
			require.Equal(t, tc.success, resp.SuccessCount)
			require.Equal(t, tc.failed, resp.ErrorCount)
			require.NotEmpty(t, resp.Msg)
			if tc.force {
				require.Contains(t, resp.Msg, "不支持清空")
			} else if tc.name == "storage failure" {
				require.Equal(t, 1, resp.WriteErrorCount)
				require.Contains(t, resp.Msg, "写入失败")
			} else {
				require.Equal(t, tc.failed, resp.InvalidCount)
			}
			current, err := s.NucleiTemplateModel.FindByTemplateId(ctx, "existing")
			require.NoError(t, err)
			require.NotNil(t, current)
			require.False(t, current.Enabled)
			if tc.code == 0 {
				require.Equal(t, "updated", current.Name)
			} else {
				require.Equal(t, "existing", current.Name)
			}
			count, err := records.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			if tc.name == "partial" {
				require.EqualValues(t, 3, count)
			} else {
				require.EqualValues(t, 2, count)
			}
		})
	}
}
