package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// rewriteEnv is Rancher with some answers changed, by the function, which is given the request and the answer.
type rewriteEnv struct {
	rancher.Env
	rewrite func(rancher.Request, rancher.Response) rancher.Response
}

func (e rewriteEnv) Do(r rancher.Request) (rancher.Response, error) {
	resp, err := e.Env.Do(r)
	return e.rewrite(r, resp), err
}

// --- the Tokens tab, whose rows depend on the login hint typed in another tab

func TestTokensSelectionIsClampedWhenTheHintChanges(t *testing.T) {
	hint := "admin" // 3 tokens
	tab := newTokens(ranchertest.New(), &hint)
	loadTokens(t, tab)
	press(tab, "down", "down")
	if tab.sel != 2 {
		t.Fatalf("sel = %d", tab.sel)
	}

	hint = "carol" // 1 token
	view := tab.View(140)
	contains(t, view, "ext tokens of carol (1 of", "▸ token-carol1")
	if tab.sel != 0 {
		t.Errorf("sel = %d, want 0, the only row", tab.sel)
	}

	// The same through a key, which is the other place the selection is used.
	hint = "admin"
	press(tab, "down", "down")
	hint = "carol"
	press(tab, "down")
	if tab.sel != 0 {
		t.Errorf("sel = %d after down on the only row", tab.sel)
	}
	hint = "admin"
	press(tab, "down", "down")
	hint = "carol"
	press(tab, "up")
	if tab.sel != 0 {
		t.Errorf("sel = %d after up on the only row", tab.sel)
	}

	// No rows at all, and a refresh with the selection beyond them.
	hint = "admin"
	press(tab, "down", "down")
	hint = "nobody"
	contains(t, tab.View(140), "None.")
	press(tab, "down", "up", "j", "k")
	hint = "admin"
	press(tab, "down", "down")
	hint = "nobody"
	loadTokens(t, tab)
	if tab.sel != 0 {
		t.Errorf("sel = %d with no rows", tab.sel)
	}

	// Back to a user with several: the selection is a row which exists.
	hint = "admin"
	contains(t, tab.View(140), "▸ token-agent1")
}

// Every list, given a selection past its rows, shows and moves without panicking and ends on a row.
func TestSelectionsPastTheRowsAreClamped(t *testing.T) {
	f, c := ranchertest.New(), newClock()

	pending, _, _ := waiting(t, 2)
	pending.sel = 9
	contains(t, pending.View(120), "▸ ops")
	if pending.sel != 1 {
		t.Errorf("pending sel = %d", pending.sel)
	}
	pending.sel = 9
	press(pending, "down")
	if pending.sel != 1 {
		t.Errorf("pending sel = %d after down", pending.sel)
	}

	clients := newClientsTab(testConfig(f, c))
	settle(clients.Update, clients.refresh())
	if len(clients.clients) == 0 {
		t.Fatal("no clients")
	}
	clients.sel = 9
	_ = clients.View(120)
	if clients.sel != len(clients.clients)-1 {
		t.Errorf("clients sel = %d", clients.sel)
	}
	clients.sel = 9
	press(clients, "down")
	if clients.sel != len(clients.clients)-1 {
		t.Errorf("clients sel = %d after down", clients.sel)
	}

	req := started(t, f, c)
	req.cur = 9
	contains(t, req.View(120), "▸ request-1")
	if req.cur != 0 {
		t.Errorf("request cur = %d", req.cur)
	}
}

// --- a success status with a body of an unexpected shape is never shown

