package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigkevmcd/cibatest/internal/oidctest"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// fakePacer is time which only moves when the command waits, and records the waits.
type fakePacer struct {
	c      *clock
	sleeps []time.Duration
	// onSleep is called with the number of waits so far, before the wait ends.
	onSleep func(n int) error
}

func (p *fakePacer) pacer() pacer {
	return pacer{now: p.c.now, sleep: func(ctx context.Context, d time.Duration) error {
		p.sleeps = append(p.sleeps, d)
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.onSleep != nil {
			if err := p.onSleep(len(p.sleeps)); err != nil {
				return err
			}
		}
		p.c.advance(d)
		return nil
	}}
}

type outcome struct {
	code           int
	stdout, stderr string
}

// runCLI runs `cibatest <args>` with the environment, as main does, and returns the exit code and output.
func runCLI(t *testing.T, ctx context.Context, p pacer, env map[string]string, args ...string) outcome {
	t.Helper()
	cmd := newRootCommand(func(k string) string { return env[k] }, func(config) error {
		t.Error("the screen was started")
		return nil
	}, p)
	var out, errOut bytes.Buffer
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err := cmd.ExecuteContext(ctx)
	o := outcome{stdout: out.String(), stderr: errOut.String()}
	var ee *exitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		o.code = ee.code
	default:
		o.code = 1
	}
	noSecrets(t, "stdout", o.stdout)
	noSecrets(t, "stderr", o.stderr)
	return o
}

// requestArgs are the flags of a request to the fake, with the credentials from the environment.
func requestArgs(f *oidctest.Fake, more ...string) []string {
	return append([]string{"request", "--discovery-url", f.DiscoveryURL(), "--client-id", oidctest.ClientID, "--login-hint", "alice"}, more...)
}

var fakeEnv = map[string]string{"CIBA_CLIENT_SECRET": oidctest.ClientSecret}

func TestRequestApproved(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Pending, oidctest.SlowDown, oidctest.Approved}
	fp := &fakePacer{c: newClock()}
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f, "--binding-message", "Deploy-it_1", "--requested-expiry", "90")...)
	if o.code != 0 || o.stdout != "RESULT: APPROVED token_type=Bearer expires_in=300 id_token=yes\n" {
		t.Errorf("code %d, stdout %q\nstderr:\n%s", o.code, o.stdout, o.stderr)
	}
	contains(t, o.stderr, "request accepted: expires in 120s, polling every 5s", "pending, 1m55s left", "slow_down", "now every 10s", "approved:", "refresh_token yes")
	// The interval is kept (5s), and slow_down adds 5s to it for the polls after (10s).
	want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second}
	if len(fp.sleeps) != 3 || fp.sleeps[0] != want[0] || fp.sleeps[1] != want[1] || fp.sleeps[2] != want[2] {
		t.Errorf("waits = %v, want %v", fp.sleeps, want)
	}
	got := f.Authorized()
	if len(got) != 1 || got[0].Get("binding_message") != "Deploy-it_1" || got[0].Get("requested_expiry") != "90" || got[0].Get("scope") != "openid" || got[0].Get("login_hint") != "alice" {
		t.Errorf("request = %v", got)
	}
}

func TestRequestHonoursTheServersInterval(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Interval = 2
	f.Script = []string{oidctest.Pending, oidctest.Approved}
	fp := &fakePacer{c: newClock()}
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f, "--scopes", "openid profile")...)
	if o.code != 0 || len(fp.sleeps) != 2 || fp.sleeps[0] != 2*time.Second || fp.sleeps[1] != 2*time.Second {
		t.Errorf("code %d, waits %v\n%s", o.code, fp.sleeps, o.stderr)
	}
	if f.Authorized()[0].Get("scope") != "openid profile" {
		t.Errorf("scope = %q", f.Authorized()[0].Get("scope"))
	}
}

