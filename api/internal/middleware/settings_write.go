package middleware

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cscan/api/internal/types"
	"cscan/internal/jsonform"

	"github.com/zeromicro/go-zero/core/mapping"
)

func readWriteObject(w http.ResponseWriter, r *http.Request, limit int64) (map[string]any, bool) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			return nil, false
		}
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.UseNumber()
	return jsonform.Object(decoder)
}

// ReadProviderWrite distinguishes a deliberate empty list (keep stored keys)
// from a missing, null or ambiguous list.
func ReadProviderWrite(w http.ResponseWriter, r *http.Request, req *types.SubfinderProviderSaveReq) bool {
	if r.URL.RawQuery != "" || r.Header.Get("Content-Type") == "" {
		return false
	}
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || fields["keys"] == nil || !jsonform.StringLists(fields, "keys") {
		return false
	}
	for key, value := range fields {
		switch key {
		case "provider", "keys", "status", "description", "revision":
			if value == nil {
				return false
			}
		default:
			return false
		}
	}
	body, err := json.Marshal(fields)
	return err == nil && json.Unmarshal(body, req) == nil
}

var accountRevisionPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// ReadManagementWrite preserves go-zero's required fields and optional nulls.
// Only flat management forms with scalar fields and string lists use this path.
func ReadManagementWrite(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" {
		return false
	}
	// 只允许一份 JSON 选择，禁止静默忽略第二个目标或版本。
	var allowed []string
	switch req.(type) {
	case *types.UserCreateReq:
		allowed = []string{"username", "password", "role", "status", "avatar"}
	case *types.UserProfileUpdateReq:
		allowed = []string{"username", "email", "phone", "avatar"}
	case *types.UserPasswordChangeReq:
		allowed = []string{"oldPassword", "newPassword"}
	case *types.UserUpdateAvatarReq:
		// 兼容旧客户端附带的 userId，仍只修改当前用户。
		allowed = []string{"avatar", "userId"}
	case *types.UserUpdateReq:
		allowed = []string{"id", "username", "status", "role", "avatar"}
	case *types.UserDeleteReq:
		allowed = []string{"id"}
	case *types.UserApproveReq:
		allowed = []string{"id", "status"}
	case *types.UserResetPasswordReq:
		allowed = []string{"id", "oldPassword", "newPassword"}
	case *types.UserTokenCreateReq:
		allowed = tokenGrantFields()
	case *types.UserTokenSetStatusReq:
		allowed = []string{"kind", "id", "status", "revision"}
	case *types.RoleCreateReq:
		allowed = []string{"name", "displayName", "description", "menuPaths", "isSuperadmin"}
	case *types.RoleUpdateReq:
		allowed = []string{"name", "revision", "displayName", "description", "menuPaths", "isSuperadmin"}
	case *types.RoleReq:
		allowed = []string{"name", "revision"}
	case *types.OrganizationSaveReq:
		allowed = []string{"id", "name", "description", "status", "revision", "businessApps"}
	case *types.OrganizationUpdateStatusReq:
		allowed = []string{"id", "revision", "status"}
	case *types.OrganizationDeleteReq:
		allowed = []string{"id", "revision", "confirmName"}
	case *types.OrganizationOwnershipReq:
		allowed = []string{"id", "referencesOnly"}
	case *types.APIConfigSaveReq:
		allowed = []string{"revision", "id", "platform", "key", "secret", "version", "status",
			"autoPullEnabled", "cronSpec", "queries", "maxResultsPerPull", "dailyCallLimit"}
	default:
		return false
	}
	values, ok := readWriteObject(w, r, 8<<20)
	if !ok {
		return false
	}
	switch req.(type) {
	case *types.UserUpdateReq, *types.UserDeleteReq, *types.UserApproveReq, *types.UserResetPasswordReq:
		allowed = append(allowed, "revision")
		if raw, present := values["revision"]; present {
			if revision, ok := raw.(string); !ok || !accountRevisionPattern.MatchString(revision) {
				return false
			}
		} else {
			// go-zero 不将 omitempty 视为可选。只有旧客户端省略时才补空值。
			values["revision"] = ""
		}
	}
	for key := range values {
		if !slices.Contains(allowed, key) {
			return false
		}
	}
	return jsonform.StringLists(values, "queries", "menuPaths", "businessApps", "reviewedRoutes",
		"mcpTools", "orgIds", "scopes", "mcpOrgIds") && mapping.UnmarshalJsonMap(values, req) == nil
}

