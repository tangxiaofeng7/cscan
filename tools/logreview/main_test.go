package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, group := range []string{"evidence", "logs"} {
		if err := os.Mkdir(filepath.Join(dir, group), 0700); err != nil {
			t.Fatal("cannot create synthetic batch")
		}
	}
	return dir
}

func put(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	file := filepath.Join(dir, name)
	if os.MkdirAll(filepath.Dir(file), 0700) != nil || os.WriteFile(file, data, 0600) != nil {
		t.Fatal("cannot create synthetic sample")
	}
}

func invoke(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if code := run(args, &out); code != want {
		t.Fatalf("exit code %d, want %d", code, want)
	}
	return out.String()
}

func TestAnonymousReview(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "evidence/hidden-name.json", []byte("ok\r\npassword=FICTIONAL\r\n"))
	put(t, dir, "logs/inside/another-name.LOG", []byte("first\rsecond\rCookie: FICTIONAL\nToken=FICTIONAL"))
	for _, ext := range []string{"txt", "jsonl", "stderr", "out", "meta"} {
		put(t, dir, "logs/z."+ext, nil)
	}
	for _, other := range []string{"outside.txt", "logs/x.md", "evidence/x.csv", "other/hidden.log"} {
		put(t, dir, other, []byte("token=FICTIONAL"))
	}
	got := invoke(t, found, "-batch", dir)
	want := "file=1 group=evidence line=2\nfile=2 group=logs line=3\nfile=2 group=logs line=4\n" +
		"files=7 lines=6 matched_files=2 matched_lines=3 converted=0 errors=0\n"
	header, details, ok := strings.Cut(got, "\n")
	if !ok || !strings.HasPrefix(header, "inventory=") || len(header) != 74 || details != want {
		t.Fatal("unexpected output or disclosure of sample details")
	}
	if invoke(t, 0, "-batch", dir, "-lookup", "2", "-expect", digestFrom(t, got)) != "\"logs/inside/another-name.LOG\"\n" {
		t.Fatal("single-file lookup did not match anonymous numbering")
	}
}

func TestMixedConsoleAndInventoryGuard(t *testing.T) {
	dir := fixture(t)
	gb, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("密码：FICTIONAL\n"))
	if err != nil {
		t.Fatal("fixture encoding failed")
	}
	put(t, dir, "logs/mixed.log", append([]byte("一份混合控制台输出\r\n"), gb...))
	output := invoke(t, found, "-batch", dir)
	if !strings.Contains(output, "encoding=mixed-utf8-gb18030") || !strings.Contains(output, "group=logs line=2") ||
		!strings.Contains(output, "matched_files=1 matched_lines=1 converted=1 errors=0") || strings.Contains(output, "FICTIONAL") {
		t.Fatal("lossless mixed-console review failed")
	}
	line, _, _ := strings.Cut(output, "\n")
	digest := strings.TrimPrefix(line, "inventory=")
	args := []string{"-batch", dir, "-lookup", "1", "-expect", digest}
	if invoke(t, 0, args...) != "\"logs/mixed.log\"\n" {
		t.Fatal("lookup did not use original inventory")
	}
	put(t, dir, "evidence/a.log", nil)
	if invoke(t, incomplete, args...) != "error=inventory_changed\n" {
		t.Fatal("changed numbering must not resolve to a different path")
	}
	put(t, dir, "logs/broken.txt", []byte("正常\n\x81"))
	if got := invoke(t, incomplete, "-batch", dir); !strings.Contains(got, "error=decode") {
		t.Fatal("invalid mixed encoding must not be silently skipped")
	}
}

func TestEncodingsAndLongLines(t *testing.T) {
	dir := fixture(t)
	sample := "正常\n密码：FICTIONAL\n"
	for _, enc := range []unicode.Endianness{unicode.LittleEndian, unicode.BigEndian} {
		data, err := unicode.UTF16(enc, unicode.UseBOM).NewEncoder().Bytes([]byte(sample))
		if err != nil {
			t.Fatal("fixture encoding failed")
		}
		name := "logs/be.txt"
		if enc == unicode.LittleEndian {
			name = "logs/le.txt"
		}
		put(t, dir, name, data)
	}
	data, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal("fixture encoding failed")
	}
	put(t, dir, "logs/gb.log", data)
	put(t, dir, "evidence/bom.jsonl", []byte("\ufeff"+sample))
	put(t, dir, "logs/long.txt", []byte(strings.Repeat("a", 100000)+" token=FICTIONAL"))
	got := invoke(t, found, "-batch", dir)
	if strings.Count(got, "line=2\n") != 4 || strings.Count(got, "encoding=utf16-bom") != 2 ||
		!strings.Contains(got, "encoding=gb18030") || !strings.Contains(got, "encoding=utf8-bom") ||
		!strings.HasSuffix(got, "files=5 lines=9 matched_files=5 matched_lines=5 converted=4 errors=0\n") {
		t.Fatal("incorrect encoding, long-line or hit totals")
	}
}

