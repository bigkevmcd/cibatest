package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"strings"
	"unicode"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// provider is the generic mode: any OpenID provider with CIBA in poll mode (Keycloak first), whose endpoints
// are the ones its discovery document advertises. There is no Rancher in this mode: no Env, no login token.
type provider struct {
	DiscoveryURL string       // the full URL of the discovery document
	HTTP         *http.Client // used for the discovery document and the CIBA requests
	Endpoints    ciba.Endpoints
}

// generic is whether the config is for a generic OpenID provider rather than Rancher.
func (c config) generic() bool { return c.Provider != nil }

// resolve reads the discovery document and fills in the endpoints. It does nothing in Rancher mode.
func (c *config) resolve(ctx context.Context) error {
	if c.Provider == nil {
		return nil
	}
	ep, err := ciba.DiscoverURL(ctx, c.Provider.HTTP, c.Provider.DiscoveryURL)
	if err != nil {
		return fmt.Errorf("discovery document %s: %w", c.Provider.DiscoveryURL, err)
	}
	c.Provider.Endpoints = ep
	if isPlainHTTP(ep.BackchannelAuthenticationEndpoint) || isPlainHTTP(ep.TokenEndpoint) {
		c.PlainHTTP = true
	}
	return nil
}

// cibaClient is the CIBA client for the credentials: against the provider's own endpoints, or Rancher's.
func (c config) cibaClient(cl rancher.Client) *ciba.Client {
	if c.Provider == nil {
		return cl.CIBA(c.Env)
	}
	return &ciba.Client{
		BackchannelAuthenticationEndpoint: c.Provider.Endpoints.BackchannelAuthenticationEndpoint,
		TokenEndpoint:                     c.Provider.Endpoints.TokenEndpoint,
		ClientID:                          cl.ID,
		ClientSecret:                      cl.Secret,
		HTTP:                              c.Provider.HTTP,
	}
}

// providerScopes is what the scopes start from in generic mode.
const providerScopes = "openid"

// validDiscoveryURL checks the URL of a discovery document: http or https, with a host.
func validDiscoveryURL(raw string) error {
	u, err := neturl.Parse(raw)
	if raw == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%q is not a URL like https://keycloak.example.com/realms/demo/.well-known/openid-configuration", raw)
	}
	return nil
}

// clean makes text from a server safe to print: anything which is not printable (control characters, which
// could move the cursor or change colours, among them) becomes a question mark.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}

// errCode is the OAuth error code of an error, or http_<status> if the server did not send one.
func errCode(e *ciba.Error) string {
	if e.Code != "" {
		return e.Code
	}
	return fmt.Sprintf("http_%d", e.Status)
}

// providerError is an error from the provider as text, with what it usually means, so that
// `invalid_request: invalid_user` is not left for the reader to decode.
func providerError(err error) string {
	var e *ciba.Error
	if !errors.As(err, &e) {
		return clean(err.Error())
	}
	text := errCode(e)
	if e.Description != "" {
		text += ": " + e.Description
	} else if e.Code == "" {
		text += ": " + e.Reason()
	}
	text = clean(text)
	if hint := keycloakHint(e); hint != "" {
		text += " (" + hint + ")"
	}
	return text
}

// keycloakHint says what Keycloak means by an error, where it is known. The texts are the ones of Keycloak's
// BackchannelAuthenticationEndpoint and CibaGrantType.
func keycloakHint(e *ciba.Error) string {
	switch {
	case e.Description == "invalid_user":
		return "Keycloak does not know that login hint, or the user is disabled: the hint is a username or an email"
	case e.Code == "invalid_binding_message":
		return "Keycloak allows 1-50 characters from a-z A-Z 0-9 - . _ + / ! ? # only: no spaces"
	case e.Code == "invalid_client":
		return "the client ID or secret is wrong, or the client is public or bearer-only: CIBA needs a confidential client"
	case e.Code == "unauthorized_client":
		return "the client is public: CIBA needs a confidential client"
	case e.Code == "invalid_scope":
		return "a scope is not one the client may ask for"
	case e.Code == "invalid_grant" && strings.Contains(e.Description, "CIBA Grant"):
		return "turn on the CIBA grant for the client"
	case e.Code == "access_denied":
		return "the user denied the request"
	case e.Code == "expired_token":
		return "nobody approved the request in time"
	case e.Code == "server_error" && e.Status >= 500:
		return "the provider could not hand the request to its approval service"
	case e.Description == "User code not supported":
		return "Keycloak does not support user_code"
	}
	return ""
}
