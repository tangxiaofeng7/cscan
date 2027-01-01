package logic

import (
	"context"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOpenRecordProjectionPrivacy(t *testing.T) {
	const public = "https://ref.invalid/help?q=42"
	const private = "https://reader:Fixture@ref.invalid/help?%74oken=Fixture&q=42"
	row := model.Vul{
		Url: private, References: []string{public, private, "https://%zz?password=Fixture"},
		VulName: "Stored note", Remediation: "Review password=Fixture", Tags: []string{"http", "apiKey=Fixture"},
	}
	got := toOpenVul(row)
	require.Equal(t, "https://ref.invalid/help?%74oken=<redacted>&q=42", got.Url)
	require.Equal(t, []string{public, got.Url, logprivacy.Omitted}, got.References)
	require.Equal(t, []string{"http", logprivacy.Omitted}, got.Tags)
	require.Equal(t, logprivacy.Omitted, got.Remediation)
	require.Equal(t, row.VulName, got.VulName)
	require.Equal(t, private, row.References[1])
	require.Equal(t, "apiKey=Fixture", row.Tags[1])
	require.Nil(t, toOpenVul(model.Vul{}).References)
	require.Equal(t, []string{}, toOpenVul(model.Vul{References: []string{}}).References)
}

func TestOpenInventoryProjectionPrivacy(t *testing.T) {
	asset := model.Asset{
		Title: "Stored title", Labels: []string{"team", "token=Fixture"},
		App: []string{"ordinary"}, Fingerprints: []string{"password=Fixture"},
	}
	view := toOpenAsset(asset)
	require.Equal(t, asset.Title, view.Title)
	require.Equal(t, []string{"team", logprivacy.Omitted}, view.Labels)
	require.Equal(t, []string{logprivacy.Omitted}, view.Fingerprints)
	view.App[0] = "changed"
	require.Equal(t, "ordinary", asset.App[0])
	require.Equal(t, "token=Fixture", asset.Labels[1])
	require.Equal(t, "password=Fixture", asset.Fingerprints[0])

	cert := &model.Cert{
		Subject:      model.CertNameInfo{CommonName: "record.invalid", OrgUnit: "password=Fixture"},
		SANs:         []string{"record.invalid", "apiKey=Fixture"},
		Fingerprints: map[string]string{"sha256": "0012", "token": "Fixture", "other": "secret=Fixture"},
	}
	detail := toOpenCert(cert)
	require.Equal(t, "record.invalid", detail.Subject.CommonName)
	require.Equal(t, logprivacy.Omitted, detail.Subject.OrgUnit)
	require.Equal(t, []string{"record.invalid", logprivacy.Omitted}, detail.SANs)
	require.Equal(t, map[string]string{"sha256": "0012", "other": logprivacy.Omitted}, detail.Fingerprints)
	require.Equal(t, "apiKey=Fixture", cert.SANs[1])
	require.Equal(t, "Fixture", cert.Fingerprints["token"])
	require.Equal(t, "secret=Fixture", cert.Fingerprints["other"])
	require.Nil(t, toOpenCert(&model.Cert{}).Fingerprints)
	require.Nil(t, toOpenCert(nil))
}

func TestStoredRecordReadMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	service := &svc.ServiceContext{MongoDB: db}
	check := func(ctx context.Context, id string, code int) {
		t.Helper()
		got, err := NewVulDetailLogic(ctx, service).VulDetail(&types.VulDetailReq{Id: id})
		require.NoError(t, err)
		require.EqualValues(t, code, got.Code)
	}
	id := primitive.NewObjectID().Hex()
	check(ctx, "bad-id", 400)
	check(ctx, id, 404)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	check(stopped, id, 503)
}
