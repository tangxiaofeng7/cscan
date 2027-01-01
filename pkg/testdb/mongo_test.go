package testdb

import (
	"strings"
	"testing"
)

func TestMongoEndpointIsolation(t *testing.T) {
	t.Setenv("CSCAN_TEST_MONGO_PORT", "")
	for _, uri := range []string{
		"mongodb://", "127.0.0.1:20000", "mongodb://127.0.0.1",
		"mongodb://127.0.0.1:0", "mongodb://127.0.0.1:65536",
		"mongodb://127.0.0.1:20000/shared", "mongodb://127.0.0.1:20000,example.invalid:20000",
		"mongodb://192.0.2.1:20000", "mongodb+srv://example.invalid",
		"/?directConnection=true", "mongodb://[::1%eth0]:20000",
		"mongodb://127.0.0.1:20000/?directConnection=false",
		"mongodb://private-fixture@127.0.0.1:20000",
	} {
		if cfg, err := parseSettings(uri, ""); err == nil || cfg != (mongoSettings{}) {
			t.Errorf("accepted unsafe endpoint %q", uri)
		} else if strings.Contains(err.Error(), "private-fixture") {
			t.Error("error disclosed URI credentials")
		}
	}
	const direct = "mongodb://127.0.0.1:20000/?directConnection=true"
	t.Setenv("CSCAN_TEST_MONGO_URI", direct)
	if got := URI(t); got != direct {
		t.Errorf("unexpected CI URI %q", got)
	}
	for _, uri := range []string{"mongodb://127.0.0.1:20000", "mongodb://[::1]:20000"} {
		t.Setenv("CSCAN_TEST_MONGO_URI", uri)
		if got := URI(t); got != uri+"/?directConnection=true" {
			t.Errorf("unexpected direct URI %q", got)
		}
	}
}

func TestMongoPortIsolation(t *testing.T) {
	const direct = "mongodb://127.0.0.1:20000/?directConnection=true"
	for _, port := range []string{
		"0", "00000", "65536", "-1", "+1", " 1", "1 ", "1\n", "1_0", "0x10",
		"20000/shared", "20000,example.invalid:20000", "20000/?directConnection=false", "private-fixture",
	} {
		if cfg, err := parseSettings("", port); err == nil || cfg != (mongoSettings{}) {
			t.Errorf("accepted unsafe port %q", port)
		} else if strings.Contains(err.Error(), "private-fixture") {
			t.Error("error disclosed port setting")
		}
	}
	for _, uri := range []string{
		"mongodb://127.0.0.1:20001/?directConnection=true",
		"mongodb://127.0.0.2:20000", "mongodb://[::1]:20000",
	} {
		if cfg, err := parseSettings(uri, "20000"); err == nil || cfg != (mongoSettings{}) {
			t.Errorf("accepted conflicting settings for %q", uri)
		}
	}
	t.Setenv("CSCAN_TEST_MONGO_URI", direct)
	t.Setenv("CSCAN_TEST_MONGO_PORT", "020000")
	if URI(t) != direct || Port(t) != "20000" {
		t.Error("matching settings were not normalized")
	}
}

func TestMongoIndependentOptIns(t *testing.T) {
	const uri = "mongodb://127.0.0.1:20000"
	for _, tc := range []struct {
		uri, port string
		want      mongoSettings
	}{
		{"", "", mongoSettings{}},
		{"", "1", mongoSettings{port: "1"}},
		{"", "65535", mongoSettings{port: "65535"}},
		{uri, "", mongoSettings{uri: uri + "/?directConnection=true"}},
		{uri, "20000", mongoSettings{uri: uri + "/?directConnection=true", port: "20000"}},
	} {
		if got, err := parseSettings(tc.uri, tc.port); err != nil || got != tc.want {
			t.Errorf("parseSettings(%q, %q) = %+v, %v, want %+v", tc.uri, tc.port, got, err, tc.want)
		}
	}
}