func TestPrivateBlockLineNumbers(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "evidence/placeholder.txt", []byte("-----BEGIN PRIVATE KEY-----\nSyntheticBody\n-----END PRIVATE KEY-----\nretained"))
	result := invoke(t, found, "-batch", dir)
	if strings.Contains(result, "SyntheticBody") || strings.Contains(result, "line=4") ||
		!strings.Contains(result, "matched_lines=3 converted=0 errors=0") {
		t.Fatal("incorrect private block reporting")
	}
}

func TestIncompleteAndLookup(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "evidence/a.txt", []byte{0xff, 0xfe, 0x61})
	put(t, dir, "logs/b.txt", []byte{0xef, 0xbb, 0xbf, 0xff})
	put(t, dir, "logs/c.txt", []byte{0x81})
	put(t, dir, "logs/d.txt", []byte("token=FICTIONAL"))
	got := invoke(t, incomplete, "-batch", dir)
	if strings.Count(got, "error=decode") != 3 ||
		!strings.Contains(got, "matched_files=1 matched_lines=1 converted=0 errors=3") {
		t.Fatal("decoding errors must take precedence over hits")
	}
	if invoke(t, 0, "-lookup=1", "-batch", dir, "-expect", digestFrom(t, got)) != "\"evidence/a.txt\"\n" {
		t.Fatal("lookup should not decode content")
	}
	for _, args := range [][]string{
		nil, {"-batch", dir, "extra"}, {"-batch", dir, "-lookup", "0"},
		{"-batch", dir, "-lookup", "5"}, {"-batch", dir, "-lookup", "1", "-lookup", "2"},
		{"-batch", dir, "-lookup", "FICTIONAL"}, {"-batch", dir + "/../FICTIONAL"},
		{"-batch", "//FICTIONAL/share"}, {"-batch", t.TempDir()},
	} {
		if got := invoke(t, incomplete, args...); strings.Contains(got, dir) || strings.Contains(got, "FICTIONAL") {
			t.Fatal("diagnostic included an argument")
		}
	}
}

func TestCleanAndChanged(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/a.log", []byte("ok\n"))
	if !strings.Contains(invoke(t, 0, "-batch", dir), "matched_files=0 matched_lines=0") {
		t.Fatal("clean result missing")
	}
	out := &report{dst: io.Discard}
	var snap snapshot
	defer snap.close(out)
	if snap.capture(dir, out) == "" || len(snap.files) != 1 {
		t.Fatal("cannot enumerate synthetic scope")
	}
	c := snap.files[0]
	if data, ok := c.read(); !ok || string(data) != "ok\n" {
		t.Fatal("unchanged file not accepted")
	}
	replacePreservingMetadata(t, dir, "logs/a.log", "no\n")
	if _, ok := c.read(); ok {
		t.Fatal("changed bytes accepted")
	}
	put(t, dir, "logs/a.log", []byte("changed\n"))
	if _, ok := c.read(); ok {
		t.Fatal("changed size accepted")
	}
}

func TestLookupUsesWholeRelativePathOrder(t *testing.T) {
	dir := fixture(t)
	// Directory traversal order would place z/a.log before z.log.
	for _, name := range []string{"logs/z/a.log", "logs/z.log", "evidence/z.log"} {
		put(t, dir, name, nil)
	}
	fp := digestFrom(t, invoke(t, 0, "-batch", dir))
	if invoke(t, 0, "-batch", dir, "-lookup", "2", "-expect", fp) != "\"logs/z.log\"\n" {
		t.Fatal("incorrect relative path ordering")
	}
}

