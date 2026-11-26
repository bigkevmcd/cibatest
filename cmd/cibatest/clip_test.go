package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestClip(t *testing.T) {
	const red, reset = "\x1b[31m", "\x1b[0m"
	for name, tc := range map[string]struct {
		in    string
		width int
		want  string
	}{
		"unknown width means no clipping": {"a long line of text", 0, "a long line of text"},
		"negative width means none":       {"a long line of text", -3, "a long line of text"},
		"fits":                            {"short", 10, "short"},
		"exactly fits":                    {"short", 5, "short"},
		"cut with an ellipsis":            {"abcdefghij", 5, "abcd…"},
		"width 1":                         {"abcdefghij", 1, "…"},
		"width 1 and it fits":             {"a", 1, "a"},
		"empty":                           {"", 3, ""},
		"colour kept when it fits":        {red + "abc" + reset, 5, red + "abc" + reset},
		"colour is closed when cut":       {red + "abcdefghij" + reset, 5, red + "abcd…" + reset},
		"reset not doubled":               {red + "abcdefghij" + reset, 4, red + "abc…" + reset},
		"wide characters count as two":    {"日本語日本語", 7, "日本語…"},
		"wide that would half fit":        {"日本語日本語", 6, "日本…"},
		"wide fits exactly":               {"日本語", 6, "日本語"},
		"wide in colour":                  {red + "日本語日本語" + reset, 7, red + "日本語…" + reset},
		"width 1 with colour":             {red + "abcdefghij" + reset, 1, "…" + reset},
	} {
		t.Run(name, func(t *testing.T) {
			got := clip(tc.in, tc.width)
			if got != tc.want {
				t.Errorf("clip(%q, %d) = %q, want %q", tc.in, tc.width, got, tc.want)
			}
		})
	}
}

// Whatever the text and the width, the result is no wider than the width, and ends with the colour off.
func TestClipNeverOverflowsOrBleeds(t *testing.T) {
	texts := []string{"plain text that is long", "\x1b[1;31mred bold and long text\x1b[0m", "日本語のとても長い行 with ascii", "emoji 😀😀😀😀😀 line", "\x1b[2mdim\x1b[0m then \x1b[33myellow to the end"}
	for _, s := range texts {
		for w := 1; w < ansi.StringWidth(s)+3; w++ {
			got := clip(s, w)
			if ansi.StringWidth(got) > w {
				t.Errorf("clip(%q, %d) = %q is %d wide", s, w, got, ansi.StringWidth(got))
			}
			if strings.Contains(s, "\x1b") && ansi.StringWidth(s) > w && !strings.HasSuffix(got, "\x1b[0m") {
				t.Errorf("clip(%q, %d) = %q leaves the colour on", s, w, got)
			}
		}
	}
}

// A clipped coloured line does not colour the line after it.
func TestClippedColourDoesNotBleedIntoTheNextLine(t *testing.T) {
	var b strings.Builder
	b.WriteString(clip("\x1b[31m"+strings.Repeat("error ", 30)+"\x1b[0m", 20) + "\nnext line\n")
	lines := strings.Split(b.String(), "\n")
	if !strings.HasSuffix(lines[0], "\x1b[0m") {
		t.Errorf("first line = %q", lines[0])
	}
	if ansi.Strip(lines[1]) != lines[1] {
		t.Errorf("second line = %q", lines[1])
	}
}
