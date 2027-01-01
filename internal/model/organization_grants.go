package model

import (
	"context"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

var (
	ErrOrganizationInUse   = errors.New("organization is in use")
	ErrOrganizationPending = errors.New("organization has unconfirmed writes")
	ErrGrantOrgUnavailable = errors.New("grant organization unavailable")
)

// WithGrantReferences coordinates a single authorization write with deletion
// on standalone MongoDB. UpdateMany is atomic per organization, so a partial
// reservation must never authorize the write. Every writer has its own ID.
func (m *OrganizationModel) WithGrantReferences(ctx context.Context, raw []string, collection string, target primitive.ObjectID, write func() error) error {
	ids, err := GrantOrganizations(raw)
	if err != nil || target.IsZero() || (collection != "user_tokens" && collection != MCPServices) {
		return ErrGrantOrgUnavailable
	}
	return m.withReferences(ctx, ids, collection, target, "", write)
}

// Manual registration is an API write. Keep the same reservation format so
// deletion and recovery recognize both kinds of write during an upgrade.
func (m *OrganizationModel) withImportReference(ctx context.Context, asset *Asset, write func() error) error {
	ids, err := GrantOrganizations([]string{asset.OrgId})
	if err != nil || asset.Id.IsZero() {
		return ErrGrantOrgUnavailable
	}
	return m.withReferences(ctx, ids, "asset", asset.Id, asset.BusinessApp, write)
}

// Exact document equality requires a stable field order on reserve and release.
type organizationReservation struct {
	ID         primitive.ObjectID `bson:"id" json:"-"`
	Collection string             `bson:"collection" json:"-"`
	Target     primitive.ObjectID `bson:"target" json:"-"`
}

func (m *OrganizationModel) withReferences(ctx context.Context, ids []primitive.ObjectID, collection string, target primitive.ObjectID, app string, write func() error) error {
	marker := organizationReservation{ID: primitive.NewObjectID(), Collection: collection, Target: target}
	filter := bson.M{"_id": bson.M{"$in": ids}, "$expr": bson.M{"$eq": bson.A{"$status", StatusEnable}}}
	if app != "" {
		filter["business_apps"] = bson.M{"$type": "array", "$eq": app}
	}
	reserved, err := m.coll.UpdateMany(ctx, filter, bson.M{"$push": bson.M{"pending_grants": marker}})
	if err != nil || reserved.MatchedCount != int64(len(ids)) {
		// No dependent write has started. Even a failed multi-update may
		// already have reserved a subset of the requested organizations.
		m.finishReference(ctx, ids, marker, false)
		if err != nil {
			logx.Errorf("[Organization] reference reservation outcome unknown: %T", err)
			return err
		}
		return ErrGrantOrgUnavailable
	}

	if err := ctx.Err(); err != nil {
		// The dependent write has not started, so cancellation is definitive.
		m.finishReference(ctx, ids, marker, false)
		return err
	}
	err = write()
	if err != nil && !errors.Is(err, ErrMCPConflict) && !errors.Is(err, mongo.ErrNoDocuments) && !mongo.IsDuplicateKeyError(err) {
		// A timeout or lost reply cannot prove the write did not commit.
		// Leave this reservation in place until its outcome is reconciled.
		logx.Errorf("[Organization] reference write outcome unknown: %T", err)
		return err
	}
	m.finishReference(ctx, ids, marker, true)
	return err
}

func (m *OrganizationModel) finishReference(ctx context.Context, ids []primitive.ObjectID, marker organizationReservation, complete bool) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	filter := bson.M{"_id": bson.M{"$in": ids}, "pending_grants": bson.M{"$type": "array", "$eq": marker}}
	update := bson.M{"$pullAll": bson.M{"pending_grants": bson.A{marker}}}
	if complete {
		// A deletion that read zero references before the write or during
		// the reservation must still fail after this marker disappears.
		update["$set"] = bson.M{"grant_revision": marker.ID}
	}
	// A lost reply or partial multi-update can leave a subset reserved. Retry
	// only this marker, under the same deadline, never the dependent write.
	// Already released documents no longer match, even after a newer commit.
	result, err := m.coll.UpdateMany(cleanup, filter, update)
	if err == nil && (!complete || result.MatchedCount == int64(len(ids))) {
		return
	}
	if cleanup.Err() == nil {
		_, err = m.coll.UpdateMany(cleanup, filter, update)
	}
	if err != nil {
		logx.Errorf("[Organization] reference reservation cleanup failed: %T", err)
	} else if cleanup.Err() != nil {
		logx.Error("[Organization] reference reservation cleanup deadline reached")
	}
}
