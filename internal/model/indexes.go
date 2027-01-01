package model

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// EnsureUserIndexes 创建 user 集合所需的索引（含 partial unique index 防止重复 superadmin）
func EnsureUserIndexes(ctx context.Context, db *mongo.Database) error {
	coll := db.Collection(UserCollection)
	indexes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "username", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys: bson.D{{Key: "role", Value: 1}},
			Options: options.Index().SetUnique(true).
				SetPartialFilterExpression(bson.M{"role": "superadmin"}),
		},
		{
			Keys: bson.D{{Key: "first_deploy", Value: 1}},
			Options: options.Index().SetName("unique_first_deploy").SetUnique(true).
				SetPartialFilterExpression(bson.M{"first_deploy": true}),
		},
	}
	_, err := coll.Indexes().CreateMany(ctx, indexes)
	if !isIndexConflictError(err) {
		return err
	}

	// Accept an equivalent constraint with a deployment-specific name. Reissue
	// the full definitions so MongoDB still checks uniqueness and partial filters.
	cursor, listErr := coll.Indexes().List(ctx)
	if listErr != nil {
		return listErr
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var current struct {
			Name   string `bson:"name"`
			Keys   bson.D `bson:"key"`
			Unique bool   `bson:"unique"`
		}
		if decodeErr := cursor.Decode(&current); decodeErr != nil {
			return decodeErr
		}
		if !current.Unique || len(current.Keys) != 1 {
			continue
		}
		for _, index := range indexes {
			if current.Keys[0].Key == index.Keys.(bson.D)[0].Key {
				index.Options.SetName(current.Name)
			}
		}
	}
	if cursor.Err() != nil {
		return cursor.Err()
	}
	_, err = coll.Indexes().CreateMany(ctx, indexes)
	return err
}
