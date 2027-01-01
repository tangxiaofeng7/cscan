package logic

import (
	"encoding/base64"
	"net/url"
	"testing"
)

func TestBrandingLogoFormats(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 5 5"><circle r="2"/></svg>`
	encoded := base64.StdEncoding.EncodeToString([]byte(svg))
	escaped := url.PathEscape(svg)
	doc := func(value string) string { return "data:image/svg+xml," + url.PathEscape(value) }
	for _, tt := range []struct {
		name string
		logo string
		ok   bool
	}{
		{"default", "", true},
		{"remote", "https://example.test/brand.png", true},
		{"remote version", "https://example.test/brand.png?v=2", true},
		{"encoded parameter", "https://example.test/brand.png?%74oken=private-fixture", false},
		{"encoded newline", "https://example.test/brand%0Aname.png", false},
		{"private URL path", "https://example.test/cscan_pat_private-fixture", false},
		{"private fragment", "https://example.test/brand.png#token=private-fixture", false},
		{"svg base64", "data:image/svg+xml;base64," + encoded, true},
		{"svg charset", "data:image/svg+xml;charset=UTF-8," + escaped, true},
		{"svg charset and base64", "data:image/svg+xml;charset=UTF-8;base64," + encoded, true},
		{"svg legacy utf8", "data:image/svg+xml;utf8," + escaped, true},
		{"svg media type case", "DATA:IMAGE/SVG+XML;BASE64," + encoded, true},
		{"svg with BOM", doc("\ufeff" + `<?xml version="1.0"?>` + svg), true},
		{"private SVG metadata", "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><desc>token=private-fixture</desc></svg>`)), false},
		{"private SVG attribute", doc(`<svg xmlns="http://www.w3.org/2000/svg" title="cscan&#95;pat_private-fixture"/>`), false},
		{"private SVG text", doc(`<svg xmlns="http://www.w3.org/2000/svg"><title>cscan&#95;pat_private-fixture</title></svg>`), false},
		{"base64 is a flag", "data:image/svg+xml;notbase64," + encoded, false},
		{"malformed parameter", "data:image/svg+xml;bad," + escaped, false},
		{"duplicate encoding", "data:image/svg+xml;base64;base64," + encoded, false},
		{"missing content", "data:image/svg+xml;base64,", false},
		{"incomplete document", doc("<svg>"), false},
		{"duplicate roots", doc(svg + svg), false},
		{"embedded script", doc(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), false},
		{"external reference", doc(`<svg xmlns="http://www.w3.org/2000/svg"><use href="https://example.invalid/logo"/></svg>`), false},
		{"event attribute", doc(`<svg xmlns="http://www.w3.org/2000/svg" onload="x"/>`), false},
		{"duplicate attributes", doc(`<svg width="1" width="2"/>`), false},
		{"trailing declaration", doc(svg + `<?xml version="1.0"?>`), false},
		{"wrong namespace", doc(`<svg xmlns="urn:other"/>`), false},
		{"not a logo", doc("<note/>"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := validBrandingLogo(tt.logo); got != tt.ok {
				t.Fatalf("expected valid=%t, got %t", tt.ok, got)
			}
		})
	}
}
