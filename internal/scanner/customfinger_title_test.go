package scanner

import (
	"testing"

	"cscan/internal/model"
)

// A fingerprint that carries rules must be decided by those rules alone. Falling
// back to the page title turned any error page mentioning a product into a hit.
func TestActiveFingerprintTitleFallbackOnlyWithoutRules(t *testing.T) {
	engine := NewCustomFingerprintEngine(nil)
	data := &FingerprintData{Title: "Apache Tomcat/9.0.31 - Error report", Body: "nothing relevant"}

	cases := []struct {
		name string
		fp   *model.Fingerprint
		want bool
	}{
		{"no rules: title fallback applies", &model.Fingerprint{Name: "Apache Tomcat", Enabled: true}, true},
		{"rule misses: no title rescue", &model.Fingerprint{Name: "Apache Tomcat", Enabled: true, Rule: `body="tomcat-manager"`}, false},
		{"rule hits", &model.Fingerprint{Name: "Apache Tomcat", Enabled: true, Rule: `body="relevant"`}, true},
		{"disabled never matches", &model.Fingerprint{Name: "Apache Tomcat", Enabled: false}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := engine.MatchActiveFingerprint(c.fp, data); got != c.want {
				t.Fatalf("MatchActiveFingerprint = %v, want %v", got, c.want)
			}
		})
	}
}
