package model

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// Only returned before an attempted write. Transport and database errors
// must not be confused with a definite refusal to store credentials.
var ErrPlatformCredentialsUnavailable = errors.New("platform credentials unavailable")

// Keep the pair together so a partial edit cannot combine credentials from
// different records. A read-only console only needs the two presence flags.
type platformCredentials struct {
	Version   int    `bson:"version" json:"-"`
	HasKey    bool   `bson:"has_key" json:"-"`
	HasSecret bool   `bson:"has_secret" json:"-"`
	Data      []byte `bson:"data" json:"-"`
}

// Only an absent field indicates a legacy record. A malformed field must
// neither enable plaintext fallback nor prevent listing and disabling the row.
func (p platformCredentials) IsZero() bool { return p.Version == 0 }

func (p *platformCredentials) UnmarshalBSONValue(kind bsontype.Type, data []byte) error {
	*p = platformCredentials{Version: -1}
	if kind != bson.TypeEmbeddedDocument {
		return nil
	}
	raw := bson.Raw(data)
	version, versionOK := raw.Lookup("version").Int32OK()
	key, keyOK := raw.Lookup("has_key").BooleanOK()
	secret, secretOK := raw.Lookup("has_secret").BooleanOK()
	subtype, payload, dataOK := raw.Lookup("data").BinaryOK()
	if versionOK && version == 1 && keyOK && secretOK && dataOK && subtype == 0 {
		*p = platformCredentials{Version: 1, HasKey: key, HasSecret: secret, Data: append([]byte(nil), payload...)}
	}
	return nil
}

func platformCipher(master string) (cipher.AEAD, error) {
	if strings.TrimSpace(master) == "" {
		return nil, ErrPlatformCredentialsUnavailable
	}
	key, err := hkdf.Key(sha256.New, []byte(master), nil, "cscan/platform/credentials/v1", 32)
	if err != nil {
		return nil, ErrPlatformCredentialsUnavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrPlatformCredentialsUnavailable
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (doc *APIConfig) credentialIdentity() []byte {
	// ObjectIDs have a fixed width. Old rows can have a non-deterministic ID.
	return []byte(doc.Id.Hex() + "/" + doc.Platform)
}

func (doc *APIConfig) sealPlatform(master string) error {
	aead, err := platformCipher(master)
	if err != nil || doc.Key == "" {
		return ErrPlatformCredentialsUnavailable
	}
	plain, err := json.Marshal([2]string{doc.Key, doc.Secret})
	if err != nil {
		return ErrPlatformCredentialsUnavailable
	}
	doc.SealedCredentials = platformCredentials{
		Version: 1, HasKey: true, HasSecret: doc.Secret != "",
		Data: aead.Seal(nil, nil, plain, doc.credentialIdentity()),
	}
	doc.Key, doc.Secret = "", ""
	return nil
}

func (doc *APIConfig) openPlatform(master string) error {
	if strings.EqualFold(strings.TrimSpace(doc.Platform), "ai") || len(doc.SealedSecret) != 0 {
		return ErrPlatformCredentialsUnavailable
	}
	sealed := doc.SealedCredentials
	if sealed.IsZero() {
		// Only a successful, version-checked edit may migrate legacy data.
		return nil
	}
	if sealed.Version != 1 || doc.Key != "" || doc.Secret != "" {
		return ErrPlatformCredentialsUnavailable
	}
	aead, err := platformCipher(master)
	if err != nil {
		return ErrPlatformCredentialsUnavailable
	}
	plain, err := aead.Open(nil, nil, sealed.Data, doc.credentialIdentity())
	var pair [2]string
	if err != nil || json.Unmarshal(plain, &pair) != nil || !sealed.HasKey ||
		pair[0] == "" || sealed.HasSecret != (pair[1] != "") {
		return ErrPlatformCredentialsUnavailable
	}
	doc.Key, doc.Secret = pair[0], pair[1]
	return nil
}

// FindPlatformCredentials reads an enabled non-AI record. Listing configuration
// uses FindAll instead and never opens the encrypted values.
func (m *APIConfigModel) FindPlatformCredentials(ctx context.Context, platform, master string) (*APIConfig, error) {
	doc, err := m.FindByPlatform(ctx, platform)
	if err != nil || doc == nil {
		return nil, err
	}
	if err := doc.openPlatform(master); err != nil || doc.Key == "" {
		return nil, ErrPlatformCredentialsUnavailable
	}
	return doc, nil
}

// SavePlatformCredentials keeps empty inputs unchanged. Read and write use
// the same revision predicate, including for disabled and pre-version rows.
func (m *APIConfigModel) SavePlatformCredentials(ctx context.Context, master, id, expected string, change APIConfig) error {
	if change.Platform == "" || strings.EqualFold(strings.TrimSpace(change.Platform), "ai") ||
		change.Revision == "" || change.Revision == expected {
		return ErrAPIConfigConflict
	}
	if id == "" {
		if expected != "" {
			return ErrAPIConfigConflict
		}
		change.Id = platformConfigID(change.Platform)
		if err := change.sealPlatform(master); err != nil {
			return err
		}
		return m.InsertPlatform(ctx, &change)
	}
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return ErrAPIConfigConflict
	}
	filter := bson.M{"_id": oid, "platform": change.Platform, "revision": platformRevisionMatch(expected)}
	var current APIConfig
	err = m.coll.FindOne(ctx, filter).Decode(&current)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrAPIConfigConflict
	}
	if err != nil {
		return err
	}

	update := bson.M{"revision": change.Revision}
	if change.Version != "" {
		update["version"] = change.Version
	}
	if change.Status != "" {
		update["status"] = change.Status
	}
	replacing := change.Key != "" || change.Secret != ""
	err = current.openPlatform(master)
	if err == nil && (current.SealedCredentials.IsZero() || replacing) {
		if change.Key != "" {
			current.Key = change.Key
		}
		if change.Secret != "" {
			current.Secret = change.Secret
		}
		err = current.sealPlatform(master)
		if err == nil {
			// Clear both old fields and install the protected pair atomically.
			update["key"], update["secret"] = "", ""
			update["sealed_credentials"] = current.SealedCredentials
		}
	}
	if err != nil {
		// Revoking access must remain possible without a working storage key.
		// Do not modify a credential or change the selected version on this path.
		// The editor submits v1 for the historical default (empty or v4).
		sameVersion := change.Version == "" || change.Version == current.Version ||
			(change.Platform == "fofa" && change.Version == "v1" && (current.Version == "" || current.Version == "v4"))
		if replacing || change.Status != StatusDisable || !sameVersion {
			return ErrPlatformCredentialsUnavailable
		}
		delete(update, "version")
	}
	return m.UpdatePlatform(ctx, id, change.Platform, expected, update)
}