func TestSymlinkRejected(t *testing.T) {
	dir := fixture(t)
	other := t.TempDir()
	put(t, other, "outside.txt", []byte("token=FICTIONAL"))
	if err := os.Symlink(other, filepath.Join(dir, "logs", "link")); err != nil {
		t.Skip("test host does not allow symbolic links")
	}
	if got := invoke(t, incomplete, "-batch", dir); got != "group=logs error=inventory\n" {
		t.Fatal("link was not rejected at inventory time")
	}
	if got := invoke(t, incomplete, "-batch", dir, "-lookup", "1", "-expect", strings.Repeat("a", 64)); got != "group=logs error=inventory\n" {
		t.Fatal("lookup followed a link")
	}
	if invoke(t, incomplete, "-batch", filepath.Join(dir, "logs", "link")) != "error=batch\n" {
		t.Fatal("batch link not rejected")
	}
	if os.Mkdir(filepath.Join(other, "child"), 0700) != nil ||
		invoke(t, incomplete, "-batch", filepath.Join(dir, "logs", "link", "child")) != "error=batch\n" {
		t.Fatal("parent link not rejected")
	}
}

func TestOversizeFile(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/oversize.log", nil)
	if os.Truncate(filepath.Join(dir, "logs", "oversize.log"), maxBytes+1) != nil {
		t.Fatal("cannot prepare oversized sample")
	}
	if got := invoke(t, incomplete, "-batch", dir); !strings.Contains(got, "error=too_large") {
		t.Fatal("oversized input must not return a clean result")
	}
}

type limitedOutput int

func (left *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > int(*left) {
		return int(*left), io.ErrShortWrite
	}
	*left -= limitedOutput(len(p))
	return len(p), nil
}

func TestOutputFailure(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/empty.log", nil)
	for _, limit := range []limitedOutput{0, 75} {
		if run([]string{"-batch", dir}, &limit) != incomplete {
			t.Fatal("truncated report marked clean")
		}
	}
	put(t, dir, "logs/empty.log", []byte("password=FICTIONAL"))
	limit := limitedOutput(75)
	if run([]string{"-batch", dir}, &limit) != incomplete {
		t.Fatal("truncated report marked complete with findings")
	}
	limit = limitedOutput(2)
	fp := digestFrom(t, invoke(t, found, "-batch", dir))
	if run([]string{"-batch", dir, "-lookup", "1", "-expect", fp}, &limit) != incomplete {
		t.Fatal("truncated lookup marked complete")
	}
}

func digestFrom(t *testing.T, output string) string {
	t.Helper()
	header, _, ok := strings.Cut(output, "\n")
	if !ok || !strings.HasPrefix(header, "inventory=") || len(header) != 74 {
		t.Fatal("missing inventory fingerprint")
	}
	return strings.TrimPrefix(header, "inventory=")
}

func replacePreservingMetadata(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	info, err := os.Stat(p)
	if err != nil || info.Size() != int64(len(text)) {
		t.Fatal("same-size fixture required")
	}
	put(t, dir, name, []byte(text))
	if os.Chtimes(p, info.ModTime(), info.ModTime()) != nil {
		t.Fatal("cannot restore fixture modification time")
	}
}

func TestInventoryBindsRawBytes(t *testing.T) {
	dir := fixture(t)
	const name = "logs/private-name.log"
	put(t, dir, name, []byte("token=FICTIONAL-A\n"))
	put(t, dir, "evidence/y.txt", []byte("ok\n"))
	initial := invoke(t, found, "-batch", dir)
	fp := digestFrom(t, initial)
	replacePreservingMetadata(t, dir, name, "token=FICTIONAL-B\n")
	changed := invoke(t, found, "-batch", dir)
	if fp == digestFrom(t, changed) {
		t.Error("same-length content change did not invalidate inventory")
	}
	for _, args := range [][]string{
		{"-batch", dir, "-expect", fp},
		{"-batch", dir, "-expect", fp, "-lookup=1"}, // Even when the requested file was unchanged.
		{"-batch", dir, "-expect", fp, "-lookup=2"},
	} {
		var out bytes.Buffer
		if run(args, &out) != incomplete || out.String() != "error=inventory_changed\n" {
			t.Error("stale inventory was accepted or disclosed details")
		}
	}
	replacePreservingMetadata(t, dir, name, "token=FICTIONAL-A\n")
	if got := invoke(t, found, "-batch", dir, "-expect", fp); got != initial {
		t.Fatal("identical batch did not retain stable fingerprint and numbering")
	}
}

