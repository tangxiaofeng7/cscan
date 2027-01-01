package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTokenUsageCannotRewind(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewUserTokenModel(db)
	token := &UserToken{UserId: primitive.NewObjectID(), TokenHash: "usage"}
	require.NoError(t, m.Insert(ctx, token))
	latest := token.UpdateTime.Add(-time.Minute).Truncate(time.Millisecond)
	require.NoError(t, m.UpdateLastUsed(ctx, token.Id, "2001:db8::1", latest))
	require.NoError(t, m.UpdateLastUsed(ctx, token.Id, "192.0.2.1", latest.Add(-time.Minute)))
	got, err := m.FindByIdAndUserId(ctx, token.Id, token.UserId)
	require.NoError(t, err)
	require.NotNil(t, got.LastUsedAt)
	require.True(t, got.LastUsedAt.Equal(latest))
	require.Equal(t, "2001:db8::1", got.LastUsedIP)
	require.True(t, got.UpdateTime.Equal(token.UpdateTime.Truncate(time.Millisecond)))
	require.NoError(t, m.UpdateLastUsed(ctx, token.Id, "", latest.Add(2*time.Minute)))
	got, err = m.FindByIdAndUserId(ctx, token.Id, token.UserId)
	require.NoError(t, err)
	require.Empty(t, got.LastUsedIP)
	require.True(t, got.UpdateTime.Equal(latest.Add(2*time.Minute)))
}

func TestTokenDuplicateIsNotQuota(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewUserTokenModel(db)
	require.NoError(t, m.ensureTokenIndexes(ctx))
	first := &UserToken{UserId: primitive.NewObjectID(), TokenHash: "duplicate"}
	require.NoError(t, m.Insert(ctx, first))
	for _, duplicate := range []*UserToken{
		{UserId: first.UserId, TokenHash: first.TokenHash},
		{Id: first.Id, UserId: first.UserId, TokenHash: "different"},
	} {
		err := m.Insert(ctx, duplicate)
		require.True(t, mongo.IsDuplicateKeyError(err), "unexpected duplicate result: %v", err)
	}
}

func TestTokenSlotRaceAndRelease(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	models := []*UserTokenModel{NewUserTokenModel(db), NewUserTokenModel(client.Database(db.Name()))}
	for _, m := range models {
		require.NoError(t, m.ensureTokenIndexes(ctx))
	}
	uid := primitive.NewObjectID()
	m := models[0]
	create := func(name string, version int64) *UserToken {
		return &UserToken{TokenHash: name, UserId: uid, SessionVersion: version}
	}
	for i := range MaxTokensPerUser - 1 {
		require.NoError(t, m.Insert(ctx, create(fmt.Sprint(i), 0)))
	}
	const attempts = 12
	var disabled []*UserToken
	for i := range attempts {
		token := create(fmt.Sprintf("old-%d", i), 0)
		token.Status = StatusDisable
		require.NoError(t, m.Insert(ctx, token))
		disabled = append(disabled, token)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range attempts {
		wg.Go(func() {
			<-start
			var err error
			if i%2 == 0 {
				err = models[0].Insert(ctx, create(fmt.Sprintf("new-%d", i), 0))
			} else {
				_, err = models[1].EnableWithQuota(ctx, uid, 0,
					bson.M{"_id": disabled[i].Id, "user_id": uid, "status": StatusDisable},
					bson.M{"$set": bson.M{"status": StatusEnable}})
			}
			if err != nil && !errors.Is(err, ErrTokenQuota) {
				t.Errorf("unexpected race error: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	check := func(version int64, want int) {
		t.Helper()
		count, err := m.CountByUserId(ctx, uid, version)
		require.NoError(t, err)
		require.EqualValues(t, want, count)
	}
	check(0, MaxTokensPerUser)
	_, err = m.coll.UpdateOne(ctx, bson.M{"token_hash": "0"}, bson.M{"$set": bson.M{"expires_at": time.Now().Add(-time.Minute)}})
	require.NoError(t, err)
	require.NoError(t, models[1].Insert(ctx, create("replacement", 0)))
	check(0, MaxTokensPerUser)
	require.NoError(t, m.Insert(ctx, create("fresh", 1)))
	_, err = m.RevokeThroughVersion(ctx, uid, 0)
	require.NoError(t, err)
	check(0, 0)
	check(1, 1)
	list, err := m.FindByUserId(ctx, uid)
	require.NoError(t, err)
	require.NotEmpty(t, list)
	for _, doc := range list {
		require.Empty(t, doc.TokenHash)
	}
}

// TestGeneratePAT_PrefixAndUniqueness 验证：
//  1. token 总是以 `cscan_pat_` 前缀开头
//  2. 多次生成的 token 彼此不同（随机性）
func TestGeneratePAT_PrefixAndUniqueness(t *testing.T) {
	const n = 64
	set := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		tok, err := GeneratePAT()
		assert.NoError(t, err)
		assert.True(t, strings.HasPrefix(tok, PATPrefix), "token must start with %q, got %q", PATPrefix, tok)
		// 去掉前缀后应有足够长度（32 字节 base64url ≈ 43 字符）
		assert.Greater(t, len(tok), len(PATPrefix)+32)
		set[tok] = struct{}{}
	}
	assert.Equal(t, n, len(set), "all generated tokens must be unique")
}

// TestHashPAT_StableAndDistinct 验证同一明文 hash 稳定、不同明文 hash 不同
func TestHashPAT_StableAndDistinct(t *testing.T) {
	tok := "cscan_pat_abcdef1234567890"
	h1 := HashPAT(tok)
	h2 := HashPAT(tok)
	assert.Equal(t, h1, h2)

	// 与裸 sha256 一致
	sum := sha256.Sum256([]byte(tok))
	assert.Equal(t, hex.EncodeToString(sum[:]), h1)

	// 不同明文不同 hash
	h3 := HashPAT("cscan_pat_ZZZZZZZZZZZZZ")
	assert.NotEqual(t, h1, h3)
}

// TestPATPrefixOf 验证截取前 12 字符作为展示前缀
func TestPATPrefixOf(t *testing.T) {
	tok := "cscan_pat_abcdef"
	assert.Equal(t, "cscan_pat_ab", PATPrefixOf(tok))
	assert.Equal(t, "short", PATPrefixOf("short"), "短字符串原样返回")
}

// TestPATPrefixOf_HashNotReversibleFromPrefix 验证从前缀无法还原 hash
func TestPATPrefixOf_HashNotReversibleFromPrefix(t *testing.T) {
	tok := "cscan_pat_abcdefghijklmnop"
	prefix := PATPrefixOf(tok)
	hash := HashPAT(tok)
	assert.NotEqual(t, hash, HashPAT(prefix), "prefix 不应是完整 token 的 hash")
}

// 用 _ 表示忽略的内部变量
var _ = sha256.Size
