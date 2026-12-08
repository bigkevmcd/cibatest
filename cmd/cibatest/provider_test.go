package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/oidctest"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// genericConfig is a config for the fake provider, with its discovery already done.
func genericConfig(t *testing.T, f *oidctest.Fake, c *clock) config {
	t.Helper()
	cfg := config{
		Provider: &provider{DiscoveryURL: f.DiscoveryURL(), HTTP: f.Client()}, Now: c.now,
		Client:    rancher.Client{ID: oidctest.ClientID, Secret: oidctest.ClientSecret},
		LoginHint: "alice",
	}
	if err := cfg.resolve(context.Background()); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// noSecrets is that nothing of what must not be shown is in the text: not the auth_req_id, not the client
// secret, not the tokens beyond their first 15 characters.
func noSecrets(t *testing.T, where, s string) {
	t.Helper()
	for _, secret := range []string{oidctest.AuthReqID, oidctest.AuthReqID[:12], oidctest.ClientSecret, oidctest.AccessToken, oidctest.AccessToken[:16],
		oidctest.RefreshToken, oidctest.IDToken, oidctest.IDToken[:16]} {
		if strings.Contains(s, secret) {
			t.Errorf("%s has %q:\n%s", where, secret, s)
		}
	}
}

func TestGenericFlagsAndEnvironment(t *testing.T) {
	const doc = "https://keycloak.example.com/realms/demo/.well-known/openid-configuration"
	dir := t.TempDir()
	secretFile := filepath.Join(dir, "secret")
	if err := os.WriteFile(secretFile, []byte("file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		args    []string
		env     map[string]string
		generic bool
		check   func(config) string
		err     string
	}{
		"flag": {args: []string{"--discovery-url", doc}, generic: true,
			check: func(c config) string {
				if c.Provider.DiscoveryURL != doc || c.Env != nil || c.Token != "" || c.scopesOrDefault() != "openid" {
					return "config"
				}
				return ""
			}},
		"environment": {env: map[string]string{"CIBA_DISCOVERY_URL": doc, "CIBA_CLIENT_ID": "client-xxxx", "CIBA_CLIENT_SECRET": "s", "CIBA_LOGIN_HINT": "alice", "CIBA_SCOPES": "openid email"}, generic: true,
			check: func(c config) string {
				if c.Client.ID != "client-xxxx" || c.Client.Secret != "s" || c.LoginHint != "alice" || c.scopesOrDefault() != "openid email" {
					return "values from CIBA_*"
				}
				return ""
			}},
		"flags beat the environment": {args: []string{"--discovery-url", doc, "--client-id", "flag-id", "--login-hint", "flag-hint", "--scopes", "openid profile", "--client-secret-file", secretFile},
			env: map[string]string{"CIBA_CLIENT_ID": "env-id", "CIBA_LOGIN_HINT": "env-hint", "CIBA_SCOPES": "x", "CIBA_CLIENT_SECRET": "env-secret"}, generic: true,
			check: func(c config) string {
				if c.Client.ID != "flag-id" || c.LoginHint != "flag-hint" || c.Client.Secret != "file-secret" || c.scopesOrDefault() != "openid profile" {
					return "the flags should win"
				}
				return ""
			}},
		"CIBA names before RANCHER names in generic mode": {args: []string{"--discovery-url", doc},
			env: map[string]string{"CIBA_CLIENT_ID": "ciba-id", "RANCHER_CLIENT_ID": "rancher-id", "RANCHER_LOGIN_HINT": "from-rancher", "RANCHER_CLIENT_SECRET": "rs"}, generic: true,
			check: func(c config) string {
				if c.Client.ID != "ciba-id" || c.LoginHint != "from-rancher" || c.Client.Secret != "rs" {
					return "CIBA first, RANCHER as the fallback"
				}
				return ""
			}},
		"a discovery flag beats RANCHER_URL": {args: []string{"--discovery-url", doc}, env: map[string]string{"RANCHER_URL": "https://rancher.example.com"}, generic: true},
		"a url flag beats CIBA_DISCOVERY_URL": {args: []string{"--url", "https://rancher.example.com"}, env: map[string]string{"CIBA_DISCOVERY_URL": doc},
			check: func(c config) string {
				if c.Provider != nil || c.Env == nil {
					return "Rancher mode"
				}
				return ""
			}},
		"both flags":       {args: []string{"--discovery-url", doc, "--url", "https://rancher.example.com"}, err: "cannot be used together"},
		"both variables":   {env: map[string]string{"CIBA_DISCOVERY_URL": doc, "RANCHER_URL": "https://rancher.example.com"}, err: "cannot be used together"},
		"token in generic": {args: []string{"--discovery-url", doc, "--token", "x"}, err: "Rancher mode"},
		"not a URL":        {args: []string{"--discovery-url", "keycloak.example.com"}, err: "not a URL like"},
		"not http":         {args: []string{"--discovery-url", "ftp://keycloak.example.com/x"}, err: "not a URL like"},
		"no host":          {args: []string{"--discovery-url", "https:///x"}, err: "not a URL like"},
		"rancher mode is as it was": {env: map[string]string{"RANCHER_URL": "https://rancher.example.com", "RANCHER_TOKEN": "t:s", "RANCHER_CLIENT_ID": "r"},
			check: func(c config) string {
				if c.Provider != nil || c.Env == nil || c.Token != "t:s" || c.Client.ID != "r" || c.scopesOrDefault() != exampleScopes {
					return "Rancher config"
				}
				return ""
			}},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := build(tc.args, func(k string) string { return tc.env[k] })
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.generic() != tc.generic {
				t.Fatalf("generic = %v", c.generic())
			}
			if tc.check != nil {
				if msg := tc.check(c); msg != "" {
					t.Errorf("%s: %+v", msg, c)
				}
			}
		})
	}
}