func TestInventoryRequiredForLookup(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/private-name.log", []byte("OK\n"))
	old := fmt.Sprintf("%x", sha256.Sum256([]byte("3\tlogs/private-name.log\n")))
	fp := digestFrom(t, invoke(t, 0, "-batch", dir))
	for _, args := range [][]string{
		{"-batch", dir, "-lookup=1"},
		{"-batch", dir, "-lookup=1", "-expect", old, "-expect", fp},
		{"-batch", dir, "-lookup=1", "-expect="},
		{"-batch", dir, "-lookup=1", "-expect", old},
	} {
		var out bytes.Buffer
		if run(args, &out) != incomplete || strings.Contains(out.String(), "private-name") {
			t.Error("missing or old fingerprint allowed lookup")
		}
	}
}

type mutatingReport struct {
	bytes.Buffer
	trigger string
	mutate  func()
}

func (w *mutatingReport) Write(p []byte) (int, error) {
	if w.mutate != nil && bytes.Contains(p, []byte(w.trigger)) {
		w.mutate()
		w.mutate = nil
	}
	return w.Buffer.Write(p)
}

func TestInventoryChangesDuringReview(t *testing.T) {
	for _, tc := range []struct{ name, trigger string }{
		{"before-read", "inventory="},
		{"after-read", "line=1"},
		{"new-file", "line=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			const name = "logs/private-name.log"
			put(t, dir, name, []byte("token=FICTIONAL-A\n"))
			out := &mutatingReport{trigger: tc.trigger, mutate: func() {
				if tc.name == "new-file" {
					put(t, dir, "evidence/hidden.txt", []byte("ok"))
				} else {
					replacePreservingMetadata(t, dir, name, "token=FICTIONAL-B\n")
				}
			}}
			if run([]string{"-batch", dir}, out) != incomplete || out.mutate != nil ||
				strings.Contains(out.String(), "errors=0") || strings.Contains(out.String(), "private-name") ||
				strings.Contains(out.String(), "hidden") || strings.Contains(out.String(), "FICTIONAL") {
				t.Fatal("changed batch marked complete or disclosed data")
			}
		})
	}
}

// Exercise the boundary between the last full content read and the final
// metadata check directly. No scheduling, file-system delays or sleeps.
func TestInventoryFinalMetadata(t *testing.T) {
	for _, change := range []string{"added", "removed", "renamed", "replaced", "resized", "retimed"} {
		t.Run(change, func(t *testing.T) {
			dir := fixture(t)
			const name = "logs/private-name.log"
			put(t, dir, name, []byte("ok\n"))
			put(t, dir, "evidence/stable.txt", nil)
			file := filepath.Join(dir, name)
			var saved snapshot
			var messages bytes.Buffer
			out := &report{dst: &messages}
			defer saved.close(out)
			if saved.capture(dir, out) == "" || !saved.verifyMetadata(dir, out) || out.failed {
				t.Fatal("unchanged batch rejected")
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal("cannot stat sample")
			}
			switch change {
			case "added":
				put(t, dir, "logs/hidden.log", nil)
			case "removed":
				err = os.Remove(file)
			case "renamed":
				err = os.Rename(file, file+".log")
			case "replaced":
				// Keep the old file alive, so even a filesystem that recycles
				// IDs cannot give the new file the same identity.
				if os.Rename(file, file+".bak") != nil {
					t.Fatal("cannot move sample")
				}
				put(t, dir, name, []byte("no\n"))
				err = os.Chtimes(file, info.ModTime(), info.ModTime())
			case "resized":
				put(t, dir, name, []byte("longer\n"))
				err = os.Chtimes(file, info.ModTime(), info.ModTime())
			case "retimed":
				earlier := info.ModTime().Add(-time.Hour)
				err = os.Chtimes(file, earlier, earlier)
			}
			if err != nil {
				t.Fatal("cannot change sample")
			}
			if saved.verifyMetadata(dir, out) || messages.String() != "error=inventory_changed\n" {
				t.Fatal("late change accepted or private details disclosed")
			}
		})
	}
}

