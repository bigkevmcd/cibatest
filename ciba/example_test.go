package ciba_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/bigkevmcd/cibatest/ciba"
)

// A request is started, then polled at the server's interval, which grows by 5 seconds each time the server
// says slow_down, until the user approves, denies, or the request expires.
func Example() {
	// A stand-in for the OpenID provider: it asks for slower polls, then is pending, then approves.
	answers := []struct {
		status int
		body   string
	}{
		{400, `{"error":"slow_down"}`},
		{400, `{"error":"authorization_pending"}`},
		{200, `{"access_token":"the-token","expires_in":600,"scope":"read-pods"}`},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/bc-authorize", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"auth_req_id":"req-1","expires_in":120,"interval":5}`)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		a := answers[0]
		answers = answers[1:]
		w.WriteHeader(a.status)
		_, _ = fmt.Fprint(w, a.body)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx := context.Background()
	client := &ciba.Client{
		BackchannelAuthenticationEndpoint: srv.URL + "/bc-authorize",
		TokenEndpoint:                     srv.URL + "/token",
		ClientID:                          "agent", ClientSecret: "secret",
	}
	auth, err := client.Authorize(ctx, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods", BindingMessage: "List the pods"})
	if err != nil {
		fmt.Println("refused:", err)
		return
	}
	interval := time.Duration(auth.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second // the spec's default
	}
	deadline := time.Now().Add(time.Duration(auth.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		fmt.Println("polling in", interval) // a real program sleeps for the interval here
		poll, err := client.PollToken(ctx, auth.ID)
		if err != nil { // could not ask (network, server error): ask again
			continue
		}
		switch poll.State {
		case ciba.SlowDown:
			interval += 5 * time.Second
		case ciba.Pending:
		case ciba.Approved:
			fmt.Println("approved:", poll.Token, poll.ExpiresIn)
			return
		case ciba.Denied:
			fmt.Println("denied")
			return
		case ciba.Expired:
			fmt.Println("expired")
			return
		case ciba.Failed:
			fmt.Println("failed:", poll.Err.Code, poll.Detail)
			return
		}
	}
	// Output:
	// polling in 5s
	// polling in 10s
	// polling in 10s
	// approved: the-token 600
}
