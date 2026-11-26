package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// tokensMsg is the ext tokens the login token's user may see.
type tokensMsg struct {
	tokens []rancher.ExtToken
	err    error
}

// tokensTab lists the ext tokens of the user the login hint names, the one in the Request tab's form. They
// are read with the user's login token, so an administrator sees every user's and anyone else only their own.
// The tokens' secrets are never shown: Rancher doesn't give them back.
type tokensTab struct {
	env   rancher.Env
	token string
	hint  func() string // the login hint now
	now   func() time.Time

	all     []rancher.ExtToken
	sel     int
	loaded  bool
	loading bool
	err     string
}

func newTokensTab(c config, hint func() string) *tokensTab {
	return &tokensTab{env: c.Env, token: c.Token, hint: hint, now: c.Now}
}

// mine is the tokens of the login hint's user. t.sel indexes them, but it is not kept within them as the hint
// changes: clampSel it wherever it is used.
func (t *tokensTab) mine() []rancher.ExtToken {
	var tokens []rancher.ExtToken
	for _, tok := range t.all {
		if tok.IsUser(t.hint()) {
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

func (t *tokensTab) Title() string {
	if t.loaded && t.hint() != "" {
		return fmt.Sprintf("Tokens (%d)", len(t.mine()))
	}
	return "Tokens"
}

func (t *tokensTab) Capturing() bool { return false }

func (t *tokensTab) Help() string { return "↑/↓ select · r refresh" }

func (t *tokensTab) refresh() tea.Cmd {
	if t.token == "" || t.loading {
		return nil
	}
	t.loading = true
	env, token := t.env, t.token
	return func() tea.Msg {
		tokens, err := rancher.ListExtTokens(env, token)
		return tokensMsg{tokens, err}
	}
}

func (t *tokensTab) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tokensMsg:
		t.loading = false
		if msg.err != nil {
			t.err = "refresh failed: " + msg.err.Error()
			return nil
		}
		t.err = ""
		var keep string
		if mine := t.mine(); len(mine) > 0 {
			keep = mine[clampSel(t.sel, len(mine))].Name
		}
		t.all, t.loaded, t.sel = msg.tokens, true, 0
		for i, tok := range t.mine() {
			if tok.Name == keep {
				t.sel = i
			}
		}
	case tea.KeyPressMsg:
		// The rows depend on the login hint, which is read live from the Request tab, so the selection may
		// point past them.
		t.sel = clampSel(t.sel, len(t.mine()))
		switch msg.String() {
		case "up", "k":
			if t.sel > 0 {
				t.sel--
			}
		case "down", "j":
			if t.sel < len(t.mine())-1 {
				t.sel++
			}
		case "r":
			return t.refresh()
		}
	}
	return nil
}

func (t *tokensTab) View(width int) string {
	var b strings.Builder
	line := func(f string, a ...any) { b.WriteString(clip(fmt.Sprintf(f, a...), width) + "\n") }
	hint := t.hint()
	switch {
	case t.token == "":
		line("No Rancher token: the tokens are listed with one. Set RANCHER_TOKEN or --token-file.")
		return b.String()
	case hint == "":
		line("No login hint: set one in the Request tab (or RANCHER_LOGIN_HINT) to list that user's tokens.")
	case !t.loaded && t.err == "":
		line("Loading %s…", rancher.ExtTokensPath)
	}
	if t.err != "" {
		line("\x1b[31m%s\x1b[0m", t.err)
	}
	if hint == "" || !t.loaded {
		return b.String()
	}
	mine := t.mine()
	line("ext tokens of %s (%d of the %d the login token may see)", hint, len(mine), len(t.all))
	if len(mine) == 0 {
		line("")
		line("None. The hint is a Rancher username or user ID; another user's tokens are only visible to an administrator.")
		return b.String()
	}
	line("")
	now := t.now()
	t.sel = clampSel(t.sel, len(mine))
	for i, tok := range mine {
		mark := "  "
		if i == t.sel {
			mark = "▸ "
		}
		line("%s%-24s %-8s %-14s %s", mark, tok.Name, orDash(tok.Kind), orDash(agentName(tok)), tokenExpiry(tok, now))
	}
	line("")
	t.detail(mine[t.sel], line)
	return b.String()
}

func agentName(tok rancher.ExtToken) string {
	if tok.Agent == nil {
		return ""
	}
	return tok.Agent.Name
}

// tokenExpiry says when a token expires, or that it has.
func tokenExpiry(tok rancher.ExtToken, now time.Time) string {
	switch {
	case tok.Expired:
		return "expired"
	case !tok.Enabled:
		return "disabled"
	case tok.ExpiresAt == "":
		return "no expiry"
	}
	at, err := time.Parse(time.RFC3339, tok.ExpiresAt)
	if err != nil {
		return "expires " + tok.ExpiresAt
	}
	return "expires in " + left(now, at)
}

func (t *tokensTab) detail(tok rancher.ExtToken, line func(string, ...any)) {
	line("\x1b[1m%s\x1b[0m", tok.Name)
	if tok.Description != "" {
		line("  %s", tok.Description)
	}
	line("  user       %s (%s) via %s", orDash(tok.LoginName), orDash(tok.UserID), orDash(tok.Provider))
	line("  kind       %s", orDash(tok.Kind))
	if tok.TTLMillis > 0 {
		line("  lifetime   %s", time.Duration(tok.TTLMillis)*time.Millisecond)
	} else {
		line("  lifetime   no expiry")
	}
	line("  created    %s", orDash(tok.Created))
	line("  expires    %s", orDash(tok.ExpiresAt))
	line("  last used  %s", orDash(tok.LastUsedAt))
	if tok.ClusterName != "" {
		line("  cluster    %s", tok.ClusterName)
	}
	if tok.Current {
		line("  this is the token being used for the listing")
	}
	if a := tok.Agent; a != nil {
		line("  agent      %s", a.Name)
		for _, r := range a.Rules {
			line("  allows     %s", ruleText(r))
		}
	}
}
