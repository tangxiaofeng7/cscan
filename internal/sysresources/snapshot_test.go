package sysresources

import (
	"encoding/json"
	"math"
	"testing"
)

func TestPercentDistinguishesZeroFromUnavailable(t *testing.T) {
	for _, value := range []float64{0, 12.5, 100} {
		if p := percent(value); p == nil || *p != value {
			t.Errorf("valid percent %v lost", value)
		}
	}
	for _, value := range []float64{-1, 101, math.NaN(), math.Inf(1)} {
		if percent(value) != nil {
			t.Errorf("invalid percent %v retained", value)
		}
	}
}

func TestCollect(t *testing.T) {
	s := Collect()
	if s.CPUCores < 1 || s.MemoryUsed > s.MemoryTotal || s.DiskFree > s.DiskTotal {
		t.Fatalf("invalid resource snapshot: %+v", s)
	}
	if s.MemoryPercent != nil && s.MemoryTotal == 0 || s.DiskPercent != nil && s.DiskTotal == 0 {
		t.Fatal("missing capacity reported as a valid percentage")
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))
}
