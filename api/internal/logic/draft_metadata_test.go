package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestDraftMetadataGuard(t *testing.T) {
	// 无执行配置，保护失效时也不会提交或启动任务。
	for _, tc := range []struct{ label, name, org, field string }{
		{"empty", "", "", "名称"},
		{"whitespace", " \t\n　", "", "名称"},
		{"invalid", "示例", "nope", "组织"},
		{"zero", "示例", primitive.NilObjectID.Hex(), "组织"},
		{"noncanonical", "示例", "ABCDEF1234567890ABCDEF12", "组织"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s := rejectBeforeStorage(t)
			resp, err := NewMainTaskCreateLogic(t.Context(), s).MainTaskCreate(&types.MainTaskCreateReq{
				Name: tc.name, OrgId: tc.org, Target: "example.invalid", SaveAsDraft: true,
			})
			require.NoError(t, err)
			require.Equal(t, 400, resp.Code)
			require.Contains(t, resp.Msg, tc.field)
		})
	}

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	mt.Run("optional or active", func(mt *mtest.T) {
		s := &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(mt.DB)}
		l := NewMainTaskCreateLogic(mt.Context(), s)
		req := &types.MainTaskCreateReq{Name: " 组内示例 ", SaveAsDraft: true}
		require.Nil(mt, l.validateDraftMetadata(req))
		require.Empty(mt, mt.GetAllStartedEvents())
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".organization", mtest.FirstBatch,
			bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable}}))
		req.OrgId = id.Hex()
		original := *req
		require.Nil(mt, l.validateDraftMetadata(req))
		require.Equal(mt, original, *req)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
	for _, tc := range []struct {
		label string
		code  int
	}{
		{"missing", 400},
		{"disabled", 400},
		{"unavailable", 500},
	} {
		mt.Run(tc.label, func(mt *mtest.T) {
			s := &svc.ServiceContext{MongoDB: mt.DB, OrganizationModel: model.NewOrganizationModel(mt.DB)}
			ns := mt.DB.Name() + ".organization"
			// 创建路径先读取全局黑名单（无配置文档即无规则），再核对组织
			noBlacklist := mtest.CreateCursorResponse(0, mt.DB.Name()+".blacklist_config", mtest.FirstBatch)
			switch tc.label {
			case "missing":
				mt.AddMockResponses(noBlacklist, mtest.CreateCursorResponse(0, ns, mtest.FirstBatch))
			case "disabled":
				mt.AddMockResponses(noBlacklist, mtest.CreateCursorResponse(0, ns, mtest.FirstBatch,
					bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusDisable}}))
			case "unavailable":
				mt.AddMockResponses(noBlacklist, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-database"}))
			}

			resp, err := NewMainTaskCreateLogic(mt.Context(), s).MainTaskCreate(&types.MainTaskCreateReq{
				Name: "示例", OrgId: id.Hex(), Target: "example.invalid", SaveAsDraft: true,
			})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			require.Contains(mt, resp.Msg, "组织")
			require.NotContains(mt, resp.Msg, "private-database")
			require.NotContains(mt, resp.Msg, id.Hex())
			events := mt.GetAllStartedEvents()
			require.NotEmpty(mt, events)
			org := events[len(events)-1]
			require.Equal(mt, "find", org.CommandName)
			require.Equal(mt, "organization", org.Command.Lookup("find").StringValue())
			require.Equal(mt, id, org.Command.Lookup("filter", "_id").ObjectID())
			for _, event := range events[:len(events)-1] {
				require.Equal(mt, "blacklist_config", event.Command.Lookup("find").StringValue(), "no write precedes a rejected draft")
			}
		})
	}

	mt.Run("conflicting organization", func(mt *mtest.T) {
		// The request field owns the organization. A config that names another
		// organization is not an error; its value is dropped before anything is stored.
		s := &svc.ServiceContext{MongoDB: mt.DB, OrganizationModel: model.NewOrganizationModel(mt.DB)}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearEvents()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, mt.DB.Name()+".blacklist_config", mtest.FirstBatch),
			mtest.CreateCursorResponse(0, mt.DB.Name()+".organization", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable}}),
			mtest.CreateSuccessResponse(),
			mtest.CreateCursorResponse(0, mt.DB.Name()+".blacklist_config", mtest.FirstBatch),
			mtest.CreateSuccessResponse(),
		)
		for _, org := range []string{id.Hex(), ""} {
			req := &types.MainTaskCreateReq{
				Name: "示例", OrgId: org, Target: "example.invalid", SaveAsDraft: true,
				Config: `{"orgId":"other-organization","workers":["smuggled"],"domainscan":{"enable":true}}`,
			}
			original := *req
			resp, err := NewMainTaskCreateLogic(mt.Context(), s).MainTaskCreate(req)
			require.NoError(mt, err)
			require.Equal(mt, 0, resp.Code, resp.Msg)
			require.Equal(mt, original, *req)
		}
		inserts := 0
		for _, event := range mt.GetAllStartedEvents() {
			if event.CommandName != "insert" {
				continue
			}
			inserts++
			values, err := event.Command.Lookup("documents").Array().Values()
			require.NoError(mt, err)
			require.Len(mt, values, 1, "one draft per request")
			doc := values[0].Document()
			config := doc.Lookup("config").StringValue()
			require.NotContains(mt, config, "other-organization", "a config organization never reaches storage")
			require.NotContains(mt, config, "smuggled", "config workers never reach storage")
			require.Contains(mt, config, `"domainscan"`, "scan phases from the config are kept")
		}
		require.Equal(mt, 2, inserts)
	})
}
