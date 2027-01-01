package mcpbridge

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// Only internal row IDs and administrative fields are eligible for export.
// In particular, a public template ID can itself disclose technical content.
type revisionPage struct {
	paging
	Kind string `json:"kind" jsonschema:"Administrative catalog: preset, standard, classification, service or dictionary."`
}

type revisionQuery struct {
	Kind string `json:"kind" jsonschema:"Catalog with individual metadata: preset or standard."`
	ID   string `json:"recordId" jsonschema:"Internal record ID returned by list_catalog_revisions."`
}

type revisionRow struct {
	ID      primitive.ObjectID `bson:"_id"`
	Enabled *bool              `bson:"enabled"`
	BuiltIn *bool              `bson:"is_builtin"`
	Created time.Time          `bson:"create_time"`
	Updated time.Time          `bson:"update_time"`
}

type catalogRevision struct {
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled,omitempty"`
	BuiltIn *bool  `json:"builtIn,omitempty"`
	Created string `json:"createdAt,omitempty"`
	Updated string `json:"updatedAt,omitempty"`
}

var revisionFields = bson.M{"enabled": 1, "is_builtin": 1, "create_time": 1, "update_time": 1}

func (p platformRead) catalog(kind string) (*mongo.Collection, error) {
	switch kind {
	case "preset":
		return p.db.Collection("scan_template"), nil
	case "standard":
		return p.db.Collection("nuclei_template"), nil
	case "classification":
		return p.db.Collection("active_fingerprint"), nil
	case "service":
		return p.db.Collection("http_service_mapping"), nil
	case "dictionary":
		return p.db.Collection("weakpass_dict"), nil
	}
	return nil, denied
}

func revisionItem(r revisionRow) (catalogRevision, error) {
	id, err := objectKey(r.ID)
	return catalogRevision{ID: id, Enabled: r.Enabled, BuiltIn: r.BuiltIn, Created: iso(r.Created), Updated: iso(r.Updated)}, err
}

func (p platformRead) revisions(ctx context.Context, q revisionPage) (results[catalogRevision], error) {
	c, err := p.catalog(q.Kind)
	if err != nil {
		return results[catalogRevision]{}, err
	}
	return readPage(ctx, c, bson.M{}, revisionFields, q.paging, revisionItem)
}

func (p platformRead) revision(ctx context.Context, q revisionQuery) (catalogRevision, error) {
	if q.Kind != "preset" && q.Kind != "standard" {
		return catalogRevision{}, denied
	}
	c, err := p.catalog(q.Kind)
	if err != nil {
		return catalogRevision{}, err
	}
	row, err := fetchRecord[revisionRow](ctx, c, bson.M{}, revisionFields, q.ID)
	if err != nil {
		return catalogRevision{}, err
	}
	return revisionItem(row)
}
