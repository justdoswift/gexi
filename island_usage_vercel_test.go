package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestVercelTokenPassUsesGrantedAllowance(t *testing.T) {
	resets := time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339)
	w, ok := vercelTokenPassWindow(&vercelTokenPass{
		Granted:   "5",
		Remaining: "4.9850057498",
		ResetsAt:  resets,
	})
	if !ok {
		t.Fatal("granted token pass was rejected")
	}
	if w.LimitUSD != 5 {
		t.Fatalf("limit = %v, want granted 5", w.LimitUSD)
	}
	if math.Abs(w.UsedUSD-0.0149942502) > 1e-6 {
		t.Fatalf("used USD = %v, want ~0.015", w.UsedUSD)
	}
	if w.Used <= 0 || w.Used >= 1 {
		t.Fatalf("used = %v%%, want ~0.3%% rather than 97%%", w.Used)
	}
	if got := w.leftValue(true); got != "$4.99" {
		t.Fatalf("left value = %q, want $4.99", got)
	}
	pace, ok := w.shownPace()
	if !ok || pace < 0 {
		t.Fatalf("token pass pace = %v (ok=%v), want ahead of even burn, not overage", pace, ok)
	}
	if text := paceText(w, true); strings.Contains(text, "超量") || strings.Contains(text, "Over") {
		t.Fatalf("token pass pace text = %q, want no overage", text)
	}
}

func TestVercelTokenPassFallsBackWhenGrantedMissing(t *testing.T) {
	w, ok := vercelTokenPassWindow(&vercelTokenPass{Remaining: "50"})
	if !ok {
		t.Fatal("token pass without granted was rejected")
	}
	if w.LimitUSD != vercelTokenPassUSD {
		t.Fatalf("limit = %v, want fallback %v", w.LimitUSD, vercelTokenPassUSD)
	}
	if math.Abs(w.UsedUSD-100) > 1e-6 || w.Used < 66 || w.Used > 67 {
		t.Fatalf("used = %v USD / %v%%, want 100 USD / 66.7%%", w.UsedUSD, w.Used)
	}
}
