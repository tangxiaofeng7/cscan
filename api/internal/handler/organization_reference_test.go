package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOrganizationWriteReasonsMongo(t *testing.T) {
	const (
		private = "FixturePrivate"
		pending = "ORG_PENDING_WRITES"
		stale   = "ORG_REVISION_CONFLICT"
	)
	a := newManagementAPI(t)
	_, admin := a.account(t, "organization-write-admin", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("organization")
	store := a.s.OrganizationModel
	seed := func(t *testing.T, name string, apps ...string) *model.Organization {
		t.Helper()
		org := &model.Organization{
			Name: private + " " + name, Description: private, BusinessApps: apps,
			Status: model.StatusEnable, Revision: primitive.NewObjectID().Hex(),
		}
		require.NoError(t, store.Insert(t.Context(), org))
		return org
	}
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := coll.Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(t.Context(), &rows))
		return rows
	}
	post := func(t *testing.T, operation string, body any, reason string) {
		t.Helper()
		code, size := 0, 2
		var before []bson.Raw
		if reason != "" {
			code, size = 409, 3
			before = snapshot(t)
		}
		var raw json.RawMessage
		a.post(t, admin, "organization/"+operation, body, code, &raw)
		if reason != "" {
			require.True(t, reflect.DeepEqual(before, snapshot(t)), "refusal changed stored organizations")
		}
		var reply struct{ Msg, Reason string }
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.NoError(t, json.Unmarshal(raw, &fields))
		require.False(t, bytes.Contains(raw, []byte(private)) || bytes.Contains(raw, []byte(admin)), "private text in response")
		require.True(t, reply.Msg != "" && fields["msg"] != nil && fields["code"] != nil)
		require.True(t, reply.Reason == reason && (fields["reason"] != nil) == (reason != ""), "expected reason %q", reason)
		require.Equal(t, size, len(fields), "unexpected response fields")
	}
	marker := func(collection string) bson.A {
		return bson.A{bson.M{"id": primitive.NewObjectID(), "target": primitive.NewObjectID(), "collection": collection}}
	}
	conflicts := func(t *testing.T, org *model.Organization, reason string) {
		t.Helper()
		id, rev := org.Id.Hex(), org.EditRevision()
		for _, op := range []string{"save", "updateStatus", "delete"} {
			t.Run(op, func(t *testing.T) {
				body := map[string]string{"id": id, "revision": rev}
				switch op {
				case "save":
					body["name"], body["status"] = org.Name, model.StatusEnable
				case "updateStatus":
					body["status"] = model.StatusEnable
				case "delete":
					body["confirmName"] = org.Name
				}
				post(t, op, body, reason)
			})
		}
	}
	for _, tc := range []struct {
		name  string
		value any
	}{
		{"pending", marker("user_tokens")},
		{"malformed", private},
		{"null", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			org := seed(t, tc.name)
			org.Status = model.StatusDisable
			_, err := coll.UpdateByID(t.Context(), org.Id, bson.M{"$set": bson.M{"status": org.Status, "pending_grants": tc.value}})
			require.NoError(t, err)
			conflicts(t, org, pending)
		})
	}
	t.Run("pending import", func(t *testing.T) {
		org := seed(t, "Registration", private+" Payroll", "Ledger")
		// Manual registration reserves the organization before storing a dependent record.
		_, err := coll.UpdateByID(t.Context(), org.Id, bson.M{"$set": bson.M{"pending_grants": marker("asset")}})
		require.NoError(t, err)
		post(t, "save", types.OrganizationSaveReq{
			Id: org.Id.Hex(), Revision: org.EditRevision(), Name: org.Name, BusinessApps: []string{"Ledger"},
		}, pending)
	})
	t.Run("referenced", func(t *testing.T) {
		org := seed(t, "Referenced", private+" Payroll")
		post(t, "delete", types.OrganizationDeleteReq{
			Id: org.Id.Hex(), Revision: org.EditRevision(), ConfirmName: org.Name,
		}, "ORG_IN_USE")
	})
	t.Run("duplicate name", func(t *testing.T) {
		existing := seed(t, "Identity")
		post(t, "save", map[string]string{"name": "  " + existing.Name + "  "}, "ORG_NAME_CONFLICT")
	})
	t.Run("old revision", func(t *testing.T) {
		org := seed(t, "Version")
		id := org.Id.Hex()
		post(t, "save", types.OrganizationSaveReq{
			Id: id, Revision: org.EditRevision(), Name: org.Name, Status: model.StatusDisable,
		}, "")
		saved, err := store.FindById(t.Context(), id)
		require.NoError(t, err)
		require.NotNil(t, saved)
		require.NotEqual(t, org.EditRevision(), saved.EditRevision())
		require.Equal(t, model.StatusDisable, saved.Status)
		conflicts(t, org, stale)
		post(t, "updateStatus", types.OrganizationUpdateStatusReq{
			Id: id, Revision: saved.EditRevision(), Status: model.StatusEnable,
		}, "")
		current, err := store.FindById(t.Context(), id)
		require.NoError(t, err)
		require.NotNil(t, current)
		require.Equal(t, model.StatusEnable, current.Status)
		post(t, "delete", types.OrganizationDeleteReq{Id: id, Revision: current.EditRevision(), ConfirmName: org.Name}, "")
		removed, err := store.FindById(t.Context(), id)
		require.NoError(t, err)
		require.Nil(t, removed)
	})
}

func TestOrganizationReferencePreflightMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "reference-admin", model.RoleSuperadmin)
	for _, tc := range []struct {
		name  string
		value any
	}{
		{"null", nil}, {"malformed", "PrivateMarker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			org := &model.Organization{Name: "PrivateName"}
			require.NoError(t, a.s.OrganizationModel.Insert(t.Context(), org))
			_, err := a.s.MongoDB.Collection("organization").UpdateByID(t.Context(), org.Id, bson.M{"$set": bson.M{"pending_grants": tc.value}})
			require.NoError(t, err)
			var raw json.RawMessage
			a.post(t, admin, "organization/ownership", types.OrganizationOwnershipReq{Id: org.Id.Hex(), ReferencesOnly: true}, 409, &raw)
			var result struct {
				Reason     string
				References map[string]int64
			}
			require.NoError(t, json.Unmarshal(raw, &result))
			require.Equal(t, "ORG_PENDING_WRITES", result.Reason)
			require.Nil(t, result.References)
			require.NotContains(t, string(raw), "Private")
		})
	}
}

func TestOrganizationPendingHistoryMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "history-admin", model.RoleSuperadmin)
	ctx := t.Context()
	store := a.s.OrganizationModel
	assets := a.s.MongoDB.Collection("asset")
	for _, field := range []string{"pending_import", "pending_observation", "pending_manual", "overlapping"} {
		t.Run(field, func(t *testing.T) {
			org := &model.Organization{Name: "History " + field}
			require.NoError(t, store.Insert(ctx, org))
			id := org.Id.Hex()
			doc := bson.M{"org_id": primitive.NewObjectID().Hex()}
			snapshot := bson.M{"org_id": id}
			if field == "overlapping" {
				doc["org_id"], doc["pending_import"], doc["pending_observation"] = id, snapshot, snapshot
				doc["pending_manual"] = snapshot
			} else {
				doc[field] = snapshot
			}
			created, err := assets.InsertOne(ctx, doc)
			require.NoError(t, err)
			var refs types.OrganizationOwnershipResp
			a.post(t, admin, "organization/ownership", types.OrganizationOwnershipReq{Id: id, ReferencesOnly: true}, 0, &refs)
			assert.EqualValues(t, 1, refs.References["assets"])
			assert.Zero(t, refs.References["history"])
			remove := types.OrganizationDeleteReq{Id: id, Revision: org.EditRevision(), ConfirmName: org.Name}
			a.post(t, admin, "organization/delete", remove, 409, nil)
			// History is persisted before the corresponding pending copy is released.
			history := a.s.MongoDB.Collection("asset_history")
			receipt, err := history.InsertOne(ctx, snapshot)
			require.NoError(t, err)
			_, err = assets.DeleteOne(ctx, bson.M{"_id": created.InsertedID})
			require.NoError(t, err)
			a.post(t, admin, "organization/delete", remove, 409, nil)
			_, err = history.DeleteOne(ctx, bson.M{"_id": receipt.InsertedID})
			require.NoError(t, err)
			a.post(t, admin, "organization/delete", remove, 0, nil)
		})
	}
}

func TestOrganizationPendingGrantMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "status-admin", model.RoleSuperadmin)
	ctx := t.Context()
	store := a.s.OrganizationModel
	for _, path := range []string{"organization/save", "organization/updateStatus"} {
		t.Run(path, func(t *testing.T) {
			org := &model.Organization{Name: "Status " + path}
			require.NoError(t, store.Insert(ctx, org))
			id := org.Id.Hex()
			status := func(current *model.Organization, value string, code int) {
				t.Helper()
				body := map[string]string{"id": id, "revision": current.EditRevision(), "status": value}
				if path == "organization/save" {
					body["name"] = current.Name
					body["description"] = "Status " + value
				}
				a.post(t, admin, path, body, code, nil)
			}
			var disabled *model.Organization
			err := store.WithGrantReferences(ctx, []string{id}, "user_tokens", primitive.NewObjectID(), func() error {
				status(org, model.StatusDisable, 0)
				var err error
				disabled, err = store.FindById(ctx, id)
				require.NoError(t, err)
				require.Equal(t, model.StatusDisable, disabled.Status)
				var refs types.OrganizationOwnershipResp
				a.post(t, admin, "organization/ownership", types.OrganizationOwnershipReq{Id: id, ReferencesOnly: true}, 0, &refs)
				assert.EqualValues(t, 1, refs.References["pending"])
				status(disabled, model.StatusEnable, 409)
				again, err := store.FindById(ctx, id)
				require.NoError(t, err)
				require.Equal(t, disabled, again)
				return nil
			})
			require.NoError(t, err)
			status(disabled, model.StatusEnable, 0)
		})
	}
	t.Run("unknown outcome", func(t *testing.T) {
		org := &model.Organization{Name: "Unknown"}
		require.NoError(t, store.Insert(ctx, org))
		id := org.Id.Hex()
		err := store.WithGrantReferences(ctx, []string{id}, model.MCPServices, primitive.NewObjectID(), func() error {
			return context.DeadlineExceeded
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		a.post(t, admin, "organization/updateStatus", types.OrganizationUpdateStatusReq{
			Id: id, Revision: org.EditRevision(), Status: model.StatusDisable,
		}, 0, nil)
		now, err := store.FindById(ctx, id)
		require.NoError(t, err)
		require.Equal(t, model.StatusDisable, now.Status)
		a.post(t, admin, "organization/delete", types.OrganizationDeleteReq{
			Id: id, Revision: now.EditRevision(), ConfirmName: org.Name,
		}, 409, nil)
		a.post(t, admin, "organization/updateStatus", types.OrganizationUpdateStatusReq{
			Id: id, Revision: now.EditRevision(), Status: model.StatusEnable,
		}, 409, nil)
	})
}

func TestOrganizationHistoricalNamesMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "name-admin", model.RoleSuperadmin)
	ctx := t.Context()
	store := a.s.OrganizationModel
	require.NoError(t, store.Insert(ctx, &model.Organization{Name: "Team A"}))
	for _, name := range []string{"Team  Ａ", "Old: registry"} {
		t.Run(name, func(t *testing.T) {
			org := &model.Organization{Name: name}
			require.NoError(t, store.Insert(ctx, org))
			require.NoError(t, store.Insert(ctx, &model.Organization{Name: name}))
			patch := types.OrganizationSaveReq{Id: org.Id.Hex(), Revision: org.EditRevision(), Name: name, Description: new("Updated")}
			a.post(t, admin, "organization/save", patch, 0, nil)
			saved, err := store.FindById(ctx, patch.Id)
			require.NoError(t, err)
			require.Equal(t, name, saved.Name)
			require.Empty(t, saved.NameKey)
			require.Equal(t, "Updated", saved.Description)
			patch.Name, patch.Revision = "New: registry", saved.EditRevision()
			a.post(t, admin, "organization/save", patch, 400, nil)
			patch.Name = "TEAM A"
			a.post(t, admin, "organization/save", patch, 409, nil)
		})
	}
}
