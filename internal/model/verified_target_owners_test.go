package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestVerifiedInventoryOwnership(t *testing.T) {
	id := "domain:dept.invalid"
	doc := AssetTargetMeta{Id: id, TargetType: "domain", TargetValue: "dept.invalid"}
	check := func(owners TargetOwners) bool { return owners.Covers([]string{id}, []AssetTargetMeta{doc}) }
	for _, org := range []string{"", "other"} {
		owners := TargetOwners{}
		require.False(t, check(owners))
		owners.observe(Asset{Host: "x.dept.invalid", OrgId: "org"}, "org")
		require.True(t, check(owners))
		require.False(t, owners.Covers([]string{id, id}, []AssetTargetMeta{doc, doc}))
		require.False(t, owners.Covers([]string{id, "other"}, []AssetTargetMeta{doc}))
		doc.Archived = true
		require.False(t, check(owners))
		doc.Archived = false
		owners.observe(Asset{Host: "b.dept.invalid", OrgId: org}, "org")
		owners.observe(Asset{Host: "c.dept.invalid", OrgId: "org"}, "org")
		require.False(t, check(owners))
		owners.observe(Asset{Host: "192.0.2.1", OrgId: "org"}, "org")
		require.True(t, owners["ip:192.0.2.1"])
		owners.observe(Asset{OrgId: org, Ip: IP{IpV4: []IPV4{{IPName: "192.0.2.1"}}}}, "org")
		require.False(t, owners["ip:192.0.2.1"])
	}
}

func TestInventoryOrgReadOnly(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("inactive or mixed ownership cannot be confirmed", func(mt *mtest.T) {
		m := &AssetTargetMetaModel{coll: mt.DB.Collection("asset_target_meta")}
		id := primitive.NewObjectID()
		org := func(status string) bson.D {
			return mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: "status", Value: status}, {Key: "name", Value: "测试"}})
		}
		mt.AddMockResponses(org(StatusDisable))
		_, err := m.VerifiedTargetOwners(mt.Context(), id.Hex())
		require.Error(mt, err)
		mt.AddMockResponses(org(StatusEnable), mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch,
			bson.D{{Key: "host", Value: "192.0.2.1"}, {Key: "org_id", Value: id.Hex()}},
			bson.D{{Key: "host", Value: "192.0.2.2"}, {Key: "org_id", Value: id.Hex()}},
			bson.D{{Key: "host", Value: "192.0.2.2"}}))
		owners, err := m.VerifiedTargetOwners(mt.Context(), id.Hex())
		require.NoError(mt, err)
		require.True(mt, owners["ip:192.0.2.1"])
		require.False(mt, owners["ip:192.0.2.2"])
		for _, event := range mt.GetAllStartedEvents() {
			require.Equal(mt, "find", event.CommandName)
		}
	})
}
