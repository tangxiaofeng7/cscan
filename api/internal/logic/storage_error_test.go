package logic

import (
	"bytes"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestAssetDiffErrorPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, operation := range []string{"list", "stat"} {
		mt.Run(operation, func(mt *mtest.T) {
			const detail = "private-database-value"
			var logs bytes.Buffer
			previous := logx.Reset()
			defer logx.SetWriter(previous)
			logx.SetWriter(logx.NewWriter(&logs))

			// Allow index setup, then fail the actual read with a diagnostic
			// containing data that should never appear in the application log.
			mt.AddMockResponses(mtest.CreateSuccessResponse(),
				mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: detail}))
			s := &svc.ServiceContext{MongoDB: mt.DB}
			switch operation {
			case "list":
				got, err := NewAssetDiffListLogic(mt.Context(), s).AssetDiffList(&types.AssetDiffListReq{})
				require.NoError(mt, err)
				require.Equal(mt, &types.AssetDiffListResp{Code: -1, Msg: "查询变化列表失败"}, got)
			case "stat":
				got, err := NewAssetDiffStatLogic(mt.Context(), s).AssetDiffStat(&types.AssetDiffStatReq{})
				require.NoError(mt, err)
				require.Equal(mt, &types.AssetDiffStatResp{Code: -1, Msg: "统计变化失败"}, got)
			}
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 2)
			require.Equal(mt, "createIndexes", events[0].CommandName)
			require.Equal(mt, "aggregate", events[1].CommandName)
			require.Contains(mt, logs.String(), "[AssetDiff] "+operation)
			require.NotContains(mt, logs.String(), detail)
		})
	}
}

// Acknowledged writes can still match zero records. Conversely, a matched
// but unchanged document is a valid update. No real database is used here.
func TestCatalogWriteReceipts(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, op := range []string{"edit", "disable", "rename", "delete"} {
		for _, tc := range []struct {
			name    string
			matched int32
			want    int
		}{
			{"missing", 0, 404},
			{"present", 1, 0},
		} {
			mt.Run(op+"/"+tc.name, func(mt *mtest.T) {
				s := &svc.ServiceContext{TagMappingModel: model.NewTagMappingModel(mt.DB)}
				mt.AddMockResponses(mtest.CreateSuccessResponse())
				s.FingerprintModel = model.NewFingerprintModel(mt.DB)
				mt.ClearEvents()
				mt.AddMockResponses(mtest.CreateSuccessResponse(
					bson.E{Key: "n", Value: tc.matched}, bson.E{Key: "nModified", Value: int32(0)},
				))
				id := primitive.NewObjectID().Hex()
				var got *types.BaseResp
				var err error
				switch op {
				case "edit":
					got, err = NewFingerprintSaveLogic(mt.Context(), s).FingerprintSave(&types.FingerprintSaveReq{Id: id, Name: "example", Rule: "fixture"})
				case "disable":
					got, err = NewFingerprintUpdateEnabledLogic(mt.Context(), s).UpdateEnabled(id, false)
				case "rename":
					got, err = NewTagMappingSaveLogic(mt.Context(), s).TagMappingSave(&types.TagMappingSaveReq{Id: id, AppName: "example", NucleiTags: []string{"example"}})
				case "delete":
					got, err = NewTagMappingDeleteLogic(mt.Context(), s).TagMappingDelete(&types.TagMappingDeleteReq{Id: id})
				}
				require.NoError(mt, err)
				require.NotNil(mt, got)
				require.EqualValues(mt, tc.want, got.Code)
				if tc.matched == 0 {
					require.Contains(mt, got.Msg, "不存在")
				}
				require.Len(mt, mt.GetAllStartedEvents(), 1)
			})
		}
	}
}

// A duplicate error includes the collection, index and submitted values. Check
// the full public message for both create and update, independent of the driver.
func TestCatalogWriteErrorPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, collection := range []string{"fingerprint", "http_service_mapping"} {
		for _, op := range []string{"insert", "update"} {
			for _, failure := range []struct {
				name string
				code int
				want types.BaseResp
			}{
				{"duplicate", 11000, types.BaseResp{Code: 409, Msg: "记录已存在，请检查后重试"}},
				{"other", 121, types.BaseResp{Code: 500, Msg: "保存失败"}},
			} {
				mt.Run(collection+"/"+op+"/"+failure.name, func(mt *mtest.T) {
					s := &svc.ServiceContext{}
					mt.AddMockResponses(mtest.CreateSuccessResponse())
					if collection == "fingerprint" {
						s.FingerprintModel = model.NewFingerprintModel(mt.DB)
					} else {
						mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+"."+collection, mtest.FirstBatch))
						s.HttpServiceMappingModel = model.NewHttpServiceMappingModel(mt.DB)
					}
					mt.ClearEvents()
					mt.AddMockResponses(mtest.CreateWriteErrorsResponse(mtest.WriteError{
						Code: failure.code, Message: "E11000 internal.collection index: private dup key: submitted-value",
					}))
					id := ""
					if op == "update" {
						id = primitive.NewObjectID().Hex()
					}
					var got *types.BaseResp
					var err error
					if collection == "fingerprint" {
						got, err = NewFingerprintSaveLogic(mt.Context(), s).FingerprintSave(&types.FingerprintSaveReq{Id: id, Name: "sample", Rule: "fixture"})
					} else {
						got, err = NewHttpServiceMappingSaveLogic(mt.Context(), s).HttpServiceMappingSave(&types.HttpServiceMappingSaveReq{Id: id, ServiceName: "sample"})
					}
					require.NoError(mt, err)
					event := mt.GetStartedEvent()
					require.NotNil(mt, event)
					require.Equal(mt, op, event.CommandName)
					require.Equal(mt, collection, event.Command.Lookup(op).StringValue())
					require.Equal(mt, &failure.want, got)
				})
			}
		}
	}
}
