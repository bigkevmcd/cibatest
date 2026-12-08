package main

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

// discoveryMsg is Rancher's OIDC discovery document.
type discoveryMsg struct {
	items []rancher.DiscoveryItem
	err   error
}

// discoveryTab shows the values of Rancher's OIDC discovery endpoint. It needs no token. The backchannel
// ones, which say whether CIBA is on, are marked.
type discoveryTab struct {
	env      rancher.Env
	provider *provider // generic mode: the document is at this URL instead of Rancher's

	items   []rancher.DiscoveryItem
	loaded  bool
	loading bool
	err     string
}

func newDiscoveryTab(c config) *discoveryTab { return &discoveryTab{env: c.Env, provider: c.Provider} }

// path is where the document is read from, for the screen.
func (d *discoveryTab) path() string {
	if d.provider != nil {
		return d.provider.DiscoveryURL
	}
	return rancher.DiscoveryPath
}

func (d *discoveryTab) Title() string {
	if d.loaded {
		return fmt.Sprintf("Discovery (%d)", len(d.items))
	}
	return "Discovery"
}

func (d *discoveryTab) Capturing() bool { return false }

func (d *discoveryTab) Help() string { return "r refresh" }

func (d *discoveryTab) refresh() tea.Cmd {
	if d.loading {
		return nil
	}
	d.loading = true
	env, p := d.env, d.provider
	return func() tea.Msg {
		if p != nil {
			items, err := rancher.DiscoveryURL(context.Background(), p.HTTP, p.DiscoveryURL)
			return discoveryMsg{items, err}
		}
		items, err := rancher.Discovery(env)
		return discoveryMsg{items, err}
	}
}

func (d *discoveryTab) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case discoveryMsg:
		d.loading = false
		if msg.err != nil {
			d.err = "refresh failed: " + msg.err.Error()
			return nil
		}
		d.err = ""
		d.items, d.loaded = msg.items, true
	case tea.KeyPressMsg:
		if msg.String() == "r" {
			return d.refresh()
		}
	}
	return nil
}

func (d *discoveryTab) View(width int) string {
	var b strings.Builder
	line := func(f string, a ...any) { b.WriteString(clip(fmt.Sprintf(f, a...), width) + "\n") }
	if !d.loaded && d.err == "" {
		line("Loading %s…", d.path())
	}
	if d.err != "" {
		line("\x1b[31m%s\x1b[0m", d.err)
	}
	if len(d.items) == 0 {
		return b.String()
	}
	line("GET %s", d.path())
	line("")
	keyWidth := 0
	for _, it := range d.items {
		keyWidth = max(keyWidth, len(it.Key))
	}
	for _, it := range d.items {
		note := ""
		if strings.Contains(it.Key, "backchannel") {
			note = "  (CIBA)"
		}
		// A value which doesn't fit is carried on to the next lines, under the first.
		rows := wrap(summary(it)+note, width-keyWidth-4)
		for r, row := range rows {
			if r == 0 {
				line("  %-*s  %s", keyWidth, it.Key, row)
			} else {
				line("  %-*s  %s", keyWidth, "", row)
			}
		}
	}
	return b.String()
}

// summary is a value on one line, for the list: a list is its entries, separated by commas.
func summary(it rancher.DiscoveryItem) string {
	if len(it.Values) == 0 {
		return "(none)"
	}
	return strings.Join(it.Values, ", ")
}

// wrap breaks text into rows of at most width characters, at the spaces after commas where it can. A width
// which is too small to be useful, as when the size of the window isn't known, gives the text in one row.
func wrap(text string, width int) []string {
	if width < 20 || len([]rune(text)) <= width {
		return []string{text}
	}
	var rows []string
	row := ""
	for _, word := range strings.SplitAfter(text, ", ") {
		if row != "" && len([]rune(row+word)) > width {
			rows = append(rows, strings.TrimRight(row, " "))
			row = ""
		}
		// A value with no break in it, such as a URL, is cut at the width.
		for r := []rune(word); len(r) > width; r = r[width:] {
			rows = append(rows, string(r[:width]))
			word = string(r[width:])
		}
		row += word
	}
	return append(rows, row)
}