func TestAdjacentPrivateBlockLineNumbers(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/first.log", []byte("-----BEGIN PRIVATE KEY-----\r\nSyntheticA\n"+
		"-----END PRIVATE KEY----------BEGIN RSA PRIVATE KEY-----\nSyntheticB\n"+
		"-----END RSA PRIVATE KEY-----\nstatus\n"))
	put(t, dir, "logs/second.log", []byte("other\n"))
	result := invoke(t, found, "-batch", dir)
	_, lines, ok := strings.Cut(result, "\n")
	const want = "file=1 group=logs line=1\nfile=1 group=logs line=2\n" +
		"file=1 group=logs line=3\nfile=1 group=logs line=4\nfile=1 group=logs line=5\n" +
		"files=2 lines=7 matched_files=1 matched_lines=5 converted=0 errors=0\n"
	if !ok || lines != want {
		t.Fatal("incorrect anonymous counts for adjacent private blocks")
	}
}

func TestNoPrivateMarkerAcrossPhysicalLines(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/one.log", []byte("-----BEGIN PRI\nVATE KEY-----\nstatus\n"))
	put(t, dir, "logs/two.log", []byte("-----BEGIN PRI"))
	put(t, dir, "logs/three.log", []byte("VATE KEY-----\nstatus\n"))
	invoke(t, 0, "-batch", dir)
}