func TestUnexpectedSuccessBodiesAreNotOnScreen(t *testing.T) {
	const receipt = "fake-receipt-do-not-show"
	mix := func(path, body string) rancher.Env {
		return rewriteEnv{ranchertest.New(), func(r rancher.Request, resp rancher.Response) rancher.Response {
			if r.Path == path {
				return rancher.Response{Status: 200, Body: []byte(body)}
			}
			return resp
		}}
	}
	start := func(env rancher.Env, c *clock) *requestTab {
		cfg := testConfig(ranchertest.New(), c)
		cfg.Env = env
		tab := newRequestTab(cfg)
		press(tab, "down", "down", "down", "enter")
		typeText(tab, "read-pods")
		press(tab, "esc", "s")
		return tab
	}

	t.Run("the request is answered with the wrong shape", func(t *testing.T) {
		tab := start(mix("/oidc/bc-authorize", `{"auth_req_id":"`+receipt+`","expires_in":"120"}`), newClock())
		view := tab.View(200)
		contains(t, view, "Rancher refused the request: 200: unexpected response from the server")
		lacks(t, view, receipt, ranchertest.AgentToken)
	})

	t.Run("the poll is answered with a token of the wrong shape", func(t *testing.T) {
		c := newClock()
		tab := start(mix("/oidc/token", `{"access_token":"`+ranchertest.AgentToken+`","expires_in":"600"}`), c)
		tickTab(tab, c, 5*time.Second)
		view := tab.View(200)
		contains(t, view, "poll failed, will try again: 200: unexpected response from the server")
		lacks(t, view, ranchertest.AgentToken, "cibatokensecret", "ext/token")
	})

	t.Run("the pending list", func(t *testing.T) {
		env := mix("/oidc/ciba/requests", `"`+ranchertest.AgentToken+`"`)
		cfg := testConfig(ranchertest.New(), newClock())
		cfg.Env = env
		tab := newPendingTab(cfg)
		settle(tab.Update, tab.refresh())
		view := tab.View(200)
		contains(t, view, "200: unexpected response from the server")
		lacks(t, view, ranchertest.AgentToken)
	})

	t.Run("the clusters of an approved request", func(t *testing.T) {
		f, c := ranchertest.New(), newClock()
		env := rewriteEnv{f, func(r rancher.Request, resp rancher.Response) rancher.Response {
			if r.Bearer == ranchertest.AgentToken {
				return rancher.Response{Status: 200, Body: []byte(`"` + ranchertest.AgentToken + `"`)}
			}
			return resp
		}}
		cfg := testConfig(f, c)
		cfg.Env = env
		tab := newRequestTab(cfg)
		press(tab, "down", "down", "down", "enter")
		typeText(tab, "read-pods")
		press(tab, "esc", "s")
		f.Reqs[0].Status = "approved"
		tickTab(tab, c, 5*time.Second)
		view := tab.View(200)
		contains(t, view, "unexpected response from the server", "token    "+ranchertest.AgentToken[:15]+"…")
		lacks(t, view, ranchertest.AgentToken)
	})
}

// --- no part of the auth_req_id is shown: requests are labelled by this tool's own number

func TestRequestsAreLabelledByTheToolsOwnNumber(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	press(tab, "n", "s")
	if len(tab.items) != 2 {
		t.Fatalf("items = %d", len(tab.items))
	}
	for _, it := range tab.items {
		receipt := it.authReqID
		if receipt == "" {
			t.Fatal("no receipt")
		}
		parts := strings.Split(receipt, ".")
		for _, part := range append(parts, receipt) {
			lacks(t, tab.View(200), part)
		}
	}
	view := tab.View(200)
	contains(t, view, "request-1", "request-2", "▸ request-2")

	// Whatever shape the server's receipt has, with a dot, without one, or empty parts.
	for _, receipt := range []string{"nodots-just-a-long-receipt", ".leading-part-zq", "trailing-part-zq.", "alphazq.bravozq.charliezq.deltazq"} {
		tab.items[0].authReqID = receipt
		for _, part := range append(strings.Split(receipt, "."), receipt) {
			if part != "" && strings.Contains(tab.View(200), part) {
				t.Errorf("the view has %q of the receipt %q", part, receipt)
			}
		}
		if got := tab.items[0].id(); got != "request-1" {
			t.Errorf("id = %q", got)
		}
	}
}

// --- warnings about the connection

func TestConnectionWarningsAreShownUnderTheTabBar(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg    func(*config)
		want   []string
		unwant []string
	}{
		"https and verified": {func(*config) {}, nil, []string{"TLS verification is OFF", "plain http"}},
		"insecure":           {func(c *config) { c.Insecure = true }, []string{"TLS verification is OFF (--insecure)"}, []string{"plain http"}},
		"plain http":         {func(c *config) { c.PlainHTTP = true }, []string{"plain http: the token is sent unencrypted"}, []string{"TLS verification"}},
		"both":               {func(c *config) { c.Insecure, c.PlainHTTP = true, true }, []string{"TLS verification is OFF (--insecure)", "plain http: the token is sent unencrypted"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig(ranchertest.New(), newClock())
			tc.cfg(&cfg)
			a := newApp(cfg)
			a.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
			for tabNo := range a.tabs { // on every tab
				a.active = tabNo
				lines := strings.Split(a.View().Content, "\n")
				contains(t, lines[1], "Rancher token: token-login:… (secret hidden)")
				contains(t, lines[1], tc.want...)
				lacks(t, lines[1], tc.unwant...)
			}
			if len(tc.want) > 0 {
				contains(t, a.View().Content, "\x1b[1;31m"+tc.want[0]+"\x1b[0m")
			}
		})
	}
}

func TestWarningsComeFromTheFlags(t *testing.T) {
	getenv := func(k string) string { return map[string]string{"RANCHER_URL": "https://rancher.example.com"}[k] }
	for name, tc := range map[string]struct {
		args            []string
		insecure, plain bool
	}{
		"https":                 {nil, false, false},
		"insecure flag":         {[]string{"--insecure"}, true, false},
		"insecure short":        {[]string{"-k"}, true, false},
		"http url":              {[]string{"--url", "http://rancher.example.com"}, false, true},
		"http url and insecure": {[]string{"--url", "HTTP://127.0.0.1:8080", "-k"}, true, true},
		"https url":             {[]string{"--url", "https://rancher.example.com"}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := build(tc.args, getenv)
			if err != nil || c.Insecure != tc.insecure || c.PlainHTTP != tc.plain {
				t.Errorf("config = Insecure %v, PlainHTTP %v, %v", c.Insecure, c.PlainHTTP, err)
			}
		})
	}
}

