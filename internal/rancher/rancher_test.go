package rancher_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

var bg = context.Background()

var client = rancher.Client{ID: ranchertest.ClientID, Secret: ranchertest.ClientSecret}

func TestHTTPEnvSendsCredentialsAndDoesNotFollowRedirects(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}
	}))
	defer srv.Close()
	env, err := rancher.NewHTTPEnv(srv.URL+"/", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Do(rancher.Request{Method: "GET", Path: "/x", Bearer: "tok"}); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("Authorization") != "Bearer tok" {
		t.Errorf("authorization = %q", got.Header.Get("Authorization"))
	}
	if _, err := env.Do(rancher.Request{Method: "POST", Path: "/x", Basic: "id:secret"}); err != nil {
		t.Fatal(err)
	}
	if u, p, ok := got.BasicAuth(); !ok || u != "id" || p != "secret" {
		t.Errorf("basic auth = %q %q %v", u, p, ok)
	}
	resp, _ := env.Do(rancher.Request{Method: "GET", Path: "/redirect", Bearer: "tok"})
	if resp.Status != 302 || got.URL.Path != "/redirect" {
		t.Errorf("followed a redirect: %d, last path %s", resp.Status, got.URL.Path)
	}
}

func TestHTTPEnvChecksTheCertificateUnlessToldNot(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	strict, _ := rancher.NewHTTPEnv(srv.URL, false)
	if _, err := strict.Do(rancher.Request{Method: "GET", Path: "/"}); err == nil {
		t.Error("an unknown certificate was accepted")
	}
	loose, _ := rancher.NewHTTPEnv(srv.URL, true)
	if _, err := loose.Do(rancher.Request{Method: "GET", Path: "/"}); err != nil {
		t.Errorf("--insecure: %v", err)
	}
}

func TestNewHTTPEnvNeedsAURL(t *testing.T) {
	for _, u := range []string{"", "rancher.example.com", "ftp://x", "https://"} {
		if _, err := rancher.NewHTTPEnv(u, false); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
}

// The CIBA client itself is tested in package ciba; these check it works through an Env, as the tool uses it.
func TestAuthorizeAndPoll(t *testing.T) {
	f := ranchertest.New()
	auth, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods", BindingMessage: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if auth.Interval != 5 || auth.ExpiresIn != 120 || !strings.HasPrefix(auth.ID, "ciba-") {
		t.Errorf("auth = %+v", auth)
	}
	if f.Reqs[0].Message != "hello" || f.Reqs[0].Scope != "read-pods" {
		t.Errorf("request = %+v", f.Reqs[0])
	}

	poll := func() ciba.Poll {
		p, err := client.CIBA(f).PollToken(bg, auth.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if s := poll().State; s != ciba.Pending {
		t.Errorf("state = %s", s)
	}
	f.SlowDowns = 1
	if s := poll().State; s != ciba.SlowDown {
		t.Errorf("state = %s", s)
	}
	for status, want := range map[string]ciba.PollState{"denied": ciba.Denied, "expired": ciba.Expired} {
		f.Reqs[0].Status = status
		if s := poll().State; s != want {
			t.Errorf("%s: state = %s", status, s)
		}
	}
	f.Reqs[0].Status = "approved"
	if p := poll(); p.State != ciba.Approved || p.Token != ranchertest.AgentToken || p.ExpiresIn != 600 || p.Scope != "read-pods" {
		t.Errorf("poll = %+v", p)
	}
}

func TestAuthorizeAndPollErrors(t *testing.T) {
	f := ranchertest.New()
	_, err := rancher.Client{ID: client.ID, Secret: "wrong"}.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods"})
	var ce *ciba.Error
	if !errors.As(err, &ce) || ce.Status != 401 || ce.Code != "invalid_client" {
		t.Errorf("err = %v", err)
	}
	if _, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin"}); err == nil || !strings.Contains(err.Error(), "scope is required") {
		t.Errorf("err = %v", err)
	}
	p, err := client.CIBA(f).PollToken(bg, "nonsense.x")
	if err != nil || p.State != ciba.Failed || p.Detail != "invalid_grant" {
		t.Errorf("poll = %+v, %v", p, err)
	}
	f.ServerError = true
	if _, err := client.CIBA(f).PollToken(bg, "nonsense.x"); err == nil {
		t.Error("a 500 was taken for an answer")
	}
}

func TestUserRequestsAndDecide(t *testing.T) {
	f := ranchertest.New()
	auth, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods", BindingMessage: "msg"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CIBA(f).Authorize(bg, ciba.AuthorizeParams{LoginHint: "carol", Scope: "read-pods", BindingMessage: "not yours"}); err != nil {
		t.Fatal(err)
	}

	views, err := rancher.UserRequests(f, ranchertest.LoginToken)
	if err != nil || len(views) != 1 {
		t.Fatalf("views = %v, %v", views, err)
	}
	if v := views[0]; v.BindingMessage != "msg" || v.Agent != "ops-agent" || v.TokenTTL != 600 || len(v.Rules) != 1 || v.ExpiresAt.IsZero() {
		t.Errorf("view = %+v", v)
	}

	_, err = rancher.UserRequests(f, "ext/token-agent:x")
	var se *rancher.StatusError
	if !errors.As(err, &se) || se.Status != 401 || !strings.Contains(err.Error(), "a login token is required") {
		t.Errorf("err = %v", err)
	}

	id := views[0].ID
	if err := rancher.Decide(f, ranchertest.LoginToken, f.Reqs[1].ID, "approve"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("deciding for another user: %v", err)
	}
	if err := rancher.Decide(f, ranchertest.LoginToken, id, "approve"); err != nil {
		t.Fatal(err)
	}
	if f.Find(id).Status != "approved" {
		t.Errorf("status = %s", f.Find(id).Status)
	}
	if p, _ := client.CIBA(f).PollToken(bg, auth.ID); p.State != ciba.Approved {
		t.Errorf("the agent saw %s", p.State)
	}
}

func TestListClusters(t *testing.T) {
	f := ranchertest.New()
	got, err := rancher.ListClusters(f, ranchertest.AgentToken)
	if err != nil || len(got) != 2 || got[0] != (rancher.Cluster{Name: "local", DisplayName: "local", State: "active"}) {
		t.Errorf("steve: %v, %v", got, err)
	}

	f.Clusters = "kube"
	got, err = rancher.ListClusters(f, ranchertest.AgentToken)
	if err != nil || len(got) != 1 || got[0].State != "ready" {
		t.Errorf("kube: %v, %v", got, err)
	}

	f.Clusters = "none"
	_, err = rancher.ListClusters(f, ranchertest.AgentToken)
	var se *rancher.StatusError
	if !errors.As(err, &se) || se.Status != 403 || !strings.Contains(err.Error(), rancher.SteveClusters) || !strings.Contains(err.Error(), rancher.KubeClusters) {
		t.Errorf("none: %v", err)
	}

	f.Clusters = ""
	if _, err = rancher.ListClusters(f, ranchertest.LoginToken); !errors.As(err, &se) || se.Status != 401 {
		t.Errorf("a login token listed clusters: %v", err)
	}
}
