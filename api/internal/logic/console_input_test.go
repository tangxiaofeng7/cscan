package logic

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// A bad request must be rejected before the first database command, even
// when the database would accept a write.
func rejectBeforeStorage(t *testing.T) *svc.ServiceContext {
	t.Helper()
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock).ShareClient(true))
	db := mt.Client.Database("input_fixture")
	s := &svc.ServiceContext{MongoClient: mt.Client, MongoDB: db, ProfileModel: model.NewTaskProfileModel(db)}
	s.Config.Mongo.DbName = db.Name()
	mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse())
	t.Cleanup(func() { require.Empty(t, mt.GetAllStartedEvents()) })
	return s
}

func TestInventorySearchWhitespace(t *testing.T) {
	filter := func(query string) any {
		return newInventoryLogic().buildInventoryFilter(&types.AssetInventoryReq{Query: query})
	}
	require.NotEqual(t, filter(""), filter("a.b c"))
	require.Equal(t, filter(""), filter("\n　\t"))
	require.Equal(t, filter("a.b c"), filter(" \ta.b c　"))
}

func TestBrandingLogoValidation(t *testing.T) {
	s := rejectBeforeStorage(t)
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	pixels := base64.StdEncoding.EncodeToString(buf.Bytes())
	for _, good := range []string{
		"https://example.invalid/logo.png", "data:image/png;base64," + pixels,
		`data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%2F%3E`,
	} {
		require.True(t, validBrandingLogo(good))
	}
	for _, bad := range []string{
		"data:image/png;base64,AA==", "data:image/jpeg;base64," + pixels,
		"data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()[:36]),
		"data:image/svg+xml,%3Chtml%2F%3E", "data:image/svg+xml,broken", "https://",
	} {
		res, err := NewBrandingConfigSaveLogic(t.Context(), s).BrandingConfigSave(&types.BrandingConfigSaveReq{LogoData: bad})
		require.Error(t, err)
		require.Nil(t, res)
	}
}

func TestTaskProfileAndChunkParameters(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, req := range []types.TaskProfileSaveReq{
		{Name: "　", Config: "{\"sample\":true}"},
		{Name: "sample", Config: "null"}, {Name: "sample", Config: "["}, {Name: "sample", Config: "{}"},
	} {
		res, err := NewTaskProfileSaveLogic(t.Context(), s).TaskProfileSave(&req)
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
	_, redis := workerStatusFixture(t)
	result, err := NewChunkProgressLogic(t.Context(), redis).ChunkProgress(&types.ChunkProgressReq{TaskId: " \t"})
	require.NoError(t, err)
	require.Equal(t, 400, result.Code)
}

func TestTaskDetailsRejectMalformedID(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, id := range []string{"", "  ", "abc", strings.Repeat("x", 24)} {
		res, err := NewMainTaskDetailLogic(t.Context(), s).MainTaskDetail(&types.MainTaskDetailReq{Id: id})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
}

func TestCreateRejectsEmptyTags(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, tag := range []string{"", " ", "\t　"} {
		res, err := NewMainTaskCreateLogic(t.Context(), s).MainTaskCreate(&types.MainTaskCreateReq{
			Target: "example.invalid", Tags: []string{"fixture", tag}, SaveAsDraft: true,
		})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
		require.Contains(t, res.Msg, "标签")
	}
}

func TestCreateRejectsCommentOnlyScope(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, target := range []string{"\t　", "# comment", "\n　# note\r\n# more\n"} {
		res, err := NewMainTaskCreateLogic(t.Context(), s).MainTaskCreate(&types.MainTaskCreateReq{Target: target, SaveAsDraft: true})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
		require.Contains(t, res.Msg, "目标")
	}
}

func TestDispositionFailurePrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("storage unavailable", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer s.QueryCache.Stop()
		s.QueryCache.Set("dashboard_summary", 1)
		s.QueryCache.Set("vul_stat", 1)
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetVulModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-storage.invalid"}))
		res, err := NewVulUpdateStatusLogic(mt.Context(), s).VulUpdateStatus(&types.VulUpdateStatusReq{
			Ids: []string{primitive.NewObjectID().Hex()}, Status: model.VulStatusFixed,
		})
		require.NoError(mt, err)
		require.Equal(mt, "update", mt.GetStartedEvent().CommandName)
		require.Equal(mt, 500, res.Code)
		require.Zero(mt, res.Updated)
		require.NotContains(mt, res.Msg, "private-storage")
		require.False(mt, s.QueryCache.Exists("dashboard_summary"))
		require.False(mt, s.QueryCache.Exists("vul_stat"))
	})
}

func TestSharedThemeInput(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, req := range []types.ThemeConfigSaveReq{
		{Theme: "unknown", ThemeStyle: "classic"},
		{Theme: "dark", ThemeStyle: "fantastic:{"},
		{Theme: "system", ThemeStyle: "fantastic:[]"},
		{Theme: "light", ThemeStyle: "fantastic:{\"sample\":\"" + strings.Repeat("x", 8192) + "\"}"},
		{Theme: "light", ThemeStyle: strings.Repeat("x", 8192)},
	} {
		res, err := NewThemeConfigSaveLogic(t.Context(), s).ThemeConfigSave(&req)
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
}

func TestSettingsValidationSuccess(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("current and legacy formats", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoClient: mt.Client}
		s.Config.Mongo.DbName = mt.DB.Name()
		for _, style := range []string{"classic", "fantastic", "fantastic:{\"light\":{\"color\":\"green\"}}"} {
			mt.AddMockResponses(reportCursor("system_config"), mtest.CreateSuccessResponse())
			res, err := NewThemeConfigSaveLogic(mt.Context(), s).ThemeConfigSave(&types.ThemeConfigSaveReq{Theme: "system", ThemeStyle: style})
			require.NoError(mt, err)
			require.Zero(mt, res.Code)
			require.Equal(mt, style, res.Config.ThemeStyle)
		}
		mt.AddMockResponses(reportCursor("system_config"), mtest.CreateSuccessResponse())
		ports := []int{1, 65535}
		res, err := NewHighRiskFilterConfigSaveLogic(mt.Context(), s).HighRiskFilterConfigSave(&types.HighRiskFilterConfigSaveReq{HighRiskPorts: ports})
		require.NoError(mt, err)
		require.Zero(mt, res.Code)
		require.Equal(mt, ports, res.Config.HighRiskPorts)
	})
}

func TestNotificationPortFilter(t *testing.T) {
	s := rejectBeforeStorage(t)
	for _, ports := range [][]int{{0}, {-1}, {65536}, {1, 65535, 1}} {
		res, err := NewHighRiskFilterConfigSaveLogic(t.Context(), s).HighRiskFilterConfigSave(
			&types.HighRiskFilterConfigSaveReq{HighRiskPorts: ports})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
}
