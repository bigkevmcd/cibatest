package rancher

import (
	"encoding/json"
	"fmt"
	"sort"
)

const (
	// SteveOIDCClients and KubeOIDCClients are two ways to list the OIDC clients, tried in that order.
	SteveOIDCClients = "/v1/management.cattle.io.oidcclients"
	KubeOIDCClients  = "/k8s/clusters/local/apis/management.cattle.io/v3/oidcclients"
)

// Scope is a name a client may ask for, and the rules it stands for.
type Scope struct {
	Name, Description string
	Rules             []Rule
}

// Backchannel is the CIBA configuration of a client.
type Backchannel struct {
	AgentName                string
	RequestExpirationSeconds int64
	TokenExpirationSeconds   int64
	Scopes                   []Scope
}

// Secret is what is known of a client secret. The secret itself is never available.
type Secret struct{ Name, LastFive, CreatedAt, LastUsedAt string }

// OIDCClient is what is shown of an OIDCClient.
type OIDCClient struct {
	Name, Description, ClientID   string
	RedirectURIs, Scopes          []string
	TokenExpirationSeconds        int64
	RefreshTokenExpirationSeconds int64
	Secrets                       []Secret
	// Backchannel is nil if the client can't make backchannel requests.
	Backchannel *Backchannel
}

// ListOIDCClients lists the OIDC clients with the token, which is the user's login token. It needs the
// user to be allowed to list them. It tries Steve's API, then Kubernetes'.
func ListOIDCClients(env Env, token string) ([]OIDCClient, error) {
	first, err := getOIDCClients(env, SteveOIDCClients, token)
	if err == nil {
		return first, nil
	}
	steve, ok := err.(*StatusError)
	if !ok || (steve.Status != 401 && steve.Status != 403 && steve.Status != 404) {
		return nil, err
	}
	second, err := getOIDCClients(env, KubeOIDCClients, token)
	if err == nil {
		return second, nil
	}
	kube, ok := err.(*StatusError)
	if !ok {
		return nil, err
	}
	status := kube.Status
	if steve.Status == 401 || steve.Status == 403 {
		status = steve.Status
	}
	return nil, &StatusError{status, fmt.Sprintf("%s: %d %s; %s: %d %s", SteveOIDCClients, steve.Status, steve.Message, KubeOIDCClients, kube.Status, kube.Message)}
}

// getOIDCClients reads the list of either form: Steve's has data, Kubernetes' has items.
func getOIDCClients(env Env, path, token string) ([]OIDCClient, error) {
	resp, err := env.Do(Request{Method: "GET", Path: path, Bearer: token})
	if err != nil {
		return nil, err
	}
	type object struct {
		ID       string `json:"id"`
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Spec struct {
			Description                   string   `json:"description"`
			RedirectURIs                  []string `json:"redirectURIs"`
			Scopes                        []string `json:"scopes"`
			TokenExpirationSeconds        int64    `json:"tokenExpirationSeconds"`
			RefreshTokenExpirationSeconds int64    `json:"refreshTokenExpirationSeconds"`
			Backchannel                   *struct {
				AgentName                string `json:"agentName"`
				RequestExpirationSeconds int64  `json:"requestExpirationSeconds"`
				TokenExpirationSeconds   int64  `json:"tokenExpirationSeconds"`
				Scopes                   []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Rules       []Rule `json:"rules"`
				} `json:"scopes"`
			} `json:"backchannel"`
		} `json:"spec"`
		Status struct {
			ClientID      string `json:"clientID"`
			ClientSecrets map[string]struct {
				LastUsedAt         string `json:"lastUsedAt"`
				CreatedAt          string `json:"createdAt"`
				LastFiveCharacters string `json:"lastFiveCharacters"`
			} `json:"clientSecrets"`
		} `json:"status"`
	}
	var doc struct{ Data, Items []object }
	if resp.Status != 200 || json.Unmarshal(resp.Body, &doc) != nil {
		return nil, &StatusError{resp.Status, message(resp)}
	}
	clients := []OIDCClient{}
	for _, o := range append(doc.Data, doc.Items...) {
		c := OIDCClient{
			Name: o.Metadata.Name, Description: o.Spec.Description, ClientID: o.Status.ClientID,
			RedirectURIs: o.Spec.RedirectURIs, Scopes: o.Spec.Scopes,
			TokenExpirationSeconds: o.Spec.TokenExpirationSeconds, RefreshTokenExpirationSeconds: o.Spec.RefreshTokenExpirationSeconds,
		}
		if c.Name == "" {
			c.Name = o.ID
		}
		for name, s := range o.Status.ClientSecrets {
			c.Secrets = append(c.Secrets, Secret{name, s.LastFiveCharacters, s.CreatedAt, s.LastUsedAt})
		}
		sort.Slice(c.Secrets, func(i, j int) bool { return c.Secrets[i].Name < c.Secrets[j].Name })
		if b := o.Spec.Backchannel; b != nil {
			bc := &Backchannel{AgentName: b.AgentName, RequestExpirationSeconds: b.RequestExpirationSeconds, TokenExpirationSeconds: b.TokenExpirationSeconds}
			if bc.AgentName == "" {
				bc.AgentName = c.Name
			}
			for _, s := range b.Scopes {
				bc.Scopes = append(bc.Scopes, Scope{Name: s.Name, Description: s.Description, Rules: s.Rules})
			}
			c.Backchannel = bc
		}
		clients = append(clients, c)
	}
	sort.Slice(clients, func(i, j int) bool { return clients[i].Name < clients[j].Name })
	return clients, nil
}