// Task writes take record identifiers exclusively from the JSON body.
func taskBodySelection(r *http.Request) bool {
	if r.Header.Get("Content-Type") == "" {
		return false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		key = strings.ToLower(strings.TrimSpace(key))
		switch strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", "") {
		case "id", "ids", "ids[]", "taskid", "taskids", "profileid":
			return false
		}
	}
	return true
}

// ReadTemplateExport 只有明确的空对象或空 ids 数组表示导出全部。
func ReadTemplateExport(w http.ResponseWriter, r *http.Request, req *types.ScanTemplateExportReq) bool {
	if r.URL.RawQuery != "" || r.Header.Get("Content-Type") == "" {
		return false
	}
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || len(fields) > 1 {
		return false
	}
	if len(fields) == 0 {
		req.Ids = nil
		return true
	}
	ids, ok := fields["ids"].([]any)
	if !ok || !jsonform.StringLists(fields, "ids") {
		return false
	}
	req.Ids = make([]string, len(ids))
	for i, id := range ids {
		req.Ids[i] = id.(string)
	}
	return true
}

// ReadTemplateWrite 不允许将无效的更新编号解释为新增，或将有歧义的跳过选项解释为覆盖。
func ReadTemplateWrite(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.URL.RawQuery != "" || r.Header.Get("Content-Type") == "" {
		return false
	}
	switch form := req.(type) {
	case *types.ScanTemplateDeleteReq:
		return ReadSettingsObject(w, r, map[string]any{"id": &form.Id}, "id")
	case *types.ScanTemplateFromTaskReq:
		return ReadSettingsObject(w, r, map[string]any{
			"taskId": &form.TaskId, "name": &form.Name, "description": &form.Description,
		}, "taskId", "name")
	case *types.ScanTemplateImportReq:
		return ReadSettingsObject(w, r, map[string]any{
			"data": &form.Data, "skipExisting": &form.SkipExisting,
		}, "data")
	case *types.ScanTemplateSaveReq:
		fields, ok := readWriteObject(w, r, 8<<20)
		if !ok || fields["name"] == nil || fields["config"] == nil || !jsonform.StringLists(fields, "tags") {
			return false
		}
		for key, value := range fields {
			switch key {
			case "id", "name", "description", "category", "config", "sortNumber":
				if value == nil {
					return false
				}
			case "tags": // 旧版空标签序列化为 null。
			default:
				return false
			}
		}
		body, err := json.Marshal(fields)
		return err == nil && json.Unmarshal(body, form) == nil
	}
	return false
}

// ReadTaskProfileWrite distinguishes an omitted or empty ID (create) from an
// invalid selector. Binding a null or misspelled ID to "" would insert a row.
func ReadTaskProfileWrite(w http.ResponseWriter, r *http.Request, req any) bool {
	if !taskBodySelection(r) {
		return false
	}
	switch form := req.(type) {
	case *types.TaskProfileSaveReq:
		return ReadSettingsObject(w, r, map[string]any{
			"id": &form.Id, "name": &form.Name, "description": &form.Description, "config": &form.Config,
		}, "name", "config")
	case *types.TaskProfileDeleteReq:
		return ReadSettingsObject(w, r, map[string]any{"id": &form.Id}, "id")
	}
	return false
}

// ReadTaskArchive accepts exactly one selection. Only the legacy single-record
// route uses id. Archive, restore and the legacy batch route require ids.
func ReadTaskArchive(w http.ResponseWriter, r *http.Request, req any) bool {
	if !taskBodySelection(r) {
		return false
	}
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || len(fields) != 1 {
		return false
	}
	switch req.(type) {
	case *types.MainTaskDeleteReq:
		_, ok = fields["id"].(string)
	case *types.MainTaskBatchDeleteReq:
		ok = fields["ids"] != nil && jsonform.StringLists(fields, "ids")
	default:
		return false
	}
	return ok && mapping.UnmarshalJsonMap(fields, req) == nil
}

// ReadCronDelete accepts exactly one selector. A second selection outside
// the JSON body must never be ignored by a destructive request.
func ReadCronDelete(w http.ResponseWriter, r *http.Request, batch bool) ([]string, bool) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" {
		return nil, false
	}
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || len(fields) != 1 {
		return nil, false
	}
	if !batch {
		id, ok := fields["id"].(string)
		return []string{id}, ok
	}
	values, ok := fields["ids"].([]any)
	if !ok || len(values) == 0 {
		return nil, false
	}
	ids := make([]string, len(values))
	for i, value := range values {
		id, ok := value.(string)
		if !ok {
			return nil, false
		}
		ids[i] = id
	}
	return ids, true
}

