package ciba_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/bigkevmcd/cibatest/ciba"
)

var bg = context.Background()

// server is a minimal CIBA provider: it records what it was sent and answers the poll as told.
type server struct {
	*httptest.Server
	authForm, pollForm url.Values
	user, pass         string
	authStatus         int
	authBody           string
	pollStatus         int
	pollBody           string
}

func newServer(t *testing.T) *server {
	s := &server{authStatus: 200, authBody: `{"auth_req_id":"req-1","expires_in":120,"interval":5}`, pollStatus: 400, pollBody: `{"error":"authorization_pending"}`}
	mux := http.NewServeMux()
	mux.HandleFunc("/bc-authorize", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		s.authForm = r.PostForm
		s.user, s.pass, _ = r.BasicAuth()
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("method %s, content type %q", r.Method, r.Header.Get("Content-Type"))
		}
		w.WriteHeader(s.authStatus)
		_, _ = io.WriteString(w, s.authBody)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		s.pollForm = r.PostForm
		s.user, s.pass, _ = r.BasicAuth()
		w.WriteHeader(s.pollStatus)
		_, _ = io.WriteString(w, s.pollBody)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *server) client() *ciba.Client {
	return &ciba.Client{BackchannelAuthenticationEndpoint: s.URL + "/bc-authorize", TokenEndpoint: s.URL + "/token",
		ClientID: "agent", ClientSecret: "s3cret", HTTP: s.Client()}
}

func TestAuthorizeSendsTheRequest(t *testing.T) {
	s := newServer(t)
	auth, err := s.client().Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods other", BindingMessage: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if auth != (ciba.AuthRequest{ID: "req-1", ExpiresIn: 120, Interval: 5}) {
		t.Errorf("auth = %+v", auth)
	}
	if s.user != "agent" || s.pass != "s3cret" {
		t.Errorf("client credentials = %q:%q", s.user, s.pass)
	}
	if s.authForm.Get("login_hint") != "admin" || s.authForm.Get("scope") != "read-pods other" || s.authForm.Get("binding_message") != "hello" {
		t.Errorf("form = %v", s.authForm)
	}
	if _, err := s.client().Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.authForm["binding_message"]; ok {
		t.Errorf("an empty binding message was sent: %v", s.authForm)
	}
	if _, ok := s.authForm["requested_expiry"]; ok {
		t.Errorf("a requested_expiry of 0 was sent: %v", s.authForm)
	}
	if _, err := s.client().Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "x", RequestedExpiry: 90}); err != nil {
		t.Fatal(err)
	}
	if s.authForm.Get("requested_expiry") != "90" {
		t.Errorf("form = %v", s.authForm)
	}
}

func TestAuthorizeErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   ciba.Error
		text   string
	}{
		"oauth error":       {401, `{"error":"invalid_client","error_description":"bad secret"}`, ciba.Error{Status: 401, Code: "invalid_client", Description: "bad secret"}, "401: bad secret"},
		"code only":         {400, `{"error":"invalid_request"}`, ciba.Error{Status: 400, Code: "invalid_request"}, "400: invalid_request"},
		"message field":     {400, `{"message":"scope is required"}`, ciba.Error{Status: 400}, "400: scope is required"},
		"not json":          {502, "bad gateway\n", ciba.Error{Status: 502}, "502: bad gateway"},
		"empty":             {503, "", ciba.Error{Status: 503}, "503: Service Unavailable"},
		"ok without a id":   {200, `{"expires_in":1}`, ciba.Error{Status: 200}, "200: unexpected response from the server"},
		"ok but not json":   {200, `nope`, ciba.Error{Status: 200}, "200: unexpected response from the server"},
		"created":           {201, `{"error":"x","error_description":"y"}`, ciba.Error{Status: 201}, "201: unexpected response from the server"},
		"wide chars cut":    {500, strings.Repeat("é", 200), ciba.Error{Status: 500}, "500: " + strings.Repeat("é", 150)},
		"long body trimmed": {500, strings.Repeat("x", 400), ciba.Error{Status: 500}, "500: " + strings.Repeat("x", 300)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.authStatus, s.authBody = tc.status, tc.body
			_, err := s.client().Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "x"})
			var e *ciba.Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v", err)
			}
			if e.Status != tc.want.Status || e.Code != tc.want.Code || e.Description != tc.want.Description {
				t.Errorf("err = %+v", e)
			}
			if err.Error() != tc.text {
				t.Errorf("text = %q, want %q", err, tc.text)
			}
		})
	}
}

