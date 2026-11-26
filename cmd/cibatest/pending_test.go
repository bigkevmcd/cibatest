package main

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

var bg = context.Background()

// mustAuthorize makes a backchannel request for the hint, as the test client.
func mustAuthorize(t *testing.T, f *ranchertest.Fake, hint, message string) {
	t.Helper()
	client := rancher.Client{ID: ranchertest.ClientID, Secret: ranchertest.ClientSecret}
	if _, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: hint, Scope: "read-pods", BindingMessage: message}); err != nil {
		t.Fatal(err)
	}
}

// waiting makes n requests for admin, and one for carol, and a Pending tab which has listed them.
func waiting(t *testing.T, n int) (*pendingTab, *ranchertest.Fake, *clock) {
	t.Helper()
	f, c := ranchertest.New(), newClock()
	client := rancher.Client{ID: ranchertest.ClientID, Secret: ranchertest.ClientSecret}
	for i := 0; i < n; i++ {
		if _, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods", BindingMessage: "message " + string(rune('A'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	mustAuthorize(t, f, "carol", "for carol")
	tab := newPendingTab(testConfig(f, c))
	settle(tab.Update, tab.refresh())
	return tab, f, c
}

func TestPendingShowsWhatIsWaiting(t *testing.T) {
	tab, f, c := waiting(t, 2)
	view := tab.View(120)
	contains(t, view, "ops", "ops-agent", "read-pods", "2m00s left", "message A", "get,list core/pods", "the ops agent", "10m0s")
	lacks(t, view, "for carol")
	contains(t, tab.Title(), "(2)")

	c.advance(30 * time.Second)
	contains(t, tab.View(120), "1m30s left")
	_ = f
}

func TestPendingRefreshesOnTicksAndOnR(t *testing.T) {
	tab, f, c := waiting(t, 1)
	mustAuthorize(t, f, "admin", "second")
	tickTab(tab, c, time.Second)
	if len(tab.views) != 1 {
		t.Error("refreshed before it was time")
	}
	tickTab(tab, c, refreshEvery)
	if len(tab.views) != 2 {
		t.Errorf("views = %d after the refresh interval", len(tab.views))
	}

	mustAuthorize(t, f, "admin", "third")
	press(tab, "r")
	if len(tab.views) != 3 {
		t.Errorf("views = %d after r", len(tab.views))
	}
}

func TestPendingShowsRefreshErrorsAndRecovers(t *testing.T) {
	tab, f, c := waiting(t, 1)
	f.ServerError = true
	press(tab, "r")
	contains(t, tab.View(200), "refresh failed", "500", "boom", "message A") // the old list stays
	f.ServerError = false
	tickTab(tab, c, refreshEvery)
	lacks(t, tab.View(200), "refresh failed")
}

func TestPendingExplainsA401(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	cfg := testConfig(f, c)
	cfg.Token = "ext/token-agent1:notalogintoken"
	tab := newPendingTab(cfg)
	settle(tab.Update, tab.refresh())
	contains(t, tab.View(300), "refresh failed", "401", "a login token is required", "LOGIN token of the approving user")
}

func TestPendingWithoutATokenSaysHowToGiveOne(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	cfg := testConfig(f, c)
	cfg.Token = ""
	tab := newPendingTab(cfg)
	if tab.refresh() != nil {
		t.Error("a refresh was made without a token")
	}
	press(tab, "a", "y")
	tickTab(tab, c, time.Minute)
	contains(t, tab.View(100), "RANCHER_TOKEN", "--token-file")
	if len(f.Decisions) != 0 {
		t.Error("decided without a token")
	}
}

func TestApproveNeedsConfirmation(t *testing.T) {
	tab, f, _ := waiting(t, 2)

	press(tab, "down", "a")
	contains(t, tab.View(120), "Approve ops-agent (client ops, read-pods, token 10m)? press y to confirm")
	lacks(t, tab.View(120), "10m0s)")
	if !tab.Capturing() {
		t.Error("the confirmation does not take the keys")
	}
	if len(f.Decisions) != 0 {
		t.Fatal("decided before confirmation")
	}
	press(tab, "n") // anything but y cancels
	if tab.Capturing() || len(f.Decisions) != 0 {
		t.Errorf("not cancelled: %v", f.Decisions)
	}
	contains(t, tab.View(120), "cancelled")

	press(tab, "a", "y")
	if len(f.Decisions) != 1 || f.Decisions[0].Decision != "approve" || f.Decisions[0].ID != f.Reqs[1].ID || f.Decisions[0].Status != 204 {
		t.Fatalf("decisions = %+v", f.Decisions)
	}
	if f.Reqs[1].Status != "approved" || f.Reqs[0].Status != "pending" {
		t.Errorf("statuses: %s, %s", f.Reqs[0].Status, f.Reqs[1].Status)
	}
	if len(tab.views) != 1 {
		t.Errorf("the decided request is still listed: %d", len(tab.views))
	}
	contains(t, tab.View(120), "approved "+f.Reqs[1].ID)
}

func TestDenyNeedsConfirmation(t *testing.T) {
	tab, f, _ := waiting(t, 1)
	press(tab, "d", "esc")
	if len(f.Decisions) != 0 {
		t.Fatal("denied without y")
	}
	press(tab, "d", "y")
	if len(f.Decisions) != 1 || f.Decisions[0].Decision != "deny" || f.Reqs[0].Status != "denied" {
		t.Errorf("decisions = %+v", f.Decisions)
	}
}

func TestAConfirmationForARequestWhichIsGoneIsDropped(t *testing.T) {
	tab, f, _ := waiting(t, 2)
	press(tab, "a")
	id := tab.confirm.id
	f.Find(id).Status = "expired"
	press(tab, "n") // cancel, then ask again to see a refresh drop it
	press(tab, "a")
	if tab.confirm == nil {
		t.Fatal("no confirmation")
	}
	tab.confirm.id = id
	settle(tab.Update, tab.refresh())
	if tab.confirm != nil {
		t.Error("the confirmation was kept for a request which is gone")
	}
	press(tab, "y")
	if len(f.Decisions) != 0 {
		t.Errorf("y decided something: %+v", f.Decisions)
	}
}

func TestAFailedDecisionIsShown(t *testing.T) {
	tab, f, _ := waiting(t, 1)
	f.Reqs[0].Status = "expired" // the list does not know yet
	press(tab, "a", "y")
	contains(t, tab.View(200), "approve "+f.Reqs[0].ID+" failed", "404", "no such request")
}

func TestSelectionStaysOnTheSameRequestAcrossARefresh(t *testing.T) {
	tab, f, _ := waiting(t, 3)
	press(tab, "down", "down")
	id := tab.selected().ID
	f.Reqs[0].Status = "denied"
	press(tab, "r")
	if tab.selected().ID != id {
		t.Errorf("selected %s, was %s", tab.selected().ID, id)
	}
	press(tab, "up", "up", "up", "k")
	if tab.sel != 0 {
		t.Errorf("sel = %d", tab.sel)
	}
	press(tab, "j", "j", "j", "down")
	if tab.sel != 1 {
		t.Errorf("sel = %d", tab.sel)
	}
}

// The program lists what is waiting as it starts, before the first tick, and again when started with
// requests already there.
func TestStartupListsWhatIsWaiting(t *testing.T) {
	f := ranchertest.New()
	client := rancher.Client{ID: ranchertest.ClientID, Secret: ranchertest.ClientSecret}
	for _, hint := range []string{"admin", "admin", "carol"} {
		if _, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: hint, Scope: "read-pods", BindingMessage: "waiting"}); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(testConfig(f, newClock()))

	var listed bool
	var run func(c tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch m := c().(type) {
		case tea.BatchMsg:
			for _, sub := range m {
				run(sub)
			}
		case listMsg:
			listed = true
			a.Update(m)
		case tickMsg: // the clock, not the startup
		default:
			a.Update(m)
		}
	}
	run(a.Init())

	if !listed {
		t.Fatal("the pending requests were not listed at startup")
	}
	pending := a.tabs[1].(*pendingTab)
	if !pending.loaded || len(pending.views) != 2 {
		t.Errorf("loaded=%v, %d requests", pending.loaded, len(pending.views))
	}
	contains(t, pending.Title(), "(2)")
}
