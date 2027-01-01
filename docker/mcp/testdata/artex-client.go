// This acceptance client is built by file name from the local ARTEX module.
// It has no dependency on cscan code. The private test key only passes on stdin.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Autumn-27/artex/mcphttp"
)

// Shared with the cscan test fixtures; the value is inert and non-routable.
const batchTarget = "https://target.example.test"

func check(ok bool, stage string) {
	if !ok {
		fmt.Fprintln(os.Stderr, "ARTEX acceptance failed", stage)
		os.Exit(1)
	}
}

func main() {
	var test struct {
		URL    string
		Key    string
		Root   []byte
		Calls  map[string]json.RawMessage
		Denied json.RawMessage
	}
	decoder := json.NewDecoder(os.Stdin)
	check(decoder.Decode(&test) == nil, "input")
	endpoint, err := url.Parse(test.URL)
	check(err == nil && endpoint.Scheme == "https" && endpoint.Hostname() == "127.0.0.1" &&
		endpoint.Path == "/api/mcp" && endpoint.User == nil && endpoint.RawQuery == "", "loopback URL")
	cert, err := x509.ParseCertificate(test.Root)
	check(err == nil, "certificate")
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	http.DefaultTransport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client, err := mcphttp.New(ctx, "cscanlab", test.URL, map[string]string{"X-API-Key": test.Key}, false)
	check(err == nil, "initialize")
	defer client.Close()
	tools, err := client.Tools(ctx)
	check(err == nil && len(tools) == len(test.Calls), "discovery")
	encoder := json.NewEncoder(os.Stdout)
	seen := map[string]bool{}
	for _, tool := range tools {
		name, ok := strings.CutPrefix(tool.Name(), "mcp__cscanlab__")
		args := test.Calls[name]
		check(ok && !seen[name] && args != nil && tool.Description() != "" && tool.InputSchema()["type"] == "object", "schema")
		seen[name] = true
		res, err := tool.Call(ctx, args, nil)
		check(err == nil && !res.IsError, name)
		var data map[string]any
		check(json.Unmarshal([]byte(res.Flatten()), &data) == nil && len(data) > 0, "text "+name)
		switch name {
		case "get_fingerprint_batch_progress", "get_fingerprint_batch_result", "get_validation_result":
			schema := tool.InputSchema()
			props, _ := schema["properties"].(map[string]any)
			task, _ := props["taskId"].(map[string]any)
			check(task["type"] == "string" && schema["additionalProperties"] == false, "job schema")
			check(data["scope"] == "owner", "job scope")
			body, _ := data["data"].(map[string]any)
			check(body["code"] == float64(0), "native job body")
			count := func(key string) float64 {
				n, _ := body[key].(float64)
				return n
			}
			rows := func(key string) int {
				items, _ := body[key].([]any)
				return len(items)
			}
			// Invariants of the native payloads, independent of the fixture state:
			// matched equals the returned fingerprints, completed equals the
			// returned rules, and the target and counts are present.
			switch name {
			case "get_validation_result":
				batch, _ := props["batchId"].(map[string]any)
				check(len(props) == 2 && batch["type"] == "string", "validation schema")
				status, _ := body["status"].(string)
				check(status != "" && status != "NOT_FOUND", "validation status")
				if status == "SUCCESS" || status == "PARTIAL" {
					check(rows("results") == int(count("completedCount")), "validation results")
				}
				check(count("totalCount") >= count("completedCount"), "validation totals")
			case "get_fingerprint_batch_progress":
				check(len(props) == 1, "batch schema")
				url, _ := body["url"].(string)
				check(url == batchTarget && count("total") >= count("completed") && count("completed") >= count("matched"), "progress body")
			default:
				check(len(props) == 1, "batch schema")
				url, _ := body["url"].(string)
				check(url == batchTarget && rows("results") == int(count("matched")), "batch results")
				for _, item := range body["results"].([]any) {
					fingerprint, _ := item.(map[string]any)
					name, _ := fingerprint["name"].(string)
					check(name != "" && fingerprint["matchedConditions"] != nil, "fingerprint detail")
				}
			}
			res, err = tool.Call(ctx, json.RawMessage(`{"taskId":"72b0f548-5ed6-48cd-8fc8-75c7f5c2bee1"}`), nil)
			check(err == nil && res.IsError, "unowned job")
		case "search_external_assets":
			schema := tool.InputSchema()
			props, _ := schema["properties"].(map[string]any)
			platform, _ := props["platform"].(map[string]any)
			check(schema["additionalProperties"] == false && len(platform["enum"].([]any)) == 3, "search schema")
			check(data["scope"] == "owner", "search scope")
			body := data["data"].(map[string]any)
			// The lab configures no third-party account, so the native response
			// is a business code; the fixture stub returns two rows.
			total, _ := body["total"].(float64)
			list, _ := body["list"].([]any)
			check(total == float64(len(list)), "search results")
			if body["code"] == float64(0) {
				check(total > 0, "search rows")
			} else {
				message, _ := body["msg"].(string)
				check(message != "", "search message")
			}
			res, err = tool.Call(ctx, json.RawMessage(`{"platform":"shodan","query":"x"}`), nil)
			check(err == nil && res.IsError, "unsupported platform")
		case "preview_task_chunks":
			schema := tool.InputSchema()
			props, _ := schema["properties"].(map[string]any)
			check(schema["additionalProperties"] == false && props["config"] != nil && props["projectId"] == nil, "preview schema")
			check(data["scope"] == "owner", "preview scope")
			body := data["data"].(map[string]any)
			check(body["code"] == float64(0) && body["totalTargets"].(float64) > 0, "preview results")
			res, err = tool.Call(ctx, json.RawMessage(`{"target":"1.1.1.1","projectId":"x"}`), nil)
			check(err == nil && res.IsError, "foreign project")
		case "get_task_progress":
			res, err = tool.Call(ctx, test.Denied, nil)
			check(err == nil && res.IsError, "foreign task denial")
		}
		check(encoder.Encode(map[string]any{"name": name, "data": data}) == nil, "output")
	}
	var event string
	check(decoder.Decode(&event) == nil, "test signal")
	if event == "repeat" {
		check(len(tools) == 5, "personal replay scope")
		for _, tool := range tools {
			name := strings.TrimPrefix(tool.Name(), "mcp__cscanlab__")
			res, err := tool.Call(ctx, test.Calls[name], nil)
			check(err == nil && !res.IsError, "replay "+name)
			var data map[string]any
			check(json.Unmarshal([]byte(res.Flatten()), &data) == nil && data["scope"] == "owner", "replay data")
			check(encoder.Encode(map[string]any{"name": name, "data": data}) == nil, "replay output")
		}
		check(decoder.Decode(&event) == nil, "final signal")
	}
	check(event == "disabled", "revocation signal")
	for _, tool := range tools {
		name := strings.TrimPrefix(tool.Name(), "mcp__cscanlab__")
		res, err := tool.Call(ctx, test.Calls[name], nil)
		check(err == nil && res.IsError, "cached call "+name)
	}
	_, err = client.Tools(ctx)
	check(err != nil, "discovery after disable")
	check(encoder.Encode("revoked") == nil, "complete")
}
