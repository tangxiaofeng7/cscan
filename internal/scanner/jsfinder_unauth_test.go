package scanner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"cscan/internal/model"
)

// An empty high-risk list means destructive routes get requested and every 2xx
// body becomes an "unauthorized access" finding. Both fall back to the shipped
// defaults; an operator's non-empty lists are kept as-is.
func TestResolveJSFinderOptionsFallsBackToSafetyDefaults(t *testing.T) {
	cases := []struct {
		name string
		in   *JSFinderOptions
	}{
		{"nil config", nil},
		{"cleared lists", &JSFinderOptions{HighRiskRoutes: []string{" "}, AuthRequiredKeywords: []string{}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := resolveJSFinderOptions(c.in)
			if !reflect.DeepEqual(opts.HighRiskRoutes, lowerSlice(model.DefaultHighRiskRoutes())) {
				t.Fatalf("high-risk routes must default, got %v", opts.HighRiskRoutes)
			}
			if !reflect.DeepEqual(opts.AuthRequiredKeywords, lowerSlice(model.DefaultAuthRequiredKeywords())) {
				t.Fatalf("auth keywords must default, got %v", opts.AuthRequiredKeywords)
			}
			if !reflect.DeepEqual(opts.SensitiveKeywords, lowerSlice(model.DefaultSensitiveKeywords())) {
				t.Fatalf("sensitive keywords must default, got %v", opts.SensitiveKeywords)
			}
		})
	}

	opts := resolveJSFinderOptions(&JSFinderOptions{HighRiskRoutes: []string{"Purge"}})
	if !reflect.DeepEqual(opts.HighRiskRoutes, []string{"purge"}) {
		t.Fatalf("operator routes must be kept lowercased, got %v", opts.HighRiskRoutes)
	}
}

func TestIsHTMLContentDetectsPagesWithoutTrustworthyContentType(t *testing.T) {
	cases := []struct {
		contentType string
		body        string
		want        bool
	}{
		{"text/html; charset=utf-8", "", true},
		{"", "<!DOCTYPE html><html><body>app</body></html>", true},
		{"", "\ufeff\n  <html lang=\"en\">", true},
		{"application/json", `{"users":[]}`, false},
		{"", `{"token":"x"}`, false},
		{"text/plain", "<div>Not Found</div>", false},
	}
	for _, c := range cases {
		if got := isHTMLContent(c.contentType, c.body); got != c.want {
			t.Fatalf("isHTMLContent(%q, %q) = %v, want %v", c.contentType, c.body, got, c.want)
		}
	}
}

func TestLooksLikeAPIPathExcludesPagesAndRoots(t *testing.T) {
	cases := map[string]bool{
		"https://app.example.com/api/users":      true,
		"https://app.example.com/api/users.json": true,
		"https://app.example.com/":               false,
		"https://app.example.com/index.html":     false,
		"https://app.example.com/a/b.HTML?x=1":   false,
		"https://app.example.com/docs/help.htm":  false,
		"https://app.example.com/config.yml":     true,
		"://bad":                                 false,
		"https://app.example.com/graphql":        true,
	}
	for raw, want := range cases {
		if got := looksLikeAPIPath(raw); got != want {
			t.Fatalf("looksLikeAPIPath(%q) = %v, want %v", raw, got, want)
		}
	}
}

// SPAs and login redirects answer every path with 200 and the index page. Only an
// API-shaped path answered with non-page content is an unauthorized-access finding.
func TestRunUnauthChecksIgnoresSPAFallbackPages(t *testing.T) {
	var mu sync.Mutex
	requested := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested[r.URL.Path] = true
		mu.Unlock()
		switch r.URL.Path {
		case "/api/users":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"users":[{"id":1}]}`))
		case "/api/profile":
			w.Write([]byte("\xef\xbb\xbf<!DOCTYPE html><html><body>login</body></html>"))
		case "/api/orders":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`{"orders":[]}`))
		case "/api/health":
			w.WriteHeader(http.StatusNoContent)
		case "/api/page.html":
			w.Write([]byte("static"))
		case "/api/session":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"error":"unauthorized"}`))
		case "/api/credentials":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"password":"hunter2"}`))
		case "/api/login":
			w.Write([]byte("<!DOCTYPE html><html><input type=\"password\"></html>"))
		case "/api/user/delete":
			w.Write([]byte(`{"deleted":true}`))
		default:
			w.Write([]byte(`{"code":401}`))
		}
	}))
	defer srv.Close()

	paths := []string{"/api/users", "/api/profile", "/api/orders", "/api/health", "/api/page.html",
		"/api/session", "/api/credentials", "/api/login", "/api/user/delete"}
	urls := make([]string, 0, len(paths))
	for _, p := range paths {
		urls = append(urls, srv.URL+p)
	}
	opts := resolveJSFinderOptions(nil)
	opts.Threads = 4
	logInfo := func(string, ...interface{}) {}

	results := runUnauthChecks(context.Background(), srv.Client(), urls, opts, logInfo)

	byPath := map[string]*jsFinderUnauthResult{}
	for _, r := range results {
		byPath[stripHost(r.URL, srv.URL)] = r
	}
	if len(byPath) != 2 {
		t.Fatalf("expected exactly the JSON endpoints, got %+v", results)
	}
	if r := byPath["/api/users"]; r == nil || r.Reason != "unauth" || r.Severity != "medium" {
		t.Fatalf("open JSON endpoint must be reported as unauth, got %+v", byPath["/api/users"])
	}
	if r := byPath["/api/credentials"]; r == nil || r.Reason != "sensitive_leak" || r.Severity != "high" || r.MatchedKeyword != "password" {
		t.Fatalf("credential body must be reported as sensitive leak, got %+v", byPath["/api/credentials"])
	}

	mu.Lock()
	defer mu.Unlock()
	if requested["/api/user/delete"] {
		t.Fatalf("a high-risk route must never be requested")
	}
}

func stripHost(raw, base string) string {
	return raw[len(base):]
}

func TestJSFinderTargetBudgetCoversWorstCaseRounds(t *testing.T) {
	budget := jsFinderTargetBudget(&JSFinderOptions{Threads: 10, Timeout: 10, MaxJSPerTarget: 200, MaxAPIPerTarget: 500})
	if budget != 72*10*time.Second {
		t.Fatalf("budget = %v, want 720s (index + 20 JS rounds + 50 API rounds + 1 spare)", budget)
	}
	if budget := jsFinderTargetBudget(&JSFinderOptions{}); budget <= 0 {
		t.Fatalf("zero options must still produce a positive budget, got %v", budget)
	}
}
