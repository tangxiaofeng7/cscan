package worker

import (
	"testing"

	"cscan/internal/scanner"
	"cscan/pkg/utils"
)

func assetHosts(assets []*scanner.Asset) []string {
	hosts := make([]string, 0, len(assets))
	for _, asset := range assets {
		hosts = append(hosts, asset.Host)
	}
	return hosts
}

func TestFilterAssetsByBlacklistCoversIPv6(t *testing.T) {
	w := &Worker{}
	matcher := utils.NewBlacklistMatcher([]string{"fd00::/8", "10.0.0.0/8"})
	assets := []*scanner.Asset{
		{Host: "a.example.com", IPV4: []scanner.IPInfo{{IP: "10.1.2.3"}}},
		{Host: "b.example.com", IPV6: []scanner.IPInfo{{IP: "fd00::1"}}},
		{Host: "c.example.com", IPV4: []scanner.IPInfo{{IP: "8.8.8.8"}}},
		{Host: "d.example.com"},
	}

	kept := w.filterAssetsByBlacklist(assets, matcher, "task-1")
	want := []string{"c.example.com", "d.example.com"}
	if got := assetHosts(kept); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("filterAssetsByBlacklist kept %v, want %v", got, want)
	}
}

func TestFilterAssetsByExcludeHostsCoversIPv6(t *testing.T) {
	w := &Worker{}
	matcher := utils.NewBlacklistMatcher([]string{"fd00::/8"})
	assets := []*scanner.Asset{
		{Host: "a.example.com", IPV6: []scanner.IPInfo{{IP: "fd00::1"}}},
		{Host: "b.example.com", IPV6: []scanner.IPInfo{{IP: "2001:db8::1"}}},
	}

	kept := w.filterAssetsByExcludeHosts(assets, matcher, "task-1")
	if got := assetHosts(kept); len(got) != 1 || got[0] != "b.example.com" {
		t.Fatalf("filterAssetsByExcludeHosts kept %v, want [b.example.com]", got)
	}
}

func TestFilterValidationTargetsDropsBlacklistedURLs(t *testing.T) {
	w := &Worker{}
	matcher := utils.NewBlacklistMatcher([]string{"169.254.169.254", "10.0.0.0/8"})
	config := map[string]interface{}{
		"url":  "http://169.254.169.254/latest/meta-data/",
		"urls": []interface{}{"http://10.0.0.5/", "https://example.com/", "http://8.8.8.8/"},
		"host": "example.com",
	}

	if dropped := w.filterValidationTargets(config, matcher); dropped != 2 {
		t.Fatalf("dropped %d targets, want 2", dropped)
	}
	if config["url"] != "" {
		t.Fatalf("url = %q, want cleared", config["url"])
	}
	if config["host"] != "example.com" {
		t.Fatalf("host = %v, want untouched", config["host"])
	}
	urls, _ := config["urls"].([]interface{})
	if len(urls) != 2 || urls[0] != "https://example.com/" || urls[1] != "http://8.8.8.8/" {
		t.Fatalf("urls = %v, want the two non-blacklisted entries", urls)
	}
}

func TestFilterValidationTargetsKeepsConfigWithoutMatcher(t *testing.T) {
	w := &Worker{}
	config := map[string]interface{}{"url": "http://10.0.0.1/", "urls": []interface{}{"http://10.0.0.2/"}}

	if dropped := w.filterValidationTargets(config, nil); dropped != 0 {
		t.Fatalf("dropped %d targets with nil matcher, want 0", dropped)
	}
	if config["url"] != "http://10.0.0.1/" {
		t.Fatalf("url = %v, want untouched", config["url"])
	}
	if urls, _ := config["urls"].([]interface{}); len(urls) != 1 {
		t.Fatalf("urls = %v, want untouched", urls)
	}
}
