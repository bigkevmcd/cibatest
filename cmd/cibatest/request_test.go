package main

import (
	"testing"
	"time"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// started is a Request tab which has sent one request, with scopes and a message typed into the form.
func started(t *testing.T, f *ranchertest.Fake, c *clock) *requestTab {
	t.Helper()
	tab := newRequestTab(testConfig(f, c))
	press(tab, "down", "down", "down", "enter") // to the scopes
	typeText(tab, "read-pods")
	press(tab, "enter") // to the message
	typeText(tab, "deploy it")
	press(tab, "enter") // the last field sends
	if len(f.Reqs) != 1 {
		t.Fatalf("%d requests were made", len(f.Reqs))
	}
	return tab
}

func TestFormMasksTheSecretAndKeepsKeysForTyping(t *testing.T) {
	tab := newRequestTab(testConfig(ranchertest.New(), newClock()))
	contains(t, tab.View(80), "client-fake", "admin", "••••••••••")
	lacks(t, tab.View(80), ranchertest.ClientSecret)

	if tab.Capturing() {
		t.Error("capturing before a field is being edited")
	}
	press(tab, "enter")
	if !tab.Capturing() {
		t.Error("not capturing while editing")
	}
	typeText(tab, "q12")
	press(tab, "backspace")
	if got := tab.fields[fieldClientID]; got != "client-fakeq1" {
		t.Errorf("client ID = %q", got)
	}
	press(tab, "esc")
	if tab.Capturing() {
		t.Error("still capturing after esc")
	}
}

func TestFormNeedsTheFieldsBeforeSending(t *testing.T) {
	f := ranchertest.New()
	tab := newRequestTab(testConfig(f, newClock()))
	tab.fields[fieldScopes] = " "
	press(tab, "s")
	contains(t, tab.View(80), "Scopes is needed")
	if len(f.Reqs) != 0 || len(tab.items) != 0 {
		t.Error("an incomplete form was sent")
	}
}

func TestRequestLifecycleToApproved(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	if f.Reqs[0].Message != "deploy it" || f.Reqs[0].User != "user-1" {
		t.Errorf("request = %+v", f.Reqs[0])
	}
	contains(t, tab.View(100), "pending", "expires in 2m00s", "next poll in 5s", "waiting for admin")
	lacks(t, tab.View(100), "secret1") // the receipt is never shown
	contains(t, tab.Title(), "1 in flight")

	// Not time to poll yet.
	tickTab(tab, c, 4*time.Second)
	if f.Polls != 0 {
		t.Errorf("polled early: %d", f.Polls)
	}
	tickTab(tab, c, time.Second)
	if f.Polls != 1 {
		t.Fatalf("polls = %d", f.Polls)
	}
	contains(t, tab.View(100), "next poll in 5s", "expires in 1m55s")

	// The user approves, and the next poll gets the token, which is used, alone, to list the clusters.
	if err := rancher.Decide(f, ranchertest.LoginToken, f.Reqs[0].ID, "approve"); err != nil {
		t.Fatal(err)
	}
	tickTab(tab, c, 5*time.Second)
	view := tab.View(100)
	contains(t, view, "approved", "agent token, expires in 10m00s", "local", "downstream", "provisioning", "active")
	lacks(t, view, ranchertest.AgentToken)
	if got := f.ClusterCalls; len(got) != 1 || got[0] != ranchertest.AgentToken {
		t.Errorf("clusters were listed with %v", got)
	}
	contains(t, tab.Title(), "0 in flight")

	// It does not poll again. Only the first 15 characters of the token are shown, whatever is pressed.
	tickTab(tab, c, time.Minute)
	if f.Polls != 2 {
		t.Errorf("polled after approval: %d", f.Polls)
	}
	contains(t, tab.View(100), "token    "+ranchertest.AgentToken[:15]+"…")
	press(tab, "t")
	view = tab.View(100)
	contains(t, view, "token    "+ranchertest.AgentToken[:15]+"…")
	lacks(t, view, ranchertest.AgentToken, ranchertest.AgentToken[:16], "cibatokensecret")
}

func TestApprovedButTheTokenMayNotListClusters(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	f.Clusters = "none"
	tab := started(t, f, c)
	f.Reqs[0].Status = "approved"
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(200), "approved", "403", "forbidden", "verbs get,list on apiGroups management.cattle.io, resources clusters")
	for _, b := range f.ClusterCalls {
		if b != ranchertest.AgentToken {
			t.Errorf("clusters asked with %q", b)
		}
	}
}

