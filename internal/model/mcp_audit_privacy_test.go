package model

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPAuditLabelWritePrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const marker = "private-audit-fixture"
	for _, tc := range []struct {
		name, label, want string
	}{
		{"ordinary", "周报 API", "周报 API"},
		{"assignment", "apiKey=" + marker, ""},
		{"authorization", "Bearer " + marker, ""},
		{"credential", MCPKeyPrefix + marker, ""},
		{"control character", "report\n" + marker, ""},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			event := MCPAudit{
				Action: "client.disable", Outcome: "success", ActorId: primitive.NewObjectID().Hex(),
				TokenId: primitive.NewObjectID().Hex(), ClientName: tc.label,
			}
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			RecordMCPAudit(mt.Context(), mt.DB, event)
			commands := mt.GetAllStartedEvents()
			require.Len(mt, commands, 1)
			cmd := commands[0].Command
			require.Equal(mt, "mcp_audit", cmd.Lookup("insert").StringValue())
			row := cmd.Lookup("documents", "0").Document()
			require.False(mt, bytes.Contains(row, []byte(marker)), "private label persisted in audit")
			require.Equal(mt, tc.want, row.Lookup("client_name").StringValue())
			require.Equal(mt, event.TokenId, row.Lookup("token_id").StringValue())
			require.Equal(mt, event.ActorId, row.Lookup("actor_id").StringValue())
			require.Equal(mt, event.Action, row.Lookup("action").StringValue())
			require.Equal(mt, event.Outcome, row.Lookup("outcome").StringValue())
			require.Equal(mt, tc.label, event.ClientName)
		})
	}
}
