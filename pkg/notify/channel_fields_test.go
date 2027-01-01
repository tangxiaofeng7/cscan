package notify

import (
	"strings"
	"testing"
)

func TestChannelFields(t *testing.T) {
	for _, data := range []string{
		`{"toAddresses":"one@example.invalid, two@example.invalid\n  \r\n"}`,
		`{"toAddresses":[" one@example.invalid", " ", "two@example.invalid "]}`,
	} {
		provider, err := CreateProvider("smtp", data, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(provider.(*SMTPProvider).config.ToAddresses, ","); got != "one@example.invalid,two@example.invalid" {
			t.Errorf("unexpected recipients %q", got)
		}
	}
	for _, data := range []string{
		"null", `{"toAddresses":true}`, `{"toAddresses":[null]}`,
		`{"toAddresses":["private-value\r\nextra"]}`, `{"port":"not-a-number"}`,
	} {
		_, err := CreateProvider("smtp", data, "")
		checkDiagnostic(t, err, "invalid smtp config")
	}
	for _, data := range []string{
		`{"headers":null}`, `{"headers":"[]"}`, `{"headers":"{"}`,
		`{"headers":{"X-Test":null}}`, `{"headers":{"X-Test":"private-value\n"}}`,
		`{"headers":{"X-Test":"private-value","x-test":"other"}}`,
		`{"headers":"{\"X-Test\":\"one\",\"X-Test\":\"two\"}"}`,
		`{"method":"POST","method":"GET"}`,
	} {
		_, err := CreateProvider("webhook", data, "")
		checkDiagnostic(t, err, "invalid webhook config")
	}
	if err := NormalizeChannelFields(map[string]any{"headers": map[string]any{"X-Test": "one", "x-test": "two"}}); err == nil {
		t.Fatal("accepted duplicate header after case folding")
	}
}