func TestPollTokenSendsTheGrant(t *testing.T) {
	s := newServer(t)
	if _, err := s.client().PollToken(bg, "req-1"); err != nil {
		t.Fatal(err)
	}
	if s.pollForm.Get("grant_type") != "urn:openid:params:grant-type:ciba" || s.pollForm.Get("auth_req_id") != "req-1" {
		t.Errorf("form = %v", s.pollForm)
	}
	if s.user != "agent" || s.pass != "s3cret" {
		t.Errorf("client credentials = %q:%q", s.user, s.pass)
	}
	if ciba.GrantType != "urn:openid:params:grant-type:ciba" {
		t.Errorf("GrantType = %s", ciba.GrantType)
	}
}

func TestPollTokenStates(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   ciba.Poll
	}{
		"pending":  {400, `{"error":"authorization_pending"}`, ciba.Poll{State: ciba.Pending}},
		"slow":     {400, `{"error":"slow_down"}`, ciba.Poll{State: ciba.SlowDown}},
		"denied":   {400, `{"error":"access_denied"}`, ciba.Poll{State: ciba.Denied}},
		"expired":  {400, `{"error":"expired_token"}`, ciba.Poll{State: ciba.Expired}},
		"approved": {200, `{"access_token":"tok","token_type":"Bearer","expires_in":600,"scope":"read-pods"}`, ciba.Poll{State: ciba.Approved, Token: "tok", TokenType: "Bearer", ExpiresIn: 600, Scope: "read-pods"}},
		"approved with id and refresh": {200, `{"access_token":"tok","token_type":"Bearer","id_token":"idt","refresh_token":"rft","expires_in":600,"scope":"openid read-pods"}`,
			ciba.Poll{State: ciba.Approved, Token: "tok", TokenType: "Bearer", IDToken: "idt", RefreshToken: "rft", ExpiresIn: 600, Scope: "openid read-pods"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.pollStatus, s.pollBody = tc.status, tc.body
			got, err := s.client().PollToken(bg, "req-1")
			if err != nil || got != tc.want {
				t.Errorf("poll = %+v, %v", got, err)
			}
		})
	}
}

func TestPollTokenFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		detail string
		code   string
	}{
		"invalid_grant":  {400, `{"error":"invalid_grant"}`, "invalid_grant", "invalid_grant"},
		"described":      {400, `{"error":"invalid_client","error_description":"who are you"}`, "who are you", "invalid_client"},
		"other":          {400, `{"error":"invalid_request"}`, "invalid_request", "invalid_request"},
		"unauthorized":   {401, `{"error":"invalid_client"}`, "invalid_client", "invalid_client"},
		"unknown status": {404, `{"message":"no such thing"}`, "no such thing", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.pollStatus, s.pollBody = tc.status, tc.body
			got, err := s.client().PollToken(bg, "req-1")
			if err != nil || got.State != ciba.Failed || got.Detail != tc.detail || got.Err == nil || got.Err.Code != tc.code || got.Err.Status != tc.status {
				t.Errorf("poll = %+v, %v", got, err)
			}
		})
	}
}

