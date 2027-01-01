package notify

import (
	"encoding/json"
	"strings"

	"cscan/internal/jsonform"

	"golang.org/x/net/http/httpguts"
)

// NormalizeChannelFields handles both textarea input and structured fields.
// Callers pass a newly decoded JSON object, never the stored record itself.
func NormalizeChannelFields(fields map[string]any) error {
	if raw, ok := fields["toAddresses"]; ok {
		var addresses []string
		switch value := raw.(type) {
		case string:
			addresses = strings.FieldsFunc(value, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' })
		case []any:
			for _, entry := range value {
				address, ok := entry.(string)
				if !ok || strings.ContainsAny(address, "\r\n") {
					return notifyError("invalid smtp recipient")
				}
				addresses = append(addresses, address)
			}
		default:
			return notifyError("invalid smtp recipients")
		}
		clean := make([]string, 0, len(addresses))
		for _, address := range addresses {
			if address = strings.TrimSpace(address); address != "" {
				clean = append(clean, address)
			}
		}
		fields["toAddresses"] = clean
	}
	if raw, ok := fields["headers"]; ok {
		if text, ok := raw.(string); ok {
			headers, valid := jsonform.Object(json.NewDecoder(strings.NewReader(text)))
			if !valid {
				return notifyError("invalid webhook headers")
			}
			raw = headers
		}
		headers, ok := raw.(map[string]any)
		if !ok {
			return notifyError("invalid webhook headers")
		}
		seen := make(map[string]bool, len(headers))
		for name, entry := range headers {
			value, ok := entry.(string)
			key := strings.ToLower(name)
			if !ok || seen[key] || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) {
				return notifyError("invalid webhook header")
			}
			seen[key] = true
		}
		fields["headers"] = headers
	}
	return nil
}

func decodeChannelConfig(raw string, target any) error {
	fields, ok := jsonform.Object(json.NewDecoder(strings.NewReader(raw)))
	if !ok {
		return notifyError("invalid channel config")
	}
	if err := NormalizeChannelFields(fields); err != nil {
		return err
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
