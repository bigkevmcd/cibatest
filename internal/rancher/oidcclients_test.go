package rancher_test

import (
	"errors"
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func TestListOIDCClients(t *testing.T) {
	for _, mode := range []string{"", "kube"} {
		f := ranchertest.New()
		f.OIDCClients = mode
		clients, err := rancher.ListOIDCClients(f, ranchertest.LoginToken)
		if err != nil || len(clients) != 2 || clients[0].Name != "grafana" || clients[1].Name != "ops-agent" {
			t.Fatalf("mode %q: %+v, %v", mode, clients, err)
		}
		ops := clients[1]
		b := ops.Backchannel
		if ops.ClientID != "client-fake" || b == nil || b.AgentName != "ops-agent" || b.TokenExpirationSeconds != 600 || len(b.Scopes) != 2 {
			t.Fatalf("mode %q: ops-agent = %+v", mode, ops)
		}
		if r := b.Scopes[1].Rules[0]; r.Resources[0] != "clusters" || r.APIGroups[0] != "management.cattle.io" || r.Verbs[1] != "list" {
			t.Errorf("rules = %+v", b.Scopes[1].Rules)
		}
		if len(ops.Secrets) != 1 || ops.Secrets[0].LastFive != "j7z6r" {
			t.Errorf("secrets = %+v", ops.Secrets)
		}
		if clients[0].Backchannel != nil || clients[0].Scopes[0] != "openid" {
			t.Errorf("grafana = %+v", clients[0])
		}
	}
}

func TestListOIDCClientsRefused(t *testing.T) {
	f := ranchertest.New()
	f.OIDCClients = "none"
	_, err := rancher.ListOIDCClients(f, ranchertest.LoginToken)
	var se *rancher.StatusError
	if !errors.As(err, &se) || se.Status != 403 {
		t.Errorf("err = %v", err)
	}
	// Anyone else's token, such as an agent's, is not a user's.
	if _, err = rancher.ListOIDCClients(ranchertest.New(), ranchertest.AgentToken); err == nil {
		t.Error("the agent token listed the clients")
	}
}
