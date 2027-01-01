package brute

import (
	"context"
	"database/sql"
	"net"
	"strconv"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"

	"cscan/internal/egress"
)

// MSSQLPlugin MSSQL爆破插件
type MSSQLPlugin struct{}

func (p *MSSQLPlugin) Name() string     { return "mssql" }
func (p *MSSQLPlugin) DefaultPort() int { return 1433 }

func (p *MSSQLPlugin) Probe(ctx context.Context, host string, port int) bool {
	conn, err := egress.DialTimeout(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

func (p *MSSQLPlugin) Brute(ctx context.Context, host string, port int, usernames, passwords []string, timeout int) *BruteResult {
	for _, username := range usernames {
		for _, password := range passwords {
			select {
			case <-ctx.Done():
				return &BruteResult{Host: host, Port: port, Service: "mssql", Success: false, Message: "canceled"}
			default:
			}

			ok := testMSSQL(ctx, host, port, username, password, timeout)
			if ok {
				return &BruteResult{
					Host:     host,
					Port:     port,
					Service:  "mssql",
					Username: username,
					Password: password,
					Success:  true,
					Message:  "Authentication successful",
				}
			}
		}
	}
	return &BruteResult{Host: host, Port: port, Service: "mssql", Success: false, Message: "Authentication failed"}
}

// mssqlDialConfig 构造连接配置。凭据按结构传递：口令中的 ; ' 等字符不再破坏连接串。
// Protocols 必须显式给出：解析器会默认填 tcp，而零值 Config 不拨号直接返回空连接
func mssqlDialConfig(host string, port int, username, password string, timeout int) msdsn.Config {
	return msdsn.Config{
		Host:        host,
		Port:        uint64(port),
		Database:    "master",
		User:        username,
		Password:    password,
		Encryption:  msdsn.EncryptionOff,
		Protocols:   []string{"tcp"},
		DialTimeout: time.Duration(timeout) * time.Second,
		ConnTimeout: time.Duration(timeout) * time.Second,
	}
}

// testMSSQL 测试MSSQL连接
func testMSSQL(ctx context.Context, host string, port int, username, password string, timeout int) bool {
	cfg := mssqlDialConfig(host, port, username, password, timeout)

	// 路由在连接器构造处捕获，database/sql opener 协程的 ctx 不携带路由值。
	connector := mssql.NewConnectorConfig(cfg)
	connector.Dialer = egressDialer{
		timeout: time.Duration(timeout) * time.Second,
		route:   egress.FromContext(ctx),
	}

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
