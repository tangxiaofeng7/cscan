package brute

import (
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	mssql "github.com/microsoft/go-mssqldb"
)

// Dictionaries contain passwords with characters that are special in every
// driver's DSN syntax. Structural configuration must carry them untouched.
const nastyPassword = `p@ss:w/rd;'=" x&y#z%25`

func TestCredentialBuildersPreserveSpecialCharacters(t *testing.T) {
	host, port, user := "192.0.2.10", 3306, "us er@x"

	my := mysqlDialConfig(host, port, user, nastyPassword, 3)
	roundTripped, err := mysql.ParseDSN(my.FormatDSN())
	if err != nil {
		t.Fatalf("mysql DSN no longer parses: %v", err)
	}
	if roundTripped.Passwd != nastyPassword || roundTripped.User != user {
		t.Fatalf("mysql credentials altered: user=%q pass=%q", roundTripped.User, roundTripped.Passwd)
	}
	if my.Addr != net.JoinHostPort(host, "3306") || my.Timeout != 3*time.Second {
		t.Fatalf("mysql target altered: %+v", my)
	}

	ms := mssqlDialConfig("2001:db8::1", 1433, user, nastyPassword, 4)
	if ms.Password != nastyPassword || ms.User != user || ms.Host != "2001:db8::1" || ms.Port != 1433 {
		t.Fatalf("mssql credentials altered: %+v", ms)
	}
	if len(ms.Protocols) == 0 {
		t.Fatal("mssql config without protocols returns a nil connection instead of dialing")
	}
	// The connector must accept the structural config without a DSN round trip.
	if mssql.NewConnectorConfig(ms) == nil {
		t.Fatal("mssql connector rejected the config")
	}

	pg := postgresConnString(host, 5432, user, nastyPassword, 2)
	parsed, err := url.Parse(pg)
	if err != nil {
		t.Fatalf("postgres conn string is not a URL: %v", err)
	}
	if got, _ := parsed.User.Password(); got != nastyPassword || parsed.User.Username() != user {
		t.Fatalf("postgres credentials altered: %q", parsed.User.String())
	}
	if parsed.Host != net.JoinHostPort(host, "5432") || parsed.Query().Get("connect_timeout") != "2" || parsed.Query().Get("sslmode") != "disable" {
		t.Fatalf("postgres parameters altered: %s", parsed)
	}
}
