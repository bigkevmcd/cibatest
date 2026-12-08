package ciba

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Endpoints are the two CIBA endpoints of an OpenID provider.
type Endpoints struct {
	BackchannelAuthenticationEndpoint string
	TokenEndpoint                     string
}

// Discover reads backchannel_authentication_endpoint and token_endpoint from the provider's discovery
// document, GET <issuer>/.well-known/openid-configuration. A nil doer is http.DefaultClient. A provider
// which does not advertise CIBA is an error. It is DiscoverURL with the usual path added to the issuer.
func Discover(ctx context.Context, doer Doer, issuer string) (Endpoints, error) {
	return DiscoverURL(ctx, doer, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration")
}

// DiscoverURL is Discover for the full URL of the discovery document, which need not be under the issuer's
// URL. The endpoints are returned exactly as the document advertises them, even if they are on another
// host. The document's own issuer is not checked against anything.
func DiscoverURL(ctx context.Context, doer Doer, discoveryURL string) (Endpoints, error) {
	if doer == nil {
		doer = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return Endpoints{}, err
	}
	status, body, err := do(doer, req)
	if err != nil {
		return Endpoints{}, err
	}
	var doc struct {
		Backchannel string `json:"backchannel_authentication_endpoint"`
		Token       string `json:"token_endpoint"`
	}
	if status != 200 || json.Unmarshal(body, &doc) != nil {
		return Endpoints{}, newError(status, body)
	}
	if doc.Backchannel == "" || doc.Token == "" {
		return Endpoints{}, fmt.Errorf("%s does not advertise backchannel_authentication_endpoint and token_endpoint", discoveryURL)
	}
	return Endpoints{doc.Backchannel, doc.Token}, nil
}