func TestPollTokenUnexpectedSuccessNeverEchoesTheBody(t *testing.T) {
	const secret = "fake-access-token-do-not-leak"
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"expires_in is a string": {200, `{"access_token":"` + secret + `","expires_in":"600"}`},
		"expires_in is a float":  {200, `{"access_token":"` + secret + `","expires_in":600.5}`},
		"html with the token":    {200, "<html>" + secret + "</html>"},
		"created":                {201, `{"access_token":"` + secret + `","expires_in":"x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.pollStatus, s.pollBody = tc.status, tc.body
			_, err := s.client().PollToken(bg, "req-1")
			if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "unexpected response from the server") {
				t.Errorf("err = %v", err)
			}
			if err != nil && !strings.HasPrefix(err.Error(), strconv.Itoa(tc.status)+": ") {
				t.Errorf("err = %v does not show the status", err)
			}
		})
	}
	t.Run("success without a token or an error", func(t *testing.T) {
		s := newServer(t)
		s.pollStatus, s.pollBody = 200, `{"something":"`+secret+`"}`
		got, err := s.client().PollToken(bg, "req-1")
		if err != nil || got.State != ciba.Failed || strings.Contains(got.Detail, secret) || strings.Contains(got.Err.Error(), secret) {
			t.Errorf("poll = %#v, %v", got, err)
		}
	})
	t.Run("authorize", func(t *testing.T) {
		const receipt = "fake-auth-req-id-do-not-leak"
		for _, body := range []string{`{"auth_req_id":"` + receipt + `","expires_in":"120"}`, `{"auth_req_id":"` + receipt + `","interval":5.5}`} {
			s := newServer(t)
			s.authBody = body
			_, err := s.client().Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "x"})
			if err == nil || strings.Contains(err.Error(), receipt) || !strings.Contains(err.Error(), "unexpected response from the server") {
				t.Errorf("err = %v", err)
			}
		}
	})
}

func TestPollRedactsItsTokens(t *testing.T) {
	p := ciba.Poll{State: ciba.Approved, Token: "access-secret", IDToken: "id-secret", RefreshToken: "refresh-secret", TokenType: "Bearer", ExpiresIn: 60}
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("polled", "poll", p)
	for name, out := range map[string]string{
		"%v": fmt.Sprintf("%v", p), "%+v": fmt.Sprintf("%+v", p), "%#v": fmt.Sprintf("%#v", p), "%s": fmt.Sprintf("<%s>", p),
		"pointer": fmt.Sprintf("%v", &p), "slog": logged.String(), "in a struct": fmt.Sprintf("%+v", struct{ P ciba.Poll }{p}),
	} {
		for _, secret := range []string{"access-secret", "id-secret", "refresh-secret"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s shows %s: %s", name, secret, out)
			}
		}
		if !strings.Contains(out, "[REDACTED]") || !strings.Contains(out, "approved") {
			t.Errorf("%s = %s", name, out)
		}
	}
	if p.Token != "access-secret" || p.IDToken != "id-secret" || p.RefreshToken != "refresh-secret" {
		t.Errorf("redacting changed the poll: %+v", p.Token)
	}
	if got := fmt.Sprint(ciba.Poll{State: ciba.Pending}); strings.Contains(got, "REDACTED") {
		t.Errorf("empty tokens are shown as redacted: %s", got)
	}
}

func TestPollTokenNotAnAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"server error":           {500, `{"error":"server_error"}`},
		"server error not oauth": {503, `{"message":"down"}`},
		"not json":               {200, "<html>"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			s.pollStatus, s.pollBody = tc.status, tc.body
			_, err := s.client().PollToken(bg, "req-1")
			var e *ciba.Error
			if !errors.As(err, &e) || e.Status != tc.status {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestTransportErrorIsNotAVerdict(t *testing.T) {
	s := newServer(t)
	c := s.client()
	s.Close()
	if _, err := c.PollToken(bg, "req-1"); err == nil {
		t.Error("no error")
	}
	if _, err := c.Authorize(bg, ciba.AuthorizeParams{LoginHint: "admin", Scope: "x"}); err == nil {
		t.Error("no error")
	}
}

func TestDiscover(t *testing.T) {
	doc := `{"issuer":"x","token_endpoint":"https://op/token","backchannel_authentication_endpoint":"https://op/bc"}`
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = io.WriteString(w, doc)
	}))
	defer srv.Close()
	got, err := ciba.Discover(bg, srv.Client(), srv.URL+"/oidc/")
	if err != nil || got != (ciba.Endpoints{BackchannelAuthenticationEndpoint: "https://op/bc", TokenEndpoint: "https://op/token"}) {
		t.Errorf("endpoints = %+v, %v", got, err)
	}
	if path != "/oidc/.well-known/openid-configuration" {
		t.Errorf("path = %s", path)
	}

	for name, body := range map[string]string{"no ciba": `{"token_endpoint":"https://op/token"}`, "no token": `{"backchannel_authentication_endpoint":"https://op/bc"}`} {
		doc = body
		if _, err := ciba.Discover(bg, srv.Client(), srv.URL); err == nil || !strings.Contains(err.Error(), "does not advertise") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	doc = "nope"
	var e *ciba.Error
	if _, err := ciba.Discover(bg, srv.Client(), srv.URL); !errors.As(err, &e) {
		t.Errorf("not json: %v", err)
	}
	if _, err := ciba.Discover(bg, srv.Client(), "http://127.0.0.1:1"); err == nil {
		t.Error("unreachable issuer")
	}
}

// DiscoverURL takes the document's own URL, wherever it is, and returns the endpoints as advertised, even
// on another host; the document's issuer is not compared to anything.
func TestDiscoverURLUsesTheURLAndTheAdvertisedEndpoints(t *testing.T) {
	var path, query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.RawQuery
		_, _ = io.WriteString(w, `{"issuer":"https://unrelated.example","token_endpoint":"https://other-host/token","backchannel_authentication_endpoint":"https://other-host/bc"}`)
	}))
	defer srv.Close()
	got, err := ciba.DiscoverURL(bg, srv.Client(), srv.URL+"/custom/doc.json?x=1")
	if err != nil || got.BackchannelAuthenticationEndpoint != "https://other-host/bc" || got.TokenEndpoint != "https://other-host/token" {
		t.Errorf("endpoints = %+v, %v", got, err)
	}
	if path != "/custom/doc.json" || query != "x=1" {
		t.Errorf("requested %s?%s", path, query)
	}
	if _, err := ciba.DiscoverURL(bg, srv.Client(), "http://127.0.0.1:1/x"); err == nil {
		t.Error("unreachable document")
	}
}
