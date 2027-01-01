package handler

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPAuditLabelReadPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const marker = "private-audit-fixture"
	const ordinary = "周报 API"
	for _, tc := range []struct {
		name, actor string
	}{
		{"without actor lookup", ""},
		{"with actor lookup", "reviewer"},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			user := &model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Status: model.StatusEnable}
			actorID := ""
			if tc.actor != "" {
				actorID = user.Id.Hex()
			}
			labels := []string{ordinary, "apiKey=" + marker, "Bearer " + marker, model.PATPrefix + marker}
			var rows []bson.D
			for _, name := range labels {
				rows = append(rows, bson.D{
					{Key: "_id", Value: primitive.NewObjectID()}, {Key: "actor_id", Value: actorID},
					{Key: "client_name", Value: name}, {Key: "action", Value: "client.disable"},
				})
			}
			mt.AddMockResponses(
				mtest.CreateCursorResponse(0, "test.mcp_audit", mtest.FirstBatch, bson.D{{Key: "n", Value: len(rows)}}),
				mtest.CreateCursorResponse(0, "test.mcp_audit", mtest.FirstBatch, rows...),
			)
			commands := []string{"aggregate", "find"}
			if tc.actor != "" {
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
					{Key: "_id", Value: user.Id}, {Key: "username", Value: tc.actor},
				}))
				commands = append(commands, "find")
			}
			query := auditQuery{mcpPage: mcpPage{Page: 1, Size: 10}}
			out, err := listMCPAudit(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}, user, query)
			require.NoError(mt, err)
			require.Zero(mt, out.Code)
			require.EqualValues(mt, len(rows), out.Total)
			require.Len(mt, out.List, len(rows))
			// Reading a historical page must never rewrite the stored audit entries.
			var observed []string
			for _, event := range mt.GetAllStartedEvents() {
				observed = append(observed, event.CommandName)
			}
			require.Equal(mt, commands, observed)
			body, err := json.Marshal(out)
			require.NoError(mt, err)
			require.False(mt, bytes.Contains(body, []byte(marker)), "historical audit label disclosed")
			for i, row := range out.List {
				require.Equal(mt, rows[i][0].Value, row.ID)
				require.Equal(mt, actorID, row.ActorId)
				require.Equal(mt, tc.actor, row.Actor)
				require.Equal(mt, "client.disable", row.Action)
				if labels[i] == ordinary {
					require.Equal(mt, ordinary, row.ClientName)
				} else {
					require.Empty(mt, row.ClientName)
				}
			}
		})
	}
}
