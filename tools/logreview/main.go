// Command logreview reviews one local acceptance batch without writing a report.
// Use -lookup only on the custodian's machine, with the same unchanged batch.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cscan/internal/logprivacy"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

const (
	found            = 1
	incomplete       = 2
	maxBytes         = 128 << 20 // Report oversized files instead of checking a prefix.
	maxMultilineJSON = 8 << 20
	maxJSONDepth     = 64
)

type candidate struct {
	group, name string
	root        *os.Root
	info        fs.FileInfo
	digest      [sha256.Size]byte
}

func (c candidate) relative() string { return c.group + "/" + c.name }

// A snapshot holds the open scopes only while the review needs them.
type snapshot struct {
	scopes []fs.FileInfo
	roots  []*os.Root
	files  []candidate
}

func (s *snapshot) close(out *report) {
	for _, root := range s.roots {
		out.closeRoot(root)
	}
}

func (s *snapshot) enumerate(dir string, out *report) bool {
	batch, err := openBatch(dir)
	if err != nil {
		out.printf("error=batch\n")
		return false
	}
	defer out.closeRoot(batch)
	info, err := batch.Stat(".")
	if err != nil {
		out.printf("error=batch\n")
		return false
	}
	s.scopes = append(s.scopes, info)
	for _, group := range []string{"evidence", "logs"} {
		info, err := batch.Lstat(group)
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			out.printf("group=%s error=scope\n", group)
			return false
		}
		root, err := batch.OpenRoot(group)
		if err != nil {
			out.printf("group=%s error=scope\n", group)
			return false
		}
		s.roots = append(s.roots, root)
		opened, err := root.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			out.printf("group=%s error=scope\n", group)
			return false
		}
		s.scopes = append(s.scopes, opened)
		if collect(root, group, &s.files) != nil {
			out.printf("group=%s error=inventory\n", group)
			return false
		}
	}
	if len(s.files) == 0 {
		out.printf("error=inventory\n")
		return false
	}
	slices.SortFunc(s.files, func(a, b candidate) int { return strings.Compare(a.relative(), b.relative()) })
	return true
}

