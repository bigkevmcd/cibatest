package rancher

import (
	"encoding/json"
	"sort"
)

// ExtTokensPath is where Rancher serves its ext.cattle.io tokens.
const ExtTokensPath = "/ext/apis/ext.cattle.io/v1/tokens"

// AgentInfo is the agent an agent token is for, and what it may do.
type AgentInfo struct {
	Name  string
	Rules []Rule
}

// ExtToken is what is shown of an ext.cattle.io token. Its secret is never part of it: Rancher doesn't
// give it back after the token is created, and it is not read here.
type ExtToken struct {
	Name, Description, Kind string
	UserID, LoginName       string
	Provider, ClusterName   string
	TTLMillis               int64
	Enabled                 bool
	Created                 string
	ExpiresAt, LastUsedAt   string
	Expired, Current        bool
	// Agent is nil unless this is an agent token.
	Agent *AgentInfo
}

// ListExtTokens lists the ext tokens the login token's user may see: their own, or all as an administrator.
func ListExtTokens(env Env, token string) ([]ExtToken, error) {
	resp, err := env.Do(Request{Method: "GET", Path: ExtTokensPath, Bearer: token})
	if err != nil {
		return nil, err
	}
	var doc struct {
		Items []struct {
			Metadata struct {
				Name              string `json:"name"`
				CreationTimestamp string `json:"creationTimestamp"`
			} `json:"metadata"`
			Spec struct {
				UserID        string `json:"userID"`
				UserPrincipal struct {
					LoginName string `json:"loginName"`
					Provider  string `json:"provider"`
				} `json:"userPrincipal"`
				Kind        string `json:"kind"`
				Description string `json:"description"`
				TTL         int64  `json:"ttl"`
				Enabled     *bool  `json:"enabled"`
				ClusterName string `json:"clusterName"`
				Agent       *struct {
					Name  string `json:"name"`
					Rules []Rule `json:"rules"`
				} `json:"agent"`
			} `json:"spec"`
			Status struct {
				Current    bool   `json:"current"`
				Expired    bool   `json:"expired"`
				ExpiresAt  string `json:"expiresAt"`
				LastUsedAt string `json:"lastUsedAt"`
			} `json:"status"`
		} `json:"items"`
	}
	if resp.Status != 200 || json.Unmarshal(resp.Body, &doc) != nil {
		return nil, &StatusError{resp.Status, message(resp)}
	}
	tokens := []ExtToken{}
	for _, o := range doc.Items {
		t := ExtToken{
			Name: o.Metadata.Name, Description: o.Spec.Description, Kind: o.Spec.Kind,
			UserID: o.Spec.UserID, LoginName: o.Spec.UserPrincipal.LoginName, Provider: o.Spec.UserPrincipal.Provider,
			ClusterName: o.Spec.ClusterName, TTLMillis: o.Spec.TTL, Enabled: o.Spec.Enabled == nil || *o.Spec.Enabled,
			Created: o.Metadata.CreationTimestamp, ExpiresAt: o.Status.ExpiresAt, LastUsedAt: o.Status.LastUsedAt,
			Expired: o.Status.Expired, Current: o.Status.Current,
		}
		if a := o.Spec.Agent; a != nil {
			t.Agent = &AgentInfo{Name: a.Name, Rules: a.Rules}
		}
		tokens = append(tokens, t)
	}
	sort.Slice(tokens, func(i, j int) bool {
		return tokens[i].Created > tokens[j].Created || (tokens[i].Created == tokens[j].Created && tokens[i].Name < tokens[j].Name)
	})
	return tokens, nil
}

// IsUser is whether the token is the user's, by what a login hint can be: the user's ID or username.
func (t ExtToken) IsUser(hint string) bool {
	return hint != "" && (t.UserID == hint || t.LoginName == hint)
}
