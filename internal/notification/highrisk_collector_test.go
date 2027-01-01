package notification

import (
	"context"
	"slices"
	"testing"
	"time"

	"cscan/pkg/notify"
	"cscan/pkg/testdb"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTaskNotificationLabelsMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database("cscan_test_notify_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(ctx); err != nil {
			t.Error(err)
		}
		if err := client.Disconnect(ctx); err != nil {
			t.Error(err)
		}
	})
	_, err = db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"taskId": "current", "port": 443, "app": bson.A{"Nginx:1.2[httpx]", "Nginx[local]", " ", "[empty]"}, "fingerprints": bson.A{"Legacy[old]"}},
		bson.M{"taskId": "current", "port": 443, "app": bson.A{"Nginx[httpx]", "Vue.js"}},
		bson.M{"taskId": "other", "port": 444, "app": bson.A{"Other"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	for _, tc := range []struct {
		name         string
		filter, want []string
	}{
		{"fpExact", []string{"nginx[httpx]"}, []string{"Nginx"}},
		{"fpPlain", []string{"nginx", "Nginx", "Vue.js"}, []string{"Nginx", "Vue.js"}},
		{"oldAndNew", []string{" LEGACY ", "NGINX"}, []string{"Legacy", "Nginx"}},
		{"otherTaskAndEmpty", []string{"Other", " ", "[empty]", "ginx"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := &notify.HighRiskFilter{Enabled: true, HighRiskFingerprints: tc.filter, NewRiskNotify: &off, FixedNotify: &off}
			info := collectHighRiskInfo(ctx, db, "current", []notify.ConfigItem{{HighRiskFilter: filter}})
			got := info.HighRiskFingerprints
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("labels = %q, want %q", got, tc.want)
			}
		})
	}
	filter := &notify.HighRiskFilter{Enabled: true, HighRiskFingerprints: []string{"nginx"}, HighRiskPorts: []int{443, 444}, NewRiskNotify: &off, FixedNotify: &off}
	info := collectHighRiskInfo(ctx, db, "current", []notify.ConfigItem{{HighRiskFilter: filter}})
	if !slices.Equal(info.HighRiskPorts, []int{443}) || !slices.Equal(info.HighRiskFingerprints, []string{"Nginx"}) {
		t.Fatalf("combined filter: %+v", info)
	}
}
