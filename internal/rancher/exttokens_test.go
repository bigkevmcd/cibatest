package rancher_test

import (
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func TestListExtTokens(t *testing.T) {
	tokens, err := rancher.ListExtTokens(ranchertest.New(), ranchertest.LoginToken)
	if err != nil || len(tokens) != 4 {
		t.Fatalf("%+v, %v", tokens, err)
	}
	// Newest first.
	if tokens[0].Name != "token-agent1" || tokens[3].Name != "token-old" {
		t.Errorf("order: %s ... %s", tokens[0].Name, tokens[3].Name)
	}
	agent := tokens[0]
	if agent.Kind != "agent" || agent.Agent == nil || agent.Agent.Name != "ops-agent" || agent.Agent.Rules[0].Resources[0] != "pods" || agent.TTLMillis != 600000 {
		t.Errorf("agent token = %+v", agent)
	}
	if !tokens[3].Expired || tokens[3].Agent != nil {
		t.Errorf("old = %+v", tokens[3])
	}
	// The user a hint names: by ID or by username, exactly, and never an empty hint.
	for hint, want := range map[string]int{"user-1": 3, "admin": 3, "carol": 1, "user-2": 1, "Admin": 0, "": 0, "nobody": 0} {
		n := 0
		for _, tok := range tokens {
			if tok.IsUser(hint) {
				n++
			}
		}
		if n != want {
			t.Errorf("hint %q matches %d tokens, want %d", hint, n, want)
		}
	}
}

func TestListExtTokensRefused(t *testing.T) {
	if _, err := rancher.ListExtTokens(ranchertest.New(), ranchertest.AgentToken); err == nil {
		t.Error("another token listed them")
	}
	f := ranchertest.New()
	f.ServerError = true
	if _, err := rancher.ListExtTokens(f, ranchertest.LoginToken); err == nil {
		t.Error("a 500 was accepted")
	}
}
