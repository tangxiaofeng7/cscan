// Package logprivacy removes credentials from diagnostic messages before
// persistence and from legacy log records before display or export.
package logprivacy

import (
	"encoding/json"
	"iter"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const Omitted = "[redacted] sensitive log omitted"

const privateLabel = `(?:[A-Z0-9]+ )*PRIVATE KEY-----`

// Known credential field names. A field may also be a suffixed environment
// variable such as DB_PASSWORD. Do not suppress ordinary status text.
const webhookField = `(?:webhook(?:[ _-]?(?:url|headers|config))?|body[ _-]?template)`
const field = `(?i)(?:connecting to (?:mongodb|redis)|install[ _-]?key(?: attempt)?|` +
	`(?:worker|proxy|ai[ _-]?config)[ _-]?key|cscan_(?:worker_)?key|cscan_mongo_uri|authorization|cookie(?:str)?|session[ _-]?id|` +
	`(?:password|passwd|passphrase|(?:redis|mongo|db|smtp)[ _-]?pass|token|api[ _-]?key|` +
	`secret(?:[ _-]?(?:access[ _-]?)?key)?)(?:[ _-]?(?:hash|digest))?|\b(?:pass|pwd)[ _-]?(?:hash|digest)|` +
	`\bX-(?:Amz|Goog)-Signature|private[ _-]?key|安装密钥|访问令牌|密码|` + webhookField + `)`

const valueKey = `(?:values?|default[ _-]?value)`
const markerKey = `configured[ _-]?secrets`
const configKey = `(?:config(?:[ _-]?data)?|initial[ _-]?config)`

// Go's fmt prints unquoted map keys and exported struct field names.
// Include semicolon lists, URL query and fragment separators, and nested
// form values such as request=name%3Dtoken%26value%3D... after decoding.
// Restrict the opening boundary to avoid matching e.g. prototype or minValue.
const attrStart = `(?i)(?:"|^|[\s\[,;{?&#=])`
const attrEnd = `"?\s*[:=]\s*`

// Legacy diagnostics use cookieStr or header[Set-Cookie] MATCHED value=...
// Protect assignments without dropping header existence checks.
const headerField = `\bheaders?\s*\[\s*["']?(?:pass|pwd|[\w.-]*` + field +
	`)["']?\s*\](?:\s+(?:matched\s+)?(?:value|pattern))?`
const assignmentPattern = `(?i)(?:` + field + `|` + headerField + `)[\\'"\s]*[:=：]`

var (
	fieldName  = regexp.MustCompile(`(?i)^(?:pass|pwd)$|` + field + `$`)
	assignment = regexp.MustCompile(assignmentPattern)
	// RedisConf.Pass is emitted as Pass:... by fmt and "Pass":... by JSON.
	// Match short aliases as whole words, preserving test output like "--- PASS: Test".
	shortAssignment = regexp.MustCompile(`(?i:\b(?:pass|pwd)\s*=|["'](?:pass|pwd)["']\s*[:：]|\bpwd\s*[:：])|\b(?:Pass|pass)\s*[:：]`)
	uri             = regexp.MustCompile(`(?i)(?:mongodb(?:\+srv)?|rediss?)://|://[^/\s?#@]+@`)
	bearer          = regexp.MustCompile(`(?i)\bbearer\s+\S|=\s*bearer\++[^+\s&#;]`)
	// Bare credentials issued by model.generateKey, including in URL paths.
	// Preserve the 12-character prefix shown in the token management UI.
	platformToken = regexp.MustCompile(`cscan_(?:pat|mcp)_[A-Za-z0-9_-]{43}`)
	startKey      = regexp.MustCompile(`(?i)-----BEGIN ` + privateLabel)
	keyBoundary   = regexp.MustCompile(`(?i)-----(?:BEGIN|END) ` + privateLabel)
	keyLine       = regexp.MustCompile(`^[A-Za-z0-9+/]+=*$`)
	logTime       = regexp.MustCompile(`^\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?(?:[ \t]+|$)`)
	logLevel      = regexp.MustCompile(`(?i)^\[(?:TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|PANIC)\](?:[ \t]+|$)`)
	ansi          = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	ansiTail      = regexp.MustCompile(`^\x1b\[[0-9;:]*$`)
	escapes       = regexp.MustCompile(`(?:%[0-9a-fA-F]{2})+`)
	webhookName   = regexp.MustCompile(`(?i)^` + webhookField + `$`)
	// Some providers put credentials in paths or a generic "key" query parameter.
	botURL = regexp.MustCompile(`(?i)https?://(?:qyapi\.weixin\.qq\.com/cgi-bin/webhook/send\?|` +
		`oapi\.dingtalk\.com/robot/send\?|open\.(?:feishu\.cn|larksuite\.com)/open-apis/bot/(?:v2/)?hook/|` +
		`hooks\.slack(?:-gov)?\.com/services/|(?:canary\.|ptb\.)?discord(?:app)?\.com/api/(?:v\d+/)?webhooks/|` +
		`api\.telegram\.org/bot[^/\s]+)`)
	pairLabel     = regexp.MustCompile(attrStart + `(?:key|name)` + attrEnd + `"\s*(?:pass|pwd|[^"\r\n]*` + field + `)\s*"`)
	fmtLabel      = regexp.MustCompile(attrStart + `(?:key|name)` + attrEnd + `(?:pass|pwd|[\w.-]*` + field + `)(?:[\s,;?&#}\]]|$)`)
	pairValue     = regexp.MustCompile(attrStart + valueKey + attrEnd)
	passwordType  = regexp.MustCompile(attrStart + `type` + attrEnd + `"?\s*password(?:["\s,;?&#}\]]|$)`)
	declared      = regexp.MustCompile(attrStart + markerKey + attrEnd + `\[\s*[^\]\s]`)
	configuration = regexp.MustCompile(attrStart + configKey + attrEnd)
	hookType      = regexp.MustCompile(attrStart + `(?:type|kind|channel|provider|key|name)` + attrEnd +
		`(?:"\s*` + webhookField + `\s*"|` + webhookField + `(?:[\s,;?&#}\]]|$))`)
	hookData = regexp.MustCompile(attrStart + `(?:url|headers)` + attrEnd)

	// Values masked before logging, such as the headers of a scanner command
	// line. The mask must be the complete value, up to a delimiter.
	maskedValue = regexp.MustCompile(assignmentPattern + `[\\'"\s]*(?:(?:basic|bearer)\s+)?` + maskForms + `(?:[\\'"\s&#,;)\]}]|$)`)
	maskedUser  = regexp.MustCompile(`(?i)://` + maskForms + `@`)
)

const (
	mask      = "<redacted>"
	maskForms = `(?:<|%3C|\\+u003c)redacted(?:>|%3E|\\+u003e)`
)

func SensitiveField(name string) bool {
	return fieldName.MatchString(strings.TrimSpace(name))
}

// WebhookField identifies objects where even arbitrary header names and
// otherwise ordinary URL fields can carry credentials.
func WebhookField(name string) bool {
	return webhookName.MatchString(strings.TrimSpace(name))
}

func matches(text string) bool {
	if strings.Contains(text, "cscan_") && platformToken.MatchString(text) {
		return true
	}
	if strings.Contains(text, "redacted") {
		text = maskedValue.ReplaceAllString(maskedUser.ReplaceAllString(text, "://"), " ")
	}
	if strings.Contains(text, "://") && (uri.MatchString(text) || botURL.MatchString(text)) ||
		strings.Contains(text, "-----") && startKey.MatchString(text) {
		return true
	}
	// Avoid scanning a full line with every regular expression. These
	// shortcuts only select candidates; the matchers still decide.
	lower := strings.ToLower(text)
	if strings.Contains(lower, "bearer") && bearer.MatchString(text) {
		return true
	}
	if !strings.ContainsAny(text, ":=：") || !hasFieldHint(lower) {
		return false
	}
	if (strings.Contains(lower, "pass") || strings.Contains(lower, "pwd") || strings.Contains(lower, "ſ")) &&
		shortAssignment.MatchString(text) {
		return true
	}
	if assignment.MatchString(text) || matchesAttributes(text, lower) {
		return true
	}
	// Only retry with single quotes after checking the literal field names.
	return strings.Contains(text, "'") && matchesAttributes(strings.ReplaceAll(text, "'", `"`), lower)
}

func hasFieldHint(lower string) bool {
	// Avoid treating a generic JSON "key" as evidence of a credential.
	// Include the long s because (?i) folds it to s, but ToLower does not.
	for _, hint := range []string{"pass", "pwd", "token", "cookie", "authorization", "secret", "session",
		"api", "worker", "proxy", "config", "install", "private", "cscan", "mongo", "redis", "webhook", "template",
		"signature", "密钥", "密码", "令牌", "ſ"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func matchesAttributes(text, lower string) bool {
	if strings.Contains(lower, "value") && pairValue.MatchString(text) &&
		(pairLabel.MatchString(text) || passwordType.MatchString(text) || fmtLabel.MatchString(text)) {
		return true
	}
	if strings.Contains(lower, "config") && declared.MatchString(text) && configuration.MatchString(text) {
		return true
	}
	return (strings.Contains(lower, "webhook") || strings.Contains(lower, "template")) &&
		hookType.MatchString(text) && hookData.MatchString(text)
}

// CredentialAttributes tracks only flags within one structured object.
// The fields may arrive in either order. Never cache names or secret values.
type CredentialAttributes struct {
	HideValues, HideConfig bool
}

func (c *CredentialAttributes) Observe(key, label string, populated bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "key", "name":
		c.HideValues = c.HideValues || label == Omitted || SensitiveField(label)
	case "type":
		c.HideValues = c.HideValues || label == Omitted || strings.EqualFold(strings.TrimSpace(label), "password")
	case "configuredsecrets", "configured_secrets", "configured-secrets", "configured secrets":
		c.HideConfig = c.HideConfig || populated
	}
}

func ValueField(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "value", "values", "defaultvalue", "default_value", "default-value", "default value":
		return true
	}
	return false
}

func ConfigField(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "config", "configdata", "config_data", "config-data", "config data",
		"initialconfig", "initial_config", "initial-config", "initial config":
		return true
	}
	return false
}

