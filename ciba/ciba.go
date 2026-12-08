package ciba

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GrantType is the token endpoint grant type of a CIBA poll.
const GrantType = "urn:openid:params:grant-type:ciba"

// Doer makes HTTP requests. *http.Client is one. It is an interface so that tests, or programs with their
// own transport, can stand in for the network.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client makes CIBA requests as an OpenID client, authenticating with HTTP basic authentication.
type Client struct {
	BackchannelAuthenticationEndpoint string // URL the authentication request is posted to
	TokenEndpoint                     string // URL polled for the result
	ClientID                          string
	ClientSecret                      string
	HTTP                              Doer // http.DefaultClient if nil
}

func (c *Client) doer() Doer {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

// AuthorizeParams are the parameters of a backchannel authentication request. New parameters will be added
// as fields, so build it with field names.
type AuthorizeParams struct {
	LoginHint      string // who is to be asked: its meaning belongs to the server
	Scope          string // space separated; CIBA requires openid among them, though a server may accept without
	BindingMessage string // optional: shown to the user to identify the request

	// RequestedExpiry is requested_expiry, the seconds the request should live, if above 0.
	RequestedExpiry int
}

// AuthRequest is the server accepting a backchannel authentication request.
type AuthRequest struct {
	ID        string // auth_req_id, which is the receipt for polling: keep it secret
	ExpiresIn int    // seconds the request lives
	Interval  int    // seconds to wait between polls; 0 if the server did not say (the spec's default is 5)
}

// Authorize asks the server to ask the user named by LoginHint for approval of the Scope. A refusal is an
// *Error. An answer with a success status which is not the expected one is an *Error too, whose text does not
// include the body, which may hold the receipt.
func (c *Client) Authorize(ctx context.Context, p AuthorizeParams) (AuthRequest, error) {
	form := url.Values{"login_hint": {p.LoginHint}, "scope": {p.Scope}}
	if p.BindingMessage != "" {
		form.Set("binding_message", p.BindingMessage)
	}
	if p.RequestedExpiry > 0 {
		form.Set("requested_expiry", strconv.Itoa(p.RequestedExpiry))
	}
	status, body, err := c.post(ctx, c.BackchannelAuthenticationEndpoint, form)
	if err != nil {
		return AuthRequest{}, err
	}
	var doc struct {
		ID        string `json:"auth_req_id"`
		ExpiresIn int    `json:"expires_in"`
		Interval  int    `json:"interval"`
	}
	if status != 200 || json.Unmarshal(body, &doc) != nil || doc.ID == "" {
		return AuthRequest{}, newError(status, body)
	}
	return AuthRequest{doc.ID, doc.ExpiresIn, doc.Interval}, nil
}

// PollState is how a backchannel request stands.
type PollState string

const (
	Pending  PollState = "pending"
	SlowDown PollState = "slow_down" // still pending, and the server wants polls further apart (add 5 seconds)
	Approved PollState = "approved"
	Denied   PollState = "denied"
	Expired  PollState = "expired"
	Failed   PollState = "failed" // any other error, which ends the request
)

// Poll is the answer to polling the token endpoint. Token, IDToken and RefreshToken are credentials: a Poll
// formats with them redacted (%v, %+v, %#v and log/slog), but they are plain fields, so do not log them.
type Poll struct {
	State        PollState
	Token        string // access token, when approved
	TokenType    string // as the server said, usually Bearer
	IDToken      string // when the server issued one (for the openid scope)
	RefreshToken string // when the server issued one
	ExpiresIn    int    // seconds, of the token
	Scope        string
	Detail       string // why, when failed
	Err          *Error // the server's error, when failed
}

const redacted = "[REDACTED]"

func (p Poll) redact() Poll {
	for _, s := range []*string{&p.Token, &p.IDToken, &p.RefreshToken} {
		if *s != "" {
			*s = redacted
		}
	}
	return p
}

// String is the Poll with its tokens redacted.
func (p Poll) String() string { return fmt.Sprintf("%+v", pollPlain(p.redact())) }

// GoString is the Poll with its tokens redacted, for %#v.
func (p Poll) GoString() string { return fmt.Sprintf("ciba.Poll(%s)", p.String()) }

// LogValue is the Poll with its tokens redacted, for log/slog.
func (p Poll) LogValue() slog.Value { return slog.StringValue(p.String()) }

// pollPlain has Poll's fields but not its methods, so that formatting it does not recurse.
type pollPlain Poll

// PollToken asks whether the user has decided. An error is a failure to ask (the network, a server error
// or an answer which is not JSON), which is worth asking again; its text never includes the body of a success
// status answer, which may hold the token; the server's verdicts are in the Poll.
func (c *Client) PollToken(ctx context.Context, authReqID string) (Poll, error) {
	status, body, err := c.post(ctx, c.TokenEndpoint, url.Values{"grant_type": {GrantType}, "auth_req_id": {authReqID}})
	if err != nil {
		return Poll{}, err
	}
	var doc struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
		Error        string `json:"error"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return Poll{}, newError(status, body)
	}
	switch {
	case doc.AccessToken != "":
		return Poll{State: Approved, Token: doc.AccessToken, TokenType: doc.TokenType, IDToken: doc.IDToken,
			RefreshToken: doc.RefreshToken, ExpiresIn: doc.ExpiresIn, Scope: doc.Scope}, nil
	case doc.Error == "authorization_pending":
		return Poll{State: Pending}, nil
	case doc.Error == "slow_down":
		return Poll{State: SlowDown}, nil
	case doc.Error == "access_denied":
		return Poll{State: Denied}, nil
	case doc.Error == "expired_token":
		return Poll{State: Expired}, nil
	case status >= 500:
		return Poll{}, newError(status, body)
	}
	e := newError(status, body)
	return Poll{State: Failed, Detail: e.Reason(), Err: e}, nil
}

func (c *Client) post(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(c.ClientID, c.ClientSecret)
	return do(c.doer(), req)
}

func do(d Doer, req *http.Request) (int, []byte, error) {
	resp, err := d.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }() // nothing to do if closing fails
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}

// unexpected is the whole text for a success status answer which is not what was expected: the body of one
// may hold a token or a receipt and is never put into an error.
const unexpected = "unexpected response from the server"

// Error is an answer from the server which is not the one asked for. Code is the OAuth error code
// (invalid_grant, invalid_client, ...) and Description its error_description, either of which may be empty
// if the server did not send an OAuth error. For a 2xx status they are always empty and the text is fixed.
type Error struct {
	Status      int
	Code        string
	Description string
	message     string
}

func (e *Error) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Reason()) }

// Reason is the reason alone: the description, or the server's message, or the code, or the start of the body.
func (e *Error) Reason() string {
	for _, s := range []string{e.Description, e.message, e.Code} {
		if s != "" {
			return s
		}
	}
	return http.StatusText(e.Status)
}

// maxMessage is the most of a body, in bytes, that an error carries.
const maxMessage = 300

func newError(status int, body []byte) *Error {
	e := &Error{Status: status}
	if status >= 200 && status < 300 {
		e.message = unexpected
		return e
	}
	var doc struct {
		Description string `json:"error_description"`
		Error       string `json:"error"`
		Message     string `json:"message"`
	}
	if json.Unmarshal(body, &doc) == nil {
		e.Code, e.Description, e.message = doc.Error, doc.Description, doc.Message
		if e.Description != "" || e.message != "" || e.Code != "" {
			return e
		}
	}
	e.message = truncate(strings.TrimSpace(string(body)), maxMessage)
	return e
}

// truncate cuts s to at most n bytes, not in the middle of a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
