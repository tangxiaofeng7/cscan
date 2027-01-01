package logic

import (
	"context"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
)

// Dictionary bodies are plaintext credentials. Users who only hold the /poc menu
// see metadata; administrators keep the full content for editing.
func TestWeakpassDictListHidesContentFromNonAdmins(t *testing.T) {
	db := testdb.Open(t)
	m := model.NewWeakpassDictModel(db)
	require.NoError(t, m.Insert(context.Background(), &model.WeakpassDict{
		Name: "ssh-common", Service: "ssh", Content: "root:toor\nadmin:admin", WordCount: 2, Enabled: true,
	}))

	for _, tc := range []struct {
		role    string
		content string
	}{
		{role: model.RoleUser, content: ""},
		{role: "poc-reader", content: ""},
		{role: model.RoleAdmin, content: "root:toor\nadmin:admin"},
		{role: model.RoleSuperadmin, content: "root:toor\nadmin:admin"},
	} {
		t.Run(tc.role, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), middleware.UserIdKey, "synthetic")
			ctx = context.WithValue(ctx, middleware.RoleKey, tc.role)
			l := NewWeakpassDictListLogic(ctx, &svc.ServiceContext{MongoDB: db})
			resp, err := l.WeakpassDictList(&types.WeakpassDictListReq{Page: 1, PageSize: 10})
			require.NoError(t, err)
			require.Len(t, resp.List, 1)
			require.Equal(t, tc.content, resp.List[0].Content)
			// Metadata stays visible for everyone.
			require.Equal(t, "ssh-common", resp.List[0].Name)
			require.Equal(t, 2, resp.List[0].WordCount)
		})
	}
}
