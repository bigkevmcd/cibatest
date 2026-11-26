package main

import (
	"testing"
	"time"

	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func loadTokens(t *testing.T, tab *tokensTab) {
	t.Helper()
	cmd := tab.refresh()
	if cmd == nil {
		t.Fatal("no refresh")
	}
	tab.Update(cmd())
}

func newTokens(f *ranchertest.Fake, hint *string) *tokensTab {
	c := newClock()
	cfg := testConfig(f, c)
	cfg.Now = func() time.Time { return time.Date(2026, 11, 25, 13, 40, 0, 0, time.UTC) }
	return newTokensTab(cfg, func() string { return *hint })
}

func TestTokensTabListsTheHintUsersTokens(t *testing.T) {
	hint := "admin"
	tab := newTokens(ranchertest.New(), &hint)
	contains(t, tab.View(120), "Loading")
	loadTokens(t, tab)

	if tab.Title() != "Tokens (3)" {
		t.Errorf("title = %q", tab.Title())
	}
	view := tab.View(140)
	contains(t, view, "ext tokens of admin (3 of the 4", "token-agent1", "ops-agent", "expires in 7m00s", "token-login1", "token-old", "expired")
	lacks(t, view, "token-carol1")
	// The newest, the agent token, is selected, and its rules are shown.
	contains(t, view, "Approved backchannel request ciba-1", "allows     get,list core/pods", "agent      ops-agent")

	press(tab, "down")
	contains(t, tab.View(140), "this is the token being used for the listing")
	press(tab, "down")
	press(tab, "down")
	if tab.sel != 2 {
		t.Errorf("sel = %d", tab.sel)
	}
}

func TestTokensTabFollowsTheHint(t *testing.T) {
	hint := "carol"
	tab := newTokens(ranchertest.New(), &hint)
	loadTokens(t, tab)
	view := tab.View(140)
	contains(t, view, "token-carol1")
	lacks(t, view, "token-agent1")

	// Changing the hint in the Request tab changes the list, with no request to Rancher.
	hint = "user-1"
	if tab.Title() != "Tokens (3)" {
		t.Errorf("title = %q", tab.Title())
	}
	contains(t, tab.View(140), "token-agent1")

	hint = "nobody"
	contains(t, tab.View(140), "None. The hint is a Rancher username or user ID")

	hint = ""
	contains(t, tab.View(140), "No login hint")
}

func TestTokensTabShowsErrorsAndNoToken(t *testing.T) {
	f := ranchertest.New()
	f.ServerError = true
	hint := "admin"
	tab := newTokens(f, &hint)
	loadTokens(t, tab)
	contains(t, tab.View(140), "refresh failed", "500")

	cfg := testConfig(ranchertest.New(), newClock())
	cfg.Token = ""
	tab = newTokensTab(cfg, func() string { return hint })
	if tab.refresh() != nil {
		t.Error("listed without a token")
	}
	contains(t, tab.View(120), "RANCHER_TOKEN")
}

func TestTokensTabIsFifthAndUsesTheRequestTabsHint(t *testing.T) {
	cfg := testConfig(ranchertest.New(), newClock())
	a := newApp(cfg)
	a.Update(key("5"))
	if a.active != 4 {
		t.Errorf("active = %d", a.active)
	}
	contains(t, a.View().Content, "5 Tokens")
	// The hint of the form is the tab's.
	tokens := a.tabs[4].(*tokensTab)
	if got := tokens.hint(); got != "admin" {
		t.Errorf("hint = %q", got)
	}
	a.tabs[0].(*requestTab).fields[fieldHint] = " carol "
	if got := tokens.hint(); got != "carol" {
		t.Errorf("hint = %q", got)
	}
	a.Update(key("6"))
	if a.active != 4 {
		t.Error("there is no tab 6")
	}
}