// PrivateBlock is scoped to one source and stream. A private-key header and
// its body can land in separate frames, log files or rows of a tail query.
type PrivateBlock struct {
	open    bool
	partial string
	color   string // Only the constant ESC or ESC[ can survive a frame.
}

// Keep only a prefix of these constant labels between frames, never bytes
// from a message. Other private labels still match when supplied in full.
var splitLabels = [...]string{
	"-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----",
	"-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----",
	"-----BEGIN EC PRIVATE KEY-----", "-----END EC PRIVATE KEY-----",
	"-----BEGIN DSA PRIVATE KEY-----", "-----END DSA PRIVATE KEY-----",
	"-----BEGIN OPENSSH PRIVATE KEY-----", "-----END OPENSSH PRIVATE KEY-----",
	"-----BEGIN ENCRYPTED PRIVATE KEY-----", "-----END ENCRYPTED PRIVATE KEY-----",
}

func (b *PrivateBlock) resume(line string, tail bool) (string, bool) {
	prefix := b.partial
	b.partial = ""
	for _, label := range splitLabels {
		if !strings.HasPrefix(label, prefix) {
			continue
		}
		rest := label[len(prefix):]
		n := min(len(line), len(rest))
		if !strings.EqualFold(line[:n], rest[:n]) {
			continue
		}
		if n < len(rest) {
			if tail {
				b.partial = label[:len(prefix)+n]
			}
			return "", false
		}
		b.open = strings.HasPrefix(label, "-----BEGIN")
		return line[n:], true
	}
	return line, false
}