func TestClustersFallBackToTheKubernetesPath(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	f.Clusters = "kube"
	tab := started(t, f, c)
	f.Reqs[0].Status = "approved"
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(100), "local", "ready")
}

func TestDeniedAndExpired(t *testing.T) {
	for status, want := range map[string]string{"denied": "admin denied the request", "expired": "expired before admin decided"} {
		f, c := ranchertest.New(), newClock()
		tab := started(t, f, c)
		f.Reqs[0].Status = status
		tickTab(tab, c, 5*time.Second)
		contains(t, tab.View(100), want)
		tickTab(tab, c, time.Minute)
		if f.Polls != 1 {
			t.Errorf("%s: polled a finished request: %d", status, f.Polls)
		}
		if len(f.ClusterCalls) != 0 {
			t.Errorf("%s: clusters were listed", status)
		}
	}
}

func TestSlowDownMakesPollsFurtherApart(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	f.SlowDowns = 1
	tickTab(tab, c, 5*time.Second) // slow_down: the interval is now 10s
	if f.Polls != 1 {
		t.Fatalf("polls = %d", f.Polls)
	}
	contains(t, tab.View(100), "poll every 10s", "next poll in 10s")
	tickTab(tab, c, 9*time.Second)
	if f.Polls != 1 {
		t.Errorf("polled after 9s, with an interval of 10s: %d", f.Polls)
	}
	tickTab(tab, c, time.Second)
	if f.Polls != 2 {
		t.Errorf("polls = %d", f.Polls)
	}
	tickTab(tab, c, 10*time.Second) // pending, and the interval stays
	tickTab(tab, c, 9*time.Second)
	if f.Polls != 3 {
		t.Errorf("polls = %d", f.Polls)
	}
}

func TestTheServersIntervalIsHonoured(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	f.Interval = 2
	tab := started(t, f, c)
	tickTab(tab, c, time.Second)
	tickTab(tab, c, time.Second)
	if f.Polls != 1 {
		t.Errorf("polls = %d", f.Polls)
	}
}

func TestAFailedPollIsTriedAgain(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	f.ServerError = true
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(150), "pending", "poll failed, will try again", "500")
	f.ServerError = false
	tickTab(tab, c, 5*time.Second)
	if f.Polls != 2 {
		t.Errorf("polls = %d", f.Polls)
	}
	lacks(t, tab.View(150), "poll failed")
}

func TestRancherRefusingTheRequestIsShown(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	cfg := testConfig(f, c)
	cfg.Client.Secret = "wrong"
	tab := newRequestTab(cfg)
	press(tab, "down", "down", "down", "enter")
	typeText(tab, "read-pods")
	press(tab, "esc", "s")
	contains(t, tab.View(150), "failed", "Rancher refused the request", "401", "invalid_client")
	tickTab(tab, c, time.Minute)
	if f.Polls != 0 {
		t.Error("polled a request which was refused")
	}
}

func TestSeveralRequestsInFlight(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	press(tab, "n") // a new request, with the same fields
	contains(t, tab.View(100), "New request")
	press(tab, "s")
	if len(f.Reqs) != 2 || len(tab.items) != 2 {
		t.Fatalf("requests: %d, items: %d", len(f.Reqs), len(tab.items))
	}
	contains(t, tab.Title(), "2 in flight")

	f.Reqs[1].Status = "denied"
	tickTab(tab, c, 5*time.Second)
	if f.Polls != 2 {
		t.Errorf("polls = %d", f.Polls)
	}
	if tab.items[0].state != ciba.Pending || tab.items[1].state != ciba.Denied {
		t.Errorf("states: %s, %s", tab.items[0].state, tab.items[1].state)
	}
	contains(t, tab.Title(), "1 in flight")

	press(tab, "x") // removes the selected, the second
	if len(tab.items) != 1 || tab.items[0].state != ciba.Pending {
		t.Errorf("items = %d", len(tab.items))
	}
	press(tab, "x")
	press(tab, "x")
	if len(tab.items) != 0 {
		t.Error("not removed")
	}
}
