package main

import (
	"testing"
	"time"
)

func TestSweetAppRejectedSteerAfterCommitReturnsToComposer(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	newApp := func() (*sweetApp, paneMessage) {
		w := &workspace{}
		p := &pane{ID: "p", initialDir: t.TempDir(), ws: w}
		p.sweet = newSweetApp(w, p)
		a := p.sweet
		a.started = true
		a.busy = true
		msg := paneMessage{FromUser: true, Agent: agentSweet, Text: "第二条消息", At: time.Now()}
		a.steerMsgs = []paneMessage{msg}
		return a, msg
	}
	check := func(t *testing.T, a *sweetApp, msg paneMessage) {
		t.Helper()
		if a.draft.Peek() != msg.Text {
			t.Fatalf("draft after rejected steer = %q, want %q", a.draft.Peek(), msg.Text)
		}
		for _, m := range a.msgs {
			if m.FromUser && m.At.Equal(msg.At) && m.Text == msg.Text {
				t.Fatalf("rejected steer stayed in transcript: %+v", m)
			}
		}
	}

	t.Run("message_start", func(t *testing.T) {
		a, msg := newApp()
		a.commitSteerMsgs()
		a.failSteer(msg, msg.Text, nil, "Agent is already processing")
		check(t, a, msg)
	})

	t.Run("agent_settled", func(t *testing.T) {
		a, msg := newApp()
		a.handle(piRecord{Type: "agent_settled"})
		a.failSteer(msg, msg.Text, nil, "Agent is already processing")
		check(t, a, msg)
	})
}

func TestSweetAppSavedChatKeepsPendingSteer(t *testing.T) {
	t.Setenv("GEXI_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	w := &workspace{}
	p := &pane{ID: "pending-steer", initialDir: t.TempDir(), ws: w}
	p.sweet = newSweetApp(w, p)
	a := p.sweet
	a.persist = true
	a.started = true
	a.busy = true
	msg := paneMessage{FromUser: true, Agent: agentSweet, Text: "运行中的补充消息", At: time.Now()}
	a.steerMsgs = []paneMessage{msg}
	a.saveHistory()

	saved, ok := readSweetSavedChat(sweetChatPath(p.ID))
	if !ok {
		t.Fatal("saved chat was not written")
	}
	if len(saved.SteerMsgs) != 1 || saved.SteerMsgs[0].Text != msg.Text {
		t.Fatalf("saved steer queue = %+v", saved.SteerMsgs)
	}

	restored := newSweetApp(w, &pane{ID: "restored", initialDir: t.TempDir(), ws: w})
	restored.applySavedChat(saved)
	if len(restored.steerMsgs) != 1 || restored.steerMsgs[0].Text != msg.Text || !restored.steerMsgs[0].At.Equal(msg.At) {
		t.Fatalf("restored steer queue = %+v", restored.steerMsgs)
	}
}
