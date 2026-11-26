package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestTabsSwitchAndBothAreInTheBar(t *testing.T) {
	a := newApp(testConfig(ranchertest.New(), newClock()))
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	view := a.View()
	if !view.AltScreen {
		t.Error("not on the alternate screen")
	}
	contains(t, view.Content, " 1 Request", " 2 Pending", " 3 Clients", "New request")
	contains(t, view.Content, "\x1b[1;7m 1 Request") // the active tab is highlighted

	for _, c := range []struct {
		key  string
		want int
	}{{"tab", 1}, {"tab", 2}, {"tab", 3}, {"tab", 4}, {"tab", 0}, {"shift+tab", 4}, {"shift+tab", 3}, {"shift+tab", 2}, {"shift+tab", 1}, {"shift+tab", 0}, {"2", 1}, {"3", 2}, {"4", 3}, {"5", 4}, {"1", 0}} {
		a.Update(key(c.key))
		if a.active != c.want {
			t.Errorf("after %s the tab is %d, want %d", c.key, a.active, c.want)
		}
	}
	a.Update(key("2"))
	contains(t, a.View().Content, "\x1b[1;7m 2 Pending", "approve")
}

func TestQuit(t *testing.T) {
	a := newApp(testConfig(ranchertest.New(), newClock()))
	if _, cmd := a.Update(key("q")); !isQuit(cmd) {
		t.Error("q does not quit")
	}
	if _, cmd := a.Update(key("ctrl+c")); !isQuit(cmd) {
		t.Error("ctrl+c does not quit")
	}

	// While typing in a field, q and the digits are text, and only ctrl+c quits.
	a.Update(key("enter"))
	if !a.tabs[0].Capturing() {
		t.Fatal("not typing")
	}
	for _, k := range []string{"q", "2", "tab"} {
		if _, cmd := a.Update(key(k)); isQuit(cmd) || a.active != 0 {
			t.Errorf("%s acted while typing", k)
		}
	}
	if got := a.tabs[0].(*requestTab).fields[fieldClientID]; got != "client-fakeq2" {
		t.Errorf("client ID = %q", got)
	}
	if _, cmd := a.Update(key("ctrl+c")); !isQuit(cmd) {
		t.Error("ctrl+c does not quit while typing")
	}
	a.Update(key("esc"))
	if _, cmd := a.Update(key("q")); !isQuit(cmd) {
		t.Error("q does not quit after esc")
	}
}

func TestQDoesNotQuitInAConfirmation(t *testing.T) {
	pending, f, _ := waiting(t, 1)
	a := &app{tabs: []tab{newRequestTab(testConfig(f, newClock())), pending}, active: 1}
	a.Update(key("a"))
	if _, cmd := a.Update(key("q")); isQuit(cmd) {
		t.Error("q quit during a confirmation")
	}
	if pending.Capturing() {
		t.Error("the confirmation was not cancelled by q")
	}
}

func TestOtherMessagesReachBothTabs(t *testing.T) {
	f := ranchertest.New()
	a := newApp(testConfig(f, newClock()))
	a.Update(listMsg{err: os.ErrPermission})
	a.Update(key("2"))
	contains(t, a.View().Content, "refresh failed")
}

