package rancher_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// stubEnv answers every request the same.
type stubEnv rancher.Response

func (s stubEnv) Do(rancher.Request) (rancher.Response, error) { return rancher.Response(s), nil }

// A success status with a body of an unexpected shape is reported without the body: it could hold a token.
func TestUnexpectedSuccessNeverEchoesTheBody(t *testing.T) {
	const secret = "fake-token-do-not-leak"
	calls := map[string]func(rancher.Env) error{
		"user requests": func(e rancher.Env) error { _, err := rancher.UserRequests(e, "t"); return err },
		"decide":        func(e rancher.Env) error { return rancher.Decide(e, "t", "id", "approve") },
		"clusters":      func(e rancher.Env) error { _, err := rancher.ListClusters(e, "t"); return err },
		"oidc clients":  func(e rancher.Env) error { _, err := rancher.ListOIDCClients(e, "t"); return err },
		"ext tokens":    func(e rancher.Env) error { _, err := rancher.ListExtTokens(e, "t"); return err },
		"discovery":     func(e rancher.Env) error { _, err := rancher.Discovery(e); return err },
	}
	for name, call := range calls {
		for _, status := range []int{200, 201, 202} {
			for _, body := range []string{`"` + secret + `"`, `{"access_token":"` + secret + `","expires_in":"600"}`, "<html>" + secret + "</html>"} {
				err := call(stubEnv{Status: status, Body: []byte(body)})
				if err == nil {
					// An answer which does fit, as a 204 does for Decide, is not an error.
					continue
				}
				if strings.Contains(err.Error(), secret) {
					t.Errorf("%s, %d, %s: the error has the body: %v", name, status, body, err)
				}
				var se *rancher.StatusError
				if !errors.As(err, &se) || se.Status != status || !strings.Contains(err.Error(), "unexpected response from the server") {
					t.Errorf("%s, %d: err = %v", name, status, err)
				}
			}
		}
	}
}

// An error status still says what the server said, but not at any length, and not in the middle of a character.
func TestErrorBodiesAreCapped(t *testing.T) {
	long := strings.Repeat("é", 400)
	_, err := rancher.UserRequests(stubEnv{Status: 500, Body: []byte(long)}, "t")
	var se *rancher.StatusError
	if !errors.As(err, &se) || se.Message != strings.Repeat("é", 150) {
		t.Errorf("err = %v", err)
	}
	_, err = rancher.UserRequests(stubEnv{Status: 400, Body: []byte(`{"error_description":"bad token"}`)}, "t")
	if err == nil || err.Error() != "400: bad token" {
		t.Errorf("err = %v", err)
	}
}
