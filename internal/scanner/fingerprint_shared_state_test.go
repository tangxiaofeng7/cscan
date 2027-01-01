package scanner

import (
	"sync"
	"testing"
)

type stubHttpServiceChecker struct{}

func (stubHttpServiceChecker) IsHttpService(string) (bool, bool) { return true, true }
func (stubHttpServiceChecker) IsHttpPort(int) bool               { return true }
func (stubHttpServiceChecker) IsNonHttpPort(int) bool            { return false }
func (stubHttpServiceChecker) CheckIsHttp(string, int) bool      { return true }

// Workers share one fingerprint scanner across concurrent tasks; each task replaces the
// engine and the service checker before its own fingerprint phase.
func TestFingerprintSharedStateIsRaceFree(t *testing.T) {
	s := NewFingerprintScanner()
	t.Cleanup(func() { SetHttpServiceChecker(nil) })

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				engine := NewCustomFingerprintEngine(nil)
				s.SetCustomFingerprintEngine(engine)
				if s.customEngine() != nil && s.customEngine().GetActiveFingerprintCount() < 0 {
					t.Error("unexpected negative active fingerprint count")
				}
				SetHttpServiceChecker(stubHttpServiceChecker{})
				if GetHttpServiceChecker() != nil {
					_ = IsHTTPService("ssh", 22)
				}
				_, _ = checkByGlobalChecker(&Asset{Service: "http", Port: 80})
				_, _ = checkByNonHttpPorts(&Asset{Port: 22})
			}
		}(i)
	}
	wg.Wait()
}
