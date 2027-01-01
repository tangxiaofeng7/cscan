// Package testdb supplies disposable MongoDB databases for integration tests.
package testdb

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const direct = "/?directConnection=true"

// URI and Port keep their separate opt-ins, but must agree when both are set.
func URI(t testing.TB) string {
	t.Helper()
	uri := os.Getenv("CSCAN_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("CSCAN_TEST_MONGO_URI not set, skip MongoDB test")
	}
	return settings(t, uri, os.Getenv("CSCAN_TEST_MONGO_PORT")).uri
}

// Port returns a decimal port for tests that connect directly to 127.0.0.1.
func Port(t testing.TB) string {
	t.Helper()
	port := os.Getenv("CSCAN_TEST_MONGO_PORT")
	if port == "" {
		t.Skip("CSCAN_TEST_MONGO_PORT not set, skip MongoDB test")
	}
	return settings(t, os.Getenv("CSCAN_TEST_MONGO_URI"), port).port
}

type mongoSettings struct {
	uri, port string
}

func settings(t testing.TB, uri, port string) mongoSettings {
	t.Helper()
	cfg, err := parseSettings(uri, port)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func parseSettings(uri, port string) (mongoSettings, error) {
	var cfg mongoSettings
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return mongoSettings{}, errors.New("CSCAN_TEST_MONGO_PORT must be a decimal port from 1 to 65535")
		}
		cfg.port = strconv.FormatUint(n, 10)
	}
	if uri != "" {
		host, ok := strings.CutPrefix(strings.TrimSuffix(uri, direct), "mongodb://")
		endpoint, err := netip.ParseAddrPort(host)
		if !ok || err != nil || !endpoint.Addr().IsLoopback() || endpoint.Addr().Zone() != "" || endpoint.Port() == 0 {
			return mongoSettings{}, errors.New("CSCAN_TEST_MONGO_URI must specify a single loopback IP and port")
		}
		if cfg.port != "" && endpoint.String() != "127.0.0.1:"+cfg.port {
			return mongoSettings{}, errors.New("CSCAN_TEST_MONGO_URI and CSCAN_TEST_MONGO_PORT must refer to the same 127.0.0.1 endpoint")
		}
		// Pin a direct connection so the driver can't discover other servers.
		cfg.uri = "mongodb://" + endpoint.String() + direct
	}
	return cfg, nil
}

// Open never uses a default server or a caller-provided database name.
func Open(t testing.TB) *mongo.Database {
	t.Helper()
	return open(t, URI(t))
}

// OpenPort also returns the direct URI for tests that create a second client.
func OpenPort(t testing.TB) (*mongo.Database, string) {
	t.Helper()
	uri := "mongodb://127.0.0.1:" + Port(t) + direct
	return open(t, uri), uri
}

func open(t testing.TB, uri string) *mongo.Database {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("connect MongoDB: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Disconnect(ctx); err != nil {
			t.Errorf("disconnect MongoDB: %v", err)
		}
	})
	if err := client.Ping(ctx, nil); err != nil {
		t.Fatalf("ping MongoDB: %v", err)
	}

	// MongoDB names are limited to 63 bytes. Random IDs also isolate concurrent runs.
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.Drop(ctx); err != nil {
			t.Errorf("drop temporary database: %v", err)
		}
	})
	return db
}
