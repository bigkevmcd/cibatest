package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/spf13/cobra"
)

// The exit codes of `cibatest request`, for scripts.
const (
	exitApproved    = 0
	exitRefused     = 1 // denied, expired, or any other answer of the provider
	exitUsage       = 2
	exitUnreachable = 3 // the provider could not be reached, or its discovery failed
)

const (
	maxRetries     = 5                // consecutive polls which could not be made before giving up
	maxBackoff     = 30 * time.Second // the longest wait between retries
	expiryGrace    = 10 * time.Second // how long past its expires_in the request is waited for
	defaultTimeout = 5 * time.Minute  // for a provider which says nothing of expires_in
)

// pacer is the time and the waiting of the command, which the tests replace.
type pacer struct {
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

var realPacer = pacer{now: time.Now, sleep: func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}}

// requestOpts are the flags of `cibatest request` which are not the shared ones.
type requestOpts struct {
	bindingMessage  string
	requestedExpiry int
	timeout         time.Duration
}

func newRequestCommand(getenv func(string) string, clk pacer) *cobra.Command {
	var o options
	var ro requestOpts
	cmd := &cobra.Command{
		Use:   "request",
		Short: "Make one CIBA request, wait for the decision and exit: 0 approved, 1 denied/expired/refused, 2 usage, 3 unreachable",
		Long: `Make one CIBA request and poll until it is decided. Progress goes to stderr. The last line on stdout is
RESULT: APPROVED, RESULT: DENIED, RESULT: EXPIRED or RESULT: ERROR <code>: <description>.
Exit codes: 0 approved, 1 denied, expired or refused by the provider, 2 bad usage, 3 the provider could not be
reached or its discovery failed. The auth_req_id and the tokens are never printed.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageFailure(cmd, fmt.Errorf("unexpected argument %q", args[0]))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := buildConfig(getenv, o, cmd.Flags())
			if err != nil {
				return usageFailure(cmd, err)
			}
			if err := checkRequestConfig(c, ro); err != nil {
				return usageFailure(cmd, err)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if code := runRequest(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), c, ro, clk); code != exitApproved {
				return &exitError{code, errors.New("not approved")}
			}
			return nil
		},
	}
	addFlags(cmd.Flags(), &o)
	cmd.Flags().StringVar(&ro.bindingMessage, "binding-message", "", "binding message shown to the approver (Keycloak: 1-50 characters of a-z A-Z 0-9 - . _ + / ! ? #, no spaces)")
	cmd.Flags().IntVar(&ro.requestedExpiry, "requested-expiry", 0, "requested_expiry in seconds (0: the provider's default)")
	cmd.Flags().DurationVar(&ro.timeout, "timeout", 0, "give up (RESULT: EXPIRED) this long after the request is accepted (default: its expires_in plus 10s)")
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error { return usageFailure(cmd, err) })
	return cmd
}

// usageFailure reports bad usage in the same shape as every other outcome, and is exit code 2.
func usageFailure(cmd *cobra.Command, err error) error {
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "cibatest request: %s\n(see cibatest request --help)\n", clean(err.Error()))
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "RESULT: ERROR usage: %s\n", clean(err.Error()))
	return &exitError{exitUsage, err}
}

// checkRequestConfig is what a request needs, which the TUI asks for in its form instead.
func checkRequestConfig(c config, ro requestOpts) error {
	switch {
	case c.Client.ID == "":
		return errors.New("--client-id (or CIBA_CLIENT_ID, RANCHER_CLIENT_ID) is needed")
	case c.Client.Secret == "":
		return errors.New("a client secret is needed: --client-secret-file, or CIBA_CLIENT_SECRET or RANCHER_CLIENT_SECRET")
	case strings.TrimSpace(c.LoginHint) == "":
		return errors.New("--login-hint (or CIBA_LOGIN_HINT, RANCHER_LOGIN_HINT) is needed")
	case ro.requestedExpiry < 0:
		return errors.New("--requested-expiry cannot be negative")
	case ro.timeout < 0:
		return errors.New("--timeout cannot be negative")
	}
	return nil
}

// scopesOrDefault is the scopes asked for: the ones given, or the default of the mode.
func (c config) scopesOrDefault() string {
	switch {
	case strings.TrimSpace(c.Scopes) != "":
		return strings.Join(strings.Fields(c.Scopes), " ")
	case c.generic():
		return providerScopes
	}
	return exampleScopes
}

// runRequest makes one request and follows it to its end, and returns the exit code. The polling is its
// own loop here, not the TUI's: the TUI follows several requests from the clock's ticks, while this follows
// one in a straight line; what they share is in the constants (the 5 second slow_down step, the default
// interval and the grace) and in the ciba package.
func runRequest(ctx context.Context, stdout, stderr io.Writer, c config, ro requestOpts, clk pacer) int {
	progress := func(format string, args ...any) { _, _ = fmt.Fprintf(stderr, format+"\n", args...) }
	result := func(code int, format string, args ...any) int {
		_, _ = fmt.Fprintf(stdout, "RESULT: "+format+"\n", args...)
		return code
	}
	interrupted := func() int {
		progress("interrupted")
		return result(exitRefused, "ERROR interrupted: stopped before the request was decided; it may still be pending at the provider")
	}
	refused := func(err error) int {
		var e *ciba.Error
		errors.As(err, &e)
		progress("%s", providerError(err))
		return result(exitRefused, "ERROR %s: %s", errCode(e), clean(e.Reason()))
	}
	unreachable := func(what string, err error) int {
		progress("%s: %s", what, clean(err.Error()))
		return result(exitUnreachable, "ERROR unreachable: %s: %s", what, clean(err.Error()))
	}
	// notAnswer is whether the error is a failure to get an answer, as opposed to the provider's verdict: the
	// network, or a gateway (such as ngrok's, with the provider behind it down) answering for it.
	notAnswer := func(err error) bool {
		var e *ciba.Error
		return !errors.As(err, &e) || (e.Code == "" && (e.Status == 502 || e.Status == 503 || e.Status == 504))
	}

	if c.generic() {
		progress("reading the discovery document %s", c.Provider.DiscoveryURL)
	}
	if err := c.resolve(ctx); err != nil {
		if ctx.Err() != nil {
			return interrupted()
		}
		return unreachable("discovery failed", err)
	}
	client, scope := c.cibaClient(c.Client), c.scopesOrDefault()
	if c.generic() {
		progress("backchannel endpoint %s", c.Provider.Endpoints.BackchannelAuthenticationEndpoint)
	}
	for _, w := range c.warnings() {
		progress("warning: %s", w)
	}
	progress("requesting approval from %q for scope %q as client %s", c.LoginHint, scope, c.Client.ID)
	auth, err := client.Authorize(ctx, ciba.AuthorizeParams{LoginHint: c.LoginHint, Scope: scope, BindingMessage: ro.bindingMessage, RequestedExpiry: ro.requestedExpiry})
	switch {
	case err != nil && ctx.Err() != nil:
		return interrupted()
	case err != nil && notAnswer(err):
		// Not tried again: the provider may have got the request, and a second would ask the user twice.
		return unreachable("could not make the request", err)
	case err != nil:
		return refused(err)
	}

	interval := time.Duration(auth.Interval) * time.Second
	if interval <= 0 {
		interval = defaultInterval
	}
	start := clk.now()
	timeout := ro.timeout
	if timeout == 0 {
		timeout = defaultTimeout
		if auth.ExpiresIn > 0 {
			timeout = time.Duration(auth.ExpiresIn)*time.Second + expiryGrace
		}
	}
	deadline := start.Add(timeout)
	expiresAt := start.Add(time.Duration(auth.ExpiresIn) * time.Second)
	progress("request accepted: expires in %ds, polling every %s, giving up in %s", auth.ExpiresIn, interval, timeout.Round(time.Second))

	wait, failures := interval, 0
	for {
		if err := clk.sleep(ctx, wait); err != nil {
			return interrupted()
		}
		// The time being up is only acted on after one more poll: the decision may have been made meanwhile.
		late := clk.now().After(deadline)
		timeUp := func() int {
			progress("no decision before the time was up")
			return result(exitRefused, "EXPIRED")
		}
		p, err := client.PollToken(ctx, auth.ID)
		if err != nil {
			if ctx.Err() != nil {
				return interrupted()
			}
			if late {
				return timeUp()
			}
			failures++
			if failures > maxRetries {
				return unreachable(fmt.Sprintf("could not poll after %d retries", maxRetries), err)
			}
			wait = min(time.Second<<(failures-1), maxBackoff)
			progress("poll failed (%s): retry %d of %d in %s", clean(err.Error()), failures, maxRetries, wait)
			continue
		}
		failures, wait = 0, interval
		switch p.State {
		case ciba.Pending:
			if late {
				return timeUp()
			}
			if auth.ExpiresIn > 0 {
				progress("pending, %s left", left(clk.now(), expiresAt))
			} else {
				progress("pending")
			}
		case ciba.SlowDown:
			if late {
				return timeUp()
			}
			interval += slowDownStep
			wait = interval
			progress("slow_down: the provider asks for polls further apart, now every %s", interval)
		case ciba.Approved:
			idToken := "no"
			if p.IDToken != "" {
				idToken = "yes"
			} else if containsWord(scope, "openid") {
				progress("warning: the scope has openid but no id_token came with the token")
			}
			refresh := "no"
			if p.RefreshToken != "" {
				refresh = "yes"
			}
			progress("approved: an access token was issued (type %s, expires in %ds, scope %q, id_token %s, refresh_token %s)", clean(p.TokenType), p.ExpiresIn, clean(p.Scope), idToken, refresh)
			return result(exitApproved, "APPROVED token_type=%s expires_in=%d id_token=%s", resultWord(p.TokenType), p.ExpiresIn, idToken)
		case ciba.Denied:
			progress("denied: the user said no (access_denied)")
			return result(exitRefused, "DENIED")
		case ciba.Expired:
			progress("expired: nobody decided in time (expired_token)")
			return result(exitRefused, "EXPIRED")
		default:
			if p.Err != nil {
				return refused(p.Err)
			}
			progress("failed: %s", clean(p.Detail))
			return result(exitRefused, "ERROR failed: %s", clean(p.Detail))
		}
	}
}

// resultWord is a value for the RESULT line, which has no spaces in it.
func resultWord(s string) string {
	if s = strings.Join(strings.Fields(clean(s)), "_"); s != "" {
		return s
	}
	return "unknown"
}

func containsWord(s, word string) bool {
	for _, w := range strings.Fields(s) {
		if w == word {
			return true
		}
	}
	return false
}
