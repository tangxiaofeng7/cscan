package brute

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/lib/pq"

	"cscan/internal/egress"
)

// PostgreSQLPlugin PostgreSQL爆破插件
type PostgreSQLPlugin struct{}

func (p *PostgreSQLPlugin) Name() string     { return "postgresql" }
func (p *PostgreSQLPlugin) DefaultPort() int { return 5432 }

func (p *PostgreSQLPlugin) Probe(ctx context.Context, host string, port int) bool {
	conn, err := egress.DialTimeout(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

func (p *PostgreSQLPlugin) Brute(ctx context.Context, host string, port int, usernames, passwords []string, timeout int) *BruteResult {
	for _, username := range usernames {
		for _, password := range passwords {
			select {
			case <-ctx.Done():
				return &BruteResult{Host: host, Port: port, Service: "postgresql", Success: false, Message: "canceled"}
			default:
			}

			ok := testPostgreSQL(ctx, host, port, username, password, timeout)
			if ok {
				return &BruteResult{
					Host:     host,
					Port:     port,
					Service:  "postgresql",
					Username: username,
					Password: password,
					Success:  true,
					Message:  "Authentication successful",
				}
			}
		}
	}
	return &BruteResult{Host: host, Port: port, Service: "postgresql", Success: false, Message: "Authentication failed"}
}

// postgresConnString 构造 URL 形式的连接串，由 net/url 负责转义：
// 口令中的空格、=、& 等字符不再破坏连接参数
func postgresConnString(host string, port int, username, password string, timeout int) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(username, password),
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/postgres",
		RawQuery: url.Values{
			"sslmode":         {"disable"},
			"connect_timeout": {strconv.Itoa(timeout)},
		}.Encode(),
	}
	return u.String()
}

// testPostgreSQL 测试PostgreSQL连接
func testPostgreSQL(ctx context.Context, host string, port int, username, password string, timeout int) bool {
	connector, err := pq.NewConnector(postgresConnString(host, port, username, password, timeout))
	if err != nil {
		return false
	}
	// 路由在连接器构造处捕获，避免依赖 database/sql 传入的 ctx 携带路由值。
	connector.Dialer(egressDialer{route: egress.FromContext(ctx)})

	db := sql.OpenDB(connector)
	defer db.Close()
	db.SetConnMaxLifetime(time.Duration(timeout) * time.Second)

	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return false
	}
	return true
}
