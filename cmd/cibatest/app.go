package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/charmbracelet/x/ansi"
)

// config is what the tabs start from.
type config struct {
	Env       rancher.Env
	Provider  *provider // generic mode: an OpenID provider instead of Rancher, which has no Env then
	Token     string    // the user's login token, for the Pending tab only
	Now       func() time.Time
	Client    rancher.Client // prefills the Request tab
	LoginHint string
	Scopes    string // replaces the example scopes in the Request tab
	Insecure  bool   // Rancher's certificate is not checked (--insecure)
	PlainHTTP bool   // Rancher's URL is http: everything, the tokens too, is sent unencrypted
}

// warnings are the things about the connection the user should not be able to miss.
func (c config) warnings() []string {
	var w []string
	if c.Insecure {
		w = append(w, "TLS verification is OFF (--insecure)")
	}
	if c.PlainHTTP {
		w = append(w, "plain http: the token is sent unencrypted")
	}
	return w
}

// tab is one page of the program. Messages which are not keys are given to both tabs, and each ignores
// the ones which are not its own.
type tab interface {
	Update(tea.Msg) tea.Cmd
	View(width int) string
	Title() string
	Help() string
	// Capturing is whether the tab takes every key itself, as when typing in a field.
	Capturing() bool
}

// Messages shared by the tabs.
type (
	tickMsg time.Time

	authMsg struct { // Rancher's answer to a new backchannel request
		seq  int
		auth ciba.AuthRequest
		err  error
	}
	pollMsg struct { // the answer to polling for the decision
		seq  int
		poll ciba.Poll
		err  error
	}
	clustersMsg struct { // what the issued agent token can list
		seq      int
		clusters []rancher.Cluster
		err      error
	}
	listMsg struct { // the pending approvals
		views []rancher.RequestView
		err   error
	}
	decidedMsg struct {
		id, decision string
		err          error
	}
)

type app struct {
	token         string // the Rancher login token, shown redacted
	status        string // what the status line says instead of the token, in generic mode
	warnings      []string
	tabs          []tab
	active        int
	width, height int
}

func newApp(c config) *app {
	if c.Now == nil {
		c.Now = time.Now
	}
	req := newRequestTab(c)
	if c.generic() { // there is no Rancher API to call: the Request and Discovery tabs are all that make sense
		return &app{status: "OpenID provider: " + c.Provider.DiscoveryURL, warnings: c.warnings(), tabs: []tab{req, newDiscoveryTab(c)}}
	}
	return &app{token: c.Token, warnings: c.warnings(), tabs: []tab{req, newPendingTab(c), newClientsTab(c), newDiscoveryTab(c),
		newTokensTab(c, func() string { return strings.TrimSpace(req.fields[fieldHint]) })}}
}

// refresher is a tab which loads something from the server.
type refresher interface{ refresh() tea.Cmd }

func tick() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }) }

func (a *app) Init() tea.Cmd {
	cmds := []tea.Cmd{tick()}
	for _, t := range a.tabs {
		if r, ok := t.(refresher); ok {
			cmds = append(cmds, r.refresh())
		}
	}
	return tea.Batch(cmds...)
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		return a, nil
	case tea.KeyPressMsg:
		return a, a.key(msg)
	case tickMsg:
		return a, tea.Batch(append(a.broadcast(msg), tick())...)
	}
	return a, tea.Batch(a.broadcast(msg)...)
}

func (a *app) broadcast(msg tea.Msg) []tea.Cmd {
	cmds := make([]tea.Cmd, len(a.tabs))
	for i, t := range a.tabs {
		cmds[i] = t.Update(msg)
	}
	return cmds
}

func (a *app) key(msg tea.KeyPressMsg) tea.Cmd {
	s := msg.String()
	switch {
	case s == "ctrl+c":
		return tea.Quit
	case a.tabs[a.active].Capturing():
	case s == "q":
		return tea.Quit
	case s == "tab":
		a.active = (a.active + 1) % len(a.tabs)
		return nil
	case s == "shift+tab":
		a.active = (a.active + len(a.tabs) - 1) % len(a.tabs)
		return nil
	case len(s) == 1 && s[0] >= '1' && s[0] < byte('1'+len(a.tabs)):
		a.active = int(s[0] - '1')
		return nil
	}
	return a.tabs[a.active].Update(msg)
}

func (a *app) View() tea.View {
	var bar []string
	for i, t := range a.tabs {
		title := fmt.Sprintf(" %d %s ", i+1, t.Title())
		if i == a.active {
			title = "\x1b[1;7m" + title + "\x1b[0m"
		}
		bar = append(bar, title)
	}
	help := fmt.Sprintf("tab/shift-tab or 1-%d switch tab · q quit", len(a.tabs))
	if a.tabs[a.active].Capturing() {
		help = "ctrl+c quit"
	}
	body := a.tabs[a.active].View(a.width) + "\n\x1b[2m" + a.tabs[a.active].Help() + " · " + help + "\x1b[0m\n"
	v := tea.NewView(strings.Join(bar, " ") + "\n" + a.statusLine() + "\n\n" + body)
	v.AltScreen = true
	return v
}

// statusLine is the redacted token, dimmed, and after it the warnings, in bold red.
func (a *app) statusLine() string {
	text := a.status
	if text == "" {
		text = tokenLine(a.token)
	}
	line := "\x1b[2m" + text + "\x1b[0m"
	for _, w := range a.warnings {
		line += "  \x1b[1;31m" + w + "\x1b[0m"
	}
	return clip(line, a.width)
}

// clip shortens a line to the width in terminal cells, ending it with an ellipsis, if there is a width
// (0 is not knowing it: no clipping). Colour sequences take no room and are kept, and a cut line is closed
// with a reset so that its colour does not run on into the next line. Wide characters count as the two
// cells they take.
func clip(s string, width int) string {
	if width <= 0 || ansi.StringWidth(s) <= width {
		return s
	}
	out := "…"
	if width > 1 {
		out = ansi.Truncate(s, width, "…")
	}
	if strings.Contains(s, "\x1b") && !strings.HasSuffix(out, "\x1b[0m") {
		out += "\x1b[0m"
	}
	return out
}

// clampSel keeps a selection within a list of n rows: the last row if it was further, 0 if there are none.
func clampSel(sel, n int) int { return max(0, min(sel, n-1)) }

// left is the time to a moment as 1m42s, or "0s" once it has passed.
func left(now, to time.Time) string {
	d := to.Sub(now).Round(time.Second)
	if d <= 0 {
		return "0s"
	}
	if d >= time.Minute {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

// tokenLine says which Rancher token is in use, without the secret: only what comes before the colon is
// shown, which is the token's name.
func tokenLine(token string) string {
	if token == "" {
		return "Rancher token: none (RANCHER_TOKEN or --token-file)"
	}
	name, _, found := strings.Cut(token, ":")
	if !found {
		return "Rancher token: set, with no name part (secret hidden)"
	}
	return "Rancher token: " + name + ":… (secret hidden)"
}