func TestMultilineJSONReview(t *testing.T) {
	cases := []struct {
		name, body string
		lines      []int
	}{
		{"pair", "{\r\n  \"name\": \"Authorization\",\r\n  \"value\": \"SyntheticField\"\r\n}", []int{3}},
		{"reversed", "{\n  \"value\": \"SyntheticField\",\n  \"key\": \"Api-Key\"\n}", []int{2}},
		{"escaped", "{\n  \"name\": \"Access\\u0054oken\",\n  \"VALUES\": [\n \"SyntheticA\",\n\n \"SyntheticB\"\n]\n}", []int{4, 6}},
		{"webhook", "{\n  \"type\": \"webhook\",\n  \"url\": \"https://example.invalid/demo\"\n}", []int{3}},
		{"field-type", "{\n \"name\":\"vendorPin\",\n \"type\":\"password\",\n \"value\":\"SyntheticValue\"\n}", []int{4}},
		{"field-reverse", "{\n \"DEFAULT_VALUE\":\"SyntheticValue\",\n \"type\":\" Password \"\n}", []int{2}},
		{"custom-secret", "{\n \"config\": {\n  \"vendorPin\":\"SyntheticValue\"\n },\n \"configuredSecrets\":[\"vendorPin\"]\n}", []int{3}},
		{"custom-string", "{\n \"configured_secrets\":[\"vendorPin\"],\n \"configData\":\"SyntheticValue\"\n}", []int{3}},
		{"custom-empty", "{\n \"configuredSecrets\":[],\n \"config\":\"public\"\n}", nil},
		{"custom-nested", "{\n \"child\":{\"configuredSecrets\":[\"vendorPin\"]},\n \"config\":\"public\"\n}", nil},
		{"credential-hash", "{\n \"passwordHash\":\"SyntheticValue\",\n \"tokenHashCount\":1\n}", []int{2}},
		{"typed-siblings", "[\n {\"type\":\"password\"},\n {\"value\":\"public\"}\n]", nil},
		{"logx", `{"level":"info","content":"-----BEGIN PRIVATE KEY-----"}
{"level":"info","content":"SyntheticBody=="}
{"level":"info","content":"-----END PRIVATE KEY-----"}
{"level":"info","content":"status"}`, []int{1, 2, 3}},
		{"archive-streams", `2026-01-02T03:04:05Z [stdout] -----BEGIN PRIVATE KEY-----
2026-01-02T03:04:06Z [stderr] status
2026-01-02T03:04:07.123456789Z [stdout] SyntheticBody==
[stderr] -----BEGIN EC PRIVATE KEY-----
public
[stdout] -----END PRIVATE KEY-----
[stderr] SyntheticOther==
[stdout] status
[stderr] -----END EC PRIVATE KEY-----
[stderr] status`, []int{1, 3, 4, 6, 7, 9}},
		{"archive-content-tail", "[stderr] {\"content\":\"-----BEGIN PRIVATE KEY-----\"}\r\n[stdout] {\"content\":\"normal\"}\r\n2026-01-02T03:04:07+08:00 [stderr] {\"content\":\"SyntheticBody==\"}", []int{1, 3}},
		{"archive-raw-context", `-----BEGIN PRIVATE KEY-----
[stdout] audit event
SyntheticBody==
-----END PRIVATE KEY-----
status`, []int{1, 3, 4}},
		{"archive-invalid-time", `[stdout] -----BEGIN PRIVATE KEY-----
not-a-time [stdout] status
[stdout] SyntheticBody==
[stdout] -----END PRIVATE KEY-----`, []int{1, 3, 4}},
		{"archive-split-label", `[stderr] -----BEGIN PRI
[stderr] VATE KEY-----
[stderr] public`, nil},
		{"cloud-pair", "{\n \"value\":\"SyntheticValue\",\n \"name\":\"secretAccessKey\"\n}", []int{2}},
		{"cloud-env", "status=ok\nAWS_SECRET_ACCESS_KEY=SyntheticValue", []int{2}},
		{"cloud-signed", `{
 "headers":{"X-Custom":"SyntheticBody"},
 "url":"https://fixture.invalid/path?X-Goog-Signature=SyntheticValue"
}`, []int{2, 3}},
		{"cloud-public", `{"signature":"public","secretAccessKeyCount":1,"X-Amz-Algorithm":"public"}`, nil},
		{"semicolon", "kind=webhook;status=ok;url=SyntheticValue\nheaders=public;provider=mail\nheaders=SyntheticValue;channel=webhook", []int{1, 3}},
		{"webhook-fmt", "map[Headers:map[X-Custom:SyntheticValue] Type:Webhook]\nstatus=ok", []int{1}},
		{"webhook-key", `{
 "webhookUrl":"https://example.invalid",
 "headers": {
   "X-Custom":"SyntheticBody"
 },
 "status":"ok"
}`, []int{2, 4}},
		{"webhook-reversed", `{
 "HEADERS":{"X-Private":"SyntheticBody"},
 "webhook_url":"https://example.invalid"
}`, []int{2, 3}},
		{"webhook-empty", `{
 "webhookConfig": {},
 "headers":{"X-Private":"SyntheticBody"}
}`, []int{2, 3}},
		{"bot-url", `{
 "headers": {
   "X-Custom":"SyntheticBody"
 },
 "url":"https://hooks.slack.com/services/fictional"
}`, []int{3, 5}},
		{"bot-sibling-order", `{
 "URL":"https://api.telegram.org/botFICTIONAL/fixture",
 "Headers":{"X-Custom":"SyntheticBody"}
}`, []int{2, 3}},
		{"webhook-separate-scope", `{
 "child":{"webhookUrl":"https://example.invalid"},
 "headers":{"mode":"local"},
 "url":"https://example.invalid/status"
}`, []int{2}},
		{"bot-separate-elements", `[
 {"url":"https://hooks.slack.com/services/fictional"},
 {"headers":{"mode":"local"}},
 {"url":"https://example.invalid/status"}
]`, []int{2}},
		{"ordinary-url", `{
 "url":"https://example.invalid/status",
 "headers":{"mode":"local"}
}`, nil},
		{"nested-headers", "{\n  \"type\": \"webhook\",\n  \"headers\": {\n    \"X-Custom\": \"SyntheticField\"\n  }\n}", []int{4}},
		{"colon", "{\n  \"password\"\n  : \"SyntheticField\"\n}", []int{3}},
		{"value-line", "{\n  \"password\":\n  \"SyntheticField\"\n}", []int{2, 3}},
		{"duplicate-hit", "{\n  \"password\": \"SyntheticField\"\n}", []int{2}},
		{"encoded-jsonl", "{\"msg\":\"-----BEGIN%2520PRIVATE%2520KEY-----\"}\n" +
			"{\"msg\":\"SyntheticBody==\"}\n{\"msg\":\"-----END PRIVATE KEY-----\"}\n" +
			"{\"msg\":\"ordinary event\"}\n", []int{1, 2, 3}},
		{"timestamps", "2026/01/01 10:20:30 [INFO] -----BEGIN PRIVATE KEY-----\n2026/01/01 10:20:31 [INFO] SyntheticBody==\n2026/01/01 10:20:32 [INFO] -----END PRIVATE KEY-----\n2026/01/01 10:20:33 [INFO] ordinary event", []int{1, 2, 3}},
		{"ordinary", "{\n \"name\": \"mode\",\n \"value\": \"public\"\n}", nil},
		{"separate-objects", "{\"name\":\"Authorization\"}\n{\"value\":\"public\"}", nil},
		{"separate-elements", "[\n{\"name\":\"Authorization\"},\n{\"value\":\"public\"}\n]", nil},
		{"nested-scope", "{\n \"child\":{\"name\":\"Authorization\"},\n \"value\":\"public\"\n}", nil},
		{"field-count", "{\n \"name\":\"token_count\",\n \"value\":9\n}", nil},
		{"malformed", "{\n  \"name\":\"token\",\n  \"value\":\"public\",\n}", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			put(t, dir, "logs/synthetic.json", []byte(tc.body))
			want := 0
			if len(tc.lines) > 0 {
				want = found
			}
			got := invoke(t, want, "-batch", dir)
			if strings.Contains(got, "Synthetic") || strings.Contains(got, "synthetic.json") ||
				strings.Count(got, " group=logs line=") != len(tc.lines) {
				t.Fatal("unexpected lines or disclosure")
			}
			for _, line := range tc.lines {
				if !strings.Contains(got, fmt.Sprintf("file=1 group=logs line=%d\n", line)) {
					t.Errorf("missing physical line %d", line)
				}
			}
		})
	}
}

