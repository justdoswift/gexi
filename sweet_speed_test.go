package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSweetAppSpeedUsesEventArrivalTime(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	a := newSweetApp(&workspace{}, &pane{ID: "p"})
	base := time.Now().Add(-3 * time.Second)
	a.turnStart = base
	a.handle(piRecord{
		Type:    "message_start",
		Message: json.RawMessage(`{"role":"assistant"}`),
		at:      base,
	})
	a.handle(piRecord{
		Type:                  "message_update",
		AssistantMessageEvent: &piAssistantEvent{Type: "thinking_start"},
		at:                    base.Add(100 * time.Millisecond),
	})
	a.handle(piRecord{
		Type:                  "message_update",
		AssistantMessageEvent: &piAssistantEvent{Type: "text_delta", Delta: "hello"},
		at:                    base.Add(300 * time.Millisecond),
	})
	a.handle(piRecord{
		Type:    "message_end",
		Message: json.RawMessage(`{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"hello"}],"usage":{"output":100,"totalTokens":120}}`),
		at:      base.Add(2 * time.Second),
	})
	if !a.speedOK {
		t.Fatal("speed was not measured from event arrival times")
	}
	if a.speed < 52 || a.speed > 53 {
		t.Fatalf("speed = %.2f, want ~52.6", a.speed)
	}
	if a.turnModelTime < 1900*time.Millisecond || a.turnModelTime > 2100*time.Millisecond {
		t.Fatalf("model time = %v, want ~2s", a.turnModelTime)
	}
}

func TestSweetAppRestoresLastMeasuredSpeed(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	a := newSweetApp(&workspace{}, &pane{ID: "p"})
	a.applySavedChat(sweetSavedChat{Msgs: []paneMessage{
		{Agent: agentSweet, Text: "old", SweetMeta: &sweetTurnMetrics{Speed: 123, SpeedOK: true}},
		{Agent: agentSweet, Text: "failed", SweetMeta: &sweetTurnMetrics{SpeedOK: false}},
	}})
	if !a.speedOK || a.speed != 123 {
		t.Fatalf("restored speed = %.2f, ok=%v; want 123, true", a.speed, a.speedOK)
	}
}

func TestSweetAppSpeedBadgeHoldsTwoSeconds(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	a := newSweetApp(&workspace{}, &pane{ID: "p"})
	base := time.Unix(1000, 0)
	got, ok := a.displaySpeed(base, 120, true)
	if !ok || got != 120 {
		t.Fatalf("first speed = %v, %v; want 120, true", got, ok)
	}
	got, ok = a.displaySpeed(base.Add(1999*time.Millisecond), 260, true)
	if !ok || got != 120 {
		t.Fatalf("speed changed before 2s hold = %v, %v; want 120, true", got, ok)
	}
	got, ok = a.displaySpeed(base.Add(2*time.Second), 260, true)
	if !ok || got != 260 {
		t.Fatalf("speed did not switch after 2s = %v, %v; want 260, true", got, ok)
	}
	got, ok = a.displaySpeed(base.Add(2500*time.Millisecond), 30, true)
	if !ok || got != 260 {
		t.Fatalf("speed flickered within next 2s = %v, %v; want 260, true", got, ok)
	}
	got, ok = a.displaySpeed(base.Add(4*time.Second), 30, true)
	if !ok || got != 30 {
		t.Fatalf("speed did not switch at next 2s boundary = %v, %v; want 30, true", got, ok)
	}
}