func partialLabel(line string) string {
	// Only an unterminated frame can continue in the next call.
	if at := strings.LastIndex(line, "-----"); at >= 0 {
		suffix := line[at:]
		for _, label := range splitLabels {
			if len(suffix) < len(label) && strings.EqualFold(suffix, label[:len(suffix)]) {
				return label[:len(suffix)]
			}
		}
	}
	for n := 4; n > 0; n-- {
		if strings.HasSuffix(line, "----"[:n]) {
			return "----"[:n]
		}
	}
	return ""
}

// PreviousBlock inspects one earlier line while walking a stream backwards.
// A body line alone is ambiguous. In that case keep looking and use the
// conservative state if the caller reaches its read limit.
func PreviousBlock(line string) (block PrivateBlock, known bool) {
	if block.Contains(line) {
		return block, true // header or footer
	}
	block = PrivateBlock{open: true}
	block.Contains(line)
	known = !block.open
	return block, known
}

func (b *PrivateBlock) Contains(frame string) bool {
	return b.contains(frame, true)
}

// ContainsRecord checks a complete log entry. Private blocks may span
// entries, but fragments of boundary labels may not join across records.
func (b *PrivateBlock) ContainsRecord(record string) bool {
	return b.contains(record, false)
}

func (b *PrivateBlock) contains(frame string, tail bool) bool {
	if b.color != "" {
		frame = b.color + frame
		b.color = ""
	}
	if !b.open && b.partial == "" && !strings.Contains(frame, "-----") && !strings.HasSuffix(frame, "-") &&
		!strings.ContainsAny(frame, "%\\\x1b") {
		return false
	}
	return visitLines(frame, tail, b.containsRecord)
}

