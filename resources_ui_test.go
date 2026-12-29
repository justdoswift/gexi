package main

import (
	"math"
	"testing"
)

func TestResourceRatiosClampToScale(t *testing.T) {
	if got := resourceMemoryRatio(50, 100); got != 0.5 {
		t.Errorf("resourceMemoryRatio(50,100) = %v, want 0.5", got)
	}
	for _, tc := range []struct {
		bytes, total int64
		want         float32
	}{
		{0, 100, 0},
		{10, 0, 0},
		{-1, 100, 0},
		{150, 100, 1},
		{200, 100, 1},
	} {
		if got := resourceMemoryRatio(tc.bytes, tc.total); got != tc.want {
			t.Errorf("resourceMemoryRatio(%d,%d) = %v, want %v", tc.bytes, tc.total, got, tc.want)
		}
	}
	if got := resourceCPURatio(34); got != 0.34 {
		t.Errorf("resourceCPURatio(34) = %v, want 0.34", got)
	}
	for _, p := range []float64{-1, 0, 1e-9, math.NaN()} {
		if got := resourceCPURatio(p); got < 0 || got > 1 {
			t.Errorf("resourceCPURatio(%v) = %v, want a ratio within [0,1]", p, got)
		}
	}
	if got := resourceCPURatio(320); got != 1 {
		t.Errorf("resourceCPURatio(320) = %v, want 1", got)
	}
}

func TestSplitResourceQuantity(t *testing.T) {
	for _, tc := range []struct{ in, value, unit string }{
		{"973 MB", "973", "MB"},
		{"1.2 GB", "1.2", "GB"},
		{"0 MB", "0", "MB"},
		{"45.6%", "45.6%", ""},
	} {
		value, unit := splitResourceQuantity(tc.in)
		if value != tc.value || unit != tc.unit {
			t.Errorf("splitResourceQuantity(%q) = (%q,%q), want (%q,%q)", tc.in, value, unit, tc.value, tc.unit)
		}
	}
}