func TestRequestEverythingFromTheEnvironment(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Approved}
	env := map[string]string{"CIBA_DISCOVERY_URL": f.DiscoveryURL(), "CIBA_CLIENT_ID": oidctest.ClientID, "CIBA_CLIENT_SECRET": oidctest.ClientSecret, "CIBA_LOGIN_HINT": "alice@example.com"}
	o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), env, "request")
	if o.code != 0 || !strings.HasPrefix(o.stdout, "RESULT: APPROVED") {
		t.Errorf("code %d\n%s%s", o.code, o.stdout, o.stderr)
	}
}

func TestRequestIDTokenYesOrNo(t *testing.T) {
	for _, tc := range []struct {
		scope, script, want string
		warning             bool
	}{
		{"openid", oidctest.NoIDToken, "id_token=no", true},
		{"profile", oidctest.NoIDToken, "id_token=no", false},
	} {
		f := oidctest.New()
		f.Script = []string{tc.script}
		o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f, "--scopes", tc.scope)...)
		if o.code != 0 || !strings.Contains(o.stdout, tc.want) || strings.Contains(o.stderr, "no id_token came") != tc.warning {
			t.Errorf("%s: code %d\n%s%s", tc.scope, o.code, o.stdout, o.stderr)
		}
		f.Close()
	}
}

func TestRequestDeniedAndExpired(t *testing.T) {
	for script, want := range map[string]string{oidctest.Denied: "RESULT: DENIED\n", oidctest.Expired: "RESULT: EXPIRED\n"} {
		f := oidctest.New()
		f.Script = []string{oidctest.Pending, script}
		o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f)...)
		if o.code != 1 || o.stdout != want {
			t.Errorf("%s: code %d, stdout %q\n%s", script, o.code, o.stdout, o.stderr)
		}
		f.Close()
	}
}

func TestRequestStopsWhenTheTimeIsUp(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.ExpiresIn = 30 // and the provider never says expired_token
	fp := &fakePacer{c: newClock()}
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f)...)
	if o.code != 1 || o.stdout != "RESULT: EXPIRED\n" {
		t.Errorf("code %d, stdout %q\n%s", o.code, o.stdout, o.stderr)
	}
	// expires_in 30 and a grace of 10: the last poll is the first one after 40s, and it did not go on for ever.
	if n := f.PollCount(); n < 6 || n > 9 {
		t.Errorf("%d polls", n)
	}
	if elapsed := fp.c.now().Sub(ranchertest.Epoch); elapsed > 50*time.Second {
		t.Errorf("waited %s", elapsed)
	}
	contains(t, o.stderr, "giving up in 40s")

	f2 := oidctest.New()
	defer f2.Close()
	fp = &fakePacer{c: newClock()}
	o = runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f2, "--timeout", "12s")...)
	if o.code != 1 || o.stdout != "RESULT: EXPIRED\n" || f2.PollCount() > 3 {
		t.Errorf("--timeout: code %d, %d polls\n%s", o.code, f2.PollCount(), o.stderr)
	}
}

func TestRequestPollsOnceMoreAtTheDeadline(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Approved}
	fp := &fakePacer{c: newClock()}
	// The first wait (5s) ends after the 3s timeout, but the decision may already be made: ask before giving up.
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f, "--timeout", "3s")...)
	if o.code != 0 || !strings.HasPrefix(o.stdout, "RESULT: APPROVED") || f.PollCount() != 1 {
		t.Errorf("code %d, %d polls, stdout %q\n%s", o.code, f.PollCount(), o.stdout, o.stderr)
	}
}

