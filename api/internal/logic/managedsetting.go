package logic

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// The two non-persisted revisions distinguish an empty collection from a valid
// pre-versioning row. Never infer either state from a failed or ambiguous read.
const (
	settingAbsent = "absent"
	settingLegacy = "legacy"
)

type managedSetting struct {
	id           bson.RawValue
	original     bson.Raw
	fieldNames   map[string]string
	revision     string
	branding     types.BrandingConfig
	theme        types.ThemeConfig
	registration types.RegistrationConfig
	notification types.HighRiskFilterConfig
}

func publicSettingText(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) < 0 && !model.PrivateSetting(value)
}

func settingsCollection(s *svc.ServiceContext) *mongo.Collection {
	return primaryDatabase(s).Collection("system_config")
}

// A reserved row with a damaged key is not an absent setting. Look up
// both identities so a conflicting legacy record also blocks the write.
func settingIdentity(key string) bson.M {
	return bson.M{"$or": bson.A{bson.M{"key": key}, bson.M{"_id": "system_config:" + key}}}
}

func validSettingID(id bson.RawValue, key string) bool {
	if oid, ok := id.ObjectIDOK(); ok {
		return !oid.IsZero()
	}
	value, ok := id.StringValueOK()
	return ok && strings.TrimSpace(value) != "" &&
		(!strings.HasPrefix(value, "system_config:") || value == "system_config:"+key)
}

// Raw.Lookup alone would silently select the first duplicate. Unknown
// metadata is not part of this view and stays on the original document.
func settingFields(row bson.Raw) (map[string]bson.RawValue, error) {
	fields, err := row.Elements()
	if err != nil {
		return nil, err
	}
	values := make(map[string]bson.RawValue, 4)
	for _, field := range fields {
		name := strings.ToLower(field.Key())
		switch name {
		case "_id", "key", "config", "revision":
			if name != field.Key() || values[name].Type != 0 {
				return nil, errors.New("ambiguous configuration record")
			}
			values[name] = field.Value()
		}
	}
	return values, nil
}

func loadManagedSetting(ctx context.Context, s *svc.ServiceContext, key string) (managedSetting, error) {
	var current managedSetting
	cursor, err := settingsCollection(s).Find(ctx, settingIdentity(key), options.Find().SetLimit(2))
	if err != nil {
		return current, err
	}
	var rows []bson.Raw
	if err = cursor.All(ctx, &rows); err != nil {
		return current, err
	}
	if len(rows) == 0 {
		current.revision = settingAbsent
		current.branding.Title = "CSCAN"
		current.theme.Theme = "system"
		current.registration.RequireApproval = true
		return current, nil
	}
	if len(rows) != 1 {
		return current, errors.New("ambiguous configuration")
	}
	row, err := settingFields(rows[0])
	if err != nil {
		return current, err
	}
	// A plain MongoDB equality predicate also matches an element of an
	// array. A key must identify only one setting.
	storedKey, validKey := row["key"].StringValueOK()
	if !validKey || storedKey != key {
		return current, errors.New("invalid configuration key")
	}
	current.id = row["_id"]
	config, ok := row["config"].DocumentOK()
	if !validSettingID(current.id, key) || !ok {
		return current, errors.New("invalid configuration record")
	}
	current.original = config
	rev := row["revision"]
	current.revision = settingLegacy
	if rev.Type != 0 {
		value, ok := rev.StringValueOK()
		parsed, parseErr := primitive.ObjectIDFromHex(value)
		if !ok || parseErr != nil || parsed.IsZero() || parsed.Hex() != value {
			return current, errors.New("invalid configuration revision")
		}
		current.revision = value
	}
	// The driver may otherwise coerce a BSON number into a bool or binary
	// bytes into a string. Use the exact stored types and reject ambiguous aliases.
	fields, err := config.Elements()
	if err != nil {
		return current, err
	}
	values := make(map[string]bson.RawValue, len(fields))
	current.fieldNames = make(map[string]string, len(fields))
	for _, field := range fields {
		name := strings.ToLower(field.Key())
		if _, ok := values[name]; ok {
			return current, errors.New("duplicate configuration field")
		}
		values[name] = field.Value()
		current.fieldNames[name] = field.Key()
	}
	updated, ok := values["updatetime"].StringValueOK()
	if !ok && values["updatetime"].Type != 0 {
		return current, errors.New("invalid configuration time")
	}
	switch key {
	case highRiskFilterConfigKey:
		if !validStoredNotification(values) || bson.Unmarshal(config, &current.notification) != nil {
			return current, errors.New("invalid notification settings")
		}
	case registrationConfigKey:
		enabled, hasEnabled := values["enabled"].BooleanOK()
		approval, hasApproval := values["requireapproval"].BooleanOK()
		if !hasEnabled || !hasApproval {
			return current, errors.New("incomplete registration settings")
		}
		// This timestamp is display-only. Hiding a private legacy value must
		// not change the registration policy or the stored snapshot.
		if !publicSettingText(updated) {
			updated = ""
		}
		current.registration = types.RegistrationConfig{Enabled: enabled, RequireApproval: approval, UpdateTime: updated}
	case brandingConfigKey:
		logo, hasLogo := values["logodata"].StringValueOK()
		title, hasTitle := values["title"].StringValueOK()
		if !hasLogo || !hasTitle {
			return current, errors.New("incomplete branding settings")
		}
		current.branding = types.BrandingConfig{LogoData: logo, Title: title, UpdateTime: updated}
	case themeConfigKey:
		theme, hasTheme := values["theme"].StringValueOK()
		style, hasStyle := values["themestyle"].StringValueOK()
		if !hasTheme || (!hasStyle && values["themestyle"].Type != 0) ||
			!validSharedTheme(theme, style) || !publicSettingText(updated) {
			return current, errors.New("invalid theme settings")
		}
		current.theme = types.ThemeConfig{Theme: theme, ThemeStyle: style, UpdateTime: updated}
	default:
		return current, errors.New("unsupported configuration key")
	}
	return current, nil
}

