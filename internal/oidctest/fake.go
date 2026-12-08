// Package oidctest is a fake OpenID provider for tests which behaves like Keycloak's CIBA support (poll
// mode): a discovery document, a backchannel authentication endpoint which validates the request the way
// Keycloak's BackchannelAuthenticationEndpoint does, and a token endpoint whose answers are scripted. It is
// an httptest server, so nothing leaves the machine.
package oidctest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// The fake credentials and values. None is real.
const (
	Realm        = "demo"
	ClientID     = "client-fake"
	ClientSecret = "fake-client-secret-not-real"
	AuthReqID    = "fake-auth-req-id-SECRET-0001"
	AccessToken  = "fake-access-token-0123456789-TAILSECRET"
	RefreshToken = "fake-refresh-token-TAILSECRET"
	IDToken      = "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0.idtokensecretsignature"
)

// Poll answers, for Script.
const (
	Pending   = "pending"
	SlowDown  = "slow_down"
	Approved  = "approved"
	Denied    = "denied"
	Expired   = "expired"
	Broken    = "broken" // the connection is closed without an answer
	Unwell    = "unwell" // 503 with a body which is not JSON
	NoIDToken = "approved-without-id-token"
)

// bindingMessage is Keycloak's rule for binding_message.
var bindingMessage = regexp.MustCompile(`^[a-zA-Z0-9-._+/!?#]{1,50}$`)

// Fake is the provider. Set the fields before the first request; read the records after.
type Fake struct {
	*httptest.Server

	Users     map[string]bool // login hint (username or email) to whether the user is enabled
	ExpiresIn int             // of the request; 120 if 0
	Interval  int             // seconds between polls; omitted from the answer if 0
	// Script is the answer to each poll in turn; once it is used up the last is repeated. Empty means pending.
	Script []string
	// NoDiscovery makes the discovery document 404.
	NoDiscovery bool
	// Document, if set, is the discovery document served instead of the usual one.
	Document string
	// RequireOpenID makes a request without openid in its scope invalid: Keycloak itself does not.
	RequireOpenID bool

	mu    sync.Mutex
	Auths []url.Values // the forms of the backchannel requests which got past validation
	Polls int
	// Raw is every form sent to either endpoint, for tests which look for secrets in the way.
	Raw []url.Values
}

// New starts a fake with the users alice (and her email) enabled and bob disabled.
func New() *Fake {
	f := &Fake{Users: map[string]bool{"alice": true, "alice@example.com": true, "bob": false}}
	f.Server = httptest.NewServer(f)
	return f
}

// NewTLS is New, served over https with a certificate nobody trusts, to try --insecure.
func NewTLS() *Fake {
	f := &Fake{Users: map[string]bool{"alice": true}}
	f.Server = httptest.NewTLSServer(f)
	return f
}

// Base is the URL of the realm; the document is under it.
func (f *Fake) Base() string { return f.URL + "/realms/" + Realm }

// DiscoveryURL is the URL of the discovery document.
func (f *Fake) DiscoveryURL() string { return f.Base() + "/.well-known/openid-configuration" }

// BackchannelPath and TokenPath are Keycloak's.
const (
	BackchannelPath = "/realms/" + Realm + "/protocol/openid-connect/ext/ciba/auth"
	TokenPath       = "/realms/" + Realm + "/protocol/openid-connect/token"
)

// DocumentFor is the usual discovery document with the endpoints under base.
func DocumentFor(base string) string {
	return fmt.Sprintf(`{"issuer":%q,"token_endpoint":%q,"backchannel_authentication_endpoint":%q,`+
		`"backchannel_token_delivery_modes_supported":["poll","ping"],`+
		`"grant_types_supported":["authorization_code","refresh_token","urn:openid:params:grant-type:ciba"],`+
		`"token_endpoint_auth_methods_supported":["client_secret_basic","client_secret_post"]}`,
		base+"/realms/"+Realm, base+TokenPath, base+BackchannelPath)
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == "GET" && r.URL.Path == "/realms/"+Realm+"/.well-known/openid-configuration":
		if f.NoDiscovery {
			http.NotFound(w, r)
			return
		}
		doc := f.Document
		if doc == "" {
			doc = DocumentFor(f.URL)
		}
		_, _ = fmt.Fprint(w, doc)
	case r.Method == "POST" && r.URL.Path == BackchannelPath:
		f.backchannel(w, r)
	case r.Method == "POST" && r.URL.Path == TokenPath:
		f.token(w, r)
	default:
		http.NotFound(w, r)
	}
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := json.Marshal(map[string]string{"error": code, "error_description": description})
	_, _ = w.Write(b)
}

