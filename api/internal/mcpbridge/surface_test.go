package mcpbridge

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

var surfaceTools = []string{"list_surface_services", "list_surface_directories", "list_surface_js",
	"list_surface_sensitive_info", "list_surface_vulnerabilities"}

func TestSurfaceProjection(t *testing.T) {
	id := primitive.NewObjectID()
	now := time.Now()
	var page surfacePage
	svc, err := page.serviceRow(storedService{Asset: model.Asset{
		Id: id, Service: privateSample, HttpStatus: privateSample, RiskLevel: privateSample, RiskScore: 101,
	}})
	require.NoError(t, err)
	require.Equal(t, privateSample, svc.Service)
	require.Equal(t, privateSample, svc.RiskLevel)
	require.Equal(t, privateSample, svc.HTTPStatus)
	require.EqualValues(t, 101, svc.RiskScore)
	dir, err := page.directoryRow(model.DirScanResult{Id: id, CreateTime: now, ContentType: privateSample})
	require.NoError(t, err)
	require.Equal(t, privateSample, dir.ContentType)
	require.Equal(t, iso(now), dir.ScannedAt)
	vul, err := page.vulnerabilityRow(model.Vul{
		Id: id, CveId: "CVE-2026-1234 " + privateSample, CweId: privateSample, CvssScore: 11, FixedAt: now,
	}, now)
	require.NoError(t, err)
	require.Equal(t, "CVE-2026-1234 "+privateSample, vul.CveId)
	require.Equal(t, privateSample, vul.CweId)
	require.Empty(t, vul.FixedAt)
	require.EqualValues(t, 11, vul.CvssScore)
	_, err = page.directoryRow(model.DirScanResult{})
	require.ErrorIs(t, err, denied)
}