func TestRequestRefusedByTheProvider(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		env    map[string]string
		stdout string
		stderr string
	}{
		"unknown user":     {args: []string{"--login-hint", "nobody"}, stdout: "RESULT: ERROR invalid_request: invalid_user\n", stderr: "does not know that login hint"},
		"disabled user":    {args: []string{"--login-hint", "bob"}, stdout: "RESULT: ERROR invalid_request: invalid_user\n"},
		"binding message":  {args: []string{"--binding-message", "has spaces"}, stdout: "RESULT: ERROR invalid_binding_message: ", stderr: "no spaces"},
		"bad secret":       {env: map[string]string{"CIBA_CLIENT_SECRET": "wrong"}, stdout: "RESULT: ERROR invalid_client: ", stderr: "client ID or secret is wrong"},
		"requested expiry": {args: []string{"--requested-expiry", "7"}, stdout: "RESULT: APPROVED"},
		"unknown scope":    {args: []string{"--scopes", "openid nonsense"}, stdout: "RESULT: ERROR invalid_scope: Invalid scopes: openid nonsense\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := oidctest.New()
			defer f.Close()
			f.Script = []string{oidctest.Approved}
			env := tc.env
			if env == nil {
				env = fakeEnv
			}
			o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), env, requestArgs(f, tc.args...)...)
			if !strings.HasPrefix(o.stdout, tc.stdout) || strings.Count(o.stdout, "\n") != 1 || !strings.Contains(o.stderr, tc.stderr) {
				t.Errorf("stdout %q, stderr:\n%s", o.stdout, o.stderr)
			}
			wantCode := 1
			if strings.HasPrefix(tc.stdout, "RESULT: APPROVED") {
				wantCode = 0
			}
			if o.code != wantCode {
				t.Errorf("code %d", o.code)
			}
			if wantCode == 1 && f.PollCount() != 0 {
				t.Error("polled a request which was refused")
			}
		})
	}
}

func TestRequestDiscoveryFailureIsExit3(t *testing.T) {
	f := oidctest.New()
	f.NoDiscovery = true
	o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f)...)
	if o.code != 3 || !strings.HasPrefix(o.stdout, "RESULT: ERROR unreachable: discovery failed: ") || strings.Count(o.stdout, "\n") != 1 {
		t.Errorf("404: code %d, stdout %q", o.code, o.stdout)
	}
	if len(f.Forms()) != 0 {
		t.Error("a request was made without discovery")
	}

	f.NoDiscovery = false
	f.Document = `{"issuer":"x"}`
	if o = runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f)...); o.code != 3 || !strings.Contains(o.stderr, "does not advertise") {
		t.Errorf("no endpoints: code %d\n%s", o.code, o.stderr)
	}
	f.Document = ""
	args := requestArgs(f)
	f.Close()
	if o = runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, args...); o.code != 3 || !strings.HasPrefix(o.stdout, "RESULT: ERROR unreachable:") {
		t.Errorf("no server: code %d, stdout %q", o.code, o.stdout)
	}
}

func TestRequestProviderUnreachableAfterDiscoveryIsExit3(t *testing.T) {
	dead := oidctest.New()
	dead.Close()
	doc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(oidctest.DocumentFor(dead.URL))) }))
	defer doc.Close()
	o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, "request", "--discovery-url", doc.URL, "--client-id", "c", "--login-hint", "alice")
	if o.code != 3 || !strings.HasPrefix(o.stdout, "RESULT: ERROR unreachable: could not make the request") {
		t.Errorf("code %d, stdout %q", o.code, o.stdout)
	}

	// A gateway which answers for a provider which is down (ngrok does) is the same, and is asked once.
	var calls int
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "openid-configuration") {
			_, _ = w.Write([]byte(oidctest.DocumentFor("http://" + r.Host)))
			return
		}
		calls++
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html>tunnel offline</html>"))
	}))
	defer gw.Close()
	o = runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, "request", "--discovery-url", gw.URL+"/realms/demo/.well-known/openid-configuration", "--client-id", "c", "--login-hint", "alice")
	if o.code != 3 || calls != 1 || !strings.Contains(o.stdout, "unreachable") {
		t.Errorf("502: code %d, %d calls, stdout %q", o.code, calls, o.stdout)
	}
}

func TestRequestRetriesPollsWhichCouldNotBeMade(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Broken, oidctest.Unwell, oidctest.Pending, oidctest.Broken, oidctest.Approved}
	fp := &fakePacer{c: newClock()}
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f)...)
	if o.code != 0 || !strings.HasPrefix(o.stdout, "RESULT: APPROVED") {
		t.Fatalf("code %d, stdout %q\n%s", o.code, o.stdout, o.stderr)
	}
	contains(t, o.stderr, "retry 1 of 5 in 1s", "retry 2 of 5 in 2s", "retry 1 of 5 in 1s") // the count starts again after an answer
	want := []time.Duration{5, 1, 2, 5, 1}
	for i, w := range want {
		if i >= len(fp.sleeps) || fp.sleeps[i] != w*time.Second {
			t.Fatalf("waits = %v", fp.sleeps)
		}
	}
	if f.PollCount() != 5 || len(f.Authorized()) != 1 {
		t.Errorf("%d polls, %d requests", f.PollCount(), len(f.Authorized()))
	}
}