// authenticate is client authentication by client_secret_basic or client_secret_post.
func authenticate(r *http.Request, form url.Values) bool {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = form.Get("client_id"), form.Get("client_secret")
	}
	return id == ClientID && secret == ClientSecret
}

func (f *Fake) backchannel(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		oauthError(w, 415, "invalid_request", "unsupported content type")
		return
	}
	_ = r.ParseForm()
	form := r.PostForm
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Raw = append(f.Raw, form)
	if !authenticate(r, form) {
		oauthError(w, 401, "invalid_client", "Invalid client or Invalid client credentials")
		return
	}
	for _, values := range form {
		if len(values) != 1 {
			oauthError(w, 400, "invalid_request", "duplicated parameter")
			return
		}
	}
	scope := form.Get("scope")
	switch {
	case !form.Has("scope"):
		oauthError(w, 400, "invalid_request", "missing parameter : scope")
		return
	case !form.Has("login_hint"):
		oauthError(w, 400, "invalid_request", "missing parameter : login_hint")
		return
	}
	if enabled, known := f.Users[form.Get("login_hint")]; !known || !enabled {
		oauthError(w, 400, "invalid_request", "invalid_user")
		return
	}
	if f.RequireOpenID && !containsWord(scope, "openid") {
		oauthError(w, 400, "invalid_scope", "Invalid scopes: "+scope)
		return
	}
	for _, s := range strings.Fields(scope) {
		if s != "openid" && s != "profile" && s != "email" {
			oauthError(w, 400, "invalid_scope", "Invalid scopes: "+scope)
			return
		}
	}
	if form.Has("binding_message") && !bindingMessage.MatchString(form.Get("binding_message")) {
		oauthError(w, 400, "invalid_binding_message", "the binding_message value has to be max 50 characters in length and must contain only basic plain-text characters without spaces")
		return
	}
	if form.Has("requested_expiry") {
		if _, err := strconv.Atoi(form.Get("requested_expiry")); err != nil {
			oauthError(w, 400, "invalid_request", "For input string: \""+form.Get("requested_expiry")+"\"")
			return
		}
	}
	if form.Has("user_code") {
		oauthError(w, 400, "invalid_request", "User code not supported")
		return
	}
	f.Auths = append(f.Auths, form)
	expires := f.ExpiresIn
	if expires == 0 {
		expires = 120
	}
	body := map[string]any{"auth_req_id": AuthReqID, "expires_in": expires}
	if f.Interval > 0 {
		body["interval"] = f.Interval
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func containsWord(s, word string) bool {
	for _, w := range strings.Fields(s) {
		if w == word {
			return true
		}
	}
	return false
}

func (f *Fake) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	form := r.PostForm
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Raw = append(f.Raw, form)
	if !authenticate(r, form) {
		oauthError(w, 401, "invalid_client", "Invalid client or Invalid client credentials")
		return
	}
	if form.Get("grant_type") != "urn:openid:params:grant-type:ciba" {
		oauthError(w, 400, "unsupported_grant_type", "Unsupported grant_type")
		return
	}
	if form.Get("auth_req_id") != AuthReqID {
		oauthError(w, 400, "invalid_grant", "Invalid auth_req_id")
		return
	}
	answer := Pending
	if len(f.Script) > 0 {
		answer = f.Script[min(f.Polls, len(f.Script)-1)]
	}
	f.Polls++
	switch answer {
	case Approved, NoIDToken:
		doc := map[string]any{"access_token": AccessToken, "token_type": "Bearer", "expires_in": 300,
			"refresh_token": RefreshToken, "scope": "openid profile"}
		if answer == Approved {
			doc["id_token"] = IDToken
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	case Denied:
		oauthError(w, 400, "access_denied", "not authorized")
	case Expired:
		oauthError(w, 400, "expired_token", "authentication timed out")
	case SlowDown:
		oauthError(w, 400, "slow_down", "too early to access")
	case Broken:
		if h, ok := w.(http.Hijacker); ok {
			if c, _, err := h.Hijack(); err == nil {
				_ = c.Close()
			}
		}
	case Unwell:
		w.WriteHeader(503)
		_, _ = fmt.Fprint(w, "<html>upstream unavailable</html>")
	default:
		oauthError(w, 400, "authorization_pending", "The authorization request is still pending as the end-user hasn't yet been authenticated.")
	}
}

// PollCount returns the number of polls made so far.
func (f *Fake) PollCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Polls
}

// Forms returns a copy of every form sent so far.
func (f *Fake) Forms() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.Raw...)
}

// Authorized returns a copy of the accepted backchannel requests.
func (f *Fake) Authorized() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.Auths...)
}