func TestSurfaceDetailScope(t *testing.T) {
	id := primitive.NewObjectID()
	// Supply full documents even for lists to check the response independently
	// of the database projection.
	for _, tc := range []struct {
		name   string
		row    func(surfacePage) (any, error)
		detail map[string]any
	}{
		{"service", func(q surfacePage) (any, error) {
			return q.serviceRow(storedService{Asset: model.Asset{
				Id: id, HttpHeader: "detail-header", HttpBody: "detail-body", Banner: "detail-banner",
			}})
		}, map[string]any{"httpHeader": "detail-header", "httpBody": "detail-body", "banner": "detail-banner"}},
		{"directory", func(q surfacePage) (any, error) {
			return q.directoryRow(model.DirScanResult{Id: id, Request: "detail-request", Response: "detail-response"})
		}, map[string]any{"request": "detail-request", "response": "detail-response"}},
		{"script", func(q surfacePage) (any, error) {
			return q.scriptRow(model.JSFinderResult{
				Id: id, Request: "detail-request", Response: "detail-response", CurlCommand: "detail-command",
			})
		}, map[string]any{"request": "detail-request", "response": "detail-response", "curlCommand": "detail-command"}},
		{"vulnerability", func(q surfacePage) (any, error) {
			return q.vulnerabilityRow(model.Vul{Id: id, Request: "detail-request"}, time.Now())
		}, map[string]any{"evidence": map[string]any{"request": "detail-request"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encode := func(q surfacePage) map[string]any {
				t.Helper()
				item, err := tc.row(q)
				require.NoError(t, err)
				data, err := json.Marshal(item)
				require.NoError(t, err)
				if q.RecordID == "" {
					require.NotContains(t, string(data), "detail-")
				}
				var row map[string]any
				require.NoError(t, json.Unmarshal(data, &row))
				require.Equal(t, id.Hex(), row["id"])
				return row
			}
			list := encode(surfacePage{})
			for key := range tc.detail {
				require.NotContains(t, list, key)
			}
			detail := encode(surfacePage{RecordID: optionalID(id.Hex())})
			require.Subset(t, detail, tc.detail)
			_, err := tc.row(surfacePage{RecordID: optionalID(primitive.NewObjectID().Hex())})
			require.ErrorIs(t, err, denied)
		})
	}
}

func TestMCPSurfaceRecordsMongo(t *testing.T) {
	f := newInsightFixture(t)
	ctx := t.Context()
	task := bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex()}
	host := "a.example.org"
	// Authorized business values and excluded data have different markers.
	// Check both representations of each successful MCP response.
	update := func(coll string, id primitive.ObjectID, fields bson.M) {
		t.Helper()
		res, err := f.db.Collection(coll).UpdateByID(ctx, id, bson.M{"$set": fields})
		require.NoError(t, err)
		require.EqualValues(t, 1, res.MatchedCount)
	}
	update("asset", f.asset, bson.M{"service": "https", "risk_level": "low", "risk_score": 12,
		"body": surfaceSample, "header": surfaceSample, "title": surfaceSample, "memo": surfaceSample, "banner": surfaceSample,
		"ip":             bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.20"}}, "ipv6": bson.A{bson.M{"ip": "2001:db8::7"}}},
		"pending_import": bson.M{"memo": privateSample}})
	update("dirscan_result", f.directory, bson.M{
		"host": host, "port": 443, "main_task_id": fixtureUUID + "-2", "status_code": 204, "content_length": 42,
		"content_type": "text/html; " + surfaceSample, "url": surfaceSample, "path": surfaceSample,
		"request": surfaceSample, "response": surfaceSample, "create_time": f.now,
	})
	update("jsfinder", f.script, bson.M{
		"host": "A.example.org", "port": 443, "main_task_id": fixtureUUID, "severity": " HIGH ",
		"tags":              bson.A{surfaceSample, "sensitive", "sensitive"},
		"extracted_results": bson.A{surfaceSample, surfaceSample}, "url": surfaceSample, "result": surfaceSample,
		"vul_name": surfaceSample, "matcher_name": surfaceSample, "curl_command": surfaceSample, "response": surfaceSample,
	})
	update("vul", f.remedy, bson.M{
		"severity": "High", "cve_id": "CVE-2026-12345", "cwe_id": "CWE-123", "cvss_score": 7.2,
		"is_risk": true, "last_verified_at": f.now, "url": surfaceSample, "extra": privateSample,
		"matcher_name": "check", "extracted_results": bson.A{surfaceSample}, "request": surfaceSample, "response": surfaceSample,
		"response_truncated": true, "reverify_status": "done", "reverify_conclusion": "inconclusive", "reverify_message": surfaceSample,
		"vul_name": surfaceSample, "result": surfaceSample, "disposition": bson.M{"remark": surfaceSample},
	})
	row := func(name string, selectors bson.M) map[string]any {
		t.Helper()
		args := maps.Clone(task)
		maps.Copy(args, selectors)
		resp := f.rpc(t, "tools/call", bson.M{"name": name, "arguments": args}, 200)
		require.Nil(t, resp["error"])
		result := resp["result"].(map[string]any)
		require.NotEqual(t, true, result["isError"], name)
		page := result["structuredContent"].(map[string]any)
		encoded, err := json.Marshal(page)
		require.NoError(t, err)
		require.JSONEq(t, string(encoded), result["content"].([]any)[0].(map[string]any)["text"].(string))
		require.EqualValues(t, 1, page["total"], name)
		require.Len(t, page["list"], 1)
		return page["list"].([]any)[0].(map[string]any)
	}
	service := row("list_surface_services", bson.M{"statusCode": 200})
	require.Subset(t, service, map[string]any{
		"id": f.asset.Hex(), "service": "https", "isHttp": true, "httpStatus": "200",
		"manual": true, "registered": true, "riskLevel": "low", "riskScore": float64(12),
		"isNew": false, "isUpdated": false, "createdAt": iso(f.now), "updatedAt": iso(f.now),
		"host": host, "port": float64(443), "businessApp": "$cost", "title": surfaceSample, "memo": surfaceSample,
		"labels": []any{surfaceSample}, "technologies": []any{surfaceSample, surfaceSample},
		"ip": "192.0.2.20", "ips": []any{"192.0.2.20", "2001:db8::7"},
	})
	require.NotContains(t, service, "httpBody")
	detail := row("list_surface_services", bson.M{"recordId": f.asset.Hex()})
	for _, key := range []string{"httpHeader", "httpBody", "banner"} {
		require.Equal(t, surfaceSample, detail[key])
	}
	scanned := primitive.NewObjectID()
	_, err := f.db.Collection("asset").InsertOne(ctx, bson.M{
		"_id": scanned, "org_id": f.org.Hex(), "taskId": fixtureUUID + "-4",
		"source": "scan", "service": "https", "host": surfaceSample, "body": surfaceSample,
	})
	require.NoError(t, err)
	observed := row("list_surface_services", bson.M{"recordId": scanned.Hex()})
	require.Equal(t, false, observed["manual"])
	require.Equal(t, scanned.Hex(), observed["id"])
	require.EqualValues(t, 2, f.call(t, "list_surface_services", task, true)["total"])
	require.EqualValues(t, 3, f.call(t, "list_surface_services", bson.M{"projectId": f.org.Hex()}, true)["total"])
	asset := service["id"]
	directory := row("list_surface_directories", bson.M{"assetId": asset, "statusCode": 204})
	require.Subset(t, directory, map[string]any{
		"id": f.directory.Hex(), "statusCode": float64(204), "contentLength": float64(42),
		"contentType": "text/html; " + surfaceSample, "updatedAt": iso(f.now), "createdAt": iso(f.now), "scannedAt": iso(f.now),
		"url": surfaceSample, "path": surfaceSample, "host": host,
	})
	require.NotContains(t, directory, "request")
	dirDetail := row("list_surface_directories", bson.M{"recordId": f.directory.Hex()})
	require.Equal(t, surfaceSample, dirDetail["request"])
	require.Equal(t, surfaceSample, dirDetail["response"])
	for _, name := range []string{"list_surface_js", "list_surface_sensitive_info"} {
		script := row(name, bson.M{"assetId": asset, "severity": "high"})
		require.Subset(t, script, map[string]any{
			"id": f.script.Hex(), "severity": " HIGH ", "tags": []any{surfaceSample, "sensitive", "sensitive"},
			"updatedAt": iso(f.now), "extractedCount": float64(2),
			"extractedResults": []any{surfaceSample, surfaceSample}, "result": surfaceSample, "url": surfaceSample,
			"matcherName": surfaceSample, "vulName": surfaceSample,
		})
		require.NotContains(t, script, "response")
		single := row(name, bson.M{"assetId": asset, "recordId": f.script.Hex(), "severity": "high"})
		require.Subset(t, single, script)
		require.Equal(t, surfaceSample, single["response"])
		require.Equal(t, surfaceSample, single["curlCommand"])
	}
	vul := row("list_surface_vulnerabilities", bson.M{"assetId": asset, "status": "fixed", "severity": "high"})
	require.Subset(t, vul, map[string]any{
		"id": f.remedy.Hex(), "severity": "high", "isRisk": true, "status": "fixed", "fixedAt": iso(f.now),
		"verifyPending": false, "lastVerifiedAt": iso(f.now), "cveId": "CVE-2026-12345", "cweId": "CWE-123", "cvssScore": 7.2,
		"vulName": surfaceSample, "result": surfaceSample, "url": surfaceSample, "matcherName": "check",
		"disposition": map[string]any{"remark": surfaceSample}, "reverifyConclusion": "inconclusive", "reverifyMessage": surfaceSample,
	})
	require.NotContains(t, vul, "evidence")
	finding := row("list_surface_vulnerabilities", bson.M{"recordId": f.remedy.Hex()})
	require.Subset(t, finding["evidence"], map[string]any{"request": surfaceSample, "response": surfaceSample, "responseTruncated": true})
	for _, review := range []struct{ date, want string }{{"2001-01-01", "open"}, {"2099-01-01", "deferred"}} {
		update("vul", f.remedy, bson.M{"status": "deferred", "disposition": bson.M{
			"review_date": review.date, "owner": surfaceSample, "remark": surfaceSample,
		}})
		finding := row("list_surface_vulnerabilities", bson.M{"recordId": f.remedy.Hex(), "status": review.want})
		require.Equal(t, review.want, finding["status"])
		require.NotContains(t, finding, "fixedAt")
	}
}

