package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// clientsMsg is the OIDC clients Rancher has.
type clientsMsg struct {
	clients []rancher.OIDCClient
	err     error
}

// clientsTab lists the OIDC clients and shows the one selected, with its backchannel configuration. It uses
// the user's login token, which has to be allowed to list them.
type clientsTab struct {
	env   rancher.Env
	token string

	clients []rancher.OIDCClient
	sel     int
	loaded  bool
	loading bool
	err     string
	hint    string // what a refusal means
}

func newClientsTab(c config) *clientsTab { return &clientsTab{env: c.Env, token: c.Token} }

func (c *clientsTab) Title() string {
	if c.loaded {
		return fmt.Sprintf("Clients (%d)", len(c.clients))
	}
	return "Clients"
}

func (c *clientsTab) Capturing() bool { return false }

func (c *clientsTab) Help() string { return "↑/↓ select · r refresh" }

// refresh lists the clients, unless they are being listed already or there is no token.
func (c *clientsTab) refresh() tea.Cmd {
	if c.token == "" || c.loading {
		return nil
	}
	c.loading = true
	env, token := c.env, c.token
	return func() tea.Msg {
		clients, err := rancher.ListOIDCClients(env, token)
		return clientsMsg{clients, err}
	}
}

func (c *clientsTab) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case clientsMsg:
		c.loading = false
		if msg.err != nil {
			c.err, c.hint = "refresh failed: "+msg.err.Error(), hintFor(msg.err)
			return nil
		}
		c.err, c.hint = "", ""
		var keep string
		if len(c.clients) > c.sel {
			keep = c.clients[c.sel].Name
		}
		c.clients, c.loaded, c.sel = msg.clients, true, 0
		for i, cl := range c.clients {
			if cl.Name == keep {
				c.sel = i
			}
		}
	case tea.KeyPressMsg:
		switch msg.String() {
		case "up", "k":
			if c.sel > 0 {
				c.sel--
			}
		case "down", "j":
			c.sel = clampSel(c.sel, len(c.clients))
			if c.sel < len(c.clients)-1 {
				c.sel++
			}
		case "r":
			return c.refresh()
		}
	}
	return nil
}

// hintFor says what a refusal to list the clients means.
func hintFor(err error) string {
	if se, ok := err.(*rancher.StatusError); ok && (se.Status == 401 || se.Status == 403) {
		return "The login token's user needs to be allowed to list OIDCClients, e.g. an administrator."
	}
	return ""
}

func (c *clientsTab) View(width int) string {
	var b strings.Builder
	line := func(f string, a ...any) { b.WriteString(clip(fmt.Sprintf(f, a...), width) + "\n") }
	switch {
	case c.token == "":
		line("No Rancher login token: the OIDC clients are listed with one. Set RANCHER_TOKEN or --token-file.")
	case !c.loaded && c.err == "":
		line("Loading the OIDC clients…")
	case c.loaded && len(c.clients) == 0:
		line("There are no OIDC clients.")
	}
	if c.err != "" {
		line("\x1b[31m%s\x1b[0m", c.err)
		if c.hint != "" {
			line("%s", c.hint)
		}
	}
	if len(c.clients) == 0 {
		return b.String()
	}
	c.sel = clampSel(c.sel, len(c.clients))
	for i, cl := range c.clients {
		mark := "  "
		if i == c.sel {
			mark = "▸ "
		}
		kind := "oidc"
		if cl.Backchannel != nil {
			kind = "oidc + backchannel"
		}
		line("%s%-24s %-18s %s", mark, cl.Name, cl.ClientID, kind)
	}
	line("")
	c.sel = clampSel(c.sel, len(c.clients))
	c.detail(c.clients[c.sel], line)
	return b.String()
}

func (c *clientsTab) detail(cl rancher.OIDCClient, line func(string, ...any)) {
	line("\x1b[1m%s\x1b[0m", cl.Name)
	if cl.Description != "" {
		line("  %s", cl.Description)
	}
	line("  client ID        %s", cl.ClientID)
	line("  token lifetime   %s    refresh token  %s", seconds(cl.TokenExpirationSeconds), seconds(cl.RefreshTokenExpirationSeconds))
	line("  redirect URIs    %s", list(cl.RedirectURIs, "none"))
	if len(cl.Scopes) > 0 {
		line("  OIDC scopes      %s", strings.Join(cl.Scopes, " "))
	}
	if len(cl.Secrets) == 0 {
		line("  secrets          none")
	}
	for _, s := range cl.Secrets {
		line("  secret           %s …%s, created %s, last used %s", s.Name, s.LastFive, stamp(s.CreatedAt), stamp(s.LastUsedAt))
	}
	b := cl.Backchannel
	if b == nil {
		line("")
		line("  backchannel (CIBA): not configured")
		return
	}
	line("")
	line("  \x1b[1mbackchannel (CIBA)\x1b[0m")
	line("    agent name         %s", b.AgentName)
	line("    approval time      %s", seconds(b.RequestExpirationSeconds))
	line("    agent token        %s", seconds(b.TokenExpirationSeconds))
	for _, s := range b.Scopes {
		line("    scope %s", s.Name)
		if s.Description != "" {
			line("      %s", s.Description)
		}
		for _, r := range s.Rules {
			line("      %s %s in %s", list(r.Verbs, "-"), list(r.Resources, "-"), groups(r.APIGroups))
		}
	}
}

func seconds(n int64) string {
	if n <= 0 {
		return "default"
	}
	return (time.Duration(n) * time.Second).String()
}

func list(items []string, none string) string {
	if len(items) == 0 {
		return none
	}
	return strings.Join(items, ",")
}

// groups shows the core API group, which is the empty string, so it can be read.
func groups(items []string) string {
	shown := make([]string, len(items))
	for i, g := range items {
		shown[i] = g
		if g == "" {
			shown[i] = "core"
		}
	}
	return list(shown, "-")
}

// stamp shows the Unix seconds Rancher records as a time, or what it is if it isn't one.
func stamp(s string) string {
	var n int64
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 {
		if s == "" {
			return "never"
		}
		return s
	}
	return time.Unix(n, 0).UTC().Format("2006-01-02 15:04")
}
