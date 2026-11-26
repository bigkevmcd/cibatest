package rancher

import (
	"encoding/json"
	"fmt"
)

const (
	// SteveClusters and KubeClusters are two ways to list the management.cattle.io clusters, tried in that order.
	SteveClusters = "/v1/management.cattle.io.clusters"
	KubeClusters  = "/k8s/clusters/local/apis/management.cattle.io/v3/clusters"
)

// Cluster is what is shown of a management.cattle.io cluster.
type Cluster struct{ Name, DisplayName, State string }

// ListClusters lists the clusters with the token, which is an agent token, and nothing else: it is what an
// agent does with what it was approved for. A token whose rules do not allow it is refused, with a 401 or 403.
func ListClusters(env Env, agentToken string) ([]Cluster, error) {
	first, err := getClusters(env, SteveClusters, agentToken)
	if err == nil {
		return first, nil
	}
	steve, ok := err.(*StatusError)
	if !ok || (steve.Status != 401 && steve.Status != 403 && steve.Status != 404) {
		return nil, err
	}
	second, err := getClusters(env, KubeClusters, agentToken)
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
	return nil, &StatusError{status, fmt.Sprintf("%s: %d %s; %s: %d %s", SteveClusters, steve.Status, steve.Message, KubeClusters, kube.Status, kube.Message)}
}

// getClusters reads the list of either form: Steve's has data, Kubernetes' has items.
func getClusters(env Env, path, token string) ([]Cluster, error) {
	resp, err := env.Do(Request{Method: "GET", Path: path, Bearer: token})
	if err != nil {
		return nil, err
	}
	type object struct {
		ID       string `json:"id"`
		Metadata struct {
			Name  string `json:"name"`
			State struct {
				Name string `json:"name"`
			} `json:"state"`
		} `json:"metadata"`
		Spec struct {
			DisplayName string `json:"displayName"`
		} `json:"spec"`
		Status struct {
			Conditions []struct{ Type, Status string } `json:"conditions"`
		} `json:"status"`
	}
	var doc struct{ Data, Items []object }
	if resp.Status != 200 || json.Unmarshal(resp.Body, &doc) != nil {
		return nil, &StatusError{resp.Status, message(resp)}
	}
	clusters := []Cluster{}
	for _, o := range append(doc.Data, doc.Items...) {
		c := Cluster{Name: o.Metadata.Name, DisplayName: o.Spec.DisplayName, State: o.Metadata.State.Name}
		if c.Name == "" {
			c.Name = o.ID
		}
		if c.State == "" {
			c.State = "unknown"
			for _, cond := range o.Status.Conditions {
				if cond.Type == "Ready" {
					c.State = map[string]string{"True": "ready", "False": "not ready"}[cond.Status]
				}
			}
		}
		clusters = append(clusters, c)
	}
	return clusters, nil
}
