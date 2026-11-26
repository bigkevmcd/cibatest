// Package ranchertest is a fake Rancher OIDC provider, for testing code which uses package rancher.
package ranchertest

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// Epoch is when the fake's requests are made. They expire two minutes later.
var Epoch = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

const (
	ClientID     = "client-fake"
	ClientSecret = "fakesecret"
	// LoginToken is the one login token the fake accepts, for the user admin.
	LoginToken = "token-login:fake"
	// AgentToken is what an approved request is given.
	AgentToken = "ext/token-ciba1:cibatokensecret"
)

// Fake behaves as Rancher's OIDC provider for backchannel requests. The users are admin, who owns the login
// token, and carol.
type Fake struct {
	// SlowDowns is how many polls of a pending request are told to slow down, before pending again.
	SlowDowns int
	// Interval is the polling interval it asks for, in seconds. It is 5 if not set.
	Interval int
	// ServerError makes the list and the polls fail with a 500.
	ServerError bool
	// Clusters is how the agent token may list clusters: "" for Steve's path, "kube" for the Kubernetes-style
	// path only, "none" for neither, which refuses with a 403.
	Clusters string
	// OIDCClients is how the user may list OIDC clients: "" for Steve's path, "kube" for the Kubernetes-style
	// path only, "none" for neither, which refuses with a 403.
	OIDCClients string

	Reqs      []*Req
	Polls     int
	Decisions []Decision
	// ClusterCalls is the bearer token of each request to list clusters, in order.
	ClusterCalls []string
}

// Req is a request an agent made.
type Req struct {
	ID, Secret, Message, Scope, User, Status string
	Expires                                  time.Time
}

// Decision is what was sent to the approval endpoint.
type Decision struct {
	ID, Decision string
	Status       int
}

// New is a Fake with nothing in it.
func New() *Fake { return &Fake{} }

