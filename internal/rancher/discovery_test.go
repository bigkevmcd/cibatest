package rancher_test

import (
	"testing"

	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/bigkevmcd/cibatest/internal/rancher/ranchertest"
)

func TestDiscovery(t *testing.T) {
	items, err := rancher.Discovery(ranchertest.New())
	if err != nil || len(items) != 7 {
		t.Fatalf("%+v, %v", items, err)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Key >= items[i].Key {
			t.Errorf("not sorted: %s, %s", items[i-1].Key, items[i].Key)
		}
	}
	by := map[string]rancher.DiscoveryItem{}
	for _, it := range items {
		by[it.Key] = it
	}
	if v := by["issuer"]; v.List || v.Values[0] != "https://rancher.example.com/oidc" {
		t.Errorf("issuer = %+v", v)
	}
	if v := by["grant_types_supported"]; !v.List || len(v.Values) != 3 || v.Values[2] != "urn:openid:params:grant-type:ciba" {
		t.Errorf("grant types = %+v", v)
	}
	if v := by["scopes_supported"]; !v.List || len(v.Values) != 0 {
		t.Errorf("scopes = %+v", v)
	}
	if v := by["claims_parameter_supported"]; v.Values[0] != "false" {
		t.Errorf("claims_parameter_supported = %+v", v)
	}
}

func TestDiscoveryFailure(t *testing.T) {
	f := ranchertest.New()
	f.ServerError = true
	if _, err := rancher.Discovery(f); err == nil {
		t.Error("a 500 was accepted")
	}
}
