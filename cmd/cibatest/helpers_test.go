package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

// clock is the time of the tests, which only moves when they say.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{ranchertest.Epoch} }

func testConfig(f *ranchertest.Fake, c *clock) config {
	return config{
		Env: f, Token: ranchertest.LoginToken, Now: c.now,
		Client:    rancher.Client{ID: ranchertest.ClientID, Secret: ranchertest.ClientSecret},
		LoginHint: "admin",
	}
}

var special = map[string]tea.KeyPressMsg{
	"tab":       {Code: tea.KeyTab},
	"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
	"enter":     {Code: tea.KeyEnter},
	"esc":       {Code: tea.KeyEscape},
	"backspace": {Code: tea.KeyBackspace},
	"up":        {Code: tea.KeyUp},
	"down":      {Code: tea.KeyDown},
	"ctrl+c":    {Code: 'c', Mod: tea.ModCtrl},
}

func key(s string) tea.KeyPressMsg {
	if k, ok := special[s]; ok {
		return k
	}
	return tea.KeyPressMsg{Code: []rune(s)[0], Text: s}
}

// settle runs the command, and what comes of it, through the update until nothing is left to do. It
// stops short of waiting for a clock tick, which the tests do themselves.
func settle(update func(tea.Msg) tea.Cmd, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			settle(update, c)
		}
	default:
		settle(update, update(msg))
	}
}

// press sends keys to a tab and settles what they cause.
func press(t tab, keys ...string) {
	for _, k := range keys {
		settle(t.Update, t.Update(key(k)))
	}
}

// typeText types into the field being edited.
func typeText(t tab, text string) {
	for _, r := range text {
		press(t, string(r))
	}
}

// tickTab is a tick of the clock, after d.
func tickTab(t tab, c *clock, d time.Duration) {
	c.advance(d)
	settle(t.Update, t.Update(tickMsg(c.now())))
}

func contains(t *testing.T, view string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(view, w) {
			t.Errorf("the view has no %q:\n%s", w, view)
		}
	}
}

func lacks(t *testing.T, view string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(view, w) {
			t.Errorf("the view has %q:\n%s", w, view)
		}
	}
}

func rancherClient(id, secret string) rancher.Client { return rancher.Client{ID: id, Secret: secret} }

func tea0Size() tea.WindowSizeMsg { return tea.WindowSizeMsg{Width: 120, Height: 30} }
