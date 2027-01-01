package model

import (
	"context"
	"fmt"
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// An organization plan may only pull its own subdomains, and a single plan never
// swallows an unbounded slice of the inventory.
func TestAsset_FindSubdomainHostsByRootDomainScopesAndCaps(t *testing.T) {
	m := NewAssetModel(testdb.Open(t))
	ctx := context.Background()

	docs := make([]interface{}, 0, 3)
	add := func(host, org string) {
		docs = append(docs, bson.M{"host": host, "org_id": org, "ip": "192.0.2.1"})
	}
	add("example.com", "org-a")
	add("www.example.com", "org-a")
	add("mail.example.com", "org-b")
	add("example.org", "org-a")
	add("evil-example.com", "org-a")
	for i := 0; i < MaxSubdomainPullHosts; i++ {
		add(fmt.Sprintf("h%d.example.com", i), "org-a")
	}
	_, err := m.coll.InsertMany(ctx, docs)
	require.NoError(t, err)

	scoped, err := m.FindSubdomainHostsByRootDomain(ctx, []string{"example.com"}, "org-b", MaxSubdomainPullHosts)
	require.NoError(t, err)
	require.Equal(t, []string{"mail.example.com"}, scoped)

	// Global plans keep the shared inventory view but never exceed the cap.
	global, err := m.FindSubdomainHostsByRootDomain(ctx, []string{"example.com"}, "", MaxSubdomainPullHosts)
	require.NoError(t, err)
	require.Len(t, global, MaxSubdomainPullHosts)
	require.NotContains(t, global, "evil-example.com")
	require.NotContains(t, global, "example.org")

	none, err := m.FindSubdomainHostsByRootDomain(ctx, []string{"example.com"}, "org-missing", MaxSubdomainPullHosts)
	require.NoError(t, err)
	require.Empty(t, none)
}
