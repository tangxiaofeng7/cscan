package handler

import (
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationEmergencyDisableMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "disable-reviewer", model.RoleSuperadmin)
	ctx := t.Context()
	orgs := a.s.MongoDB.Collection("organization")
	for _, tc := range []struct {
		name, key string
		value     any
	}{
		{"legacy null entry", "business_apps", bson.A{"Billing", nil}},
		{"malformed registry", "business_apps", "Billing"},
		{"unknown completion", "grant_revision", bson.A{primitive.NewObjectID()}},
		{"unknown pending write", "pending_grants", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			where := bson.M{"_id": id}
			_, err := orgs.InsertOne(ctx, bson.M{"_id": id, "name": id.Hex(), "status": model.StatusEnable, tc.key: tc.value})
			require.NoError(t, err)
			read := func() bson.Raw {
				t.Helper()
				raw, err := orgs.FindOne(ctx, where).Raw()
				require.NoError(t, err)
				return raw
			}
			before := read()
			req := bson.M{"id": id.Hex(), "revision": "stale", "status": model.StatusDisable}
			a.post(t, admin, "organization/updateStatus", req, 409, nil)
			require.Equal(t, before, read())
			req["revision"] = "initial"
			a.post(t, admin, "organization/updateStatus", req, 0, nil)
			after := read()
			require.Equal(t, model.StatusDisable, after.Lookup("status").StringValue())
			require.NotEmpty(t, after.Lookup("revision").StringValue())
			require.Equal(t, before.Lookup(tc.key), after.Lookup(tc.key))
			a.post(t, admin, "organization/updateStatus", req, 409, nil)
			require.Equal(t, after, read())
		})
	}
}