func TestStructuredReviewLimits(t *testing.T) {
	for _, body := range []string{
		strings.Repeat("[", maxJSONDepth+1) + "\n0" + strings.Repeat("]", maxJSONDepth+1),
		"{\n" + strings.Repeat(" ", maxMultilineJSON) + "\n\"token\":\"SyntheticField\"\n}",
	} {
		dir := fixture(t)
		put(t, dir, "logs/synthetic.json", []byte(body))
		got := invoke(t, incomplete, "-batch", dir)
		if !strings.Contains(got, "file=1 group=logs error=json_limit") ||
			!strings.Contains(got, "errors=1") || strings.Contains(got, "Synthetic") {
			t.Fatal("structured limit omitted or disclosed the record")
		}
	}
}

func TestInventorySameContent(t *testing.T) {
	for _, change := range []string{"replaced", "retimed"} {
		t.Run(change, func(t *testing.T) {
			dir := fixture(t)
			const name, data = "logs/private-name.log", "token=FICTIONAL\n"
			put(t, dir, name, []byte(data))
			file := filepath.Join(dir, name)
			out := &mutatingReport{trigger: "line=1", mutate: func() {
				info, err := os.Stat(file)
				if err != nil {
					t.Fatal("cannot stat sample")
				}
				stamp := info.ModTime()
				if change == "replaced" {
					if os.Rename(file, file+".bak") != nil {
						t.Fatal("cannot move sample")
					}
					put(t, dir, name, []byte(data))
				} else {
					stamp = stamp.Add(-time.Hour)
				}
				if os.Chtimes(file, stamp, stamp) != nil {
					t.Fatal("cannot set sample timestamp")
				}
			}}
			if run([]string{"-batch", dir}, out) != incomplete || out.mutate != nil ||
				!strings.HasSuffix(out.String(), "error=inventory_changed\n") ||
				strings.Contains(out.String(), "errors=0") || strings.Contains(out.String(), "private-name") ||
				strings.Contains(out.String(), "FICTIONAL") {
				t.Fatal("same-byte change accepted or private details disclosed")
			}
		})
	}
}

func TestInventoryScopeIdentity(t *testing.T) {
	dir := fixture(t)
	put(t, dir, "logs/sample.log", []byte("ok\n"))
	var saved snapshot
	var messages bytes.Buffer
	out := &report{dst: &messages}
	digest := saved.capture(dir, out)
	saved.close(out)
	if digest == "" || out.failed {
		t.Fatal("cannot record sample")
	}
	empty := filepath.Join(dir, "evidence")
	if os.Rename(empty, empty+".bak") != nil || os.Mkdir(empty, 0700) != nil {
		t.Fatal("cannot replace empty group")
	}
	if saved.verifyMetadata(dir, out) || messages.String() != "error=inventory_changed\n" {
		t.Fatal("group replacement accepted or private details disclosed")
	}
	// A different run can still use the same byte inventory.
	invoke(t, 0, "-batch", dir, "-expect", digest, "-lookup", "1")
}

