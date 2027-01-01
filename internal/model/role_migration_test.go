package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestLegacyRoleMenusMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewRoleModel(db)
	// A missing field needs migration. An explicit empty array is a
	// deliberate access restriction and must survive every restart.
	_, err := m.coll.InsertMany(ctx, []any{
		bson.M{"name": RoleUser},
		bson.M{"name": RoleAdmin, "menu_paths": bson.A{}},
		bson.M{"name": "custom", "menu_paths": bson.A{"/dashboard"}},
	})
	require.NoError(t, err)
	read := func(name string) *Role {
		t.Helper()
		role, err := m.FindByName(ctx, name)
		require.NoError(t, err)
		require.NotNil(t, role)
		return role
	}
	require.NoError(t, m.EnsureBuiltInRoles(ctx))
	user := read(RoleUser)
	require.NotEmpty(t, user.MenuPaths)
	require.ElementsMatch(t, DefaultUserMenuPaths(), user.MenuPaths)
	require.False(t, user.IsSuperadmin)
	require.Equal(t, []string{}, read(RoleAdmin).MenuPaths)
	require.Equal(t, []string{"/dashboard"}, read("custom").MenuPaths)

	_, err = m.coll.UpdateOne(ctx, bson.M{"name": RoleUser}, bson.M{"$set": bson.M{"menu_paths": bson.A{}}})
	require.NoError(t, err)
	require.NoError(t, m.EnsureBuiltInRoles(ctx))
	require.Equal(t, []string{}, read(RoleUser).MenuPaths)
	require.ElementsMatch(t, MenuPathList(), read(RoleSuperadmin).MenuPaths)
}
