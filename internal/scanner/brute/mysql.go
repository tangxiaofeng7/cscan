package brute

import (
	"context"
	"database/sql"
	"net"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"

	"cscan/internal/egress"
)

// MySQLPlugin MySQL爆破插件
type MySQLPlugin struct{}

func (p *MySQLPlugin) Name() string     { return "mysql" }
func (p *MySQLPlugin) DefaultPort() int { return 3306 }

func (p *MySQLPlugin) Probe(ctx context.Context, host string, port int) bool {
	conn, err := egress.DialTimeout(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

func (p *MySQLPlugin) Brute(ctx context.Context, host string, port int, usernames, passwords []string, timeout int) *BruteResult {
	for _, username := range usernames {
		for _, password := range passwords {
			select {
			case <-ctx.Done():
				return &BruteResult{Host: host, Port: port, Service: "mysql", Success: false, Message: "canceled"}
			default:
			}

			ok := testMySQL(ctx, host, port, username, password, timeout)
			if ok {
				return &BruteResult{
					Host:     host,
					Port:     port,
					Service:  "mysql",
					Username: username,
					Password: password,
					Success:  true,
					Message:  "Authentication successful",
				}
			}
		}
	}
	return &BruteResult{Host: host, Port: port, Service: "mysql", Success: false, Message: "Authentication failed"}
}

// mysqlDialConfig 构造连接配置。凭据按结构传递：口令中的 @ : / 等字符不再破坏 DSN
func mysqlDialConfig(host string, port int, username, password string, timeout int) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd = username, password
	cfg.Net, cfg.Addr = "tcp", net.JoinHostPort(host, strconv.Itoa(port))
	cfg.Timeout = time.Duration(timeout) * time.Second
	cfg.InterpolateParams = false
	return cfg
}

// testMySQL 测试MySQL连接
func testMySQL(ctx context.Context, host string, port int, username, password string, timeout int) bool {
	cfg := mysqlDialConfig(host, port, username, password, timeout)
	// database/sql 的 opener 协程使用无值的 ctx 建连，路由必须在连接器构造处捕获。
	cfg.DialFunc = egressDialer{
		timeout: time.Duration(timeout) * time.Second,
		route:   egress.FromContext(ctx),
	}.DialContext

	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return false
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