// Find returns the request with the ID, or nil.
func (f *Fake) Find(id string) *Req {
	for _, r := range f.Reqs {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// Do answers a request.
func (f *Fake) Do(r rancher.Request) (rancher.Response, error) {
	path, _, _ := strings.Cut(r.Path, "?")
	var status int
	var body string
	switch {
	case r.Method == "POST" && path == "/oidc/bc-authorize":
		status, body = f.authorize(r)
	case r.Method == "POST" && path == "/oidc/token":
		status, body = f.poll(r)
	case r.Method == "GET" && path == "/oidc/ciba/requests":
		status, body = f.list(r)
	case r.Method == "POST" && strings.HasPrefix(path, "/oidc/ciba/requests/"):
		status, body = f.decide(r, strings.TrimPrefix(path, "/oidc/ciba/requests/"))
	case r.Method == "GET" && (path == rancher.SteveClusters || path == rancher.KubeClusters):
		status, body = f.clusters(r, path)
	case r.Method == "GET" && path == rancher.ExtTokensPath:
		status, body = f.extTokens(r)
	case r.Method == "GET" && path == rancher.DiscoveryPath:
		status, body = f.discovery()
	case r.Method == "GET" && (path == rancher.SteveOIDCClients || path == rancher.KubeOIDCClients):
		status, body = f.oidcClients(r, path)
	default:
		status, body = 404, ""
	}
	return rancher.Response{Status: status, Body: []byte(body)}, nil
}

func (f *Fake) authorize(r rancher.Request) (int, string) {
	if r.Basic != ClientID+":"+ClientSecret {
		return 401, `{"error":"invalid_client"}`
	}
	form, _ := url.ParseQuery(string(r.Body))
	if form.Get("scope") == "" {
		return 400, `{"error":"invalid_scope","error_description":"scope is required"}`
	}
	n := len(f.Reqs) + 1
	req := &Req{
		ID: fmt.Sprintf("ciba-%016d", n), Secret: fmt.Sprintf("secret%d", n), Message: form.Get("binding_message"),
		Scope: form.Get("scope"), Status: "pending", Expires: Epoch.Add(2 * time.Minute),
		// Anyone who is not one of the two users gets a request nobody can approve, and the same response.
		User: map[string]string{"admin": "user-1", "carol": "user-2"}[form.Get("login_hint")],
	}
	f.Reqs = append(f.Reqs, req)
	interval := f.Interval
	if interval == 0 {
		interval = 5
	}
	return 200, fmt.Sprintf(`{"auth_req_id":"%s.%s","expires_in":120,"interval":%d}`, req.ID, req.Secret, interval)
}

func (f *Fake) poll(r rancher.Request) (int, string) {
	f.Polls++
	if f.ServerError {
		return 500, ""
	}
	form, _ := url.ParseQuery(string(r.Body))
	id, secret, _ := strings.Cut(form.Get("auth_req_id"), ".")
	req := f.Find(id)
	if r.Basic != ClientID+":"+ClientSecret || req == nil || req.Secret != secret {
		return 400, `{"error":"invalid_grant"}`
	}
	switch req.Status {
	case "approved":
		return 200, `{"access_token":"` + AgentToken + `","token_type":"Bearer","expires_in":600,"scope":"` + req.Scope + `"}`
	case "denied":
		return 400, `{"error":"access_denied"}`
	case "expired":
		return 400, `{"error":"expired_token"}`
	}
	if f.SlowDowns > 0 {
		f.SlowDowns--
		return 400, `{"error":"slow_down"}`
	}
	return 400, `{"error":"authorization_pending"}`
}

// list is what the OIDC provider shows the user of the login token: their requests which are pending.
func (f *Fake) list(r rancher.Request) (int, string) {
	if r.Bearer != LoginToken {
		return 401, `{"error":"invalid_request","error_description":"a login token is required"}`
	}
	if f.ServerError {
		return 500, `{"error":"server_error","error_description":"boom"}`
	}
	views := []map[string]any{}
	for _, req := range f.Reqs {
		if req.User == "user-1" && req.Status == "pending" {
			views = append(views, map[string]any{
				"id": req.ID, "client": "ops", "description": "the ops agent", "agent": "ops-agent",
				"scopes": strings.Fields(req.Scope), "bindingMessage": req.Message, "tokenTTLSeconds": 600,
				"createdAt": Epoch, "expiresAt": req.Expires,
				"rules": []map[string]any{{"verbs": []string{"get", "list"}, "apiGroups": []string{""}, "resources": []string{"pods"}}},
			})
		}
	}
	b, _ := json.Marshal(views)
	return 200, string(b)
}

// decide only lets the user a request asks decide it, and only while it is pending.
func (f *Fake) decide(r rancher.Request, id string) (int, string) {
	var body struct{ Decision string }
	_ = json.Unmarshal(r.Body, &body)
	call := Decision{ID: id, Decision: body.Decision}
	req := f.Find(id)
	switch {
	case r.Bearer != LoginToken:
		call.Status = 401
	case req == nil || req.User != "user-1" || req.Status != "pending":
		call.Status = 404
	default:
		req.Status = map[string]string{"approve": "approved", "deny": "denied"}[body.Decision]
		call.Status = 204
	}
	f.Decisions = append(f.Decisions, call)
	if call.Status == 404 {
		return 404, `{"error":"not_found","error_description":"no such request waiting for you"}`
	}
	return call.Status, ""
}

// clusters lists the clusters for the issued agent token, and for nothing else, as Rancher's authorization
// would not let the user's token be this agent.
func (f *Fake) clusters(r rancher.Request, path string) (int, string) {
	f.ClusterCalls = append(f.ClusterCalls, r.Bearer)
	switch {
	case r.Bearer != AgentToken:
		return 401, `{"type":"error","message":"Unauthorized"}`
	case f.Clusters == "none":
		return 403, `{"type":"error","message":"clusters.management.cattle.io is forbidden: cannot list resource"}`
	case path == rancher.SteveClusters && f.Clusters == "kube":
		return 404, `{"type":"error","message":"not found"}`
	case path == rancher.SteveClusters:
		return 200, `{"data":[{"id":"local","metadata":{"name":"local","state":{"name":"active"}},"spec":{"displayName":"local"}},` +
			`{"id":"c-m-abc","metadata":{"name":"c-m-abc","state":{"name":"provisioning"}},"spec":{"displayName":"downstream"}}]}`
	}
	return 200, `{"items":[{"metadata":{"name":"local"},"spec":{"displayName":"local"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`
}

const oidcClientObjects = `{"metadata":{"name":"ops-agent"},"spec":{"description":"Ops agent","redirectURIs":[],"tokenExpirationSeconds":3600,` +
	`"refreshTokenExpirationSeconds":86400,"backchannel":{"agentName":"ops-agent","requestExpirationSeconds":120,"tokenExpirationSeconds":600,` +
	`"scopes":[{"name":"read-pods","description":"Read pods","rules":[{"apiGroups":[""],"resources":["pods"],"verbs":["get","list"]}]},` +
	`{"name":"read-clusters","rules":[{"apiGroups":["management.cattle.io"],"resources":["clusters"],"verbs":["get","list"]}]}]}},` +
	`"status":{"clientID":"client-fake","clientSecrets":{"client-secret-1":{"createdAt":"1795532515","lastFiveCharacters":"j7z6r"}}}},` +
	`{"metadata":{"name":"grafana"},"spec":{"redirectURIs":["https://grafana.example.com/login"],"scopes":["openid","profile"],"tokenExpirationSeconds":3600,` +
	`"refreshTokenExpirationSeconds":86400},"status":{"clientID":"client-grafana"}}`

// oidcClients lists the OIDC clients for the user's login token.
func (f *Fake) oidcClients(r rancher.Request, path string) (int, string) {
	switch {
	case r.Bearer != LoginToken:
		return 401, `{"type":"error","message":"Unauthorized"}`
	case f.OIDCClients == "none":
		return 403, `{"type":"error","message":"oidcclients.management.cattle.io is forbidden: cannot list resource"}`
	case path == rancher.SteveOIDCClients && f.OIDCClients == "kube":
		return 404, `{"type":"error","message":"not found"}`
	case path == rancher.SteveOIDCClients:
		return 200, `{"data":[` + oidcClientObjects + `]}`
	}
	return 200, `{"items":[` + oidcClientObjects + `]}`
}

// discovery is the discovery document, which is public.
func (f *Fake) discovery() (int, string) {
	if f.ServerError {
		return 500, ""
	}
	return 200, `{"issuer":"https://rancher.example.com/oidc","token_endpoint":"https://rancher.example.com/oidc/token",` +
		`"backchannel_authentication_endpoint":"https://rancher.example.com/oidc/bc-authorize",` +
		`"backchannel_token_delivery_modes_supported":["poll"],"grant_types_supported":["authorization_code","refresh_token","urn:openid:params:grant-type:ciba"],` +
		`"scopes_supported":[],"claims_parameter_supported":false}`
}

// extTokens lists ext tokens. The user admin, who owns the login token, is shown all of them, as an
// administrator would be.
func (f *Fake) extTokens(r rancher.Request) (int, string) {
	if r.Bearer != LoginToken {
		return 401, `{"type":"error","message":"Unauthorized"}`
	}
	if f.ServerError {
		return 500, ""
	}
	return 200, `{"items":[` +
		`{"metadata":{"name":"token-login1","creationTimestamp":"2026-11-25T09:00:00Z"},"spec":{"userID":"user-1","userPrincipal":{"loginName":"admin","provider":"local"},` +
		`"kind":"session","ttl":57600000,"enabled":true},"status":{"current":true,"expiresAt":"2026-11-26T01:00:00Z","lastUsedAt":"2026-11-25T13:00:00Z"}},` +
		`{"metadata":{"name":"token-agent1","creationTimestamp":"2026-11-25T13:37:00Z"},"spec":{"userID":"user-1","userPrincipal":{"loginName":"admin","provider":"local"},` +
		`"kind":"agent","description":"Approved backchannel request ciba-1","ttl":600000,"enabled":true,` +
		`"agent":{"name":"ops-agent","rules":[{"apiGroups":[""],"resources":["pods"],"verbs":["get","list"]}]}},"status":{"expiresAt":"2026-11-25T13:47:00Z"}},` +
		`{"metadata":{"name":"token-old","creationTimestamp":"2026-11-20T09:00:00Z"},"spec":{"userID":"user-1","userPrincipal":{"loginName":"admin","provider":"local"},` +
		`"kind":"","ttl":3600000,"enabled":true},"status":{"expired":true,"expiresAt":"2026-11-20T10:00:00Z"}},` +
		`{"metadata":{"name":"token-carol1","creationTimestamp":"2026-11-25T10:00:00Z"},"spec":{"userID":"user-2","userPrincipal":{"loginName":"carol","provider":"local"},` +
		`"kind":"session","ttl":57600000,"enabled":true},"status":{"expiresAt":"2026-11-26T02:00:00Z"}}]}`
}