// Only one revision can win an edit, including the first edit of a legacy
// record. A deterministic _id serializes concurrent creates without modifying
// unrelated settings or installing an index over existing user data.
func saveManagedSetting(ctx context.Context, s *svc.ServiceContext, key, expected string, config any) (string, int) {
	if expected == "" && key != highRiskFilterConfigKey && key != themeConfigKey {
		return "", 409
	}
	current, err := loadManagedSetting(ctx, s, key)
	if err != nil {
		return "", 500
	}
	// Theme and older notification forms do not send a revision. Guard the
	// interval between the server-side read and the conditional write.
	if expected == "" {
		expected = current.revision
	}
	if expected != current.revision {
		return "", 409
	}
	collection := settingsCollection(s)
	next := primitive.NewObjectID().Hex()
	if expected == settingAbsent {
		_, err = collection.InsertOne(ctx, bson.M{"_id": "system_config:" + key, "key": key, "config": config, "revision": next})
		if mongo.IsDuplicateKeyError(err) {
			return "", 409
		}
		if err != nil {
			return "", 500
		}
		return next, 0
	}
	filter := bson.M{"_id": bson.M{"$eq": current.id}, "key": key, "config": bson.M{"$eq": current.original}, "revision": expected}
	if expected == settingLegacy {
		filter["revision"] = bson.M{"$exists": false}
	}
	// MongoDB query equality can also match a member of a replacement array.
	actual := bson.A{"$key", "$config"}
	original := bson.A{key, current.original}
	if expected != settingLegacy {
		actual = append(actual, "$revision")
		original = append(original, expected)
	}
	filter["$expr"] = bson.M{"$eq": bson.A{actual, bson.M{"$literal": original}}}
	// Patch only fields owned by this view. Preserve other nested metadata and
	// the spelling of historical BSON names such as requireApproval.
	changes := bson.M{"revision": next}
	field := func(name string) string {
		if stored := current.fieldNames[name]; stored != "" {
			name = stored
		}
		return "config." + name
	}
	ops := bson.M{"$set": changes}
	switch value := config.(type) {
	case types.BrandingConfig:
		changes[field("title")] = value.Title
		changes[field("logodata")] = value.LogoData
		changes[field("updatetime")] = value.UpdateTime
	case types.ThemeConfig:
		changes[field("theme")] = value.Theme
		changes[field("themestyle")] = value.ThemeStyle
		changes[field("updatetime")] = value.UpdateTime
	case types.RegistrationConfig:
		changes[field("enabled")] = value.Enabled
		changes[field("requireapproval")] = value.RequireApproval
		changes[field("updatetime")] = value.UpdateTime
	case types.HighRiskFilterConfig:
		changes[field("enabled")] = value.Enabled
		changes[field("high_risk_fingerprints")] = value.HighRiskFingerprints
		changes[field("high_risk_ports")] = value.HighRiskPorts
		changes[field("high_risk_poc_severities")] = value.HighRiskPocSeverities
		changes[field("new_asset_notify")] = value.NewAssetNotify
		changes[field("update_time")] = value.UpdateTime
		unset := bson.M{}
		for name, flag := range map[string]*bool{"new_risk_notify": value.NewRiskNotify, "fixed_notify": value.FixedNotify} {
			if flag == nil {
				unset[field(name)] = ""
			} else {
				changes[field(name)] = *flag
			}
		}
		if len(unset) > 0 {
			ops["$unset"] = unset
		}
	default:
		return "", 500
	}
	result, err := collection.UpdateOne(ctx, filter, ops)
	if err != nil {
		return "", 500
	}
	if result.MatchedCount != 1 {
		return "", 409
	}
	return next, 0
}
