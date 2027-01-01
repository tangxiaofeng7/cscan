package model

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

const MCPServices = "mcp_services"

func MCPEndpoint(serviceID string) string {
	if serviceID == "" {
		return "/api/mcp"
	}
	return "/api/mcp/" + serviceID
}

type MCPServiceSpec struct {
	Name         string   `bson:"name" json:"name"`
	OrgIDs       []string `bson:"org_ids" json:"orgIds"`
	AllowedTools []string `bson:"allowed_tools" json:"allowedTools"`
}

type MCPRelease struct {
	MCPServiceSpec `bson:",inline"`
	Version        int64  `bson:"version" json:"version"`
	PublishedAt    int64  `bson:"published_at" json:"publishedAt"`
	PublishedBy    string `bson:"published_by" json:"publishedBy"`
}

// A single compare-and-swap publishes an immutable snapshot. Draft edits
// cannot affect connected clients until the release pointer changes.
type MCPService struct {
	ID         primitive.ObjectID `bson:"_id" json:"id"`
	OwnerID    primitive.ObjectID `bson:"owner_id" json:"ownerId"`
	Revision   int64              `bson:"revision" json:"revision"`
	Enabled    bool               `bson:"enabled" json:"enabled"`
	Draft      *MCPServiceSpec    `bson:"draft,omitempty" json:"draft,omitempty"`
	Live       *MCPRelease        `bson:"live,omitempty" json:"live,omitempty"`
	History    []MCPRelease       `bson:"history" json:"history"`
	CreateTime time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime time.Time          `bson:"update_time" json:"updateTime"`
}

func MCPServiceID(raw string) (primitive.ObjectID, bool) {
	id, err := primitive.ObjectIDFromHex(raw)
	return id, err == nil && !id.IsZero() && id.Hex() == raw
}

func (spec MCPServiceSpec) Valid() bool {
	_, err := GrantOrganizations(spec.OrgIDs)
	return err == nil && len(spec.AllowedTools) > 0 && validMCPTools(spec.AllowedTools) &&
		slices.Equal(spec.AllowedTools, IntersectMCP(spec.AllowedTools, LegacyMCPTools())) &&
		spec.Name != "" && spec.Name == strings.TrimSpace(spec.Name) && len(spec.Name) <= 160 &&
		!ContainsCredential(spec.Name) && strings.IndexFunc(spec.Name, unicode.IsControl) < 0
}

func (s MCPService) Active() bool {
	return s.Enabled && !s.ID.IsZero() && !s.OwnerID.IsZero() && s.Revision > 0 &&
		s.Live != nil && s.Live.Version > 0 && s.Live.Valid()
}

func (s MCPService) CanManage(u *User) bool {
	return u != nil && !u.Id.IsZero() && u.IsSuperadmin() && u.Status == StatusEnable &&
		(u.Id == s.OwnerID || u.Role == RoleSuperadmin)
}

// Services can only narrow global tool policy and a client's explicit grants.
func (s MCPService) Intersect(orgIDs []string, global MCPConfig) ([]string, MCPConfig) {
	if !s.Active() || !global.Enabled {
		return nil, MCPConfig{}
	}
	ids := slices.DeleteFunc(slices.Clone(orgIDs), func(id string) bool {
		return !slices.Contains(s.Live.OrgIDs, id)
	})
	global.AllowedTools = slices.DeleteFunc(slices.Clone(global.AllowedTools), func(tool string) bool {
		return !slices.Contains(s.Live.AllowedTools, tool)
	})
	return ids, global
}

func ReadMCPService(ctx context.Context, db *mongo.Database, raw string) (*MCPService, error) {
	id, ok := MCPServiceID(raw)
	if !ok {
		return nil, ErrMCPInvalid
	}
	var doc MCPService
	err := db.Collection(MCPServices).FindOne(ctx, bson.M{"_id": id}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
}

func (s MCPService) Next(operation string, draft *MCPServiceSpec, version int64, actor string, now time.Time) (MCPService, error) {
	if _, ok := MCPServiceID(actor); !ok || s.Revision < 0 || s.Revision == math.MaxInt64 ||
		(operation != "save" && draft != nil) || (operation != "rollback" && version != 0) {
		return MCPService{}, ErrMCPInvalid
	}
	switch operation {
	case "save":
		if draft == nil || !draft.Valid() {
			return MCPService{}, ErrMCPInvalid
		}
		s.Draft = draft
	case "pause":
		if !s.Enabled || s.Live == nil {
			return MCPService{}, ErrMCPInvalid
		}
		s.Enabled = false
	case "resume":
		if s.Enabled || s.Live == nil || !s.Live.Valid() {
			return MCPService{}, ErrMCPInvalid
		}
		s.Enabled = true
	case "publish", "rollback":
		spec := s.Draft
		if operation == "rollback" {
			index := slices.IndexFunc(s.History, func(item MCPRelease) bool { return item.Version == version })
			if index < 0 || version < 1 {
				return MCPService{}, ErrMCPInvalid
			}
			spec = &s.History[index].MCPServiceSpec
		} else {
			s.Draft = nil
		}
		if spec == nil || !spec.Valid() {
			return MCPService{}, ErrMCPInvalid
		}
		next := int64(1)
		if s.Live != nil {
			if s.Live.Version < 1 || s.Live.Version == math.MaxInt64 {
				return MCPService{}, ErrMCPInvalid
			}
			next = s.Live.Version + 1
			s.History = append([]MCPRelease{*s.Live}, s.History...)
			s.History = s.History[:min(10, len(s.History))]
		}
		s.Live = &MCPRelease{MCPServiceSpec: *spec, Version: next, PublishedBy: actor, PublishedAt: now.Unix()}
		// Only the first release opens a service. A paused service stays
		// closed across releases and rollbacks until an explicit resume.
		if next == 1 {
			s.Enabled = true
		}
	default:
		return MCPService{}, ErrMCPInvalid
	}
	s.Revision++
	s.UpdateTime = now
	return s, nil
}

// WriteMCPService must run inside WithGrantReferences when adding organization references.
func WriteMCPService(ctx context.Context, db *mongo.Database, next MCPService) error {
	coll := db.Collection(MCPServices)
	if next.Revision == 1 {
		_, err := coll.InsertOne(ctx, next)
		return err
	}
	result, err := coll.ReplaceOne(ctx, bson.M{
		"_id": next.ID, "owner_id": next.OwnerID, "revision": next.Revision - 1,
	}, next)
	if err == nil && result.MatchedCount != 1 {
		return ErrMCPConflict
	}
	return err
}