// --- the confirmation says what is being decided

func TestConfirmationRestatesWhatIsDecided(t *testing.T) {
	tab, f, _ := waiting(t, 1)
	press(tab, "a")
	view := tab.View(200)
	contains(t, view, "Approve ops-agent (client ops, read-pods, token 10m)? press y to confirm")

	press(tab, "n", "d")
	contains(t, tab.View(200), "Deny ops-agent (client ops, read-pods, token 10m)? press y to confirm")

	// Several scopes, an unnamed agent and an unknown token lifetime.
	tab.views[0].Scopes = []string{"read-pods", "read-clusters"}
	tab.views[0].Agent, tab.views[0].TokenTTL = "", 0
	press(tab, "n", "a")
	contains(t, tab.View(200), "Approve - (client ops, read-pods read-clusters, token lifetime unknown)? press y to confirm")
	press(tab, "n")
	if len(f.Decisions) != 0 {
		t.Error("decided")
	}
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Minute: "10m", 90 * time.Second: "1m30s", 45 * time.Second: "45s", time.Hour: "1h", 90 * time.Minute: "1h30m", 2*time.Hour + 5*time.Second: "2h0m5s",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

// --- a request Rancher never says is expired

func TestARequestIsGivenUpOnAfterItsExpiryAndAGrace(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c) // expires in 120s
	step := 5 * time.Second
	for elapsed := step; elapsed <= 120*time.Second+answerGrace; elapsed += step {
		tickTab(tab, c, step)
		if tab.items[0].state != ciba.Pending {
			t.Fatalf("gave up at %v, before expiry + grace", elapsed)
		}
	}
	polls := f.Polls
	contains(t, tab.View(150), "past its expiry; waiting for Rancher to say")
	contains(t, tab.Title(), "1 in flight")

	tickTab(tab, c, step) // 155s: more than expiry + 30s
	if tab.items[0].state != ciba.Expired {
		t.Fatalf("state = %s", tab.items[0].state)
	}
	view := tab.View(150)
	contains(t, view, "expired", "no answer from Rancher after it expired", "the request expired before admin decided it")
	contains(t, tab.Title(), "0 in flight")
	if f.Polls != polls {
		t.Errorf("polled once more as it gave up: %d, was %d", f.Polls, polls)
	}
	tickTab(tab, c, time.Minute)
	if f.Polls != polls {
		t.Errorf("polled after giving up: %d, was %d", f.Polls, polls)
	}
}

func TestAnExpiredAnswerFromRancherIsNotTakenForNoAnswer(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	tickTab(tab, c, 125*time.Second)
	f.Reqs[0].Status = "expired"
	tickTab(tab, c, 5*time.Second)
	if tab.items[0].state != ciba.Expired || tab.items[0].noAnswer {
		t.Errorf("state %s, noAnswer %v", tab.items[0].state, tab.items[0].noAnswer)
	}
	lacks(t, tab.View(150), "no answer from Rancher")
}

func TestAnApprovalWithinTheGraceIsStillTaken(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	tab := started(t, f, c)
	tickTab(tab, c, 140*time.Second) // past expiry, within the grace
	f.Reqs[0].Status = "approved"
	tickTab(tab, c, 5*time.Second) // 145s
	if tab.items[0].state != ciba.Approved {
		t.Errorf("state = %s", tab.items[0].state)
	}
}

func TestNoExpiryFromTheServerIsNeverGivenUpOn(t *testing.T) {
	f, c := ranchertest.New(), newClock()
	env := rewriteEnv{f, func(r rancher.Request, resp rancher.Response) rancher.Response {
		if r.Path == "/oidc/bc-authorize" {
			resp.Body = []byte(strings.Replace(string(resp.Body), `"expires_in":120`, `"expires_in":0`, 1))
		}
		return resp
	}}
	cfg := testConfig(f, c)
	cfg.Env = env
	tab := newRequestTab(cfg)
	press(tab, "down", "down", "down", "enter")
	typeText(tab, "read-pods")
	press(tab, "esc", "s")
	tickTab(tab, c, 10*time.Minute)
	if tab.items[0].state != ciba.Pending {
		t.Errorf("state = %s", tab.items[0].state)
	}
	contains(t, tab.View(150), "no expiry given")
	f.Reqs[0].Status = "approved"
	tickTab(tab, c, 10*time.Second)
	if tab.items[0].state != ciba.Approved {
		t.Errorf("state = %s", tab.items[0].state)
	}
}
