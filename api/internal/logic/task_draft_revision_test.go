package logic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMainTaskDraftTags(t *testing.T) {
	id := primitive.NewObjectID()
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("preserve legacy blanks without accepting more", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		for _, tc := range []struct {
			next []string
			code int
		}{
			{[]string{"　", "复核"}, 0},
			{[]string{"复核"}, 0},
			{[]string{}, 0},
			{[]string{"　", "　"}, 400},
			{[]string{" "}, 400},
			{[]string{""}, 400},
		} {
			mt.ClearEvents()
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: "status", Value: "CREATED"}, {Key: "tags", Value: bson.A{"　", "原标签"}}}))
			if tc.code == 0 {
				mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}))
			}
			req := &types.MainTaskUpdateReq{Id: id.Hex(), DraftRevision: new(int64), Tags: tc.next}
			resp, err := NewMainTaskUpdateLogic(mt.Context(), s).MainTaskUpdate(req)
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			events := mt.GetAllStartedEvents()
			if tc.code != 0 {
				require.Len(mt, events, 1)
				require.Equal(mt, "find", events[0].CommandName)
				continue
			}
			require.Len(mt, events, 2)
			var tags []string
			require.NoError(mt, events[1].Command.Lookup("updates", "0", "u", "$set", "tags").Unmarshal(&tags))
			require.Equal(mt, tc.next, tags)
		}
	})
}

func TestMainTaskDraftName(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("trim a supplied name and preserve an omitted name", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		id := primitive.NewObjectID()
		logic := NewMainTaskUpdateLogic(mt.Context(), s)
		for _, tc := range []struct {
			extra string
			want  string
			code  int
		}{
			{"", "", 0},
			{`,"name":""`, "", 0},
			{`,"name":"  \t\n　"`, "", 400},
			{`,"name":"　季度  复核 \t"`, "季度  复核", 0},
		} {
			mt.ClearEvents()
			body := `{"id":"` + id.Hex() + `","draftRevision":0,"tags":["review"]` + tc.extra + `}`
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			var req types.MainTaskUpdateReq
			require.NoError(mt, httpx.Parse(r, &req))
			if tc.code == 0 {
				mt.AddMockResponses(
					mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch,
						bson.D{{Key: "_id", Value: id}, {Key: "status", Value: "CREATED"}, {Key: "name", Value: "原名称"}}),
					mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}),
				)
			}
			resp, err := logic.MainTaskUpdate(&req)
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code, resp.Msg)
			events := mt.GetAllStartedEvents()
			if tc.code != 0 {
				require.Contains(mt, resp.Msg, "任务名称")
				require.Empty(mt, events)
				continue
			}
			require.Len(mt, events, 2)
			set := events[1].Command.Lookup("updates", "0", "u", "$set").Document()
			require.Equal(mt, "review", set.Lookup("tags", "0").StringValue())
			if tc.want == "" {
				require.Zero(mt, set.Lookup("name").Type)
			} else {
				require.Equal(mt, tc.want, set.Lookup("name").StringValue())
			}
		}
	})
}

func TestMainTaskDraftRevision(t *testing.T) {
	id := primitive.NewObjectID()
	parse := func(extra string) types.MainTaskUpdateReq {
		t.Helper()
		body := `{"id":"` + id.Hex() + `","name":"renamed"` + extra + `}`
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.MainTaskUpdateReq
		require.NoError(t, httpx.Parse(r, &req))
		return req
	}
	legacy := parse("")
	first := parse(`,"draftRevision":0`)
	second := parse(`,"draftRevision":1`)
	// 标签未传时保留，显式空数组才清空。验证 HTTP 解析器的行为。
	require.Nil(t, first.Tags)
	require.Equal(t, []string{}, parse(`,"draftRevision":0,"tags":[]`).Tags)
	require.Nil(t, legacy.DraftRevision)
	require.NotNil(t, first.DraftRevision)
	require.Zero(t, *first.DraftRevision)
	require.NotNil(t, second.DraftRevision)
	require.EqualValues(t, 1, *second.DraftRevision)

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("stale edits fail even when the draft status stays unchanged", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		read := func(revision int64) bson.D {
			doc := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: "CREATED"}}
			if revision > 0 {
				doc = append(doc, bson.E{Key: "draft_revision", Value: revision})
			}
			return mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, doc)
		}
		for _, revision := range []int64{0, 1} {
			mt.AddMockResponses(read(revision))
			detail, err := NewMainTaskDetailLogic(mt.Context(), s).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Zero(mt, detail.Code)
			data, err := json.Marshal(detail.Data)
			require.NoError(mt, err)
			var fields map[string]any
			require.NoError(mt, json.Unmarshal(data, &fields))
			require.Equal(mt, float64(revision), fields["draftRevision"])
		}
		mt.ClearEvents()
		res, err := NewMainTaskUpdateLogic(mt.Context(), s).MainTaskUpdate(&legacy)
		require.NoError(mt, err)
		require.Equal(mt, 409, res.Code)
		require.Empty(mt, mt.GetAllStartedEvents())
		for _, tc := range []struct {
			req      types.MainTaskUpdateReq
			current  int64
			write    bool
			matched  int
			wantCode int
		}{
			{first, 0, true, 1, 0},    // Existing draft with no revision field.
			{first, 1, false, 0, 409}, // Explicit zero is stale, not an omitted revision.
			{second, 1, true, 0, 409}, // Concurrent save after this request's initial read.
			{second, 1, true, 1, 0},
			{second, 2, false, 0, 409},
		} {
			mt.ClearEvents()
			mt.AddMockResponses(read(tc.current))
			if tc.write {
				mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: tc.matched}, bson.E{Key: "nModified", Value: tc.matched}))
			}
			res, err := NewMainTaskUpdateLogic(mt.Context(), s).MainTaskUpdate(&tc.req)
			require.NoError(mt, err)
			require.Equal(mt, tc.wantCode, res.Code, res.Msg)
			events := mt.GetAllStartedEvents()
			if !tc.write {
				require.Len(mt, events, 1)
				require.Equal(mt, "find", events[0].CommandName)
				continue
			}
			require.Len(mt, events, 2)
			require.Equal(mt, "update", events[1].CommandName)
			op := events[1].Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, op.Lookup("q", "_id").ObjectID())
			require.Equal(mt, "CREATED", op.Lookup("q", "status").StringValue())
			require.True(mt, op.Lookup("q", "archived", "$ne").Boolean())
			if tc.current == 0 {
				require.Zero(mt, op.Lookup("q", "$or", "0", "draft_revision").AsInt64())
				require.False(mt, op.Lookup("q", "$or", "1", "draft_revision", "$exists").Boolean())
			} else {
				require.Equal(mt, tc.current, op.Lookup("q", "draft_revision").AsInt64())
			}
			require.EqualValues(mt, 1, op.Lookup("u", "$inc", "draft_revision").AsInt64())
			require.Zero(mt, op.Lookup("u", "$set", "draft_revision").Type)
		}
	})
}