func TestMCPSurfaceLargePageMongo(t *testing.T) {
	f := newInsightFixture(t)
	// Both screenshots fit individually, but a $facet combining the page
	// into one BSON result would exceed MongoDB's 16 MiB document limit.
	shot := strings.Repeat("x", 8<<20)
	view := orgRead{db: f.db, org: model.Organization{Id: f.empty}}
	for _, host := range []string{"one.example.test", "two.example.test"} {
		_, err := f.db.Collection("asset").InsertOne(t.Context(), bson.M{"org_id": f.empty.Hex(), "host": host, "screenshot": shot})
		require.NoError(t, err)
	}
	out, err := view.surfaceServices(t.Context(), surfaceServiceQuery{})
	require.NoError(t, err)
	require.EqualValues(t, 2, out.Total)
	require.Len(t, out.List, 2)
	for _, item := range out.List {
		require.Len(t, item.Screenshot, len(shot))
	}
}

func TestMCPSurfaceServiceCertificateScopeMongo(t *testing.T) {
	f := newInsightFixture(t)
	args := bson.M{"projectId": f.org.Hex(), "recordId": f.asset.Hex()}
	cert := func(task, org, name string, age int) bson.M {
		return bson.M{"task_id": task, "org_id": org, "host": "a.example.org", "port": 443,
			"subject": bson.M{"common_name": name}, "issuer": bson.M{"organization": name},
			"not_after": f.now.AddDate(1, 0, 0), "update_time": f.now.Add(time.Duration(age) * time.Second)}
	}
	_, err := f.db.Collection("cert").InsertMany(t.Context(), []any{
		cert(f.task.Hex(), f.org.Hex(), "older", 1),
		cert(fixtureUUID+"-2", f.org.Hex(), surfaceSample, 2),
		cert(f.otherTask.Hex(), f.other.Hex(), privateSample, 3),
		cert(f.task.Hex(), f.other.Hex(), privateSample, 4),
	})
	require.NoError(t, err)
	service := func() map[string]any {
		return f.call(t, "list_surface_services", args, true)["list"].([]any)[0].(map[string]any)
	}
	require.NotContains(t, service(), "tls")
	args["taskId"] = f.task.Hex()
	require.Subset(t, service()["tls"], map[string]any{"subjectCn": surfaceSample, "issuerOrg": surfaceSample, "status": "valid"})
}