// ReadInventoryUpdate rejects ambiguous inputs before decoding pointers.
// A missing field means "keep", whereas an empty array or string means "clear".
func ReadInventoryUpdate(w http.ResponseWriter, r *http.Request, req *types.AssetTargetUpdateReq) bool {
	if r.Header.Get("Content-Type") == "" {
		return false
	}
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || fields["targetId"] == nil || !jsonform.StringLists(fields, "labels") {
		return false
	}
	for key, value := range fields {
		if value == nil {
			return false
		}
		switch key {
		case "targetId", "registrationRevision", "labels", "memo", "colorTag":
		case "expected", "registration":
			object, ok := value.(map[string]any)
			if !ok {
				return false
			}
			allowed := []string{"labels", "memo", "colorTag"}
			if key == "registration" {
				allowed = []string{"assetAffiliation", "responsiblePerson"}
			}
			for name, item := range object {
				if item == nil || !slices.Contains(allowed, name) {
					return false
				}
			}
		default:
			return false
		}
	}
	body, err := json.Marshal(fields)
	return err == nil && json.Unmarshal(body, req) == nil
}

// ReadRecordChange binds only the selected records and the declared decision
// fields. The URL cannot provide a second selection or override the decision.
func ReadRecordChange(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.URL.RawQuery != "" || r.Header.Get("Content-Type") == "" {
		return false
	}
	switch req.(type) {
	case *types.RecordDeleteReq:
		return readInventoryFields(w, r, req, []string{"id"})
	case *types.RecordBatchDeleteReq:
		return readInventoryFields(w, r, req, []string{"ids"})
	case *types.VulUpdateStatusReq:
		return readInventoryFields(w, r, req, []string{"ids", "status", "owner", "reviewDate", "approvalRef", "remark"})
	}
	return false
}

// ReadInventoryDelete requires a single selection in the JSON body. Never
// silently ignore a second selection or confirmation flag in the URL.
func ReadInventoryDelete(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" {
		return false
	}
	var allowed []string
	switch req.(type) {
	case *types.AssetDeleteReq, *types.SiteDeleteReq:
		allowed = []string{"id"}
	case *types.AssetBatchDeleteReq, *types.SiteBatchDeleteReq:
		allowed = []string{"ids"}
	case *types.DomainDeleteReq:
		allowed = []string{"id", "orgId"}
	case *types.IPDeleteReq:
		allowed = []string{"ip", "orgId"}
	case *types.IPBatchDeleteReq:
		allowed = []string{"ips", "orgId"}
	case *types.DomainBatchDeleteReq, *types.AppBatchDeleteReq, *types.IconBatchDeleteReq:
		allowed = []string{"ids", "orgId"}
	case *types.AssetTargetDeleteReq:
		allowed = []string{"targetId", "previewId", "preview", "restore", "confirm", "expected", "deleteAssets"}
	default:
		return false
	}
	return readInventoryFields(w, r, req, allowed)
}

func readInventoryFields(w http.ResponseWriter, r *http.Request, req any, allowed []string) bool {
	fields, ok := readWriteObject(w, r, 8<<20)
	if !ok || fields[allowed[0]] == nil || !jsonform.StringLists(fields, "ids", "ips") {
		return false
	}
	if _, decision := req.(*types.VulUpdateStatusReq); decision && fields["status"] == nil {
		return false
	}
	for key, value := range fields {
		if !slices.Contains(allowed, key) || value == nil && key != "expected" {
			return false
		}
		if key == "orgId" {
			if id, ok := value.(string); !ok || strings.TrimSpace(id) != id {
				return false
			}
		}
	}
	if expected, ok := fields["expected"].(map[string]any); ok {
		for _, count := range expected {
			if _, ok := count.(json.Number); !ok {
				return false
			}
		}
	}
	body, err := json.Marshal(fields)
	return err == nil && json.Unmarshal(body, req) == nil
}

// The channel form allows decimal strings as well as integer ports. Bind
// through the concrete filter type so interface{} cannot lose json.Number
// values and the optional detail switches remain distinct from false.
func channelFilter(fields map[string]any) (*types.HighRiskFilter, bool) {
	if _, global := fields["revision"]; global {
		return nil, false
	}
	var filter types.HighRiskFilterConfigSaveReq
	if fields["highRiskPorts"] == nil || fields["highRiskFingerprints"] == nil || fields["highRiskPocSeverities"] == nil ||
		fields["newAssetNotify"] == nil || !notificationFields(fields, &filter) {
		return nil, false
	}
	if mapping.UnmarshalJsonMap(fields, &filter) != nil {
		return nil, false
	}
	seen := make(map[int]bool)
	for _, port := range filter.HighRiskPorts {
		if port < 1 || port > 65535 || seen[port] {
			return nil, false
		}
		seen[port] = true
	}
	return &types.HighRiskFilter{
		Enabled: filter.Enabled, HighRiskFingerprints: filter.HighRiskFingerprints,
		HighRiskPorts: filter.HighRiskPorts, HighRiskPocSeverities: filter.HighRiskPocSeverities,
		NewAssetNotify: filter.NewAssetNotify, NewRiskNotify: filter.NewRiskNotify, FixedNotify: filter.FixedNotify,
	}, true
}

