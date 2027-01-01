package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"cscan/api/internal/svc"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

type cronPrivacyFixture struct{ failure error }

func (r cronPrivacyFixture) RoundTrip(*http.Request) (*http.Response, error) {
	if r.failure != nil {
		return nil, r.failure
	}
	const body = `{"code":200,"data":{"total":0,"arr":[],"rest_quota":"fixture-private-quota"}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestCronProviderPrivacy(t *testing.T) {
	var logs bytes.Buffer
	transport, writer := http.DefaultTransport, logx.Reset()
	t.Cleanup(func() {
		http.DefaultTransport = transport
		logx.SetWriter(writer)
	})
	logx.SetWriter(logx.NewWriter(&logs))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, platform := range []string{"fofa", "hunter", "quake"} {
		for name, failure := range map[string]error{
			"disconnect": io.EOF,
			"timeout":    context.DeadlineExceeded,
			"dns":        &net.DNSError{Name: "fixture-private-address", Err: "failure"},
			"quota":      nil,
		} {
			if name == "quota" && platform != "hunter" {
				continue
			}
			mt.Run(platform+"/"+name, func(mt *mtest.T) {
				logs.Reset()
				http.DefaultTransport = cronPrivacyFixture{failure}
				row := bson.D{{Key: "platform", Value: platform}, {Key: "key", Value: "fixture-private-key"}}
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.api_config", mtest.FirstBatch, row))
				err := createAndPushSpaceEngineTask(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}, nil,
					&CronExecuteMessage{Platform: platform, Query: "fixture-private-query", CronTaskId: "fixture-cron"})
				if (err == nil) != (failure == nil) || !strings.Contains(logs.String(), "fixture-cron") {
					mt.Fatal("unexpected result or missing cron log")
				}
				if strings.Contains(logs.String(), "fixture-private") || (err != nil && strings.Contains(err.Error(), "fixture-private")) {
					mt.Fatal("cron revealed a private value")
				}
			})
		}
	}
}
