//go:build localconsole

// Local-only console deployment. Only the handlers below are linked into the
// HTTP mux. This executable does not start the application or any schedulers.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	_ "time/tzdata" // The scratch image has no system timezone database.

	"cscan/api/internal/handler"
	"cscan/api/internal/handler/container"
	"cscan/api/internal/handler/dashboard"
	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/role"
	"cscan/api/internal/handler/user"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var revision string

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "health" {
		c := http.Client{Timeout: 3 * time.Second}
		res, err := c.Get("http://127.0.0.1:8080/healthz")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New("console is not ready")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"db:27017"}).SetDirect(true).SetServerSelectionTimeout(4*time.Second))
	if err != nil {
		return err
	}
	s := &svc.ServiceContext{MongoClient: client}
	defer s.Close()
	if err = client.Ping(ctx, nil); err != nil {
		return err
	}
	db := client.Database("local_console")
	s.MongoDB = db
	s.UserModel = model.NewUserModel(db)
	s.RoleModel = model.NewRoleModel(db)
	s.UserTokenModel = model.NewUserTokenModel(db)
	s.QueryCache = cache.NewLocalCache(time.Minute)
	s.Config.Mongo.DbName = db.Name()
	if len(os.Args) == 2 && os.Args[1] == "seed" {
		return seed(ctx, s)
	}
	if len(os.Args) != 1 {
		return errors.New("unexpected command")
	}
	s.RedisClient = redis.NewClient(&redis.Options{Addr: "cache:6379", MaxRetries: -1})
	if err = s.RedisClient.Ping(ctx).Err(); err != nil {
		return err
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		return err
	}
	s.Config.Auth.AccessSecret = hex.EncodeToString(secret)
	s.Config.Auth.AccessExpire = 8 * 3600
	if err = mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		return err
	}
	if _, err = os.Stat("/web/index.html"); err != nil {
		return err
	}
	server := &http.Server{Addr: ":8080", Handler: console(s), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Printf("Local administration console %s", revision)
	return server.ListenAndServe()
}

// The two initial passwords enter the disposable seed process over stdin.
// Existing accounts are never overwritten on a later deployment.
func seed(ctx context.Context, s *svc.ServiceContext) error {
	var accounts map[string]struct{ Username, Password string }
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&accounts); err != nil {
		return errors.New("invalid seed input")
	}
	if err := s.RoleModel.EnsureIndexes(); err != nil {
		return err
	}
	for _, kind := range []string{"admin", "viewer"} {
		account := accounts[kind]
		if account.Username != "local-"+kind || len(account.Password) < 24 {
			return errors.New("invalid local account")
		}
		name := model.RoleUser
		paths := []string{"/dashboard"}
		label := "只读用户"
		if kind == "admin" {
			name = model.RoleAdmin
			label = "本地管理员"
			paths = model.MenuPathList()
		}
		role, err := s.RoleModel.FindByName(ctx, name)
		if err != nil {
			return err
		}
		if role == nil {
			if err = s.RoleModel.Insert(ctx, &model.Role{Name: name, DisplayName: label, MenuPaths: paths, IsBuiltIn: true, IsSuperadmin: kind == "admin"}); err != nil {
				return err
			}
		}
		existing, err := s.UserModel.FindByUsername(ctx, account.Username)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.Role != name || existing.Status != model.StatusEnable || !model.CheckPassword(account.Password, existing.Password) {
				return errors.New("existing local identity does not match the deployment credentials")
			}
			continue
		}
		if err = s.UserModel.Insert(ctx, &model.User{Username: account.Username, Password: account.Password, Role: name, Status: model.StatusEnable, OnboardingDone: true}); err != nil {
			return err
		}
	}
	return nil
}

func console(s *svc.ServiceContext) http.Handler {
	auth := middleware.NewAuthMiddleware(s.Config.Auth.AccessSecret).WithRoleAdmin(s.IsAdminRole).
		WithSessionLookup(s.UserModel.FindSessionByID)
	api := map[string]http.HandlerFunc{
		"login":               user.LoginHandler(s),
		"system/status":       user.SystemStatusHandler(s),
		"theme/config/get":    notify.ThemeConfigGetHandler(s),
		"branding/config/get": notify.BrandingConfigGetHandler(s),

		"role/menus/sync":        auth.Handle(role.RoleSyncMenusHandler(s)),
		"user/onboarding/status": auth.Handle(user.OnboardingStatusHandler(s, false)),
		"user/profile/get":       auth.Handle(user.UserProfileGetHandler(s)),
		"user/profile/update":    auth.Handle(auth.RequireAdmin(user.UserProfileUpdateHandler(s))),
		"user/token/list":        auth.Handle(user.UserTokenListHandler(s)),
		"user/token/scopes":      auth.Handle(user.UserTokenScopeListHandler(s)),
		"dashboard/summary": auth.Handle(middleware.ConsoleAccess(http.MethodPost, "/api/v1/dashboard/summary",
			s.ConsoleRole, false, dashboard.DashboardSummaryHandler(s))),
		"dashboard/resources": auth.Handle(middleware.ConsoleAccess(http.MethodPost, "/api/v1/dashboard/resources",
			s.ConsoleRole, false, dashboard.DashboardResourcesHandler(s))),
	}
	addAdmin := func(name string, fn http.HandlerFunc) {
		if api[name] != nil {
			panic("duplicate console route: " + name)
		}
		api[name] = auth.Handle(middleware.ConsoleAccess(http.MethodPost, "/api/v1/"+name,
			s.ConsoleRole, true, fn))
	}
	addAdmin("branding/config/save", notify.BrandingConfigSaveHandler(s))
	addAdmin("registration/config/get", user.RegistrationConfigGetHandler(s))
	addAdmin("registration/config/save", user.RegistrationConfigSaveHandler(s))
	for name, fn := range handler.LocalConsoleReads(s) {
		addAdmin(name, fn)
	}
	get := map[string]http.HandlerFunc{
		"container/logs/dates": auth.Handle(middleware.ConsoleAccess(http.MethodGet, "/api/v1/container/logs/dates",
			s.ConsoleRole, true, container.ContainerLogDatesHandler(s))),
	}
	pages := map[string]bool{"/": true, "/index.html": true, "/login": true, "/profile": true}
	for _, p := range model.MenuPathList() {
		pages[p] = true
	}
	files := http.FileServer(http.Dir("/web"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "127.0.0.1:") || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) {
			http.Error(w, "local access only", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		route := r.URL.Path
		if route == "/healthz" && r.Method == "GET" {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			w.Header().Set("Content-Type", "application/json")
			ok := s.MongoClient.Ping(ctx, nil) == nil && s.RedisClient.Ping(ctx).Err() == nil
			if !ok {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			fmt.Fprintf(w, `{"ok":%t,"mode":"local-console","revision":%q}`, ok, revision)
			return
		}
		if strings.HasPrefix(route, "/api/") {
			key := strings.TrimPrefix(route, "/api/v1/")
			var fn http.HandlerFunc
			switch r.Method {
			case "POST":
				fn = api[key]
			case "GET":
				fn = get[key]
			}
			if fn == nil || r.URL.RawQuery != "" {
				http.NotFound(w, r)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
			fn(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			http.NotFound(w, r)
			return
		}
		if pages[route] {
			http.ServeFile(w, r, "/web/index.html")
		} else {
			if path.Clean(route) != route || path.Ext(route) == "" {
				http.NotFound(w, r)
				return
			}
			files.ServeHTTP(w, r)
		}
	})
}