func TestFlagsAndEnvironment(t *testing.T) {
	dir := t.TempDir()
	tokenFile, secretFile := filepath.Join(dir, "token"), filepath.Join(dir, "secret")
	for path, content := range map[string]string{tokenFile: "file-token\n", secretFile: "file-secret\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"RANCHER_URL": "https://rancher.example.com", "RANCHER_TOKEN": "env-token", "RANCHER_CLIENT_SECRET": "env-secret"}
	getenv := func(k string) string { return env[k] }

	env["RANCHER_CLIENT_ID"] = "env-client"
	if c, err := build(nil, getenv); err != nil || c.Client.ID != "env-client" {
		t.Errorf("client id from the environment: %+v, %v", c, err)
	}
	if c, _ := build([]string{"--client-id", "flag-client"}, getenv); c.Client.ID != "flag-client" {
		t.Errorf("the flag should win over the environment: %q", c.Client.ID)
	}
	delete(env, "RANCHER_CLIENT_ID")

	env["RANCHER_LOGIN_HINT"] = "env-user"
	if c, err := build(nil, getenv); err != nil || c.LoginHint != "env-user" {
		t.Errorf("login hint from the environment: %+v, %v", c, err)
	}
	if c, _ := build([]string{"--login-hint", "flag-user"}, getenv); c.LoginHint != "flag-user" {
		t.Errorf("the flag should win over the environment: %q", c.LoginHint)
	}
	delete(env, "RANCHER_LOGIN_HINT")

	c, err := build([]string{"--client-id", "cid", "--login-hint", "admin"}, getenv)
	if err != nil || c.Token != "env-token" || c.Client != (rancherClient("cid", "env-secret")) || c.LoginHint != "admin" {
		t.Errorf("config = %+v, %v", c, err)
	}
	c, _ = build([]string{"--token", "flag-token"}, getenv)
	if c.Token != "flag-token" {
		t.Errorf("token = %q", c.Token)
	}
	c, err = build([]string{"--token-file", tokenFile, "--client-secret-file", secretFile, "-k"}, getenv)
	if err != nil || c.Token != "file-token" || c.Client.Secret != "file-secret" {
		t.Errorf("config = %+v, %v", c, err)
	}
	if _, err = build([]string{"--token-file", filepath.Join(dir, "missing")}, getenv); err == nil {
		t.Error("a missing token file was accepted")
	}
	c, err = build(nil, func(k string) string { return map[string]string{"RANCHER_URL": "http://x"}[k] })
	if err != nil || c.Token != "" {
		t.Errorf("no token: %+v, %v", c, err)
	}
	if _, err = build(nil, func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), "--url") {
		t.Errorf("no URL: %v", err)
	}
}

// The tool has no login by password and runs no other program.
func TestNoPasswordLoginAndNoSubprocesses(t *testing.T) {
	forbidden := []string{"os/exec", "exec.Command", "localProviders", "password", "Password", "kubectl"}
	for _, dir := range []string{".", "../../internal"} {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "app_test.go") {
				return err
			}
			src, _ := os.ReadFile(path)
			for _, word := range forbidden {
				if strings.Contains(string(src), word) {
					t.Errorf("%s mentions %q", path, word)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The form starts with example scopes for the user to edit, and explains the selected field.
func TestRequestFormExampleAndHelp(t *testing.T) {
	tab := newRequestTab(config{})
	if tab.fields[fieldScopes] != exampleScopes {
		t.Errorf("scopes = %q", tab.fields[fieldScopes])
	}
	if tab = newRequestTab(config{Scopes: "read-pods scale"}); tab.fields[fieldScopes] != "read-pods scale" {
		t.Errorf("scopes override = %q", tab.fields[fieldScopes])
	}
	for sel, want := range map[int]string{fieldHint: "Only that user sees the request", fieldScopes: "read-pods", fieldClientID: "RANCHER_CLIENT_ID"} {
		tab.sel = sel
		var b strings.Builder
		tab.viewForm(func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) })
		contains(t, b.String(), want)
	}
}

// The screen says which Rancher token is in use, with only the part before the colon.
func TestTokenLineIsRedacted(t *testing.T) {
	a := newApp(testConfig(ranchertest.New(), newClock()))
	view := a.View().Content
	contains(t, view, "Rancher token: token-login:… (secret hidden)")
	lacks(t, view, "token-login:fake", ":fake")
	a.Update(key("2"))
	contains(t, a.View().Content, "Rancher token: token-login:…")

	for token, want := range map[string]string{
		"":                       "Rancher token: none",
		"ext/token-abc:s3cr3t":   "Rancher token: ext/token-abc:… (secret hidden)",
		"justasecretwithoutname": "no name part",
	} {
		got := tokenLine(token)
		if !strings.Contains(got, want) || (token != "" && strings.Contains(got, "s3cr3t")) || strings.Contains(got, "justasecret") {
			t.Errorf("tokenLine(%q) = %q", token, got)
		}
	}
}
