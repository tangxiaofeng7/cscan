package mcpbridge

import (
	"context"
	"sync"
	"time"

	"cscan/api/internal/logic"
	"cscan/internal/model"
	"cscan/internal/sysresources"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Platform summaries are explicitly delegated separately from tenant data.
// Their input schemas do not accept a project selection or arbitrary filters.
type platformRead struct{ db *mongo.Database }

type platformResult[T any] struct {
	Scope string `json:"scope"`
	Data  T      `json:"data"`
}

type healthSummary struct {
	At     string   `json:"sampledAt"`
	CPU    *float64 `json:"cpuPercent,omitempty"`
	Memory *float64 `json:"memoryPercent,omitempty"`
	Disk   *float64 `json:"diskPercent,omitempty"`
}

var resourceSample struct {
	sync.Mutex
	at   time.Time
	data healthSummary
}

func (platformRead) health(context.Context) (healthSummary, error) {
	resourceSample.Lock()
	defer resourceSample.Unlock()
	if time.Since(resourceSample.at) >= 5*time.Second {
		r := sysresources.Collect()
		resourceSample.at = time.Now()
		resourceSample.data = healthSummary{At: iso(resourceSample.at), CPU: r.CPUPercent, Memory: r.MemoryPercent, Disk: r.DiskPercent}
	}
	return resourceSample.data, nil
}

type configCount struct {
	Total   int64 `json:"total"`
	Enabled int64 `json:"enabled"`
}

func (p platformRead) channelCounts(ctx context.Context, collection string, filter bson.M) (configCount, error) {
	return summarize[configCount](ctx, p.db.Collection(collection), filter, bson.M{
		"_id": nil, "total": bson.M{"$sum": 1}, "enabled": sumIf(equals("status", model.StatusEnable)),
	})
}

func (p platformRead) setting(ctx context.Context, key string) (string, error) {
	cur, err := p.db.Collection("system_config").Find(ctx, bson.M{"key": key},
		options.Find().SetLimit(2).SetProjection(bson.M{"_id": 0, "key": 1, "config.enabled": 1}))
	if err != nil {
		return "", unavailable
	}
	defer cur.Close(ctx)
	var rows []bson.Raw
	if cur.All(ctx, &rows) != nil {
		return "", unavailable
	}
	if len(rows) == 0 {
		return "unset", nil
	}
	stored, ok := rows[0].Lookup("key").StringValueOK()
	enabled, valid := rows[0].Lookup("config", "enabled").BooleanOK()
	if len(rows) != 1 || !ok || stored != key || !valid {
		return "", unavailable
	}
	if enabled {
		return model.StatusEnable, nil
	}
	return model.StatusDisable, nil
}

type policyStatus struct {
	Registration    string               `json:"registration"`
	Exclusions      configCount          `json:"exclusions"`
	ScriptPolicies  int64                `json:"scriptPolicies"`
	ServicePolicies int64                `json:"servicePolicies"`
	Inventory       registrationCoverage `json:"inventory"`
}

type registrationCoverage struct {
	Total      int64 `json:"total"`
	Registered int64 `json:"registered"`
	Missing    int64 `json:"missing"`
}

// Top-level metadata can be shared across organizations. Its registration
// check is only a platform count. No affiliation, person or grouping key is
// returned to the API process.
func (p platformRead) registrations(ctx context.Context) (registrationCoverage, error) {
	present := func(field string) bson.M {
		value := bson.M{"$cond": bson.A{scalar(field), "$" + field, ""}}
		return bson.M{"$ne": bson.A{bson.M{"$trim": bson.M{"input": value}}, ""}}
	}
	out, err := summarize[registrationCoverage](ctx, p.db.Collection("asset_target_meta"),
		bson.M{"archived": bson.M{"$ne": true}}, bson.M{
			"_id": nil, "total": bson.M{"$sum": 1},
			"registered": sumIf(bson.M{"$or": bson.A{
				present("registration.asset_affiliation"), present("registration.responsible_person"),
			}}),
		})
	out.Missing = out.Total - out.Registered
	return out, err
}

func (p platformRead) policies(ctx context.Context) (policyStatus, error) {
	registration, err := p.setting(ctx, "registration_config")
	if err != nil {
		return policyStatus{}, err
	}
	exclusions, err := p.channelCounts(ctx, "blacklist_config", bson.M{})
	if err != nil {
		return policyStatus{}, err
	}
	scripts, err := p.db.Collection("jsfinder_config").CountDocuments(ctx, bson.M{})
	if err != nil {
		return policyStatus{}, unavailable
	}
	services, err := p.db.Collection("http_service_config").CountDocuments(ctx, bson.M{})
	if err != nil {
		return policyStatus{}, unavailable
	}
	inventory, err := p.registrations(ctx)
	if err != nil {
		return policyStatus{}, err
	}
	return policyStatus{Registration: registration, Exclusions: exclusions, ScriptPolicies: scripts,
		ServicePolicies: services, Inventory: inventory}, nil
}

type notificationStatus struct {
	Channels  configCount `json:"channels"`
	Filter    string      `json:"filter"`
	Supported int         `json:"supported"`
}

func (p platformRead) notifications(ctx context.Context) (notificationStatus, error) {
	channels, err := p.channelCounts(ctx, "notify_config", bson.M{})
	if err != nil {
		return notificationStatus{}, err
	}
	filter, err := p.setting(ctx, "high_risk_filter_config")
	if err != nil {
		return notificationStatus{}, err
	}
	return notificationStatus{Channels: channels, Filter: filter, Supported: logic.NotifyProviderCount()}, nil
}

type integrationStatus struct {
	AI        configCount `json:"ai"`
	Other     configCount `json:"other"`
	Providers configCount `json:"providers"`
	Supported int         `json:"supportedProviders"`
}

func (p platformRead) integrations(ctx context.Context) (integrationStatus, error) {
	ai, err := p.channelCounts(ctx, "api_config", bson.M{"platform": "ai"})
	if err != nil {
		return integrationStatus{}, err
	}
	other, err := p.channelCounts(ctx, "api_config", bson.M{"platform": bson.M{"$ne": "ai"}})
	if err != nil {
		return integrationStatus{}, err
	}
	providers, err := p.channelCounts(ctx, "subfinder_provider", bson.M{})
	if err != nil {
		return integrationStatus{}, err
	}
	return integrationStatus{AI: ai, Other: other, Providers: providers, Supported: len(model.SubfinderProviderInfo)}, nil
}

type templateTotals struct {
	Profiles   int64 `json:"profiles"`
	Templates  int64 `json:"templates"`
	BuiltIn    int64 `json:"builtIn"`
	Categories int64 `json:"categories"`
}

func (p platformRead) templates(ctx context.Context) (templateTotals, error) {
	out, err := summarize[templateTotals](ctx, p.db.Collection("scan_template"), bson.M{}, bson.M{
		"_id": nil, "templates": bson.M{"$sum": 1}, "builtin": sumIf(equals("is_builtin", true)),
	})
	if err != nil {
		return templateTotals{}, err
	}
	out.Profiles, err = p.db.Collection("task_profile").CountDocuments(ctx, bson.M{})
	if err != nil {
		return templateTotals{}, unavailable
	}
	out.Categories, err = p.categoryCount(ctx, "scan_template", "category")
	return out, err
}

func (p platformRead) categoryCount(ctx context.Context, coll, field string) (int64, error) {
	result, err := one[struct{ Counts []struct{ N int64 } }](ctx, p.db.Collection(coll), bson.A{
		bson.M{"$match": bson.M{"$expr": nonempty(field)}},
		bson.M{"$group": bson.M{"_id": "$" + field}},
		bson.M{"$facet": bson.M{"counts": bson.A{bson.M{"$count": "n"}}}},
	})
	if err != nil || len(result.Counts) == 0 {
		return 0, err
	}
	return result.Counts[0].N, nil
}

type librarySummary struct {
	Name       string `json:"name"`
	Total      int64  `json:"total"`
	Enabled    int64  `json:"enabled"`
	Categories *int64 `json:"categories,omitempty"`
}

type libraries struct {
	List []librarySummary `json:"list"`
}

type librarySource struct{ name, collection, category string }

func (p platformRead) libraries(ctx context.Context, sources ...librarySource) (libraries, error) {
	out := libraries{List: make([]librarySummary, 0, len(sources))}
	for _, src := range sources {
		counts, err := summarize[librarySummary](ctx, p.db.Collection(src.collection), bson.M{}, bson.M{
			"_id": nil, "total": bson.M{"$sum": 1}, "enabled": sumIf(equals("enabled", true)),
		})
		if err != nil {
			return libraries{}, err
		}
		counts.Name = src.name
		if src.category != "" {
			n, err := p.categoryCount(ctx, src.collection, src.category)
			if err != nil {
				return libraries{}, err
			}
			counts.Categories = &n
		}
		out.List = append(out.List, counts)
	}
	return out, nil
}

func (p platformRead) dictionaries(ctx context.Context) (libraries, error) {
	return p.libraries(ctx, librarySource{"directory", "dirscan_dict", ""},
		librarySource{"domain", "subdomain_dict", ""}, librarySource{"passwordPolicy", "weakpass_dict", ""})
}

func (p platformRead) rules(ctx context.Context) (libraries, error) {
	return p.libraries(ctx, librarySource{"custom", "custom_poc", "protocol"},
		librarySource{"standard", "nuclei_template", "category"}, librarySource{"tags", "tag_mapping", ""})
}

func (p platformRead) classifications(ctx context.Context) (libraries, error) {
	return p.libraries(ctx, librarySource{"classification", "fingerprint", "category"},
		librarySource{"active", "active_fingerprint", ""}, librarySource{"service", "http_service_mapping", ""})
}