func TestMCPSurfaceSensitiveScopeMongo(t *testing.T) {
	f := newInsightFixture(t)
	project, task := f.org.Hex(), f.task.Hex()
	normal := primitive.NewObjectID()
	records := []any{bson.M{"_id": normal, "main_task_id": task, "tags": bson.A{"js-file", "jsfinder"}}}
	for _, tags := range []any{nil, bson.A{}, bson.A{"url"}, "risk"} {
		records = append(records, bson.M{"main_task_id": task, "tags": tags})
	}
	allowed := []string{f.script.Hex()}
	for i, key := range []string{fixtureUUID, task + "-3", fixtureUUID + "-9"} {
		id := primitive.NewObjectID()
		allowed = append(allowed, id.Hex())
		tag := []string{"risk", "sensitive", "info-leak"}[i]
		records = append(records, bson.M{"_id": id, "main_task_id": key, "org_id": project,
			"tags": bson.A{tag, "js-file"}, "severity": "medium", "result": surfaceSample})
	}
	for _, invalid := range []bson.M{
		{"main_task_id": task, "org_id": f.other.Hex()}, {"main_task_id": task, "org_id": bson.A{project}},
		{"main_task_id": bson.A{task}}, {"main_task_id": task + "-1x"}, {"main_task_id": f.otherTask.Hex()},
	} {
		doc := bson.M{"tags": bson.A{"risk"}}
		maps.Copy(doc, invalid)
		records = append(records, doc)
	}
	_, err := f.db.Collection("jsfinder").InsertMany(t.Context(), records)
	require.NoError(t, err)
	args := bson.M{"projectId": project, "taskId": task, "pageSize": 2}
	slices.Reverse(allowed)
	var seen []string
	for n := 1; n <= 3; n++ {
		args["pageIndex"] = n
		out := f.call(t, "list_surface_sensitive_info", args, true)
		require.EqualValues(t, 4, out["total"])
		if n == 3 {
			require.Equal(t, []any{}, out["list"])
			continue
		}
		require.Len(t, out["list"], 2)
		for _, item := range out["list"].([]any) {
			seen = append(seen, item.(map[string]any)["id"].(string))
		}
	}
	require.Equal(t, allowed, seen)
	args["pageIndex"], args["severity"] = 1, "high"
	require.Zero(t, f.call(t, "list_surface_sensitive_info", args, true)["total"])
	delete(args, "severity")
	args["recordId"] = normal.Hex()
	require.Zero(t, f.call(t, "list_surface_sensitive_info", args, true)["total"])
	require.EqualValues(t, 1, f.call(t, "list_surface_js", args, true)["total"])
}