func TestGenericWarnings(t *testing.T) {
	get := func(k string) string {
		return map[string]string{"CIBA_DISCOVERY_URL": "http://kc.example.com/realms/demo/.well-known/openid-configuration"}[k]
	}
	c, err := build([]string{"-k"}, get)
	if err != nil {
		t.Fatal(err)
	}
	w := strings.Join(c.warnings(), "|")
	contains(t, w, "TLS verification is OFF (--insecure)", "plain http: the token is sent unencrypted")
	c, _ = build(nil, func(k string) string { return map[string]string{"CIBA_DISCOVERY_URL": "https://kc.example.com/d"}[k] })
	if len(c.warnings()) != 0 {
		t.Errorf("warnings = %v", c.warnings())
	}
}

func TestResolveUsesTheDocumentAndFailsClearly(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	cfg := genericConfig(t, f, c)
	ep := cfg.Provider.Endpoints
	if ep.BackchannelAuthenticationEndpoint != f.URL+oidctest.BackchannelPath || ep.TokenEndpoint != f.URL+oidctest.TokenPath {
		t.Errorf("endpoints = %+v", ep)
	}
	if !cfg.PlainHTTP {
		t.Error("an http provider is not marked as plain http")
	}

	// The endpoints are used as advertised, even on another host than the document.
	other := oidctest.New()
	defer other.Close()
	doc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(oidctest.DocumentFor(other.URL))) }))
	defer doc.Close()
	cfg = config{Provider: &provider{DiscoveryURL: doc.URL + "/anything", HTTP: doc.Client()}}
	if err := cfg.resolve(context.Background()); err != nil || cfg.Provider.Endpoints.TokenEndpoint != other.URL+oidctest.TokenPath {
		t.Errorf("endpoints = %+v, %v", cfg.Provider.Endpoints, err)
	}

	f.NoDiscovery = true
	cfg = config{Provider: &provider{DiscoveryURL: f.DiscoveryURL(), HTTP: f.Client()}}
	if err := cfg.resolve(context.Background()); err == nil || !strings.Contains(err.Error(), f.DiscoveryURL()) || !strings.Contains(err.Error(), "404") {
		t.Errorf("404: %v", err)
	}
	f.NoDiscovery = false
	f.Document = `{"issuer":"x","token_endpoint":"https://op/token"}`
	if err := cfg.resolve(context.Background()); err == nil || !strings.Contains(err.Error(), "does not advertise") {
		t.Errorf("missing endpoint: %v", err)
	}
	f.Close()
	if err := cfg.resolve(context.Background()); err == nil {
		t.Error("unreachable provider")
	}
	if err := (&config{}).resolve(context.Background()); err != nil {
		t.Errorf("Rancher mode has nothing to resolve: %v", err)
	}
}

func TestGenericHasOnlyTheRequestAndDiscoveryTabs(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	a := newApp(genericConfig(t, f, c))
	a.Update(tea0Size())
	if len(a.tabs) != 2 {
		t.Fatalf("%d tabs", len(a.tabs))
	}
	view := a.View().Content
	contains(t, view, " 1 Request", " 2 Discovery", "OpenID provider: "+f.DiscoveryURL(), "1-2 switch tab", "client-fake")
	lacks(t, view, "Pending", "Clients", "Tokens", "Rancher token", "1-5")
	for _, c := range []struct {
		key  string
		want int
	}{{"3", 0}, {"2", 1}, {"5", 1}, {"tab", 0}, {"tab", 1}, {"shift+tab", 0}, {"shift+tab", 1}, {"1", 0}} {
		a.Update(key(c.key))
		if a.active != c.want {
			t.Errorf("after %s the tab is %d, want %d", c.key, a.active, c.want)
		}
	}
	// Rancher mode keeps its five.
	if r := newApp(testConfig(ranchertest.New(), newClock())); len(r.tabs) != 5 {
		t.Errorf("Rancher mode has %d tabs", len(r.tabs))
	}
}

