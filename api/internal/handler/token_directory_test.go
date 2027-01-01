package handler

import (
	"bytes"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestTokenDirectoryUsageMongo(t *testing.T) {
	a := newManagementAPI(t)
	owner, session := a.account(t, "directory-owner", model.RoleSuperadmin)
	tokens := a.s.UserTokenModel.Collection()
	ctx := t.Context()
	for _, kind := range []string{"api", "mcp"} {
		t.Run(kind, func(t *testing.T) {
			var ids []primitive.ObjectID
			var before []bson.Raw
			read := func(id primitive.ObjectID) bson.Raw {
				t.Helper()
				raw, err := tokens.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return raw
			}
			for _, field := range []string{"", "last_used_ip", "last_used_at", "private"} {
				id := primitive.NewObjectID()
				row := bson.M{
					"_id": id, "user_id": owner.Id, "name": "Review", "token_hash": "fixture-" + id.Hex(),
					"session_version": owner.SessionVersion, "status": model.StatusEnable,
					"last_used_ip": "2001:db8::1", "last_used_at": time.Unix(100, 0),
					"scopes": []string{"organization:read"},
				}
				if kind == "mcp" {
					row["scopes"], row["mcp_revision"] = []string{model.MCPScope}, int64(7)
				}
				switch field {
				case "private":
					row["last_used_ip"] = "Bearer private-usage-fixture"
				case "last_used_ip", "last_used_at":
					row[field] = bson.M{"unexpected": "private-usage-fixture"}
				}
				_, err := tokens.InsertOne(ctx, row)
				require.NoError(t, err)
				ids = append(ids, id)
				before = append(before, read(id))
			}
			var out logic.MCPClientsResponse
			a.post(t, session, "user/token/list", bson.M{"kind": kind}, 0, &out)
			require.Len(t, out.List, len(ids))
			byID := make(map[string]logic.MCPClient)
			for _, item := range out.List {
				byID[item.ID] = item
			}
			for i, id := range ids {
				item, ok := byID[id.Hex()]
				require.True(t, ok)
				require.Equal(t, model.StatusEnable, item.Status)
				if kind == "mcp" {
					require.EqualValues(t, 7, item.Revision)
				}
				if i == 1 || i == 3 {
					require.Empty(t, item.LastUsedIP)
				} else {
					require.Equal(t, "2001:db8::1", item.LastUsedIP)
				}
				if i == 2 {
					require.Zero(t, item.LastUsedAt)
				} else {
					require.EqualValues(t, 100, item.LastUsedAt)
				}
				require.True(t, bytes.Equal(before[i], read(id)), "directory changed a stored token")
			}
		})
	}
}
