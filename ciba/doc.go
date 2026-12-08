// Package ciba is a client for OpenID Connect Client-Initiated Backchannel Authentication (CIBA). A client
// (for example an agent) asks the OpenID provider to get a user's approval out of band, then polls the token
// endpoint until the user has approved, denied or let the request expire, and is then given a token.
//
// Only the poll delivery mode is supported. Not supported: ping and push modes, signed authentication
// requests (the request parameter), user_code, login_hint_token and id_token_hint. The login hint is a plain
// string whose meaning belongs to the server (Rancher: a username or user ID).
//
// CIBA requires the openid scope; Rancher accepts a request without it, and returns an ID token with it.
// A response with a success status which is not the expected one is reported without its body, which may hold
// a token, and a [Poll] prints its tokens redacted.
//
// This is a module of its own (github.com/bigkevmcd/cibatest/ciba) with no requirements. The package uses the standard library only and knows nothing of any particular provider: give a [Client]
// the endpoints, or fill them from the provider's discovery document with [Discover] (the issuer) or [DiscoverURL]
// (the full URL of the document).
package ciba
