package worker

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestWorkerLogFilterBeforeLimit(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for name, export := range map[string]bool{"history": false, "export": true} {
		for _, tc := range []struct {
			kind, params, pattern string
			negated               bool
		}{
			{"default", "", "^DEBUG$", true},
			{"level", `,"level":"error"`, `^error\z`, false},
			{"debug", `,"level":"DEBUG"`, `^DEBUG\z`, false},
			{"all", `,"includeDebug":true`, "", false},
		} {
			mt.Run(name+"_"+tc.kind, func(mt *mtest.T) {
				logRequest(mt, export, `{"worker":"one","limit":2`+tc.params+`}`,
					mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch))
				events := mt.GetAllStartedEvents()
				require.Len(mt, events, 1)
				cmd := events[0].Command
				filter := cmd.Lookup("filter").Document()
				require.Equal(mt, "one", filter.Lookup("worker").StringValue())
				if !export {
					require.EqualValues(mt, 2, cmd.Lookup("limit").AsInt64())
				}
				if tc.pattern == "" {
					require.Zero(mt, filter.Lookup("level").Type)
					return
				}
				path := []string{"level"}
				if tc.negated {
					path = append(path, "$not")
				}
				pattern, options, ok := filter.Lookup(path...).RegexOK()
				require.True(mt, ok)
				require.Equal(mt, tc.pattern, pattern)
				require.Equal(mt, "i", options)
			})
		}
	}
}
