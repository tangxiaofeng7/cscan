package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegistrationAdvice(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("text groups are opt-in, normalized and independent of registration", func(mt *mtest.T) {
		const targets = "192.0.2.10 example.com item.example.com 192.0.2.10"
		read := func(body string) map[string]json.RawMessage {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: "domain:example.com"}, {Key: "registration", Value: bson.M{
					"asset_affiliation": "财务部", "evidence": "private-evidence",
				}}}))
			w := httptest.NewRecorder()
			RegistrationAdviceHandler(&svc.ServiceContext{MongoDB: mt.DB})(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
			var result map[string]json.RawMessage
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &result))
			require.NotContains(mt, w.Body.String(), "private-evidence")
			require.NotContains(mt, w.Body.String(), "item.example.com")
			delete(result, "serverTime")
			return result
		}
		original := read(`{"targets":"` + targets + `"}`)
		require.NotContains(mt, original, "groups")
		result := read(`{"targets":"` + targets + `","includeGroups":true,"assetIds":[]}`)
		require.JSONEq(mt, `[{"id":"domain:example.com","label":"example.com"},{"id":"ip:192.0.2.10","label":"192.0.2.10"}]`, string(result["groups"]))
		require.Equal(mt, "1", string(result["missing"]))
		require.Equal(mt, "false", string(result["incomplete"]))
		delete(result, "groups")
		require.Equal(mt, original, result)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
	mt.Run("only current inventory readers can see the affiliation and contact", func(mt *mtest.T) {
		const path = "/api/v1/asset/target/registrationAdvice"
		const full = `[{"label":"example.com","registration":{"assetAffiliation":"财务部","responsiblePerson":"张三"}}]`
		const statusOnly = `[{"label":"example.com","registration":{"registered":true}}]`
		for _, tc := range []struct {
			role model.Role
			want string
		}{
			{model.Role{Name: "tasks", MenuPaths: []string{"/task/create"}}, statusOnly},
			{model.Role{Name: "reader", MenuPaths: []string{"/asset-management/space-search"}}, full},
			{model.Role{Name: model.RoleSuperadmin}, full},
		} {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: "domain:example.com"}, {Key: "registration", Value: bson.M{
					"asset_affiliation": "财务部", "responsible_person": " 张三 ", "authorization": "denied",
				}}},
				bson.D{{Key: "_id", Value: "domain:example.org"}, {Key: "registration", Value: bson.M{
					"authorization": "authorized", "asset_affiliation": "  ", "responsible_person": "",
				}}}))
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"targets":"example.com example.org"}`))
			ctx := context.WithValue(req.Context(), middleware.UserIdKey, "user")
			ctx = context.WithValue(ctx, middleware.RoleKey, tc.role.Name)
			handler := RegistrationAdviceHandler(&svc.ServiceContext{MongoDB: mt.DB})
			lookup := func(context.Context, string) (*model.Role, error) { return &tc.role, nil }
			middleware.ConsoleAccess(http.MethodPost, path, lookup, false, handler)(w, req.WithContext(ctx))
			require.Equal(mt, http.StatusOK, w.Code)
			var result map[string]json.RawMessage
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &result))
			require.JSONEq(mt, tc.want, string(result["registrations"]))
			require.Equal(mt, "1", string(result["missing"]))
		}
	})
	mt.Run("read only, grouped and limited to status without inventory access", func(mt *mtest.T) {
		id := primitive.NewObjectID()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, bson.D{{Key: "host", Value: "item.example.com"}}),
			mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: "domain:example.com"}, {Key: "registration", Value: bson.M{
					"asset_affiliation": "private-team", "responsible_person": "private-person",
					"approval_source": "doc", "partial": true, "evidence": "private-evidence", "actor": "private-actor",
				}}}),
		)
		body, err := json.Marshal(adviceRequest{Targets: "example.com\nother.example.org\ninvalid", AssetIDs: []string{id.Hex(), id.Hex()}, IncludeGroups: true})
		require.NoError(mt, err)
		w := httptest.NewRecorder()
		RegistrationAdviceHandler(&svc.ServiceContext{MongoDB: mt.DB})(w, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
		var result adviceResult
		require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &result))
		require.Zero(mt, result.Code)
		require.Positive(mt, result.ServerTime)
		require.True(mt, result.Incomplete)
		require.Equal(mt, 1, result.Missing)
		require.Len(mt, result.Registrations, 1)
		require.Equal(mt, "example.com", result.Registrations[0].Label)
		require.True(mt, result.Registrations[0].Registration.Registered)
		require.Nil(mt, result.Registrations[0].Registration.InventoryRegistration)
		require.NotContains(mt, w.Body.String(), "private-")
		require.NotContains(mt, w.Body.String(), "item.example.com")
		require.NotContains(mt, w.Body.String(), `"groups"`)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		for _, event := range events {
			require.Equal(mt, "find", event.CommandName)
		}
		require.True(mt, events[1].Command.Lookup("filter", "archived", "$ne").Boolean())
		require.Zero(mt, events[1].Command.Lookup("projection", "registration.evidence").Type)
		require.Zero(mt, events[1].Command.Lookup("projection", "registration.authorization").Type)
		require.EqualValues(mt, 1, events[1].Command.Lookup("projection", "registration.asset_affiliation").AsInt64())
		require.EqualValues(mt, 1, events[1].Command.Lookup("projection", "registration.responsible_person").AsInt64())
	})
	mt.Run("selected group IDs are read directly, deduplicated and filtered for archival", func(mt *mtest.T) {
		const domain, ip = "domain:example.com", "ip:192.0.2.10"
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch,
			bson.D{{Key: "_id", Value: ip}, {Key: "registration", Value: bson.M{"responsible_person": "张三"}}}))
		result, err := readRegistrationAdvice(mt.Context(), mt.DB, adviceRequest{AssetIDs: []string{ip, domain, ip}, IncludeGroups: true})
		require.NoError(mt, err)
		require.Nil(mt, result.Groups)
		require.False(mt, result.Incomplete)
		require.Equal(mt, 1, result.Missing)
		require.Len(mt, result.Registrations, 1)
		require.Equal(mt, "192.0.2.10", result.Registrations[0].Label)
		require.Equal(mt, "张三", result.Registrations[0].Registration.ResponsiblePerson)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 1)
		cmd := events[0].Command
		require.Equal(mt, "asset_target_meta", cmd.Lookup("find").StringValue())
		require.True(mt, cmd.Lookup("filter", "archived", "$ne").Boolean())
		require.Equal(mt, domain, cmd.Lookup("filter", "_id", "$in", "0").StringValue())
		require.Equal(mt, ip, cmd.Lookup("filter", "_id", "$in", "1").StringValue())
	})
	mt.Run("over the item limit", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch))
		result, err := readRegistrationAdvice(mt.Context(), mt.DB, adviceRequest{Targets: strings.Repeat("example.com ", adviceLimit) + "example.org", IncludeGroups: true})
		require.NoError(mt, err)
		require.True(mt, result.Incomplete)
		require.Equal(mt, 1, result.Missing)
		require.Equal(mt, []adviceGroup{{ID: "domain:example.com", Label: "example.com"}}, result.Groups)
	})
	w := httptest.NewRecorder()
	RegistrationAdviceHandler(&svc.ServiceContext{})(w, httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat(" ", 65537))))
	require.Contains(t, w.Body.String(), `"code":413`)
}

func TestRegistrationAdviceMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	db := client.Database("cscan_advice_test_" + primitive.NewObjectID().Hex())
	defer db.Drop(ctx)
	targets := model.NewAssetTargetMetaModel(db)
	const id = "domain:example.com"
	err = targets.Upsert(ctx, &model.AssetTargetMeta{Id: id, TargetType: "domain", TargetValue: "example.com"})
	require.NoError(t, err)
	change := model.RegistrationChange{ActorID: "operator", Reason: "$memo", After: model.InventoryRegistration{
		AssetAffiliation: "财务部", ResponsiblePerson: "张三",
	}}
	require.NoError(t, targets.SaveRegistration(ctx, id, 0, change))
	asset := primitive.NewObjectID()
	_, err = db.Collection("asset").InsertOne(ctx, bson.M{"_id": asset, "host": "item.example.com"})
	require.NoError(t, err)
	req := adviceRequest{AssetIDs: []string{asset.Hex(), id}, Targets: "example.com"}
	got, err := readRegistrationAdvice(ctx, db, req)
	require.NoError(t, err)
	require.False(t, got.Incomplete)
	require.Len(t, got.Registrations, 1)
	require.Equal(t, "财务部", got.Registrations[0].Registration.AssetAffiliation)
	change.After = model.InventoryRegistration{ResponsiblePerson: "李四"}
	require.NoError(t, targets.SaveRegistration(ctx, id, 1, change))
	require.ErrorIs(t, targets.SaveRegistration(ctx, id, 1, change), mongo.ErrNoDocuments)
	require.NoError(t, targets.SaveInventoryFields(ctx, id, bson.M{"memo": "notes"}))
	var raw bson.Raw
	require.NoError(t, db.Collection("asset_target_meta").FindOne(ctx, bson.M{"_id": id}).Decode(&raw))
	require.Equal(t, int64(2), raw.Lookup("registration_revision").AsInt64())
	require.Equal(t, "李四", raw.Lookup("registration", "responsible_person").StringValue())
	require.Equal(t, "张三", raw.Lookup("registration_history", "1", "before", "responsible_person").StringValue())
	require.Equal(t, "$memo", raw.Lookup("registration_history", "1", "reason").StringValue())
	req = adviceRequest{AssetIDs: []string{id}}
	got, err = readRegistrationAdvice(ctx, db, req)
	require.NoError(t, err)
	require.False(t, got.Incomplete)
	require.Len(t, got.Registrations, 1)
	require.Equal(t, "李四", got.Registrations[0].Registration.ResponsiblePerson)
	const company = "domain:example-org.invalid"
	require.NoError(t, targets.Upsert(ctx, &model.AssetTargetMeta{Id: company, TargetType: "domain", TargetValue: "example-org.invalid"}))
	require.NoError(t, targets.SaveRegistration(ctx, company, 0, change))
	byName, err := readRegistrationAdvice(ctx, db, adviceRequest{Targets: "example-org.invalid"})
	require.NoError(t, err)
	byID, err := readRegistrationAdvice(ctx, db, adviceRequest{AssetIDs: []string{company}})
	require.NoError(t, err)
	require.Len(t, byID.Registrations, 1)
	require.Equal(t, byID, byName)
	before, err := targets.FindByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, before)
	require.NoError(t, targets.SetArchived(ctx, before, true))
	got, err = readRegistrationAdvice(ctx, db, req)
	require.NoError(t, err)
	require.Empty(t, got.Registrations)
	require.Equal(t, 1, got.Missing)
}
