// Command artexfixture supplies only the three requests used by TestDockerARTEX.
// It runs on the disposable internal bridge, without a published port.
package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	_ "github.com/lib/pq"
)

func fixture(password string, companies func(*http.Request) (string, error)) http.Handler {
	var mu sync.Mutex
	var token string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/status", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"initialized": token != ""})
	})
	mux.HandleFunc("POST /api/auth/init", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Password string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if token != "" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if password == "" || body.Password != password {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		token = rand.Text()
		_ = json.NewEncoder(w).Encode(map[string]string{"token": token})
	})
	mux.HandleFunc("GET /api/companies", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		allowed := token != "" && r.Header.Get("Authorization") == "Bearer "+token
		mu.Unlock()
		if !allowed {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, err := companies(r)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	return mux
}

func main() {
	password := os.Getenv("LAB_PASSWORD")
	if password == "" || os.Getenv("CSCAN_DOCKER_LAB") != "1" {
		log.Fatal("requires a disposable Docker test network")
	}
	db, err := sql.Open("postgres", os.Getenv("ARTEX_PG_DSN"))
	if err != nil {
		log.Fatal("fixture database unavailable")
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE fixture_companies (name text NOT NULL)"); err != nil {
		log.Fatal("cannot initialize fresh company table")
	}
	h := fixture(password, func(r *http.Request) (string, error) {
		var body string
		err := db.QueryRowContext(r.Context(), "SELECT COALESCE(json_agg(c), '[]') FROM fixture_companies c").Scan(&body)
		return body, err
	})
	server := http.Server{Addr: ":8787", Handler: h, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