func TestMCPSurfaceAccessMongo(t *testing.T) {
	f := newInsightFixture(t)
	ctx := t.Context()
	task := bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex()}
	schemas := f.catalog(t)
	for _, name := range surfaceTools {
		schema := schemas[name]
		props := schema["properties"].(map[string]any)
		require.EqualValues(t, 100, props["pageSize"].(map[string]any)["maximum"])
		require.EqualValues(t, 1, props["pageIndex"].(map[string]any)["minimum"])
		require.Equal(t, "^[0-9a-f]{24}$", props["recordId"].(map[string]any)["pattern"])
		required := []string{"projectId"}
		if name != "list_surface_services" {
			require.Contains(t, props, "assetId")
			required = append(required, "taskId")
			f.call(t, name, bson.M{"projectId": f.org.Hex()}, false)
			for _, bad := range []any{nil, "", f.foreignAsset.Hex(), f.task.Hex(), privateSample} {
				args := maps.Clone(task)
				args["assetId"] = bad
				f.call(t, name, args, false)
			}
		} else {
			require.NotContains(t, props, "assetId")
		}
		require.ElementsMatch(t, required, schema["required"], name)
		for _, bad := range []bson.M{
			{"projectId": f.other.Hex()}, {"projectId": f.empty.Hex()}, {"taskId": f.otherTask.Hex()},
			{"taskId": nil}, {"taskId": ""}, {"taskId": fixtureUUID}, {"recordId": nil}, {"recordId": ""},
			{"recordId": privateSample}, {"recordId": primitive.NilObjectID.Hex()},
			{"pageSize": 0}, {"pageSize": 101}, {"pageIndex": 0}, {"pageIndex": -1}, {"pageIndex": 10001},
			{"filter": bson.M{"$ne": nil}}, {"host": privateSample},
		} {
			args := maps.Clone(task)
			maps.Copy(args, bad)
			f.call(t, name, args, false)
		}
		// An exact filter never broadens the result or reveals whether a
		// foreign record exists. IDs in the grant and those in the task differ.
		args := maps.Clone(task)
		args["recordId"] = f.foreignAsset.Hex()
		require.Equal(t, map[string]any{"total": float64(0), "list": []any{}}, f.call(t, name, args, true))
	}
	for _, name := range surfaceTools[:2] {
		for _, invalid := range []any{nil, 0, 99, 600, "200"} {
			args := maps.Clone(task)
			args["statusCode"] = invalid
			f.call(t, name, args, false)
		}
	}
	for _, name := range surfaceTools[2:] {
		args := maps.Clone(task)
		for _, invalid := range []any{nil, "", "HIGH", privateSample} {
			args["severity"] = invalid
			f.call(t, name, args, false)
		}
	}
	for _, invalid := range []any{nil, "", "any"} {
		f.call(t, "list_surface_vulnerabilities", bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex(), "status": invalid}, false)
	}

	// An existing manual assignment is authoritative, even when explicitly
	// cleared. Only older services with no business link fall back to taskId.
	for _, tc := range []struct {
		change bson.M
		want   int
	}{
		{bson.M{"$set": bson.M{"business_task_id": "", "taskId": f.task.Hex()}}, 0},
		{bson.M{"$unset": bson.M{"business_task_id": ""}, "$set": bson.M{"taskId": fixtureUUID + "-3"}}, 1},
		{bson.M{"$set": bson.M{"taskId": bson.A{f.task.Hex()}}}, 0},
	} {
		_, err := f.db.Collection("asset").UpdateByID(ctx, f.asset, tc.change)
		require.NoError(t, err)
		require.EqualValues(t, tc.want, f.call(t, "list_surface_services", task, true)["total"])
		for _, name := range surfaceTools[1:] {
			args := maps.Clone(task)
			args["assetId"] = f.asset.Hex()
			f.call(t, name, args, tc.want == 1)
		}
	}
	_, err := f.db.Collection("maintask").UpdateByID(ctx, f.otherTask, bson.M{"$set": bson.M{"task_id": fixtureUUID}})
	require.NoError(t, err)
	for _, name := range surfaceTools {
		f.call(t, name, task, false)
	}
}

