package rancher

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// DiscoveryPath is Rancher's OpenID Provider configuration, which needs no authentication.
const DiscoveryPath = "/oidc/.well-known/openid-configuration"

// DiscoveryItem is one value of the discovery document: a list has a value for each entry.
type DiscoveryItem struct {
	Key    string
	Values []string
	List   bool // the value is a JSON array, even if it has one entry or none
}

// Discovery reads the OIDC discovery document, sorted by key.
func Discovery(env Env) ([]DiscoveryItem, error) {
	resp, err := env.Do(Request{Method: "GET", Path: DiscoveryPath})
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if resp.Status != 200 || json.Unmarshal(resp.Body, &doc) != nil {
		return nil, &StatusError{resp.Status, message(resp)}
	}
	items := make([]DiscoveryItem, 0, len(doc))
	for key, v := range doc {
		item := DiscoveryItem{Key: key}
		if list, ok := v.([]any); ok {
			item.List = true
			for _, e := range list {
				item.Values = append(item.Values, show(e))
			}
		} else {
			item.Values = []string{show(v)}
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return items, nil
}

// show formats a value of the document as text.
func show(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case bool, float64, nil:
		return strings.TrimSpace(fmt.Sprint(v))
	}
	b, _ := json.Marshal(v)
	return string(b)
}
