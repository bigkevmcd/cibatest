package rancher

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/bigkevmcd/cibatest/ciba"
)

// Rule is what a token may do, as the OIDC provider shows it.
type Rule struct {
	Verbs     []string `json:"verbs"`
	APIGroups []string `json:"apiGroups"`
	Resources []string `json:"resources"`
}

// RequestView is what the OIDC provider shows a user of a request waiting for them.
type RequestView struct {
	ID             string    `json:"id"`
	Client         string    `json:"client"`
	Description    string    `json:"description"`
	Agent          string    `json:"agent"`
	Scopes         []string  `json:"scopes"`
	Rules          []Rule    `json:"rules"`
	BindingMessage string    `json:"bindingMessage"`
	CreatedAt      time.Time `json:"createdAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	TokenTTL       int64     `json:"tokenTTLSeconds"`
}

// UserRequests returns the requests waiting for the user who owns the login token.
func UserRequests(env Env, token string) ([]RequestView, error) {
	resp, err := env.Do(Request{Method: "GET", Path: "/oidc/ciba/requests", Bearer: token})
	if err != nil {
		return nil, err
	}
	var views []RequestView
	if resp.Status != 200 || json.Unmarshal(resp.Body, &views) != nil {
		return nil, &StatusError{resp.Status, message(resp)}
	}
	return views, nil
}

// Decide approves ("approve") or denies ("deny") a request as the user who owns the login token.
func Decide(env Env, token, id, decision string) error {
	resp, err := env.Do(jsonRequest("POST", "/oidc/ciba/requests/"+id, token, map[string]string{"decision": decision}))
	if err != nil {
		return err
	}
	if resp.Status != 204 {
		return &StatusError{resp.Status, message(resp)}
	}
	return nil
}

// Client is the credentials of an OIDC client, which is how an agent asks for approval.
type Client struct{ ID, Secret string }

// CIBA returns a CIBA client for Rancher's backchannel and token endpoints, which makes its requests with env.
func (c Client) CIBA(env Env) *ciba.Client {
	return &ciba.Client{
		BackchannelAuthenticationEndpoint: envBase + "/oidc/bc-authorize",
		TokenEndpoint:                     envBase + "/oidc/token",
		ClientID:                          c.ID,
		ClientSecret:                      c.Secret,
		HTTP:                              envDoer{env},
	}
}

// envBase is a placeholder host: an Env knows where Rancher is and only the path of a URL is used.
const envBase = "http://env.invalid"

// envDoer adapts an Env to ciba.Doer. ciba takes the standard http.Client shape rather than Env's own
// Request and Response, so that outside programs use it with a plain *http.Client; this small adapter is
// the price of keeping Env (and the fake behind it) as the way the tool talks to Rancher.
type envDoer struct{ env Env }

func (d envDoer) Do(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		var err error
		if body, err = io.ReadAll(r.Body); err != nil {
			return nil, err
		}
	}
	req := Request{Method: r.Method, Path: r.URL.Path, ContentType: r.Header.Get("Content-Type"), Body: body}
	if id, secret, ok := r.BasicAuth(); ok {
		req.Basic = id + ":" + secret
	}
	resp, err := d.env.Do(req)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: resp.Status, Body: io.NopCloser(bytes.NewReader(resp.Body)), Header: http.Header{}}, nil
}