func TestRequestGivesUpAfterFiveRetries(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Broken} // for ever
	fp := &fakePacer{c: newClock()}
	o := runCLI(t, context.Background(), fp.pacer(), fakeEnv, requestArgs(f)...)
	if o.code != 3 || !strings.HasPrefix(o.stdout, "RESULT: ERROR unreachable: could not poll after 5 retries: ") || strings.Count(o.stdout, "\n") != 1 {
		t.Errorf("code %d, stdout %q", o.code, o.stdout)
	}
	if f.PollCount() != 6 {
		t.Errorf("%d polls, want 1 and 5 retries", f.PollCount())
	}
	want := []time.Duration{5, 1, 2, 4, 8, 16}
	for i, w := range want {
		if i >= len(fp.sleeps) || fp.sleeps[i] != w*time.Second {
			t.Fatalf("waits = %v", fp.sleeps)
		}
	}
}

func TestRequestInterrupted(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fp := &fakePacer{c: newClock(), onSleep: func(n int) error {
		if n == 3 {
			cancel() // ctrl+c while waiting
		}
		return nil
	}}
	o := runCLI(t, ctx, fp.pacer(), fakeEnv, requestArgs(f)...)
	if o.code != 1 || !strings.HasPrefix(o.stdout, "RESULT: ERROR interrupted") || strings.Count(o.stdout, "\n") != 1 {
		t.Errorf("code %d, stdout %q\n%s", o.code, o.stdout, o.stderr)
	}
	contains(t, o.stderr, "interrupted")
	if n := f.PollCount(); n != 2 {
		t.Errorf("%d polls: the command went on after ctrl+c", n)
	}

	// Cancelled before it starts: nothing is sent.
	f2 := oidctest.New()
	defer f2.Close()
	done, stop := context.WithCancel(context.Background())
	stop()
	o = runCLI(t, done, (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f2)...)
	if o.code != 1 || !strings.Contains(o.stdout, "interrupted") || len(f2.Forms()) != 0 {
		t.Errorf("code %d, stdout %q, %d forms", o.code, o.stdout, len(f2.Forms()))
	}
}

func TestRequestUsageErrorsAreExit2AndSendNothing(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	d := f.DiscoveryURL()
	for name, args := range map[string][]string{
		"nothing":          {"request"},
		"both modes":       {"request", "--discovery-url", d, "--url", "https://rancher.example.com", "--client-id", "c", "--login-hint", "a"},
		"bad URL":          {"request", "--discovery-url", "keycloak", "--client-id", "c", "--login-hint", "a"},
		"no client":        {"request", "--discovery-url", d, "--login-hint", "a"},
		"no hint":          {"request", "--discovery-url", d, "--client-id", "c"},
		"unknown flag":     {"request", "--discovery-url", d, "--print-token"},
		"extra argument":   {"request", "extra", "--discovery-url", d, "--client-id", "c", "--login-hint", "a"},
		"negative expiry":  {"request", "--discovery-url", d, "--client-id", "c", "--login-hint", "a", "--requested-expiry", "-1"},
		"bad timeout":      {"request", "--discovery-url", d, "--client-id", "c", "--login-hint", "a", "--timeout", "soon"},
		"negative timeout": {"request", "--discovery-url", d, "--client-id", "c", "--login-hint", "a", "--timeout", "-5s"},
		"token in generic": {"request", "--discovery-url", d, "--client-id", "c", "--login-hint", "a", "--token", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"CIBA_CLIENT_SECRET": "s"}
			if name == "no client" || name == "nothing" {
				env = nil
			}
			o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), env, args...)
			if o.code != 2 || !strings.HasPrefix(o.stdout, "RESULT: ERROR usage: ") || strings.Count(o.stdout, "\n") != 1 || o.stderr == "" {
				t.Errorf("code %d, stdout %q, stderr %q", o.code, o.stdout, o.stderr)
			}
			if len(f.Forms()) != 0 {
				t.Error("something was sent")
			}
		})
	}
	// No secret is also a usage error.
	o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), nil, "request", "--discovery-url", d, "--client-id", "c", "--login-hint", "a")
	if o.code != 2 || !strings.Contains(o.stdout, "client secret is needed") {
		t.Errorf("code %d, stdout %q", o.code, o.stdout)
	}
}

