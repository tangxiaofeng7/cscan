package logic

import (
	"fmt"
	"sync"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestNotifyCreateCannotOverwriteExisting(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	previous := &model.NotifyConfig{Name: "old", Provider: "smtp", Config: `{"server":"old.invalid","password":"old"}`, Status: "disable"}
	require.NoError(t, s.NotifyConfigModel.Insert(ctx, previous))
	res, err := NewNotifyConfigSaveLogic(ctx, s).NotifyConfigSave(&types.NotifyConfigSaveReq{
		Provider: "smtp", Name: "new", Config: `{"server":"new.invalid","password":"different"}`,
	})
	require.NoError(t, err)
	require.Equal(t, 409, res.Code)
	docs, err := s.NotifyConfigModel.FindAll(ctx)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, previous.Config, docs[0].Config)
	require.Equal(t, previous.Status, docs[0].Status)
	require.Equal(t, previous.Id, docs[0].Id)
}

func TestNotifyConcurrentCreate(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	const n = 12
	start := make(chan struct{})
	accepted := make(chan string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			name := fmt.Sprint("config-", i)
			res, err := NewNotifyConfigSaveLogic(ctx, s).NotifyConfigSave(&types.NotifyConfigSaveReq{
				Name: name, Provider: "smtp", Config: `{"server":"host.invalid","password":"private"}`,
			})
			switch {
			case err != nil:
				t.Error(err)
			case res.Code == 0:
				accepted <- name
			case res.Code != 409:
				t.Errorf("unexpected code %d", res.Code)
			}
		})
	}
	close(start)
	wg.Wait()
	close(accepted)
	require.Len(t, accepted, 1)
	docs, err := s.NotifyConfigModel.FindAll(ctx)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, <-accepted, docs[0].Name)
}

func TestNotifyStaleFormCannotChangeOrDelete(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	doc := &model.NotifyConfig{Name: "legacy", Provider: "smtp", Config: `{"server":"old.invalid","password":"private"}`}
	require.NoError(t, s.NotifyConfigModel.Insert(ctx, doc))
	second := &model.NotifyConfig{Name: "second", Provider: "smtp", Config: doc.Config}
	require.NoError(t, s.NotifyConfigModel.Insert(ctx, second))
	save := NewNotifyConfigSaveLogic(ctx, s)
	originalRevision := doc.EditRevision()
	edit := &types.NotifyConfigSaveReq{Id: doc.Id.Hex(), Revision: originalRevision, Provider: doc.Provider, Name: "first", Config: maskNotifyConfigSensitive(doc.Config)}
	first, err := save.NotifyConfigSave(edit)
	require.NoError(t, err)
	require.Zero(t, first.Code)
	edit.Name = "stale"
	stale, err := save.NotifyConfigSave(edit)
	require.NoError(t, err)
	require.Equal(t, 409, stale.Code)
	del := NewNotifyConfigDeleteLogic(ctx, s)
	req := &types.NotifyConfigDeleteReq{Id: doc.Id.Hex(), Revision: originalRevision}
	result, err := del.NotifyConfigDelete(req)
	require.NoError(t, err)
	require.Equal(t, 409, result.Code)
	got, err := s.NotifyConfigModel.FindById(ctx, doc.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, "first", got.Name)
	require.Equal(t, model.StatusEnable, got.Status)
	require.NotEmpty(t, got.Revision)
	require.NotEqual(t, originalRevision, got.Revision)
	req.Revision = got.EditRevision()
	result, err = del.NotifyConfigDelete(req)
	require.NoError(t, err)
	require.Zero(t, result.Code)
	docs, err := s.NotifyConfigModel.FindAll(ctx)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, second.Id, docs[0].Id)
}

func TestNotifyDraftStatusMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	store := model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	s.NotifyConfigModel = store
	doc := &model.NotifyConfig{Provider: "smtp", Config: "{}", Status: model.StatusDisable}
	require.NoError(t, store.Insert(ctx, doc))
	save := NewNotifyConfigSaveLogic(ctx, s)
	edit := &types.NotifyConfigSaveReq{
		Id: doc.Id.Hex(), Revision: doc.EditRevision(), Provider: doc.Provider,
		Config: "{}", KeepConfig: true, Name: "renamed",
	}
	resp, err := save.NotifyConfigSave(edit)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	got, err := store.FindById(ctx, doc.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, model.StatusDisable, got.Status)
	require.Equal(t, edit.Name, got.Name)
	edit.Revision, edit.Status = got.EditRevision(), "unknown"
	resp, err = save.NotifyConfigSave(edit)
	require.NoError(t, err)
	require.Equal(t, 400, resp.Code)
	got, err = store.FindById(ctx, doc.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, edit.Revision, got.EditRevision())
}

func TestNotifyListMasksCompleteSecrets(t *testing.T) {
	for _, raw := range []string{
		`{"password":"sensitive","secret":"sensitive","BotToken":"sensitive","api_key":"sensitive"}`,
		`{"webhookUrl":"https://example.invalid/sensitive","URL":"sensitive","headers":{"Authorization":"sensitive"},"bodyTemplate":"sensitive"}`,
		`{"password":"sensitive"`,
	} {
		masked := maskNotifyConfigSensitive(raw)
		require.NotContains(t, masked, "sensitive")
		require.NotContains(t, masked, "se****ve")
	}
}
