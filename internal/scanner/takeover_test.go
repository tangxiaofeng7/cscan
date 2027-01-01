package scanner

import (
	"errors"
	"net"
	"testing"
)

// Only a dangling CNAME into a third-party domain is a takeover risk. Transient
// resolver failures and CNAMEs that stay inside the organisation's own domain
// are not.
func TestDanglingCNAMERequiresNXDOMAINAndExternalTarget(t *testing.T) {
	nxdomain := &net.DNSError{Err: "no such host", Name: "app.example.com", IsNotFound: true}
	timeout := &net.DNSError{Err: "i/o timeout", Name: "app.example.com", IsTimeout: true}

	cases := []struct {
		name      string
		cname     string
		lookupErr error
		want      bool
	}{
		{"external target, nxdomain", "app.herokuapp.com.", nxdomain, true},
		{"external target, timeout is not takeover", "app.herokuapp.com.", timeout, false},
		{"external target, resolvable", "app.herokuapp.com.", nil, false},
		{"internal target, nxdomain", "server.internal.example.com", nxdomain, false},
		{"same apex different case", "Server.Example.COM.", nxdomain, false},
		{"external, wrapped error", "app.herokuapp.com.", errors.Join(errors.New("lookup failed"), nxdomain), true},
		{"unrelated error type", "app.herokuapp.com.", errors.New("connection refused"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := danglingCNAME(c.cname, "app.example.com", c.lookupErr); got != c.want {
				t.Fatalf("danglingCNAME(%q, %v) = %v, want %v", c.cname, c.lookupErr, got, c.want)
			}
		})
	}
}
