package model

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"os"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	notifyConfigMarker = "sealed:v1"
	notifyLocalKeyFile = "notify-config.key"
)

var ErrNotifyCredentialsUnavailable = errors.New("notification credentials unavailable")

// The API and notification consumers already share Redis authentication.
// A local, passwordless installation needs a separate persistent user key.
func NewNotifyConfigStore(db *mongo.Database, redisPassword string) *NotifyConfigModel {
	m := NewNotifyConfigModel(db)
	if redisPassword == "" {
		m.local = true
	} else if strings.TrimSpace(redisPassword) != "" {
		m.shared = notifyCipher([]byte(redisPassword))
	}
	return m
}

func notifyCipher(secret []byte) cipher.AEAD {
	key, err := hkdf.Key(sha256.New, secret, nil, "cscan/notify/channel/v1", 32)
	if err != nil {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil
	}
	return aead
}

func (m *NotifyConfigModel) channelCipher(ctx context.Context, create bool) cipher.AEAD {
	if !m.local {
		return m.shared
	}
	key, err := localConfigKey(notifyLocalKeyFile, false)
	if create && errors.Is(err, os.ErrNotExist) {
		// Never replace a lost key while a protected channel exists. A
		// concurrent first writer may have just published the winning key.
		existing := m.coll.FindOne(ctx, bson.M{"sealed_config": bson.M{"$exists": true}},
			options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
		key, err = localConfigKey(notifyLocalKeyFile, errors.Is(existing, mongo.ErrNoDocuments))
	}
	if err != nil || len(key) != 32 {
		return nil
	}
	return notifyCipher(key)
}

// Creation time distinguishes re-created channels with the same deterministic
// provider ID. Edits and emergency disabling preserve all three fields.
func (c *NotifyConfig) credentialIdentity() []byte {
	return []byte(c.Id.Hex() + "/" + strconv.FormatInt(c.CreateTime.UnixMilli(), 10) + "/" + c.Provider)
}

func (m *NotifyConfigModel) sealChannel(ctx context.Context, doc *NotifyConfig, config string) ([]byte, error) {
	if doc.CredentialsUnavailable || doc.Id.IsZero() || doc.Provider == "" || config == "" || config == notifyConfigMarker {
		return nil, ErrNotifyCredentialsUnavailable
	}
	aead := m.channelCipher(ctx, true)
	if aead == nil {
		return nil, ErrNotifyCredentialsUnavailable
	}
	return aead.Seal(nil, nil, []byte(config), doc.credentialIdentity()), nil
}

type protectedChannel struct {
	NotifyConfig `bson:",inline"`
	Sealed       []byte `bson:"sealed_config" json:"-"`
}

func (m *NotifyConfigModel) protectChannel(ctx context.Context, doc *NotifyConfig) (*protectedChannel, error) {
	data, err := m.sealChannel(ctx, doc, doc.Config)
	if err != nil {
		return nil, err
	}
	record := &protectedChannel{NotifyConfig: *doc, Sealed: data}
	record.Config = notifyConfigMarker
	return record, nil
}

// The explicit config field shadows the inline string. Do not let the driver
// convert binary data into a legacy string or abort a list on one broken row.
type storedChannel struct {
	NotifyConfig `bson:",inline"`
	Config       bson.RawValue `bson:"config" json:"-"`
	Sealed       bson.RawValue `bson:"sealed_config" json:"-"`
}

func (m *NotifyConfigModel) readChannel(ctx context.Context, stored storedChannel) NotifyConfig {
	doc := stored.NotifyConfig
	value, valid := stored.Config.StringValueOK()
	if valid && stored.Sealed.Type == 0 && value != notifyConfigMarker && value != "" {
		doc.Config = value
		return doc // Legacy plaintext. Never migrate as a side effect of reading.
	}
	doc.Config, doc.CredentialsUnavailable = "", true
	subtype, data, ok := stored.Sealed.BinaryOK()
	if !valid || value != notifyConfigMarker || !ok || subtype != 0 || doc.Id.IsZero() || doc.Provider == "" {
		return doc
	}
	doc.ciphertext = data
	aead := m.channelCipher(ctx, false)
	if aead == nil {
		return doc
	}
	plain, err := aead.Open(nil, nil, data, doc.credentialIdentity())
	if err == nil && len(plain) > 0 {
		doc.Config, doc.CredentialsUnavailable = string(plain), false
		doc.protected = true
	}
	return doc
}
