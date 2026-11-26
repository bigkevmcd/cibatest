package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

const refreshEvery = 5 * time.Second

// pendingTab is the approver's view: what is waiting for the user who owns the login token.
type pendingTab struct {
	env   rancher.Env
	token string
	now   func() time.Time

	views       []rancher.RequestView
	sel         int
	loaded      bool
	loading     bool
	nextRefresh time.Time
	status      string
	err         string // the last refresh failed
	decideErr   string // the last decision failed

	confirm *decision // set while asking the user to confirm
}

// decision is a question to the user, whether to approve or deny a request. The summary restates what is
// being decided, to go in the question.
type decision struct{ id, verb, summary string } // verb is approve or deny

// summarize is what the user is deciding: the agent, its client, the scopes and how long the token lives.
func summarize(v rancher.RequestView) string {
	ttl := "token lifetime unknown"
	if v.TokenTTL > 0 {
		ttl = "token " + shortDuration(time.Duration(v.TokenTTL)*time.Second)
	}
	return fmt.Sprintf("%s (client %s, %s, %s)", orDash(v.Agent), orDash(v.Client), orDash(strings.Join(v.Scopes, " ")), ttl)
}

// shortDuration is 10m rather than 10m0s.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func newPendingTab(c config) *pendingTab { return &pendingTab{env: c.Env, token: c.Token, now: c.Now} }

func (p *pendingTab) Title() string {
	if p.loaded {
		return fmt.Sprintf("Pending (%d)", len(p.views))
	}
	return "Pending"
}

func (p *pendingTab) Capturing() bool { return p.confirm != nil }

func (p *pendingTab) Help() string {
	if p.confirm != nil {
		return fmt.Sprintf("y confirm %s · any other key cancels", p.confirm.verb)
	}
	return "↑/↓ select · a approve · d deny · r refresh"
}

// refresh lists the approvals, unless one is being listed already or there is no token.
func (p *pendingTab) refresh() tea.Cmd {
	if p.token == "" || p.loading {
		return nil
	}
	p.loading = true
	p.nextRefresh = p.now().Add(refreshEvery)
	env, token := p.env, p.token
	return func() tea.Msg {
		views, err := rancher.UserRequests(env, token)
		return listMsg{views, err}
	}
}

func (p *pendingTab) selected() *rancher.RequestView {
	p.sel = clampSel(p.sel, len(p.views))
	if p.sel < len(p.views) {
		return &p.views[p.sel]
	}
	return nil
}

func (p *pendingTab) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tickMsg:
		if !p.now().Before(p.nextRefresh) {
			return p.refresh()
		}
	case listMsg:
		p.loading = false
		if msg.err != nil {
			p.err = "refresh failed: " + explain(msg.err)
			return nil
		}
		p.err = ""
		var keep string
		if v := p.selected(); v != nil {
			keep = v.ID
		}
		p.views, p.loaded = msg.views, true
		p.sel = 0
		for i, v := range p.views {
			if v.ID == keep {
				p.sel = i
			}
		}
		// A question about a request which is gone is dropped, so that y never decides something else.
		if p.confirm != nil && !p.has(p.confirm.id) {
			p.confirm, p.status = nil, "the request you were asked about is no longer waiting"
		}
	case decidedMsg:
		p.decideErr, p.status = "", fmt.Sprintf("%sd %s", msg.decision, msg.id)
		if msg.err != nil {
			p.decideErr, p.status = fmt.Sprintf("%s %s failed: %s", msg.decision, msg.id, explain(msg.err)), ""
		}
		p.loading = false
		return p.refresh()
	case tea.KeyPressMsg:
		return p.key(msg.String())
	}
	return nil
}

func (p *pendingTab) has(id string) bool {
	for _, v := range p.views {
		if v.ID == id {
			return true
		}
	}
	return false
}

func (p *pendingTab) key(s string) tea.Cmd {
	if c := p.confirm; c != nil {
		p.confirm = nil
		if s != "y" {
			p.status = "cancelled"
			return nil
		}
		p.status = fmt.Sprintf("sending %s…", c.verb)
		env, token := p.env, p.token
		return func() tea.Msg {
			return decidedMsg{c.id, c.verb, rancher.Decide(env, token, c.id, c.verb)}
		}
	}
	p.decideErr = ""
	switch s {
	case "up", "k":
		if p.sel > 0 {
			p.sel--
		}
	case "down", "j":
		p.sel = clampSel(p.sel, len(p.views))
		if p.sel+1 < len(p.views) {
			p.sel++
		}
	case "r":
		p.status = ""
		return p.refresh()
	case "a", "d":
		if v := p.selected(); v != nil && p.token != "" {
			p.confirm = &decision{v.ID, map[string]string{"a": "approve", "d": "deny"}[s], summarize(*v)}
		}
	}
	return nil
}

// explain says what an error means. A 401 is the usual mistake: not a login token.
func explain(err error) string {
	var se *rancher.StatusError
	if errors.As(err, &se) && se.Status == 401 {
		return err.Error() + " (the approval endpoints need a LOGIN token of the approving user; API keys and agent tokens are refused)"
	}
	return err.Error()
}

func (p *pendingTab) View(width int) string {
	var b strings.Builder
	line := func(format string, args ...any) { b.WriteString(clip(fmt.Sprintf(format, args...), width) + "\n") }
	if p.token == "" {
		line("No Rancher token, so there is nothing to list.")
		line("")
		line("Give the login token of the user who approves, by RANCHER_TOKEN, --token-file, or --token.")
		return b.String()
	}
	now := p.now()
	p.sel = clampSel(p.sel, len(p.views))
	switch {
	case !p.loaded && p.err == "":
		line("loading…")
	case len(p.views) == 0 && p.err == "":
		line("Nothing is waiting for you.")
	}
	for i, v := range p.views {
		mark := "  "
		if i == p.sel {
			mark = "▸ "
		}
		line("%s%-12s %-14s %-24s %6s left", mark, orDash(v.Client), orDash(v.Agent), strings.Join(v.Scopes, " "), left(now, v.ExpiresAt))
	}
	if v := p.selected(); v != nil {
		line("")
		line("  request  %s", v.ID)
		line("  client   %s %s", v.Client, v.Description)
		line("  agent    %s", orDash(v.Agent))
		line("  scopes   %s", strings.Join(v.Scopes, " "))
		for _, r := range v.Rules {
			line("  allows   %s", ruleText(r))
		}
		line("  message  %s", orDash(v.BindingMessage))
		line("  token    lasts %s once approved · expires in %s", time.Duration(v.TokenTTL)*time.Second, left(now, v.ExpiresAt))
	}
	line("")
	if c := p.confirm; c != nil {
		line("\x1b[1m%s %s? press y to confirm\x1b[0m", strings.ToUpper(c.verb[:1])+c.verb[1:], c.summary)
	}
	for _, e := range []string{p.decideErr, p.err} {
		if e != "" {
			line("\x1b[31m%s\x1b[0m", e)
		}
	}
	if p.status != "" {
		line("%s", p.status)
	}
	return b.String()
}

func ruleText(r rancher.Rule) string {
	groups := make([]string, len(r.APIGroups))
	for i, g := range r.APIGroups {
		groups[i] = g
		if g == "" {
			groups[i] = "core"
		}
	}
	return fmt.Sprintf("%s %s/%s", strings.Join(r.Verbs, ","), strings.Join(groups, ","), strings.Join(r.Resources, ","))
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
