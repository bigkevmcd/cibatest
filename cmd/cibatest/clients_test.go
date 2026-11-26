package main

import (
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// load runs the tab's refresh against the fake and gives the result back to the tab.
func load(t *testing.T, c *clientsTab) {
	t.Helper()
	cmd := c.refresh()
	if cmd == nil {
		t.Fatal("no refresh")
	}
	c.Update(cmd())
}

func TestClientsTabListsAndShowsDetails(t *testing.T) {
	f := ranchertest.New()
	c := newClientsTab(testConfig(f, newClock()))
	contains(t, c.View(120), "Loading")
	load(t, c)

	if c.Title() != "Clients (2)" {
		t.Errorf("title = %q", c.Title())
	}
	view := c.View(120)
	contains(t, view, "grafana", "ops-agent", "oidc + backchannel", "client-grafana")
	// grafana is first, and has no backchannel.
	contains(t, view, "backchannel (CIBA): not configured", "https://grafana.example.com/login", "openid profile")

	press(c, "down")
	view = c.View(120)
	contains(t, view, "agent name         ops-agent", "approval time      2m0s", "agent token        10m0s",
		"scope read-pods", "Read pods", "get,list pods in core", "scope read-clusters",
		"get,list clusters in management.cattle.io", "client-secret-1 …j7z6r", "2026-")
	if c.sel != 1 {
		t.Errorf("sel = %d", c.sel)
	}
	press(c, "down")
	if c.sel != 1 {
		t.Error("moved past the last client")
	}
	press(c, "up")
	press(c, "up")
	if c.sel != 0 {
		t.Errorf("sel = %d", c.sel)
	}
}

func TestClientsTabKeepsTheSelectionOnRefresh(t *testing.T) {
	c := newClientsTab(testConfig(ranchertest.New(), newClock()))
	load(t, c)
	press(c, "down")
	press(c, "r")
	c.loading = false
	load(t, c)
	if c.clients[c.sel].Name != "ops-agent" {
		t.Errorf("selected %q", c.clients[c.sel].Name)
	}
}

func TestClientsTabShowsWhyItCouldNotList(t *testing.T) {
	f := ranchertest.New()
	f.OIDCClients = "none"
	c := newClientsTab(testConfig(f, newClock()))
	load(t, c)
	contains(t, c.View(200), "refresh failed", "403", "needs to be allowed to list OIDCClients")

	// With no token it says how to give one, and makes no request.
	cfg := testConfig(ranchertest.New(), newClock())
	cfg.Token = ""
	c = newClientsTab(cfg)
	if c.refresh() != nil {
		t.Error("listed without a token")
	}
	contains(t, c.View(120), "RANCHER_TOKEN")
	var _ rancher.OIDCClient
}

func TestThirdTabIsTheClients(t *testing.T) {
	a := newApp(testConfig(ranchertest.New(), newClock()))
	a.Update(key("3"))
	if a.active != 2 {
		t.Errorf("active = %d", a.active)
	}
	contains(t, a.View().Content, "3 Clients")
}
