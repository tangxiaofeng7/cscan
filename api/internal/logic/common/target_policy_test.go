package common

import (
	"strconv"
	"strings"
	"testing"

	"cscan/api/internal/config"
	"cscan/internal/scanner"

	"github.com/stretchr/testify/require"
)

func TestValidateTargetsPolicyBoundsCIDRBreadth(t *testing.T) {
	policy := DefaultTargetPolicy()
	cases := []struct {
		target string
		valid  bool
	}{
		{"10.0.0.0/16", false},
		{"10.0.0.0/19", false},
		{"10.0.0.0/20", true},
		{"10.0.0.0/24", true},
		{"2001:db8::/32", false},
		{"2001:db8::/64", false},
		{"2001:db8::/115", false},
		{"2001:db8::/116", true},
		{"2001:db8::/120", true},
	}
	for _, tc := range cases {
		errs := ValidateTargetsPolicy(tc.target, policy)
		if tc.valid {
			require.Empty(t, errs, "%s should be accepted", tc.target)
			continue
		}
		require.Len(t, errs, 1, "%s should be rejected", tc.target)
		require.Contains(t, errs[0].Message, "网段过大", tc.target)
	}
}

// Every accepted CIDR/range must be expandable by the scanner in full.
func TestTargetPolicyNeverAdmitsWhatTheScannerTruncates(t *testing.T) {
	policy := DefaultTargetPolicy()
	require.Equal(t, scanner.MaxTargetCount, policy.MaxRangeSpan)

	accepted := []string{
		"10.0.0.0/" + strconv.Itoa(policy.MinIPv4Prefix),
		"2001:db8::/" + strconv.Itoa(policy.MinIPv6Prefix),
		"10.0.0.0-10.0.15.255",
	}
	for _, target := range accepted {
		require.Empty(t, ValidateTargetsPolicy(target, policy), target)
		parsed := scanner.ParseTargetsForPortScan(target)
		require.Empty(t, parsed.Truncated, "%s must be expanded without truncation", target)
	}
}

func TestValidateTargetsPolicyBoundsRangeSpan(t *testing.T) {
	policy := DefaultTargetPolicy()
	require.Empty(t, ValidateTargetsPolicy("10.0.0.0-10.0.15.255", policy), "4096 addresses is the limit")
	errs := ValidateTargetsPolicy("10.0.0.0-10.0.16.255", policy)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Message, "范围过大")
}

func TestValidateTargetsPolicyBoundsTargetCount(t *testing.T) {
	policy := TargetPolicy{MaxTargets: 3, MinIPv4Prefix: 20, MinIPv6Prefix: 116, MaxRangeSpan: 4096}
	require.Empty(t, ValidateTargetsPolicy("1.1.1.1\n2.2.2.2\n\n# comment\n3.3.3.3", policy))

	errs := ValidateTargetsPolicy("1.1.1.1\n2.2.2.2\n3.3.3.3\n4.4.4.4", policy)
	require.Len(t, errs, 1)
	require.Equal(t, 1, errs[0].Line)
	require.Contains(t, errs[0].Message, "上限 3")
}

func TestValidateTargetsRejectsLocalhost(t *testing.T) {
	require.Len(t, ValidateTargets("localhost"), 1)
	for _, target := range []string{"http://localhost:8080/", "https://localhost"} {
		errs := ValidateTargets(target)
		require.Len(t, errs, 1, target)
		require.Contains(t, errs[0].Message, "无效的主机名", target)
	}
}

func TestValidateTargetsPolicyZeroValuesUseDefaults(t *testing.T) {
	require.NotEmpty(t, ValidateTargetsPolicy("10.0.0.0/8", TargetPolicy{}))
	require.Empty(t, ValidateTargetsPolicy("10.0.0.0/24", TargetPolicy{}))
}

func TestPolicyFromConfigOverlaysDefaults(t *testing.T) {
	require.Equal(t, DefaultTargetPolicy(), PolicyFromConfig(config.ScanPolicyConfig{}))

	policy := PolicyFromConfig(config.ScanPolicyConfig{MaxTargets: 5})
	require.Equal(t, 5, policy.MaxTargets)
	require.Equal(t, DefaultTargetPolicy().MinIPv4Prefix, policy.MinIPv4Prefix)
	require.Equal(t, DefaultTargetPolicy().MinIPv6Prefix, policy.MinIPv6Prefix)
	require.Equal(t, DefaultTargetPolicy().MaxRangeSpan, policy.MaxRangeSpan)
}

// Stricter operator settings are honoured; looser ones are clamped to what the scanner can scan.
func TestPolicyFromConfigClampsToScannerCapacity(t *testing.T) {
	stricter := PolicyFromConfig(config.ScanPolicyConfig{MinIPv4Prefix: 24, MinIPv6Prefix: 128, MaxRangeSpan: 100})
	require.Equal(t, 24, stricter.MinIPv4Prefix)
	require.Equal(t, 128, stricter.MinIPv6Prefix)
	require.Equal(t, 100, stricter.MaxRangeSpan)

	looser := PolicyFromConfig(config.ScanPolicyConfig{MinIPv4Prefix: 8, MinIPv6Prefix: 32, MaxRangeSpan: 1 << 20})
	require.Equal(t, 20, looser.MinIPv4Prefix)
	require.Equal(t, 116, looser.MinIPv6Prefix)
	require.Equal(t, 4096, looser.MaxRangeSpan)
	require.NotEmpty(t, ValidateTargetsPolicy("10.0.0.0/16", looser), "a clamped policy must still reject /16")
}

func TestValidateTargetsPolicyReportsEveryBadLine(t *testing.T) {
	errs := ValidateTargetsPolicy("example.com\n0.0.0.0/0\nnot a target\n::/0", DefaultTargetPolicy())
	require.Len(t, errs, 3)
	require.Equal(t, 2, errs[0].Line)
	require.Equal(t, 3, errs[1].Line)
	require.Equal(t, 4, errs[2].Line)
	require.False(t, strings.HasPrefix(errs[1].Message, "网段"))
}