func TestReviewFormsAndDocumentStreams(t *testing.T) {
	const pair = "{\n  \"name\": \"Authorization\",\n  \"value\": \"SyntheticValue\"\n}"
	const event = "{\"event\":\"ok\"}"
	for _, tc := range []struct {
		name, text string
		want       []int
	}{
		{"two-documents", pair + "\n" + pair, []int{3, 7}},
		{"complete-before-ordinary", pair + "\nfinished", []int{3}},
		{"complete-before-truncated", pair + "\n{\n\"value\":", []int{3}},
		{"complete-before-malformed", pair + "\n{\n\"name\":\"token\",\n\"value\":\"public\",\n}", []int{3}},
		{"complete-before-junk", pair + "\n" + pair + " trailing junk", []int{3}},
		{"ordinary-between", pair + "\nfinished\n" + pair, []int{3, 8}},
		{"ordinary-before", "status=ok\n" + pair, []int{4}},
		{"level-before", "[INFO] ready\n" + pair, []int{4}},
		{"channel-between", pair + "\n[stdout] complete\n" + pair, []int{3, 8}},
		{"bad-record-between", pair + "\n{\n\"value\":false,\n}\n" + pair, []int{3, 10}},
		{"bad-line-between", pair + "\n{broken}\n" + pair, []int{3, 8}},
		{"junk-between", pair + " junk\n" + pair, []int{7}},
		{"restart-at-error-line", "{\n\"label\":false\n" + pair, []int{5}},
		{"broken-not-joined", "{\n\"key\":\"token\",\n}\n{\n\"value\":\"public\"\n}", nil},
		{"middle", event + "\n" + pair + "\n" + event, []int{4}},
		{"first", pair + "\n" + event, []int{3}},
		{"empty-lines", "\r\n \r\n" + event + "\r\n\r\n" + pair + "\r\n", []int{7}},
		{"multiline-array", "[\n" + pair + "\n]\n" + pair, []int{4, 9}},
		{"braces-in-string", "{\"event\":\"{\\\"}\"}\n" + pair, []int{4}},
		{"reversed", event + "\n{\n\"value\":\"SyntheticValue\",\n\"key\":\"token\"\n}", []int{3}},
		{"independent", "{\n\"name\":\"Authorization\"\n}\n{\n\"value\":\"public\"\n}", nil},
		{"malformed", "{\n\"name\":\"token\",\n\"value\":\"public\",\n}", nil},
		{"plain", "ordinary log\n" + event + "\nstatus=ok", nil},
		{"query", "https://fixture.invalid/?name=ApiKey&value=SyntheticValue", []int{1}},
		{"encoded-query", "https://fixture.invalid/?name%3DApiKey%26value%3DSyntheticValue", []int{1}},
		{"form-values", "type=password&value=SyntheticValue\nheaders=SyntheticValue&channel=webhook\nkind=webhook&url=https://fixture.invalid/SyntheticValue\n", []int{1, 2, 3}},
		{"bearer", "status=ok\nreason=Bearer+SyntheticValue", []int{2}},
		{"public", "key=token&minValue=3\nprototype=webhook&url=public", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			put(t, dir, "logs/synthetic.log", []byte(tc.text))
			code := 0
			if len(tc.want) > 0 {
				code = found
			}
			got := invoke(t, code, "-batch", dir)
			if strings.Contains(got, "Synthetic") || strings.Contains(got, "synthetic.log") || strings.Count(got, " group=logs line=") != len(tc.want) {
				t.Fatal("unexpected lines or disclosure")
			}
			for _, line := range tc.want {
				if !strings.Contains(got, fmt.Sprintf("file=1 group=logs line=%d\n", line)) {
					t.Errorf("missing physical line %d", line)
				}
			}
		})
	}
}

func TestMultilineLimitsPerDocument(t *testing.T) {
	const pair = "{\n\"name\":\"token\",\n\"value\":\"SyntheticValue\"\n}"
	line := "{\"note\":\"" + strings.Repeat("x", 1<<16) + "\"}\n"
	const count = maxMultilineJSON/(1<<16) + 1
	large := strings.Repeat(line, count)
	if _, complete := multilineHits(large); !complete {
		t.Fatal("independent JSONL records counted against a single limit")
	}
	if hits, complete := multilineHits(large + pair); !complete || len(hits) <= count+3 || hits[count+3] != matchedLine {
		t.Error("large stream hid a small multiline record")
	}
	if _, complete := multilineHits(line + "{\n" + strings.Repeat(" ", maxMultilineJSON) + "}"); complete {
		t.Error("oversized multiline record was not reported")
	}
	if _, complete := multilineHits(line + strings.Repeat("[", maxJSONDepth+1) + "\n0" + strings.Repeat("]", maxJSONDepth+1)); complete {
		t.Error("excessive depth was not reported")
	}
}
