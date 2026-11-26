package main

import (
	"strings"
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func loadDiscovery(t *testing.T, d *discoveryTab) {
	t.Helper()
	cmd := d.refresh()
	if cmd == nil {
		t.Fatal("no refresh")
	}
	d.Update(cmd())
}

func TestDiscoveryTabShowsTheWholeDocument(t *testing.T) {
	cfg := testConfig(ranchertest.New(), newClock())
	cfg.Token = "" // the endpoint is public
	d := newDiscoveryTab(cfg)
	contains(t, d.View(120), "Loading")
	loadDiscovery(t, d)

	if d.Title() != "Discovery (7)" {
		t.Errorf("title = %q", d.Title())
	}
	view := d.View(200)
	contains(t, view, "/oidc/.well-known/openid-configuration", "backchannel_authentication_endpoint", "(CIBA)",
		"https://rancher.example.com/oidc/bc-authorize", "claims_parameter_supported",
		"authorization_code, refresh_token, urn:openid:params:grant-type:ciba", "(none)")
	// There is nothing to select and no section for one key: the list is all of it.
	lacks(t, view, "▸", "(empty list)")
	if d.Help() != "r refresh" {
		t.Errorf("help = %q", d.Help())
	}
	press(d, "down")
	if view2 := d.View(200); view2 != view {
		t.Error("a key changed the view")
	}
}

func TestDiscoveryTabShowsErrorsAndKeepsWhatItLoaded(t *testing.T) {
	f := ranchertest.New()
	d := newDiscoveryTab(testConfig(f, newClock()))
	loadDiscovery(t, d)
	f.ServerError = true
	d.loading = false
	press(d, "r")
	d.loading = false
	loadDiscovery(t, d)
	contains(t, d.View(160), "refresh failed", "500", "backchannel_authentication_endpoint")
}

func TestFourthTabIsTheDiscovery(t *testing.T) {
	a := newApp(testConfig(ranchertest.New(), newClock()))
	a.Update(key("4"))
	if a.active != 3 {
		t.Errorf("active = %d", a.active)
	}
	contains(t, a.View().Content, "4 Discovery")
}

// A long list is shown whole, as comma separated values, over more than one row if it doesn't fit.
func TestDiscoveryListsAreCommaSeparatedAndWrapped(t *testing.T) {
	d := newDiscoveryTab(testConfig(ranchertest.New(), newClock()))
	loadDiscovery(t, d)
	wide := d.View(200)
	contains(t, wide, "grant_types_supported", "authorization_code, refresh_token, urn:openid:params:grant-type:ciba")
	lacks(t, wide, "3 values")

	// In 80 columns nothing is cut off: every value is still there, in order.
	narrow := d.View(80)
	lacks(t, narrow, "…")
	flat := strings.Join(strings.Fields(narrow), " ")
	contains(t, flat, "authorization_code, refresh_token, urn:openid:params:grant-type:ciba")
	for _, row := range strings.Split(narrow, "\n") {
		if n := len([]rune(row)); n > 80 && !strings.Contains(row, "\x1b") {
			t.Errorf("row of %d characters: %q", n, row)
		}
	}
}

func TestWrap(t *testing.T) {
	text := "alpha, beta, gamma, delta, epsilon"
	if got := wrap(text, 1000); len(got) != 1 || got[0] != text {
		t.Errorf("fits: %q", got)
	}
	if got := wrap(text, 0); len(got) != 1 {
		t.Errorf("no width: %q", got)
	}
	got := wrap(text, 24)
	if strings.Join(got, " ") != "alpha, beta, gamma, delta, epsilon" {
		t.Errorf("wrap lost something: %q", got)
	}
	for _, row := range got {
		if len(row) > 24 {
			t.Errorf("row %q is too long", row)
		}
	}
}
