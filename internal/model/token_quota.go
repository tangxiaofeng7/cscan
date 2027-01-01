package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var ErrTokenQuota = errors.New("active token quota reached")

// Each enabled token occupies a unique slot in [1, MaxTokensPerUser].
// Pre-upgrade records without slots reserve the high end of that range.
// Their number can only fall: every new issuance or reactivation takes a slot.
// The unique index arbitrates concurrent writers across API replicas.
func (m *UserTokenModel) withQuota(ctx context.Context, owner primitive.ObjectID, version int64, write func(int) error) error {
	if err := m.ensureTokenIndexes(ctx); err != nil {
		return err
	}
	for retry := 0; retry <= MaxTokensPerUser; retry++ {
		cursor, err := m.coll.Find(ctx, activeTokenFilter(owner, version),
			options.Find().SetProjection(bson.M{"quota_slot": 1, "_id": 0}).SetLimit(MaxTokensPerUser))
		if err != nil {
			return err
		}
		var active []UserToken
		if err := cursor.All(ctx, &active); err != nil {
			return err
		}
		if len(active) >= MaxTokensPerUser {
			return ErrTokenQuota
		}
		var occupied [MaxTokensPerUser + 1]bool
		limit := MaxTokensPerUser
		for _, token := range active {
			if token.QuotaSlot < 1 || token.QuotaSlot > MaxTokensPerUser {
				limit--
			} else {
				occupied[token.QuotaSlot] = true
			}
		}
		slot := 1
		for slot <= limit && occupied[slot] {
			slot++
		}
		if slot > limit {
			return ErrTokenQuota
		}
		err = write(slot)
		if !tokenSlotConflict(err) {
			return err
		}
		// An expired grant can still hold its indexed slot. Release only
		// expired slots, then re-read in case a concurrent writer won.
		_, err = m.coll.UpdateMany(ctx, bson.M{"user_id": owner, "session_version": TokenVersionFilter(version),
			"status": StatusEnable, "quota_slot": bson.M{"$exists": true}, "expires_at": bson.M{"$lte": time.Now()}},
			bson.M{"$unset": bson.M{"quota_slot": ""}})
		if err != nil {
			return err
		}
	}
	return errors.New("token slot unavailable")
}

// The caller's ownership, revision, expiry and scope checks stay in the same
// conditional write that claims the slot, including for legacy version zero.
func (m *UserTokenModel) EnableWithQuota(ctx context.Context, owner primitive.ObjectID, version int64, filter, update bson.M) (*mongo.UpdateResult, error) {
	set, ok := update["$set"].(bson.M)
	if !ok || set["status"] != StatusEnable || filter["user_id"] != owner {
		return nil, errors.New("invalid token activation")
	}
	// Reserve the exact organizations in the conditional update, including
	// on a quota retry. Account-only tokens have neither organization list.
	grant, restricted := filter["api_grant.org_ids"]
	if mcp, present := filter["mcp_org_ids"]; present {
		if restricted {
			return nil, ErrGrantOrgUnavailable
		}
		grant, restricted = mcp, true
	}
	ids, _ := grant.([]string)
	target, _ := filter["_id"].(primitive.ObjectID)
	var result *mongo.UpdateResult
	write := func() error {
		var err error
		result, err = m.coll.UpdateOne(ctx, filter, update)
		return err
	}
	err := m.withQuota(ctx, owner, version, func(slot int) error {
		set["quota_slot"], set["session_version"] = slot, version
		if !restricted {
			return write()
		}
		return NewOrganizationModel(m.coll.Database()).WithGrantReferences(ctx, ids, m.coll.Name(), target, write)
	})
	return result, err
}

func tokenSlotConflict(err error) bool {
	if !mongo.IsDuplicateKeyError(err) {
		return false
	}
	var write mongo.WriteException
	if errors.As(err, &write) && len(write.WriteErrors) == 1 {
		if pattern, ok := write.WriteErrors[0].Raw.Lookup("keyPattern").DocumentOK(); ok {
			return pattern.Lookup("quota_slot").Type != 0
		}
	}
	// 兼容未返回 keyPattern 的旧服务端。
	var server mongo.ServerError
	return errors.As(err, &server) && server.HasErrorMessage("index: active_token_slot ")
}
