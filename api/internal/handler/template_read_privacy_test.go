package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredTemplateReadPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.ScanTemplateModel = model.NewScanTemplateModel(a.s.MongoDB)
	for _, role := range []*model.Role{
		{Name: "template-reader", MenuPaths: []string{model.MenuScanTemplate}},
		{Name: "template-limited", MenuPaths: []string{"/dashboard"}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	_, admin := a.account(t, "template-admin", model.RoleSuperadmin)
	_, reader := a.account(t, "template-viewer", "template-reader")
	_, limited := a.account(t, "template-limited", "template-limited")

	// 每条受限记录只有一个敏感字段，均不含可执行内容。
	const private = "private-template-term"
	const secret = "token=" + private
	note := func(name string) model.ScanTemplate {
		return model.ScanTemplate{
			Id: primitive.NewObjectID(), Name: name, Description: "Ordinary note",
			Category: "records", Tags: []string{"archive"}, Config: "{}", UseCount: 7,
		}
	}
	safe := note("Archive [A]")
	config, name, description := note("Config"), note(secret+"-name"), note("Description")
	config.Category, config.Tags = "hidden-only", []string{"hidden-facet"}
	config.Config = `{"token":"` + private + `-config"}`
	description.Description = secret + "-description"
	category, tag := note("Category"), note("Tag")
	category.Category = secret + "-category"
	tag.Tags = []string{secret + "-tag"}
	restricted := []model.ScanTemplate{config, name, description, category, tag}
	docs := []any{safe}
	for _, row := range restricted {
		docs = append(docs, row)
	}
	coll := a.s.MongoDB.Collection("scan_template")
	_, err := coll.InsertMany(ctx, docs)
	require.NoError(t, err)
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(ctx, &rows))
		return rows
	}
	before := snapshot(t)
	require.Len(t, before, len(docs))

	type item struct {
		ID, Name, Description, Category, Config string
		Tags                                    []string
		Restricted                              bool
	}
	type response struct {
		List             []item
		Total            int
		Data             *item
		Categories, Tags []string
	}
	check := func(t *testing.T, token, action string, body any, status, code int) response {
		t.Helper()
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, "/api/v1/task/template/"+action, body, status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(private)), "private template field returned by %s", action)
		var reply response
		require.NoError(t, json.Unmarshal(raw, &reply))
		if code != 0 {
			require.Empty(t, reply)
			require.False(t, bytes.Contains(raw, []byte(safe.Name)), "denial returned stored data")
		}
		after := snapshot(t)
		require.Len(t, after, len(before))
		for i := range before {
			require.True(t, bytes.Equal(before[i], after[i]), "request changed a stored template or its use count")
		}
		t.Logf("POST /api/v1/task/template/%s http=%d business=%d", action, status, code)
		return reply
	}
	want := item{ID: safe.Id.Hex(), Name: safe.Name, Description: safe.Description, Category: safe.Category, Tags: safe.Tags, Config: "{}"}
	byID := func(id string) bson.M { return bson.M{"id": id} }
	for _, tc := range []struct {
		action string
		body   bson.M
	}{
		{"list", bson.M{}}, {"categories", bson.M{}}, {"detail", byID(safe.Id.Hex())},
		{"use", byID(config.Id.Hex())},
	} {
		check(t, "", tc.action, tc.body, 401, 401)
		check(t, limited, tc.action, tc.body, 403, 403)
	}
	for _, who := range []struct{ name, token string }{{"admin", admin}, {"reader", reader}} {
		t.Run(who.name, func(t *testing.T) {
			read := func(action string, body bson.M, code int) response {
				t.Helper()
				return check(t, who.token, action, body, 200, code)
			}
			page := read("list", bson.M{}, 0)
			require.Equal(t, len(docs), page.Total)
			require.Len(t, page.List, len(docs))
			seen := make(map[string]item)
			for _, row := range page.List {
				seen[row.ID] = row
			}
			require.Equal(t, want, seen[safe.Id.Hex()])
			for _, stored := range restricted {
				row, ok := seen[stored.Id.Hex()]
				require.True(t, ok)
				require.True(t, row.Restricted)
				require.Empty(t, row.Config)
			}

			// 隐藏字段不能通过搜索条数泄露，普通符号按字面文本搜索。
			hidden := read("list", bson.M{"keyword": private}, 0)
			require.Zero(t, hidden.Total)
			require.Empty(t, hidden.List)
			literal := read("list", bson.M{"keyword": "["}, 0)
			require.Equal(t, 1, literal.Total)
			require.Equal(t, []item{want}, literal.List)
			facets := read("categories", bson.M{}, 0)
			require.Contains(t, facets.Categories, safe.Category)
			require.Contains(t, facets.Tags, safe.Tags[0])
			require.NotContains(t, facets.Categories, config.Category)
			require.NotContains(t, facets.Tags, config.Tags[0])
			require.Zero(t, read("list", bson.M{"category": config.Category}, 0).Total)
			require.Zero(t, read("list", bson.M{"tags": config.Tags}, 0).Total)

			require.Equal(t, &want, read("detail", byID(safe.Id.Hex()), 0).Data)
			read("detail", byID("invalid-id"), 400)
			read("detail", byID(primitive.NilObjectID.Hex()), 400)
			read("detail", byID(primitive.NewObjectID().Hex()), 404)
			// 仅验证拒绝访问受限记录，不调用普通记录的使用接口。
			for _, stored := range restricted {
				read("detail", byID(stored.Id.Hex()), 403)
				read("use", byID(stored.Id.Hex()), 403)
			}
		})
	}
}