func TestMCPSurfaceGrantMongo(t *testing.T) {
	f := newInsightFixture(t)
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, f.owner.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	args := bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex()}
	const tool = "list_surface_sensitive_info"
	profile := logic.NewUserProfileLogic(ctx, f.svcCtx)
	req := &types.UserTokenCreateReq{
		Kind: "mcp", Name: "Sensitive inventory", ExpiresType: "custom", ExpiresAt: time.Now().Add(time.Hour).Unix(),
		OrgIDs: []string{f.org.Hex()}, MCPTools: []string{tool},
	}
	preview, err := profile.MCPTokenGrant(req, true, false)
	require.NoError(t, err)
	review, ok := preview.(*logic.MCPTokenPreview)
	require.True(t, ok)
	require.Equal(t, req.MCPTools, review.MCPTools)
	require.False(t, review.PlatformSummary)
	req.ReviewedRevision = &review.Revision
	issued, err := profile.MCPTokenGrant(req, false, false)
	require.NoError(t, err)
	receipt, ok := issued.(*types.UserTokenCreateResp)
	require.True(t, ok && receipt.Code == 0 && receipt.Token != "")
	f.key = receipt.Token
	require.Equal(t, []string{tool}, slices.Collect(maps.Keys(f.catalog(t))))
	for _, name := range surfaceTools {
		if page := f.call(t, name, args, name == tool); name == tool {
			require.EqualValues(t, 1, page["total"])
			require.Equal(t, []any{surfaceSample}, page["list"].([]any)[0].(map[string]any)["extractedResults"])
		}
	}
	f.call(t, tool, bson.M{"projectId": f.other.Hex(), "taskId": f.otherTask.Hex()}, false)
	audit, err := f.db.Collection("mcp_audit").Find(ctx, bson.M{
		"action": tool, "outcome": "success", "org_ids": bson.A{f.org.Hex()},
	})
	require.NoError(t, err)
	var records []bson.Raw
	require.NoError(t, audit.All(ctx, &records))
	require.Len(t, records, 1)
	require.NotContains(t, records[0].String(), surfaceSample)
	require.NotContains(t, records[0].String(), receipt.Token)
	_, err = f.db.Collection("mcp_config").UpdateByID(ctx, "global", bson.M{"$pull": bson.M{"allowed_tools": tool}})
	require.NoError(t, err)
	require.Empty(t, f.catalog(t))
	f.call(t, tool, args, false)
}