// Fingerprint the sorted paths and raw bytes before decoding. Only a single
// batch digest is printed. Versioning rejects the old size-only inventories.
func (s *snapshot) capture(dir string, out *report) string {
	if !s.enumerate(dir, out) {
		return ""
	}
	h := sha256.New()
	_, _ = io.WriteString(h, "logreview:2\n")
	for i := range s.files {
		c := &s.files[i]
		if c.info.Size() > maxBytes {
			out.printf("file=%d group=%s error=too_large\n", i+1, c.group)
			return ""
		}
		hash := sha256.New()
		if !c.copyTo(hash) {
			out.printf("file=%d group=%s error=read\n", i+1, c.group)
			return ""
		}
		copy(c.digest[:], hash.Sum(nil))
		// Frame paths by their byte lengths, including paths with tabs or newlines.
		name := c.relative()
		_, _ = fmt.Fprintf(h, "%d:%s", len(name), name)
		_, _ = h.Write(c.digest[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// File identity and modification time must remain stable within one run.
// They are deliberately excluded from the portable inventory digest.
func (s *snapshot) sameInventory(other *snapshot) bool {
	return slices.EqualFunc(s.scopes, other.scopes, os.SameFile) &&
		slices.EqualFunc(s.files, other.files, func(a, b candidate) bool {
			return a.relative() == b.relative() && a.matches(b.info, nil)
		})
}

// After the last full read, catch files added during hashing and changes to
// already-read entries. This narrows the window but cannot freeze a live tree.
func (s *snapshot) verifyMetadata(dir string, out *report) bool {
	var final snapshot
	defer final.close(out)
	if !final.enumerate(dir, out) {
		return false
	}
	if !s.sameInventory(&final) {
		out.printf("error=inventory_changed\n")
		return false
	}
	return true
}

// Reopen the directories to catch additions and replacements, including files
// that changed after their own findings were already emitted.
func (s *snapshot) unchanged(dir, digest string, out *report) bool {
	var current snapshot
	defer current.close(out)
	next := current.capture(dir, out)
	if next == "" {
		return false
	}
	if next != digest || !s.sameInventory(&current) {
		out.printf("error=inventory_changed\n")
		return false
	}
	return current.verifyMetadata(dir, out)
}

// Reject links in the batch path too. OpenRoot alone follows a link at its root.
func openBatch(dir string) (*os.Root, error) {
	if dir == "" || strings.HasPrefix(strings.ReplaceAll(dir, "\\", "/"), "//") ||
		slices.Contains(strings.Split(filepath.ToSlash(dir), "/"), "..") {
		return nil, fs.ErrInvalid
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var parents []string
	for p := abs; ; p = filepath.Dir(p) {
		parents = append(parents, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	// Inspect ancestors first, before touching any path beneath a possible link.
	for _, p := range slices.Backward(parents) {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return nil, fs.ErrInvalid
		}
	}
	return os.OpenRoot(abs)
}

func collect(root *os.Root, group string, files *[]candidate) error {
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink != 0 {
			return fs.ErrInvalid
		}
		if entry.IsDir() {
			return nil
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".log", ".txt", ".json", ".jsonl", ".meta", ".out", ".stderr":
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				return fs.ErrInvalid
			}
			*files = append(*files, candidate{group: group, name: name, root: root, info: info})
		}
		return nil
	})
}

func (c candidate) matches(info fs.FileInfo, err error) bool {
	return err == nil && info.Mode().IsRegular() && os.SameFile(info, c.info) &&
		info.Size() == c.info.Size() && info.ModTime().Equal(c.info.ModTime())
}

func (c candidate) copyTo(dst io.Writer) (ok bool) {
	name := filepath.FromSlash(c.name)
	if c.info.Size() > maxBytes || !c.matches(c.root.Lstat(name)) {
		return false
	}
	f, err := c.root.Open(name)
	if err != nil {
		return false
	}
	defer func() {
		if f.Close() != nil {
			ok = false
		}
	}()
	if !c.matches(f.Stat()) {
		return false
	}
	n, err := io.Copy(dst, io.LimitReader(f, c.info.Size()+1))
	return err == nil && n == c.info.Size() && c.matches(f.Stat()) && c.matches(c.root.Lstat(name))
}

func (c candidate) read() ([]byte, bool) {
	var data bytes.Buffer
	if !c.copyTo(&data) || sha256.Sum256(data.Bytes()) != c.digest {
		return nil, false
	}
	return data.Bytes(), true
}

// Console captures can contain independent UTF-8 and GB18030 lines. Never
// guess halfway through a line or accept a lossy decoder replacement.
func decodeConsole(data []byte) (string, string, bool) {
	var out strings.Builder
	encoding := "gb18030"
	for len(data) > 0 {
		end := bytes.IndexAny(data, "\n\r")
		if end < 0 {
			end = len(data)
		} else {
			end++
		}
		line := data[:end]
		data = data[end:]
		if utf8.Valid(line) {
			if !isASCII(line) {
				encoding = "mixed-utf8-gb18030"
			}
		} else {
			decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(line)
			if err != nil || bytes.Contains(decoded, []byte("\ufffd")) {
				return "", encoding, false
			}
			back, err := simplifiedchinese.GB18030.NewEncoder().Bytes(decoded)
			if err != nil || !bytes.Equal(line, back) {
				return "", encoding, false
			}
			line = decoded
		}
		out.Write(line)
	}
	return out.String(), encoding, true
}

func isASCII(line []byte) bool {
	for _, ch := range line {
		if ch >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func decode(data []byte) (string, string, bool) {
	var err error
	encoding := "utf8"
	switch {
	case bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}):
		encoding, data = "utf8-bom", data[3:]
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		encoding = "utf16-bom"
		data, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
	case !utf8.Valid(data):
		if bytes.IndexByte(data, 0) >= 0 {
			return "", "unknown", false
		}
		return decodeConsole(data)
	}
	// x/text can replace malformed sequences without returning an error.
	if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 ||
		(encoding != "utf8" && bytes.Contains(data, []byte("\ufffd"))) {
		return "", encoding, false
	}
	return string(data), encoding, true
}

type totals struct {
	files, lines, matchedFiles, matchedLines, converted, errors int
}

// A partial report must never be mistaken for a complete review or lookup.
type report struct {
	dst    io.Writer
	failed bool
}

func (r *report) printf(format string, args ...any) {
	if r.failed {
		return
	}
	line := fmt.Appendf(nil, format, args...)
	n, err := r.dst.Write(line)
	r.failed = err != nil || n != len(line)
}

func (r *report) closeRoot(root *os.Root) {
	if root.Close() != nil {
		r.failed = true
	}
}

// Inspect a complete multiline JSON document in addition to the ordinary
// per-line rules. Keep sibling labels and values within the same object.
// Suppress duplicate hits without retaining field names or values in a report.
type jsonLine byte

const (
	emptyLine jsonLine = iota
	scalarLine
	matchedLine
)

type jsonReview struct {
	input        string
	decoder      *json.Decoder
	offset, line int
	lines        []jsonLine
}

type lineSpan struct{ first, last int }

func (r *jsonReview) token() (json.Token, error) {
	token, err := r.decoder.Token()
	end := int(r.decoder.InputOffset())
	r.line += strings.Count(r.input[r.offset:end], "\n")
	r.offset = end
	return token, err
}

func (r *jsonReview) mark(span lineSpan) {
	for i := span.first; i > 0 && i <= span.last; i++ {
		if r.lines[i] == scalarLine {
			r.lines[i] = matchedLine
		}
	}
}

// Return the span occupied by scalar values, excluding outer braces.
func (r *jsonReview) value(depth int) (lineSpan, string, bool) {
	if depth > maxJSONDepth {
		return lineSpan{}, "", false
	}
	token, err := r.token()
	if err != nil {
		return lineSpan{}, "", false
	}
	start, container := token.(json.Delim)
	if !container {
		if r.lines[r.line] == emptyLine {
			r.lines[r.line] = scalarLine
		}
		text, _ := token.(string)
		return lineSpan{r.line, r.line}, text, true
	}
	var span lineSpan
	var credentials logprivacy.CredentialAttributes
	var webhook bool
	var values, configs, destinations []lineSpan
	for r.decoder.More() {
		var key string
		if start == '{' {
			member, err := r.token()
			if err != nil {
				return lineSpan{}, "", false
			}
			key, _ = member.(string)
		}
		startValue := r.offset
		child, label, ok := r.value(depth + 1)
		if !ok {
			return lineSpan{}, "", false
		}
		// Match the writer's protection for sibling URLs and arbitrary
		// header names, regardless of order or an empty webhook object.
		if start == '{' && logprivacy.WebhookField(key) {
			webhook = true
		}
		if child.first == 0 {
			continue
		}
		if span.first == 0 {
			span.first = child.first
		}
		span.last = child.last
		if start != '{' {
			continue
		}
		if logprivacy.SensitiveField(key) {
			r.mark(child)
		}
		// Empty containers already have no scalar span. Null is not a declaration.
		raw := strings.TrimLeft(r.input[startValue:r.offset], ": \t\r\n")
		credentials.Observe(key, label, raw != "null")
		if logprivacy.ValueField(key) {
			values = append(values, child)
		}
		if logprivacy.ConfigField(key) {
			configs = append(configs, child)
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "key", "name", "type", "kind", "channel", "provider":
			webhook = webhook || logprivacy.WebhookField(label)
		case "url":
			webhook = webhook || logprivacy.IsSensitive(label)
			fallthrough
		case "headers":
			destinations = append(destinations, child)
		}
	}
	if _, err = r.token(); err != nil {
		return lineSpan{}, "", false
	}
	if credentials.HideConfig {
		for _, config := range configs {
			r.mark(config)
		}
	}
	if credentials.HideValues {
		for _, value := range values {
			r.mark(value)
		}
	}
	if webhook {
		for _, destination := range destinations {
			r.mark(destination)
		}
	}
	return span, "", true
}

func multilineHits(text string) ([]jsonLine, bool) {
	if !strings.Contains(text, "\n") || !strings.ContainsAny(text, "{[") {
		return nil, true
	}

	// A log may contain several pretty-printed JSON records. Keep the line
	// numbers global but never carry credentials across record boundaries.
	var hits []jsonLine
	rest, line := text, 1
	for {
		body := strings.TrimLeft(rest, " \t\r\n")
		line += strings.Count(rest[:len(rest)-len(body)], "\n")
		if body == "" {
			return hits, true
		}
		// Complete single lines already have ordinary checks. A long JSONL
		// stream must not consume the limit for one multiline record.
		head, _, _ := strings.Cut(body, "\n")
		if (body[0] != '{' && body[0] != '[') || json.Valid([]byte(head)) {
			rest = body[len(head):]
			continue
		}
		// Limit decoder read-ahead, including for a truncated document.
		var doc json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(body[:min(len(body), maxMultilineJSON+1)]))
		if err := decoder.Decode(&doc); err != nil {
			if err == io.ErrUnexpectedEOF && len(body) > maxMultilineJSON {
				return hits, false
			}
			// Skip a malformed prefix (including ordinary [INFO] lines).
			// A new record can begin on the line that broke the previous
			// one. Always consume at least one line, without rescanning
			// the entire prefix or carrying over credential state.
			if syntax, ok := err.(*json.SyntaxError); ok && syntax.Offset > 0 {
				skip := strings.LastIndexByte(body[:syntax.Offset-1], '\n') + 1
				if skip == 0 {
					skip = len(head)
				}
				line += strings.Count(body[:skip], "\n")
				rest = body[skip:]
				continue
			}
			return hits, true
		}
		if len(doc) > maxMultilineJSON {
			return hits, false
		}
		rest = strings.TrimLeft(body[len(doc):], " \t\r")
		if rest != "" && rest[0] != '\n' {
			// Trailing junk invalidates just this record.
			line += strings.Count(body[:len(doc)], "\n")
			tail, _, _ := strings.Cut(rest, "\n")
			rest = rest[len(tail):]
			continue
		}
		if hits == nil {
			hits = make([]jsonLine, strings.Count(text, "\n")+2)
		}
		r := jsonReview{
			input: body[:len(doc)], decoder: json.NewDecoder(bytes.NewReader(doc)),
			line: line, lines: hits,
		}
		r.decoder.UseNumber()
		if _, _, ok := r.value(0); !ok {
			clear(hits[line:])
			return hits, false
		}
		line = r.line
	}
}

// Match archiveBody's optional RFC3339Nano stamp and channel labels. Keep
// the original newline: adjacent physical records cannot form a split marker.
func reviewStream(line string) (int, string) {
	body := line
	if i := strings.IndexByte(line, ' '); i > 0 && i <= 40 && strings.HasPrefix(line[i+1:], "[") {
		if _, err := time.Parse(time.RFC3339Nano, line[:i]); err == nil {
			body = line[i+1:]
		}
	}
	if rest, ok := strings.CutPrefix(body, "[stdout] "); ok {
		return 1, rest
	}
	if rest, ok := strings.CutPrefix(body, "[stderr] "); ok {
		return 2, rest
	}
	return 0, line
}

func (t *totals) check(out *report, id int, c candidate) {
	t.files++
	data, ok := c.read()
	if !ok {
		t.errors++
		out.printf("file=%d group=%s error=read\n", id, c.group)
		return
	}
	text, enc, ok := decode(data)
	if !ok {
		t.errors++
		out.printf("file=%d group=%s encoding=%s error=decode\n", id, c.group, enc)
		return
	}
	if enc != "utf8" {
		t.converted++
		out.printf("file=%d group=%s encoding=%s\n", id, c.group, enc)
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	n, hits := 0, 0
	extra, complete := multilineHits(text)
	if !complete {
		t.errors++
		out.printf("file=%d group=%s error=json_limit\n", id, c.group)
	}
	var blocks [3]logprivacy.PrivateBlock // raw, stdout, stderr
	for line := range strings.Lines(text) {
		n++
		// A physical newline ends a record, not a fragment of a marker.
		stream, body := reviewStream(line)
		if blocks[stream].Contains(body) || (extra != nil && extra[n] == matchedLine) || logprivacy.IsSensitive(strings.TrimSuffix(line, "\n")) {
			hits++
			out.printf("file=%d group=%s line=%d\n", id, c.group, n)
		}
	}
	t.lines += n
	if hits > 0 {
		t.matchedFiles++
		t.matchedLines += hits
	}
}

func run(args []string, dst io.Writer) (code int) {
	out := &report{dst: dst}
	defer func() {
		if out.failed {
			code = incomplete
		}
	}()

	flags := flag.NewFlagSet("logreview", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Never echo a path, input argument or OS error.
	var dir, expect string
	flags.Func("expect", "expected inventory fingerprint before lookup or review", func(value string) error {
		if expect != "" || value == "" {
			return fs.ErrInvalid
		}
		expect = value
		return nil
	})
	id := 0
	flags.Func("batch", "local acceptance batch", func(value string) error {
		if dir != "" || value == "" {
			return fs.ErrInvalid
		}
		dir = value
		return nil
	})
	flags.Func("lookup", "one local file number", func(value string) error {
		n, err := strconv.Atoi(value)
		if id != 0 || err != nil || n < 1 {
			return fs.ErrInvalid
		}
		id = n
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 || dir == "" {
		out.printf("usage: logreview -batch DIR [-expect INVENTORY [-lookup NUMBER]]\n")
		return incomplete
	}
	if id > 0 && expect == "" {
		out.printf("error=inventory_required\n")
		return incomplete
	}
	var initial snapshot
	defer initial.close(out)
	digest := initial.capture(dir, out)
	if digest == "" || out.failed {
		return incomplete
	}
	if id > len(initial.files) {
		out.printf("error=inventory\n")
		return incomplete
	}
	if expect != "" && expect != digest {
		out.printf("error=inventory_changed\n")
		return incomplete
	}
	if id > 0 {
		if !initial.unchanged(dir, digest, out) || out.failed {
			return incomplete
		}
		out.printf("%q\n", initial.files[id-1].relative())
		return 0
	}
	out.printf("inventory=%s\n", digest)
	var t totals
	for i, file := range initial.files {
		t.check(out, i+1, file)
		if out.failed {
			return incomplete
		}
	}
	if !initial.unchanged(dir, digest, out) || out.failed {
		return incomplete
	}
	out.printf("files=%d lines=%d matched_files=%d matched_lines=%d converted=%d errors=%d\n",
		t.files, t.lines, t.matchedFiles, t.matchedLines, t.converted, t.errors)
	if t.errors > 0 {
		return incomplete
	}
	if t.matchedLines > 0 {
		return found
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdout)) }
