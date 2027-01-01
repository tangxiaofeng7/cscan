package sync

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func builtinTestDB(t *testing.T) *mongo.Database {
	t.Helper()
	port := testdb.Port(t)
	client, err := mongo.Connect(t.Context(), options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("builtin_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		if err := db.Drop(context.Background()); err != nil {
			t.Error(err)
		}
		if err := client.Disconnect(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return db
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
}

func TestBuiltinPath(t *testing.T) {
	root := t.TempDir()
	s := &SyncMethods{rulesRoot: root}
	require.Equal(t, filepath.Join(root, "url"), s.builtinPath("url"))
	s.rulesRoot = ""
	name := primitive.NewObjectID().Hex()
	require.Equal(t, filepath.Join("rules", name), s.builtinPath(name))
}

func TestBuiltinRulePersistenceMongo(t *testing.T) {
	db := builtinTestDB(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	ctx := t.Context()
	writeFixture(t, filepath.Join(root, "fingerprint/fixture.json"), `[
		{"name":"changed","rule":"factory"},
		{"name":"disabled","rule":"factory"},
		{"name":"deleted","rule":"factory"},
		{"name":"two","rule":"first"},
		{"name":"two","rule":"second"}
	]`)
	writeFixture(t, filepath.Join(root, "fingerprint/active-paths.yaml"), "edited: [placeholder]\ndeleted: [placeholder]")
	// 只含元数据，无请求或匹配器。
	for _, dir := range []string{"pocs", "nuclei-templates"} {
		for _, key := range []string{"edited", "deleted"} {
			writeFixture(t, filepath.Join(root, dir, key+".yaml"), "id: "+key+"\ninfo:\n  name: "+key+"\n")
		}
	}
	require.Equal(t, filepath.Join(root, "nuclei-templates"), getNucleiTemplatesDir())
	start := func() {
		s := NewSyncMethods(model.NewNucleiTemplateModel(db), model.NewFingerprintModel(db),
			model.NewCustomPocModel(db), model.NewActiveFingerprintModel(db), nil, nil)
		s.customImport.importCustomFingerprints(ctx, root)
		s.customImport.importActiveFingerprints(ctx, root)
		s.customImport.importCustomPocs(ctx, root)
		s.SyncNucleiTemplates()
	}
	start()
	records := []struct {
		coll, name string
		before     bson.Raw
	}{
		{"fingerprint", "disabled", nil},
		{"fingerprint", "changed", nil},
		{"active_fingerprint", "edited", nil},
		{"custom_poc", "edited", nil},
		{"nuclei_template", "edited", nil},
	}
	for i, tc := range records {
		coll := db.Collection(tc.coll)
		filter := bson.M{"name": tc.name}
		changes := bson.M{"enabled": false, "description": "admin"}
		if tc.name == "changed" {
			changes["rule"] = "manual"
		}
		if tc.coll == "active_fingerprint" {
			changes["paths"] = bson.A{"manual"}
		}
		r, err := coll.UpdateOne(ctx, filter, bson.M{"$set": changes})
		require.NoError(t, err)
		require.EqualValues(t, 1, r.MatchedCount, tc.coll)
		records[i].before, err = coll.FindOne(ctx, filter).Raw()
		require.NoError(t, err)
	}
	for _, coll := range []string{"fingerprint", "active_fingerprint", "custom_poc", "nuclei_template"} {
		r, err := db.Collection(coll).DeleteOne(ctx, bson.M{"name": "deleted"})
		require.NoError(t, err)
		require.EqualValues(t, 1, r.DeletedCount, coll)
	}
	writeFixture(t, filepath.Join(root, "fingerprint/more.json"), `[{"name":"added","rule":"placeholder"}]`)
	writeFixture(t, filepath.Join(root, "nuclei-templates/more.yaml"), "id: added\ninfo:\n  name: added\n")
	start()
	start()
	for _, tc := range records {
		t.Run(tc.coll+" "+tc.name, func(t *testing.T) {
			coll := db.Collection(tc.coll)
			filter := bson.M{"name": tc.name}
			count, err := coll.CountDocuments(ctx, filter)
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			raw, err := coll.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			require.Equal(t, tc.before, raw)
		})
	}
	for coll, want := range map[string]int{"fingerprint": 5, "active_fingerprint": 1, "custom_poc": 1, "nuclei_template": 2} {
		t.Run("deleted "+coll, func(t *testing.T) {
			count, err := db.Collection(coll).CountDocuments(ctx, bson.M{"name": "deleted"})
			require.NoError(t, err)
			require.Zero(t, count)
			count, err = db.Collection(coll).CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, want, count)
		})
	}
	for _, coll := range []string{"fingerprint", "nuclei_template"} {
		count, err := db.Collection(coll).CountDocuments(ctx, bson.M{"name": "added"})
		require.NoError(t, err)
		require.EqualValues(t, 1, count)
	}
	// 显式同步与冷启动采用不同入口。单独验证用户请求能恢复已删除的记录。
	s := NewSyncMethods(model.NewNucleiTemplateModel(db), nil, nil, nil, nil, nil)
	s.SyncLocalTemplates()
	count, err := db.Collection("nuclei_template").CountDocuments(ctx, bson.M{"name": "deleted"})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestBuiltinRuleStorageUnavailableMongo(t *testing.T) {
	db := builtinTestDB(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	writeFixture(t, filepath.Join(root, "fingerprint/fixture.json"), `[{"name":"one","rule":"placeholder"}]`)
	writeFixture(t, filepath.Join(root, "fingerprint/active-paths.yaml"), "test: [placeholder]")
	for _, dir := range []string{"pocs", "nuclei-templates"} {
		writeFixture(t, filepath.Join(root, dir, "fixture.yaml"), "id: one\ninfo:\n  name: one\n")
	}
	require.Equal(t, filepath.Join(root, "nuclei-templates"), getNucleiTemplatesDir())
	s := NewSyncMethods(model.NewNucleiTemplateModel(db), model.NewFingerprintModel(db),
		model.NewCustomPocModel(db), model.NewActiveFingerprintModel(db), nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.customImport.importCustomFingerprints(ctx, root)
	s.customImport.importActiveFingerprints(ctx, root)
	s.customImport.importCustomPocs(ctx, root)
	s.nucleiSync.syncTemplates(ctx, true)
	s.nucleiSync.syncTemplates(ctx, false)
	for _, coll := range []string{"builtin_seed_history", "nuclei_template", "custom_poc", "active_fingerprint", "fingerprint"} {
		n, err := db.Collection(coll).CountDocuments(t.Context(), bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
	}
}

func TestBuiltinSettingsPersistenceMongo(t *testing.T) {
	db := builtinTestDB(t)
	t.Chdir(t.TempDir())
	ctx := t.Context()
	writeFixture(t, "rules/blacklist/a.txt", "# test\nfirst.invalid\nFIRST.invalid\n")
	writeFixture(t, "rules/blacklist/b.txt", "second.invalid")
	writeFixture(t, "rules/http-service/a.txt", "[http_ports]\n12121\n[service_mapping]\nfixture=http\nkept=http")
	writeFixture(t, "rules/http-service/b.txt", "[http_ports]\n12122\n[service_mapping]\nfixture=http")
	start := func() *SyncMethods {
		s := &SyncMethods{rulesRoot: "rules", blacklistModel: model.NewBlacklistConfigModel(db), httpServiceModel: model.NewHttpServiceModel(db)}
		s.initBuiltinBlacklist(ctx)
		s.importHttpServiceMappings(ctx)
		return s
	}
	first := start()
	rules, err := first.blacklistModel.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, "first.invalid\nsecond.invalid", rules.Rules)
	ports, err := first.httpServiceModel.GetConfig(ctx)
	require.NoError(t, err)
	require.Contains(t, ports.HttpPorts, 12121)
	require.Contains(t, ports.HttpPorts, 12122)
	mappings := db.Collection("http_service_mapping")
	_, err = mappings.UpdateOne(ctx, bson.M{"service_name": "kept"}, bson.M{"$set": bson.M{"enabled": false, "description": "edited"}})
	require.NoError(t, err)
	deleted, err := mappings.DeleteOne(ctx, bson.M{"service_name": "fixture"})
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted.DeletedCount)
	read := func(t *testing.T, name string, filter bson.M) bson.Raw {
		t.Helper()
		raw, err := db.Collection(name).FindOne(ctx, filter).Raw()
		require.NoError(t, err)
		return raw
	}
	kept := read(t, mappings.Name(), bson.M{"service_name": "kept"})
	for _, text := range []string{"custom.invalid", ""} {
		rules.Rules, rules.Status = text, "disable"
		require.NoError(t, first.blacklistModel.Save(ctx, rules))
		require.NoError(t, first.httpServiceModel.SaveConfig(ctx, &model.HttpServiceConfig{HttpPorts: []int{}, HttpsPorts: []int{12443}, Description: "edited"}))
		blacklist := read(t, "blacklist_config", bson.M{})
		config := read(t, "http_service_config", bson.M{})
		writeFixture(t, "rules/http-service/upgrade.txt", "[service_mapping]\nnew=http")
		start()
		start()
		t.Run("blacklist-"+text, func(t *testing.T) {
			require.Equal(t, blacklist, read(t, "blacklist_config", bson.M{}))
		})
		t.Run("config-"+text, func(t *testing.T) {
			require.Equal(t, config, read(t, "http_service_config", bson.M{}))
		})
	}
	require.Equal(t, kept, read(t, mappings.Name(), bson.M{"service_name": "kept"}))
	require.True(t, read(t, mappings.Name(), bson.M{"service_name": "new"}).Lookup("enabled").Boolean())
	count, err := mappings.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

func TestBuiltinLegacySettingsMongo(t *testing.T) {
	db := builtinTestDB(t)
	root := t.TempDir()
	ctx := t.Context()
	writeFixture(t, filepath.Join(root, "blacklist/demo.txt"), "factory.invalid")
	writeFixture(t, filepath.Join(root, "http-service/demo.txt"), "[https_ports]\n12123\n[non_http_ports]\n12124\n[service_mapping]\nexample=http")
	writeFixture(t, filepath.Join(root, "http-service/ignore.md"), "[service_mapping]\nignored=http")
	s := &SyncMethods{rulesRoot: root, blacklistModel: model.NewBlacklistConfigModel(db), httpServiceModel: model.NewHttpServiceModel(db)}
	for coll, fields := range map[string]bson.M{
		"blacklist_config":     {"rules": "", "status": "disable"},
		"http_service_config":  {"http_ports": bson.A{}},
		"http_service_mapping": {"service_name": "Example", "enabled": false},
	} {
		_, err := db.Collection(coll).InsertOne(ctx, fields)
		require.NoError(t, err)
	}
	before := func(name string) bson.Raw {
		raw, err := db.Collection(name).FindOne(ctx, bson.M{}).Raw()
		require.NoError(t, err)
		return raw
	}
	snapshots := make(map[string]bson.Raw)
	for _, coll := range []string{"blacklist_config", "http_service_config", "http_service_mapping"} {
		snapshots[coll] = before(coll)
	}
	s.initBuiltinBlacklist(ctx)
	s.importHttpServiceMappings(ctx)
	for coll, raw := range snapshots {
		count, err := db.Collection(coll).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 1, count)
		require.Equal(t, raw, before(coll))
	}
	require.Error(t, readBuiltinText(filepath.Join(root, "missing"), func(string) { t.Fatal("unexpected partial import") }))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := s.httpServiceModel.SeedBuiltins(canceled, model.HttpServiceConfig{HttpPorts: []int{12125}}, nil)
	require.Error(t, err)
	_, err = s.httpServiceModel.SeedBuiltins(canceled, model.HttpServiceConfig{}, nil)
	require.Error(t, err)
}

func TestBuiltinDictionaryPersistenceMongo(t *testing.T) {
	db := builtinTestDB(t)
	t.Chdir(t.TempDir())
	ctx := t.Context()
	writeFixture(t, "rules/url/shared.txt", "factory")
	writeFixture(t, "rules/url/original.txt", "factory")
	writeFixture(t, "rules/subdomain/original.txt", "factory")
	writeFixture(t, "rules/weakpass/default-weakpass.txt", "[fixture]\nsynthetic")
	start := func() {
		s := &SyncMethods{
			rulesRoot:          "rules",
			dirscanDictModel:   model.NewDirScanDictModel(db),
			subdomainDictModel: model.NewSubdomainDictModel(db),
			weakpassDictModel:  model.NewWeakpassDictModel(db),
		}
		s.initBuiltinDirScanDicts(ctx)
		s.initBuiltinSubdomainDicts(ctx)
		s.initBuiltinWeakpassDicts(ctx)
	}
	dir := db.Collection("dirscan_dict")
	_, err := dir.InsertOne(ctx, bson.M{"name": "shared", "content": "user owned", "is_builtin": false})
	require.NoError(t, err)
	read := func(coll *mongo.Collection, name string) bson.Raw {
		t.Helper()
		raw, err := coll.FindOne(ctx, bson.M{"name": name}).Raw()
		require.NoError(t, err)
		return raw
	}
	shared := read(dir, "shared")
	start()
	cases := []struct {
		coll   *mongo.Collection
		name   string
		before bson.Raw
	}{
		{dir, "original", nil},
		{db.Collection("subdomain_dict"), "original", nil},
		{db.Collection("weakpass_dict"), "fixture-弱口令", nil},
	}
	for i, tc := range cases {
		r, err := tc.coll.UpdateOne(ctx, bson.M{"name": tc.name}, bson.M{"$set": bson.M{
			"enabled": false, "description": "edited", "content": "admin", "legacy": true,
		}})
		require.NoError(t, err)
		require.EqualValues(t, 1, r.MatchedCount)
		cases[i].before = read(tc.coll, tc.name)
	}
	writeFixture(t, "rules/url/new.txt", "added")
	start()
	start()
	t.Run("same-name custom", func(t *testing.T) {
		require.Equal(t, shared, read(dir, "shared"))
	})
	require.Equal(t, "added", read(dir, "new").Lookup("content").StringValue())
	for _, tc := range cases {
		t.Run(tc.coll.Name(), func(t *testing.T) {
			require.Equal(t, tc.before, read(tc.coll, tc.name))
		})
		_, err := tc.coll.DeleteOne(ctx, bson.M{"name": tc.name})
		require.NoError(t, err)
	}
	start()
	for _, tc := range cases {
		t.Run("deleted "+tc.coll.Name(), func(t *testing.T) {
			count, err := tc.coll.CountDocuments(ctx, bson.M{"name": tc.name})
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}
	count, err := dir.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}