func TestGenericDiscoveryTabReadsTheDocumentURL(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	cfg := genericConfig(t, f, c)
	d := newDiscoveryTab(cfg)
	contains(t, d.View(200), "Loading "+f.DiscoveryURL())
	loadDiscovery(t, d)
	view := d.View(300)
	contains(t, view, f.DiscoveryURL(), "issuer", f.Base(), "backchannel_authentication_endpoint", "(CIBA)", "client_secret_basic, client_secret_post")
	if !strings.HasPrefix(d.Title(), "Discovery (") {
		t.Errorf("title = %q", d.Title())
	}

	f.NoDiscovery = true
	d.loading = false
	press(d, "r")
	d.loading = false
	loadDiscovery(t, d)
	contains(t, d.View(200), "refresh failed", "404", "issuer") // what was loaded stays

	// The same tab in Rancher mode still reads Rancher's path.
	rd := newDiscoveryTab(testConfig(ranchertest.New(), newClock()))
	loadDiscovery(t, rd)
	contains(t, rd.View(200), rancher.DiscoveryPath)
}

// sent is a generic Request tab which has sent a request with the form as it is.
func sent(t *testing.T, f *oidctest.Fake, c *clock, hint, message string) *requestTab {
	t.Helper()
	tab := newRequestTab(genericConfig(t, f, c))
	tab.fields[fieldHint], tab.fields[fieldMessage] = hint, message
	press(tab, "s")
	return tab
}

func TestGenericFormStartsWithOpenIDAndHelpsForKeycloak(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	tab := newRequestTab(genericConfig(t, f, c))
	if tab.fields[fieldScopes] != "openid" || tab.fields[fieldHint] != "alice" {
		t.Errorf("fields = %v", tab.fields)
	}
	contains(t, tab.View(200), "New request: POST "+f.URL+oidctest.BackchannelPath, "then poll "+f.URL+oidctest.TokenPath)
	for sel, want := range map[int]string{fieldHint: "username or an email", fieldScopes: "Include openid", fieldMessage: "1 to 50 characters", fieldClientID: "confidential client"} {
		tab.sel = sel
		contains(t, tab.View(200), want)
	}
	lacks(t, tab.View(200), "Rancher", "Pending tab")
	rt := newRequestTab(testConfig(ranchertest.New(), newClock()))
	rt.sel = fieldMessage
	lacks(t, rt.View(200), "Keycloak", "1 to 50")
	if rt.fields[fieldScopes] != exampleScopes {
		t.Errorf("Rancher scopes = %q", rt.fields[fieldScopes])
	}
}

func TestGenericRequestToApproved(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	f.Script = []string{oidctest.Pending, oidctest.SlowDown, oidctest.Approved}
	tab := sent(t, f, c, "alice", "")
	if got := f.Authorized(); len(got) != 1 || got[0].Get("login_hint") != "alice" || got[0].Get("scope") != "openid" {
		t.Fatalf("requests = %v", got)
	}
	contains(t, tab.View(200), "pending", "expires in 2m00s", "waiting for alice")
	lacks(t, tab.View(200), "Rancher")

	tickTab(tab, c, 5*time.Second) // pending
	contains(t, tab.View(200), "next poll in 5s")
	tickTab(tab, c, 5*time.Second) // slow_down: 5 seconds more
	contains(t, tab.View(200), "next poll in 10s")
	tickTab(tab, c, 10*time.Second) // approved
	view := tab.View(200)
	contains(t, view, "approved", "token issued", "token    "+oidctest.AccessToken[:15]+"…", "type     Bearer", `scope "openid profile"`,
		"id_token yes, refresh_token yes (never shown)", "expires in 5m00s")
	lacks(t, view, "clusters", "listing")
	noSecrets(t, "the request tab", view)
	if got := f.PollCount(); got != 3 {
		t.Errorf("polls = %d", got)
	}
	tickTab(tab, c, time.Minute)
	if got := f.PollCount(); got != 3 {
		t.Errorf("polled after approval: %d", got)
	}
	press(tab, "t")
	noSecrets(t, "the request tab", tab.View(200))
	contains(t, tab.Title(), "0 in flight")
}

func TestGenericApprovedWithoutIDTokenSaysSo(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	f.Script = []string{oidctest.NoIDToken}
	tab := sent(t, f, c, "alice", "")
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(200), "id_token no, refresh_token yes")
}

