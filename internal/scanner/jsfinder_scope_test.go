package scanner

import (
	"context"
	"reflect"
	"testing"
)

func TestCollectAPIURLsStaysOnScannedSite(t *testing.T) {
	base := "http://192.0.2.10:8080/app/"
	findings := []*jsFinderFinding{
		{Type: "url", Value: "/api/users"},
		{Type: "absurl", Value: "http://192.0.2.10:8080/api/orders"},
		{Type: "absurl", Value: "http://169.254.169.254/latest/meta-data/"},
		{Type: "absurl", Value: "http://127.0.0.1:6379/"},
		{Type: "absurl", Value: "http://[::1]:8080/admin"},
		{Type: "absurl", Value: "http://internal.corp.local/admin"},
		{Type: "absurl", Value: "ftp://192.0.2.10/etc"},
		{Type: "other", Value: "http://192.0.2.10:8080/skip"},
	}

	got := collectAPIURLs(context.Background(), findings, base, 0)
	want := []string{"http://192.0.2.10:8080/api/users", "http://192.0.2.10:8080/api/orders"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collectAPIURLs = %v, want %v", got, want)
	}
}

func TestCollectAPIURLsRejectsOffSiteHostsForDomainBase(t *testing.T) {
	base := "http://app.example.com/"
	findings := []*jsFinderFinding{
		{Type: "absurl", Value: "http://127.0.0.1/x"},
		{Type: "absurl", Value: "http://169.254.169.254/x"},
		{Type: "absurl", Value: "http://app.example.com.evil.net/x"},
		{Type: "absurl", Value: "http://192.0.2.99/x"},
	}

	got := collectAPIURLs(context.Background(), findings, base, 0)
	if len(got) != 0 {
		t.Fatalf("collectAPIURLs kept off-site URLs %v", got)
	}
}

func TestCollectAPIURLsHonoursMax(t *testing.T) {
	base := "http://192.0.2.10/"
	findings := []*jsFinderFinding{
		{Type: "url", Value: "/a"},
		{Type: "url", Value: "/b"},
		{Type: "url", Value: "/c"},
	}
	if got := collectAPIURLs(context.Background(), findings, base, 2); len(got) != 2 {
		t.Fatalf("collectAPIURLs returned %d URLs with max 2: %v", len(got), got)
	}
}
