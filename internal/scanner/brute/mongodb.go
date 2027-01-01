package brute

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/zeromicro/go-zero/core/logx"

	"cscan/internal/egress"
)

// MongoDBPlugin MongoDB爆破插件
type MongoDBPlugin struct{}

func (p *MongoDBPlugin) Name() string     { return "mongodb" }
func (p *MongoDBPlugin) DefaultPort() int { return 27017 }

func (p *MongoDBPlugin) Probe(ctx context.Context, host string, port int) bool {
	conn, err := egress.DialTimeout(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

func (p *MongoDBPlugin) Brute(ctx context.Context, host string, port int, usernames, passwords []string, timeout int) *BruteResult {
	logx.Infof("[MongoDB Brute] Starting brute force for %s:%d, usernames=%d, passwords=%d, timeout=%d", host, port, len(usernames), len(passwords), timeout)

	// MongoDB: 先尝试无认证检测
	ok, debugMsg := testMongoDBNoAuth(ctx, host, port, timeout)
	logx.Infof("[MongoDB Brute] Testing no-auth for %s:%d - Result: %v, Debug: %s", host, port, ok, debugMsg)
	if ok {
		return &BruteResult{
			Host:     host,
			Port:     port,
			Service:  "mongodb",
			Username: "",
			Password: "",
			Success:  true,
			Message:  "No authentication required (anonymous access allowed)",
		}
	}

	// 无认证失败，尝试带用户名/密码的认证
	seen := make(map[string]bool)
	for _, username := range usernames {
		for _, password := range passwords {
			if password == "" {
				continue
			}
			key := username + ":" + password
			if seen[key] {
				continue
			}
			seen[key] = true

			select {
			case <-ctx.Done():
				return &BruteResult{Host: host, Port: port, Service: "mongodb", Success: false, Message: "canceled"}
			default:
			}

			ok := testMongoDBWithAuth(ctx, host, port, username, password, timeout)
			logx.Debugf("[MongoDB Brute] Testing '%s' with password(len=%d) for %s:%d - Result: %v", username, len(password), host, port, ok)
			if ok {
				return &BruteResult{
					Host:     host,
					Port:     port,
					Service:  "mongodb",
					Username: username,
					Password: password,
					Success:  true,
					Message:  "Authentication successful",
				}
			}
		}
	}
	return &BruteResult{Host: host, Port: port, Service: "mongodb", Success: false, Message: "Authentication failed"}
}

// testMongoDBNoAuth 测试MongoDB无认证访问
// 返回: 是否成功, 调试信息
func testMongoDBNoAuth(ctx context.Context, host string, port int, timeout int) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	// 使用 MongoDB 官方驱动检测无认证访问
	client, err := mongo.Connect(ctx, mongoClientOptions(ctx, host, port, timeout, nil))
	if err != nil {
		logx.Infof("[MongoDB Brute] Connection failed: %v", err)
		return false, fmt.Sprintf("Connection failed: %v", err)
	}
	defer func() {
		if err := client.Disconnect(context.Background()); err != nil {
			// ignore
		}
	}()

	// Ping/hello 在启用认证的 MongoDB 上也始终被允许，不能据此判定无认证访问。
	// 必须执行一个需要授权的真实操作：listDatabases 在无认证实例上成功，
	// 在启用认证的实例上返回未授权错误（命令被拒绝即说明存在认证）。
	_, err = client.ListDatabaseNames(ctx, bson.D{})
	if err != nil {
		errStr := err.Error()
		logx.Infof("[MongoDB Brute] listDatabases failed: %v", err)
		if isMongoAuthError(errStr) {
			return false, "Authentication required"
		}
		return false, errStr
	}

	return true, "Anonymous access confirmed (listDatabases allowed)"
}

// isMongoAuthError 判断错误是否为 MongoDB 的认证/授权拒绝。
func isMongoAuthError(errStr string) bool {
	for _, marker := range []string{
		"auth", "Authentication", "Unauthorized", "not authorized", "requires authentication",
	} {
		if strings.Contains(errStr, marker) {
			return true
		}
	}
	return false
}

// testMongoDBWithAuth 测试MongoDB带认证访问
func testMongoDBWithAuth(ctx context.Context, host string, port int, username, password string, timeout int) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	// 使用 MongoDB 官方驱动检测认证访问。凭据按结构传递：口令中的 @ : / 等字符不再破坏连接串
	client, err := mongo.Connect(ctx, mongoClientOptions(ctx, host, port, timeout, &options.Credential{
		Username: username, Password: password, AuthSource: "admin",
	}))
	if err != nil {
		return false
	}
	defer func() {
		if err := client.Disconnect(context.Background()); err != nil {
			// ignore
		}
	}()

	// Ping 数据库检测连接
	err = client.Ping(ctx, nil)
	if err != nil {
		return false
	}

	return true
}

// mongoClientOptions 构造经任务出口路由拨号的客户端选项；
// SDAM/RTT 监控协程以无值的 ctx 建连（server_monitor/rtt_monitor 用 Background），路由必须在此捕获。
func mongoClientOptions(ctx context.Context, host string, port int, timeout int, auth *options.Credential) *options.ClientOptions {
	opts := options.Client().
		SetHosts([]string{net.JoinHostPort(host, strconv.Itoa(port))}).
		SetConnectTimeout(time.Duration(timeout) * time.Second).
		SetServerSelectionTimeout(time.Duration(timeout) * time.Second).
		SetDialer(egressDialer{
			timeout: time.Duration(timeout) * time.Second,
			route:   egress.FromContext(ctx),
		})
	if auth != nil {
		opts.SetAuth(*auth)
	}
	return opts
}
