package browser

import (
	"context"
	"errors"
	"testing"
	"time"
)

func (f *tabsChrome) callsOn(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pageCalls[id]...)
}

func TestPrimaryAgentTab(t *testing.T) {
	f := newTabsChrome(t)
	m := newAgentTestManager(t, f)
	ctx := context.Background()

	if _, err := m.PrimaryAgentTab(ctx, "s"); !errors.Is(err, ErrNoAgentTab) {
		t.Fatalf("no tab yet: err = %v", err)
	}
	a, err := m.AgentTab(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.PrimaryAgentTab(ctx, "s")
	if err != nil || got != a.TargetID {
		t.Fatalf("PrimaryAgentTab = %q, %v; want %q", got, err, a.TargetID)
	}
	before := len(f.created)
	// Gone behind our back: reported as missing, and never re-created.
	f.setTargets()
	if _, err := m.PrimaryAgentTab(ctx, "s"); !errors.Is(err, ErrNoAgentTab) {
		t.Fatalf("gone tab: err = %v", err)
	}
	if len(f.created) != before {
		t.Fatal("PrimaryAgentTab created a tab")
	}
}

func TestAttachAgentTabRejectsForeignTargets(t *testing.T) {
	f := newTabsChrome(t)
	m := newAgentTestManager(t, f)
	ctx := context.Background()
	user, err := m.UserTab(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.AgentTab(ctx, "sess-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.AgentTab(ctx, "sess-b")
	if err != nil {
		t.Fatal(err)
	}
	f.setTargets(append(f.targets, "restored1")...)

	for _, c := range []struct{ key, target string }{
		{"sess-a", b.TargetID},      // another session's tab
		{"sess-a", user.TargetID()}, // the user tab
		{"sess-a", "restored1"},     // a tab nobody owns
		{"sess-none", a.TargetID},   // a session without tabs
		{"", a.TargetID},            // no session
		{"sess-a", ""},              // no target
	} {
		if tab, err := m.AttachAgentTab(ctx, c.key, c.target); !errors.Is(err, ErrNoAgentTab) {
			if tab != nil {
				tab.Close()
			}
			t.Errorf("AttachAgentTab(%q, %q) err = %v, want ErrNoAgentTab", c.key, c.target, err)
		}
	}
}

// Handing a tab over must not touch what the agent left in it: no navigation,
// no reload (not even on a viewport switch, which reloads the user tab), and
// detaching leaves the tab open.
func TestAttachAgentTabNeverNavigatesOrReloads(t *testing.T) {
	f := newTabsChrome(t)
	m := newAgentTestManager(t, f)
	ctx := context.Background()
	a, err := m.AgentTab(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	created := len(f.created)

	tab, err := m.AttachAgentTab(ctx, "s", a.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	if !tab.IsHandoff() || tab.TargetID() != a.TargetID {
		t.Fatalf("attached to %s (handoff=%v), want %s", tab.TargetID(), tab.IsHandoff(), a.TargetID)
	}
	sub, err := tab.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The URL bar is seeded from the target list (the page is not reloaded,
	// so no navigation event would carry it).
	select {
	case msg := <-sub.C:
		if string(msg) != `{"type":"url","url":"about:blank"}` {
			t.Fatalf("first message = %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no url message")
	}
	for _, mode := range []string{ViewportMobile, ViewportDesktop, ViewportMobile} {
		if err := tab.HandleInput(ctx, InputMessage{Type: "viewport", Mode: mode, Height: 700}); err != nil {
			t.Fatalf("viewport %s: %v", mode, err)
		}
	}
	if err := tab.HandleInput(ctx, InputMessage{Type: "scroll", X: 1, Y: 1, DeltaY: 10}); err != nil {
		t.Fatal(err)
	}
	sub.Close()
	tab.Close()

	calls := f.callsOn(a.TargetID)
	for _, c := range calls {
		switch c {
		case "Page.navigate", "Page.reload", "Page.navigateToHistoryEntry",
			"Emulation.setDeviceMetricsOverride", "Emulation.setUserAgentOverride", "Emulation.setTouchEmulationEnabled":
			t.Fatalf("handoff controller called %s; calls = %v", c, calls)
		}
	}
	want := map[string]bool{"Page.startScreencast": false, "Input.dispatchMouseEvent": false, "Page.stopScreencast": false}
	for _, c := range calls {
		if _, ok := want[c]; ok {
			want[c] = true
		}
	}
	for c, seen := range want {
		if !seen {
			t.Errorf("expected %s; calls = %v", c, calls)
		}
	}
	if len(f.created) != created {
		t.Fatal("attach created a tab")
	}
	// Detaching drops only our CDP session: the agent's tab stays.
	select {
	case <-tab.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("controller connection not closed")
	}
	if !f.has(a.TargetID) {
		t.Fatal("agent tab was closed by detaching")
	}
	for _, c := range f.methods {
		if c == "Target.closeTarget" {
			t.Fatal("detaching closed a target")
		}
	}
	if got, err := m.PrimaryAgentTab(ctx, "s"); err != nil || got != a.TargetID {
		t.Fatalf("agent lost its tab: %q, %v", got, err)
	}
}