func visitLines(frame string, tail bool, visit func(string, bool) bool) bool {
	// A frame may carry several physical lines. Process every boundary even
	// after the whole frame has been marked for omission.
	omit := false
	for {
		at := strings.IndexAny(frame, "\r\n")
		if at < 0 {
			return visit(frame, tail) || omit
		}
		if visit(frame[:at], false) {
			omit = true
		}
		frame = frame[at+1:]
	}
}

func (b *PrivateBlock) containsRecord(line string, tail bool) bool {
	// Parse the original JSON, including its escaped quotes, before splitting
	// embedded newlines. Do not discard a boundary outside the message.
	raw := line
	line = recordForm(line)
	if strings.Contains(line, "{") && (b.open || strings.Contains(line, "-----")) {
		if msg, ok := logMessage(stripLogPrefix(stripANSI(raw))); ok {
			msg = recordForm(msg)
			if !keyBoundary.MatchString(line) || keyBoundary.MatchString(msg) {
				line, tail = msg, false // Never join partial labels across objects.
			}
		}
	}
	// A split SGR needs only its introducer. Discard the parameters and
	// never keep a slice of the input, even for arbitrarily long colors.
	if at := strings.LastIndexByte(line, '\x1b'); tail && at >= 0 {
		switch {
		case line[at:] == "\x1b":
			b.color, line = "\x1b", line[:at]
		case ansiTail.MatchString(line[at:]):
			b.color, line = "\x1b[", line[:at]
		}
	}
	return visitLines(line, tail, b.containsLine)
}

func recordForm(line string) string {
	for form := range diagnosticForms(line, true) {
		line = form
	}
	return line
}

func logMessage(line string) (string, bool) {
	if !strings.HasPrefix(line, "{") {
		return "", false
	}
	// Avoid stitching together values from unrelated fields or objects.
	var record struct {
		Message, Msg, Log *string
		Content           json.RawMessage
	}
	if json.Unmarshal([]byte(line), &record) != nil {
		return "", false
	}
	var message *string
	for _, value := range []*string{record.Message, record.Msg, record.Log} {
		if value != nil {
			if message != nil {
				return "", false
			}
			message = value
		}
	}
	// go-zero logx uses content for its message. Other formats may have
	// non-string content metadata alongside an existing message field.
	if len(record.Content) > 0 && record.Content[0] == '"' {
		if message != nil || json.Unmarshal(record.Content, &message) != nil {
			return "", false
		}
	}
	if message == nil {
		return "", false
	}
	return *message, true
}

func (b *PrivateBlock) containsLine(line string, tail bool) bool {
	found := false
	if b.partial != "" {
		line, found = b.resume(line, tail)
	}
	if strings.Contains(line, "-----") {
		// Adjacent blocks may share a physical line. The last marker sets
		// the state for the following frame, regardless of earlier footers.
		for {
			marker := keyBoundary.FindString(line)
			if marker == "" {
				break
			}
			found = true
			b.open = startKey.MatchString(marker)
			_, line, _ = strings.Cut(line, marker)
		}
	}
	if tail && b.partial == "" {
		b.partial = partialLabel(line)
		line = line[:len(line)-len(b.partial)]
	}
	if found {
		return true
	}
	if !b.open {
		return false
	}
	// Strip only known prefixes while a private block is open. The remaining
	// payload must still look like a body line or a supported PEM header.
	body := stripLogPrefix(line)
	// A missing footer must not hide unrelated audit messages indefinitely.
	b.open = body == "" || strings.HasPrefix(body, "Proc-Type:") || strings.HasPrefix(body, "DEK-Info:") || keyLine.MatchString(body)
	return b.open
}