func TestRequestWarnsAboutPlainHTTPAndTLS(t *testing.T) {
	f := oidctest.New()
	defer f.Close()
	f.Script = []string{oidctest.Approved}
	o := runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(f, "-k")...)
	contains(t, o.stderr, "warning: TLS verification is OFF (--insecure)", "warning: plain http: the token is sent unencrypted")

	// A certificate which is not trusted is refused, and accepted with -k.
	tls := oidctest.NewTLS()
	defer tls.Close()
	tls.Script = []string{oidctest.Approved}
	if o = runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(tls)...); o.code != 3 {
		t.Errorf("untrusted certificate: code %d\n%s", o.code, o.stderr)
	}
	if o = runCLI(t, context.Background(), (&fakePacer{c: newClock()}).pacer(), fakeEnv, requestArgs(tls, "--insecure")...); o.code != 0 {
		t.Errorf("--insecure: code %d\n%s", o.code, o.stderr)
	}
	lacks(t, o.stderr, "plain http")
}

func TestRequestInRancherMode(t *testing.T) {
	for status, want := range map[string]struct {
		code   int
		stdout string
	}{"approved": {0, "RESULT: APPROVED token_type=Bearer expires_in=600 id_token=no\n"}, "denied": {1, "RESULT: DENIED\n"}, "expired": {1, "RESULT: EXPIRED\n"}} {
		f, c := ranchertest.New(), newClock()
		cfg := testConfig(f, c)
		fp := &fakePacer{c: c, onSleep: func(n int) error {
			if n == 2 { // the user decides while the command waits
				f.Reqs[0].Status = status
			}
			return nil
		}}
		var out, errOut bytes.Buffer
		code := runRequest(context.Background(), &out, &errOut, cfg, requestOpts{}, fp.pacer())
		if code != want.code || out.String() != want.stdout {
			t.Errorf("%s: code %d, stdout %q\n%s", status, code, out.String(), errOut.String())
		}
		if len(f.ClusterCalls) != 0 {
			t.Errorf("%s: clusters were listed", status)
		}
		if f.Reqs[0].Scope != exampleScopes || f.Reqs[0].User != "user-1" {
			t.Errorf("request = %+v", f.Reqs[0])
		}
		if strings.Contains(out.String()+errOut.String(), ranchertest.AgentToken) || strings.Contains(out.String()+errOut.String(), "secret1") {
			t.Errorf("%s: a secret was printed:\n%s%s", status, out.String(), errOut.String())
		}
	}

	// Rancher unreachable: exit 3.
	cfg := testConfig(ranchertest.New(), newClock())
	env, err := rancher.NewHTTPEnv("http://127.0.0.1:1", false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Env = env
	var out, errOut bytes.Buffer
	if code := runRequest(context.Background(), &out, &errOut, cfg, requestOpts{}, (&fakePacer{c: newClock()}).pacer()); code != 3 || !strings.HasPrefix(out.String(), "RESULT: ERROR unreachable") {
		t.Errorf("code %d, stdout %q", code, out.String())
	}
}

func TestRancherModeIsUnchangedByTheSubcommand(t *testing.T) {
	var got config
	cmd := newRootCommand(func(k string) string { return map[string]string{"RANCHER_URL": "https://rancher.example.com"}[k] }, func(c config) error { got = c; return nil }, realPacer)
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil || got.generic() || got.Env == nil {
		t.Errorf("config = %+v, %v", got, err)
	}
}
