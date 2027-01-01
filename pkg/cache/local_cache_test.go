package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInvalidatedFillCannotOverwriteNewSummary(t *testing.T) {
	const key = "dashboard_summary"
	for _, op := range []string{"delete", "clear"} {
		t.Run(op, func(t *testing.T) {
			cache := NewLocalCache(time.Minute)
			defer cache.Stop()
			started, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				_, _ = cache.GetOrSetIf(key, time.Minute, func() (any, bool, error) {
					close(started)
					<-resume
					return "old", true, nil
				})
			}()
			<-started
			if op == "delete" {
				cache.Delete(key)
			} else {
				cache.Clear()
			}
			next := make(chan any, 1)
			go func() {
				value, _ := cache.GetOrSet(key, func() (any, error) { return "new", nil })
				next <- value
			}()
			select {
			case value := <-next:
				close(resume)
				require.Equal(t, "new", value)
			case <-time.After(3 * time.Second):
				close(resume)
				t.Fatal("fresh request joined the invalidated query")
			}
			<-done
			value, ok := cache.Get(key)
			require.True(t, ok)
			require.Equal(t, "new", value)
		})
	}
}

func TestStaleLoadCannotRestoreInvalidatedData(t *testing.T) {
	for _, action := range []string{"delete", "clear", "overwrite"} {
		t.Run(action, func(t *testing.T) {
			c := NewLocalCache(time.Minute)
			defer c.Stop()
			started, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				_, _ = c.GetOrSet("key", func() (any, error) {
					close(started)
					<-resume
					return "stale", nil
				})
			}()
			<-started
			switch action {
			case "delete":
				c.Delete("key")
			case "clear":
				c.Clear()
			case "overwrite":
				c.Set("key", "fresh")
			}
			close(resume)
			<-done
			value, err := c.GetOrSetWithTTL("key", time.Hour, func() (any, error) { return "fresh", nil })
			require.NoError(t, err)
			require.Equal(t, "fresh", value)
		})
	}
}

func TestCacheSharesLoadsAndRetriesErrors(t *testing.T) {
	c := NewLocalCache(time.Minute)
	t.Cleanup(c.Stop)
	_, err := c.GetOrSet("key", func() (any, error) { return nil, errors.New("temporary") })
	require.Error(t, err)
	var calls atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			got, err := c.GetOrSet("key", func() (any, error) {
				calls.Add(1)
				return 42, nil
			})
			if err != nil || got != 42 {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, calls.Load())
	c.SetWithTTL("key", "expired", -time.Second)
	require.False(t, c.Exists("key"))
	require.Zero(t, c.Size())
	c.Stop()
}

func TestCacheNewReadDoesNotWaitForInvalidatedLoad(t *testing.T) {
	c := NewLocalCache(time.Minute)
	defer c.Stop()
	release, started, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.GetOrSet("key", func() (any, error) {
			close(started)
			<-release
			return "old", nil
		})
	}()
	<-started
	c.Clear()
	result := make(chan any, 1)
	go func() {
		v, _ := c.GetOrSetWithTTL("key", time.Second, func() (any, error) { return "new", nil })
		result <- v
	}()
	select {
	case value := <-result:
		if value != "new" {
			t.Errorf("received %v from an invalidated lookup", value)
		}
	case <-time.After(2 * time.Second):
		t.Error("new lookup blocked by invalidated lookup")
	}
	close(release)
	<-done
	value, _ := c.Get("key")
	require.Equal(t, "new", value)
}
