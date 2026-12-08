// Package rancher is the little cibatest needs of Rancher: an HTTP client, the CIBA backchannel calls an
// agent makes with its client's credentials, and the approval calls a user makes with a login token.
package rancher

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// Env makes requests to Rancher. It is an interface so that tests can stand in for Rancher.
type Env interface {
	Do(Request) (Response, error)
}

// Request is an HTTP request to Rancher.
type Request struct {
	Method      string
	Path        string
	Bearer      string // sent as Authorization: Bearer
	Basic       string // client:secret, sent as basic authentication
	ContentType string
	Body        []byte
}

// Response is what Rancher answered.
type Response struct {
	Status int
	Body   []byte
}

// HTTPEnv makes the requests with net/http.
type HTTPEnv struct {
	base   string
	client *http.Client
}

// NewHTTPEnv returns an Env for the Rancher at the URL. With insecure its certificate is not checked.
func NewHTTPEnv(rawURL string, insecure bool) (*HTTPEnv, error) {
	u, err := url.Parse(rawURL)
	if rawURL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("%q is not a URL like https://rancher.example.com", rawURL)
	}
	return &HTTPEnv{base: strings.TrimRight(u.String(), "/"), client: NewHTTPClient(insecure)}, nil
}

// NewHTTPClient is the HTTP client the tool uses for everything: a 30 second timeout and no following of
// redirects, since the credentials are not for wherever one leads. With insecure the certificate of the
// server is not checked.
func NewHTTPClient(insecure bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- asked for, for test servers
	}
	return &http.Client{
		Timeout:       30 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Do makes the request.
func (e *HTTPEnv) Do(r Request) (Response, error) {
	req, err := http.NewRequest(r.Method, e.base+r.Path, bytes.NewReader(r.Body))
	if err != nil {
		return Response{}, err
	}
	if r.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+r.Bearer)
	}
	if r.Basic != "" {
		id, secret, _ := strings.Cut(r.Basic, ":")
		req.SetBasicAuth(id, secret)
	}
	if r.ContentType != "" {
		req.Header.Set("Content-Type", r.ContentType)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }() // nothing to do if closing fails
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Response{}, err
	}
	return Response{Status: resp.StatusCode, Body: body}, nil
}

// StatusError is an answer from Rancher which is not the one asked for.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Message) }

// unexpected is the whole text for a success status answer which is not what was expected: the body of one
// may hold a token and is never put into an error.
const unexpected = "unexpected response from the server"

// maxMessage is the most of a body, in bytes, that an error carries.
const maxMessage = 300

// message is the reason in an error response, whichever of the usual fields has it, or the start of the
// body. For a success status, which can only be here because the answer was not the expected one, it is a
// fixed text and never any of the body.
func message(resp Response) string {
	if resp.Status >= 200 && resp.Status < 300 {
		return unexpected
	}
	var doc struct {
		Description string `json:"error_description"`
		Error       string `json:"error"`
		Message     string `json:"message"`
	}
	if json.Unmarshal(resp.Body, &doc) == nil {
		for _, s := range []string{doc.Description, doc.Message, doc.Error} {
			if s != "" {
				return s
			}
		}
	}
	text := strings.TrimSpace(string(resp.Body))
	if text == "" {
		return http.StatusText(resp.Status)
	}
	return truncate(text, maxMessage)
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

func jsonRequest(method, path, token string, body any) Request {
	b, _ := json.Marshal(body)
	return Request{Method: method, Path: path, Bearer: token, ContentType: "application/json", Body: b}
}