func stripLogPrefix(line string) string {
	body := strings.TrimSpace(line)
	// Accept one timestamp and one level, in either order.
	if level := logLevel.FindString(body); level != "" {
		body = strings.TrimPrefix(body, level)
		return strings.TrimPrefix(body, logTime.FindString(body))
	}
	body = strings.TrimPrefix(body, logTime.FindString(body))
	return strings.TrimPrefix(body, logLevel.FindString(body))
}

func stripANSI(text string) string {
	if strings.Contains(text, "\x1b[") {
		return ansi.ReplaceAllString(text, "")
	}
	return text
}

// Nested JSON strings can have multiple layers of backslashes before a
// quote or delimiter. Decode only for classification, never for display.
func unescapeDiagnostic(text string, splitLines bool) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var decoded strings.Builder
	last := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		start := i
		for i < len(text) && text[i] == '\\' {
			i++
		}
		if i == len(text) {
			break
		}
		var value rune
		switch text[i] {
		case '"', '\'', '/':
			value = rune(text[i])
		case 'n', 'r':
			if splitLines {
				value = '\n'
			} else {
				value = ' '
			}
		case 't':
			value = ' '
		case 'u':
			r, _, _, err := strconv.UnquoteChar(text[i-1:], '"')
			if err != nil {
				continue
			}
			value = r
			i += 4
		default:
			continue
		}
		if last == 0 {
			decoded.Grow(len(text))
		}
		decoded.WriteString(text[last:start])
		decoded.WriteRune(value)
		last = i + 1
	}
	if last == 0 {
		return text
	}
	decoded.WriteString(text[last:])
	return decoded.String()
}

func unescapePercent(text string) string {
	if !strings.Contains(text, "%") {
		return text
	}
	decoded, err := url.PathUnescape(text)
	if err != nil {
		// A literal percent in a progress message must not disable decoding.
		decoded = escapes.ReplaceAllStringFunc(text, func(run string) string {
			s, _ := url.PathUnescape(run)
			return s
		})
	}
	return decoded
}

// Share the same bounded decoding between whole diagnostics and private
// blocks. Check intermediate forms too and never expose them to the caller.
func diagnosticForms(text string, splitLines bool) iter.Seq[string] {
	return func(yield func(string) bool) {
		text = stripANSI(text)
		if !yield(text) {
			return
		}
		const maxRounds = 3
		for range maxRounds {
			before := text
			if next := unescapePercent(text); next != text {
				text = stripANSI(next)
				if !yield(text) {
					return
				}
			}
			if next := unescapeDiagnostic(text, splitLines); next != text {
				text = stripANSI(next)
				if !yield(text) {
					return
				}
			}
			if text == before {
				return
			}
		}
	}
}

// IsSensitive classifies the entire message. Never return a decoded copy.
func IsSensitive(text string) bool {
	for form := range diagnosticForms(text, false) {
		if matches(form) {
			return true
		}
	}
	return false
}

// URL masks the credentials of a scan target but keeps its location, which
// Text would drop together with the rest of the message.
func URL(raw string) string {
	if !IsSensitive(raw) {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return Omitted
	}
	parsed.User = nil
	pairs := strings.Split(parsed.RawQuery, "&")
	for i, pair := range pairs {
		name, _, _ := strings.Cut(pair, "=")
		if SensitiveField(unescapePercent(name)) {
			pairs[i] = name + "=" + mask
		}
	}
	parsed.RawQuery = strings.Join(pairs, "&")
	if masked := parsed.String(); !IsSensitive(masked) {
		return masked
	}
	return Text(parsed.Scheme + "://" + parsed.Host + "/" + mask)
}

// Text replaces a complete message rather than guessing the end of a value.
func Text(text string) string {
	if IsSensitive(text) {
		return Omitted
	}
	return text
}