// The mapper ignores unknown fields. Reject extra selectors and misspelled
// switches before binding either a channel form or its embedded filter.
func notificationFields(values map[string]any, req any) bool {
	var allowed []string
	switch req.(type) {
	case *types.NotifyConfigSaveReq:
		allowed = []string{"revision", "clearSecrets", "id", "keepConfig", "name", "provider", "config",
			"status", "messageTemplate", "webUrl", "highRiskFilter"}
	case *types.NotifyConfigDeleteReq:
		allowed = []string{"id", "revision"}
	case *types.NotifyConfigTestReq:
		allowed = []string{"revision", "id", "clearSecrets", "provider", "config", "messageTemplate"}
	case *types.HighRiskFilterConfigSaveReq:
		allowed = []string{"revision", "enabled", "highRiskFingerprints", "highRiskPorts", "highRiskPocSeverities",
			"newAssetNotify", "newRiskNotify", "fixedNotify"}
	default:
		return false
	}
	for name := range values {
		if !slices.Contains(allowed, name) {
			return false
		}
	}
	for _, name := range []string{"clearSecrets", "highRiskFingerprints", "highRiskPocSeverities", "highRiskPorts"} {
		if values[name] == nil {
			continue
		}
		items, ok := values[name].([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			switch item.(type) {
			case string:
			case json.Number:
				if name != "highRiskPorts" {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// ReadNotificationWrite accepts the notification forms' numeric lists and
// nested settings. Keep the existing go-zero field and null semantics.
func ReadNotificationWrite(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" {
		return false
	}
	values, ok := readWriteObject(w, r, 8<<20)
	if !ok || !notificationFields(values, req) {
		return false
	}
	if save, ok := req.(*types.NotifyConfigSaveReq); ok && values["highRiskFilter"] != nil {
		fields, _ := values["highRiskFilter"].(map[string]any)
		filter, ok := channelFilter(fields)
		delete(values, "highRiskFilter")
		if !ok || mapping.UnmarshalJsonMap(values, save) != nil {
			return false
		}
		save.HighRiskFilter = filter
		return true
	}
	return mapping.UnmarshalJsonMap(values, req) == nil
}

// A misspelled scope must not silently select the legacy default grant.
func tokenGrantFields() []string {
	return []string{
		"kind", "name", "resourceMode", "orgIds", "scopes", "expiresType", "expiresAt",
		"platformSummary", "reviewedRoutes", "mcpTools", "reviewedRevision", "mcpOrgIds",
	}
}

// ReadTokenGrant keeps the wizard's smaller limit and exact field names.
// Rebind the checked object with encoding/json to retain its optional fields
// and int64 semantics, including an omitted expiresAt for permanent grants.
func ReadTokenGrant(w http.ResponseWriter, r *http.Request, req *types.UserTokenCreateReq) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	values, ok := readWriteObject(w, r, 32<<10)
	if !ok || !jsonform.StringLists(values) {
		return false
	}
	allowed := tokenGrantFields()
	for key := range values {
		if !slices.Contains(allowed, key) {
			return false
		}
	}
	body, err := json.Marshal(values)
	return err == nil && json.Unmarshal(body, req) == nil
}

// ReadSettingsObject accepts only the named scalar fields, without type coercion.
func ReadSettingsObject(w http.ResponseWriter, r *http.Request, fields map[string]any, required ...string) bool {
	values, ok := readWriteObject(w, r, 8<<20)
	if !ok {
		return false
	}
	for key, value := range values {
		switch field := fields[key].(type) {
		case *string:
			*field, ok = value.(string)
		case *bool:
			*field, ok = value.(bool)
		case *int:
			number, valid := value.(json.Number)
			if !valid {
				return false
			}
			n, err := strconv.Atoi(number.String())
			if err != nil {
				return false
			}
			*field = n
		default:
			return false
		}
		if !ok {
			return false
		}
	}
	for _, key := range required {
		if _, present := values[key]; !present {
			return false
		}
	}
	return true
}