func TestGenericRequestDeniedAndExpired(t *testing.T) {
	for script, want := range map[string]string{oidctest.Denied: "alice denied the request", oidctest.Expired: "expired before alice decided"} {
		f, c := oidctest.New(), newClock()
		f.Script = []string{script}
		tab := sent(t, f, c, "alice", "")
		tickTab(tab, c, 5*time.Second)
		contains(t, tab.View(200), want)
		lacks(t, tab.View(200), "token  ")
		f.Close()
	}
	// A request nobody answers for is given up on, in the provider's name.
	f, c := oidctest.New(), newClock()
	defer f.Close()
	tab := sent(t, f, c, "alice", "")
	tickTab(tab, c, 2*time.Minute+31*time.Second)
	contains(t, tab.View(200), "expired", "no answer from the provider after it expired")
	lacks(t, tab.View(200), "Rancher")
}

func TestGenericRequestErrorsAreShownWithWhatTheyMean(t *testing.T) {
	for name, tc := range map[string]struct {
		hint, message, secret string
		want                  []string
	}{
		"unknown user":    {hint: "nobody", want: []string{"failed", "invalid_request: invalid_user", "does not know that login hint"}},
		"disabled user":   {hint: "bob", want: []string{"invalid_request: invalid_user"}},
		"binding message": {hint: "alice", message: "has spaces", want: []string{"invalid_binding_message", "no spaces", "Keycloak allows 1-50 characters"}},
		"bad secret":      {hint: "alice", secret: "wrong", want: []string{"invalid_client", "client ID or secret is wrong"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, c := oidctest.New(), newClock()
			defer f.Close()
			cfg := genericConfig(t, f, c)
			if tc.secret != "" {
				cfg.Client.Secret = tc.secret
			}
			tab := newRequestTab(cfg)
			tab.fields[fieldHint], tab.fields[fieldMessage] = tc.hint, tc.message
			press(tab, "s") // a message with spaces is not refused here: the server says so
			if len(f.Forms()) != 1 {
				t.Fatalf("%d forms were sent", len(f.Forms()))
			}
			contains(t, tab.View(700), append(tc.want, "the provider refused the request")...)
			noSecrets(t, "the view", tab.View(700))
			if f.PollCount() != 0 {
				t.Error("polled a request which was refused")
			}
		})
	}
}

func TestGenericPollFailureAndServerTextIsCleaned(t *testing.T) {
	f, c := oidctest.New(), newClock()
	defer f.Close()
	f.Script = []string{oidctest.Unwell, oidctest.Approved}
	tab := sent(t, f, c, "alice", "")
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(200), "poll failed, will try again", "503")
	tickTab(tab, c, 5*time.Second)
	contains(t, tab.View(200), "approved")

	// A server which sends control characters in its errors does not get to move the cursor.
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte("{\"error\":\"invalid_request\",\"error_description\":\"\\u001b[2Jbad\\u0007 \\u202eevil\"}"))
	}))
	defer evil.Close()
	cfg := config{Provider: &provider{HTTP: evil.Client(), Endpoints: ciba.Endpoints{BackchannelAuthenticationEndpoint: evil.URL, TokenEndpoint: evil.URL}},
		Now: c.now, Client: rancher.Client{ID: "a", Secret: "b"}, LoginHint: "alice"}
	tab = newRequestTab(cfg)
	press(tab, "s")
	view := tab.View(200)
	contains(t, view, "?[2Jbad? ?evil")
	lacks(t, view, "\x1b[2J", "\x07", "\u202e")
}

func TestCleanAndProviderError(t *testing.T) {
	if got := clean("a\x1b[31mb\nc\u0085d\u202ee é"); got != "a?[31mb?c?d?e é" {
		t.Errorf("clean = %q", got)
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&ciba.Error{Status: 400, Code: "invalid_request", Description: "invalid_user"}, "invalid_request: invalid_user (Keycloak does not know"},
		{&ciba.Error{Status: 400, Code: "invalid_binding_message", Description: "x"}, "invalid_binding_message: x (Keycloak allows 1-50"},
		{&ciba.Error{Status: 401, Code: "invalid_client"}, "invalid_client (the client ID or secret is wrong"},
		{&ciba.Error{Status: 400, Code: "invalid_grant", Description: "Client not allowed OIDC CIBA Grant"}, "turn on the CIBA grant"},
		{&ciba.Error{Status: 502}, "http_502: Bad Gateway"},
		{os.ErrPermission, "permission denied"},
	} {
		if got := providerError(tc.err); !strings.Contains(got, tc.want) {
			t.Errorf("providerError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
