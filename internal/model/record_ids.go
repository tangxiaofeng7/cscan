package model

import (
	"errors"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

var ErrInvalidRecordIDs = errors.New("invalid or duplicate record ID")

// ParseRecordIDs rejects the entire write selection if any ID is missing,
// invalid or repeated, including differently cased copies of the same ID.
func ParseRecordIDs(ids []string) ([]primitive.ObjectID, error) {
	if len(ids) == 0 {
		return nil, ErrInvalidRecordIDs
	}
	oids := make([]primitive.ObjectID, 0, len(ids))
	seen := make(map[primitive.ObjectID]bool, len(ids))
	for _, id := range ids {
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil || oid.IsZero() || seen[oid] {
			return nil, ErrInvalidRecordIDs
		}
		seen[oid] = true
		oids = append(oids, oid)
	}
	return oids, nil
}
