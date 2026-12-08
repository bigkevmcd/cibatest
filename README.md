# cibatest

**Experimental.** It has two modes. The **Rancher mode** works only with Rancher's OIDC provider with the
`oidc-provider` and `ciba-authorization` features enabled. The **generic OpenID provider mode** makes CIBA requests
(poll mode) to any OpenID provider which advertises them in its discovery document, Keycloak first, and
only triggers the request: see [Using it with Keycloak](#using-it-with-keycloak-or-another-openid-provider). The
interfaces it uses and its own are not stable. It is a test tool.

![A short screencast of cibatest: making a request, approving it, and listing the clusters with the issued token](cibatest.svg)

One terminal program, `cibatest`, for trying CIBA agent approval against Rancher's OIDC provider. It is a
stand-in for the Rancher UI approval page, and a CIBA client. In Rancher mode (`--url`) it has five tabs, described
here. In generic mode (`--discovery-url`) it has two, Request and Discovery, and there is also the command
`cibatest request`; both are described [below](#using-it-with-keycloak-or-another-openid-provider).

**1 Request** is the agent side. It lists the backchannel requests this tool has made, and `n` makes a new
one with a form (client ID, client secret, login hint, scopes, binding message): `POST /oidc/bc-authorize`.
Each request is then polled in the background (`POST /oidc/token`, grant
`urn:openid:params:grant-type:ciba`) at the interval Rancher asks, and is slowed by 5 seconds each time
Rancher says `slow_down`. A request shows as pending (with its time to expiry and to the next poll),
approved, denied, expired, or failed with the error. Several can be in flight at once. Each is labelled with
this tool's own number for it (`request-1`, `request-2`, ...): no part of the `auth_req_id` is ever shown. A
request which Rancher never reports as expired is polled until 30 seconds after its expiry, then marked expired
here, with the message "no answer from Rancher after it expired".

When one is approved the agent token is collected, and **only that token** (never the Rancher login token)
is used to list the clusters, `GET /v1/management.cattle.io.clusters` first and, if that is refused or not
found, `/k8s/clusters/local/apis/management.cattle.io/v3/clusters`. Each cluster is shown with its name,
display name and state. If the token may not list them (401 or 403) the error is shown with the rule the
approved scopes would need: verbs `get,list`, apiGroups `management.cattle.io`, resources `clusters`.

**2 Pending** is the approver side: the requests waiting for the user who owns the Rancher token
(`GET /oidc/ciba/requests`), refreshed every 5 seconds and on `r`, with client, agent, scopes, the rules
they would allow, binding message, token lifetime and time left. `a` approves and `d` denies, each after
asking you to press `y`; any other key cancels. The question restates what is being decided, for example
`Approve ops-agent (client ops, read-pods read-clusters, token 10m)? press y to confirm`. Refresh and decision
errors stay on screen.

## Setup

You need four things from Rancher, and the environment on your side. Nothing here is secret except the
client secret and the login token, which the tool takes from the environment (or from files).

### 1. Rancher side

1. **Turn on the features.** CIBA lives on Rancher's OIDC provider, so both `oidc-provider` and
   `ciba-authorization` must be on. `oidc-provider` is set at start-up (for a Helm install, with
   `CATTLE_FEATURES=oidc-provider=true` through `extraEnv`). `ciba-authorization` can be switched at run time:

   ```bash
   kubectl patch features.management.cattle.io ciba-authorization --type=merge -p '{"spec":{"value":true}}'
   ```

   The **Discovery** tab shows whether it worked: with CIBA on, the document has the `backchannel_*` keys and
   the CIBA grant.

2. **Create an OIDC client that may make backchannel requests.** The `spec.backchannel` part is what makes it
   an agent: it names the agent, the scopes the client may ask for, and what each scope lets the agent do.
   This one can read pods and list the Rancher clusters:

   ```yaml
   apiVersion: management.cattle.io/v3
   kind: OIDCClient
   metadata:
     name: ops-agent
   spec:
     description: Ops agent
     redirectURIs: []
     tokenExpirationSeconds: 3600
     refreshTokenExpirationSeconds: 86400
     backchannel:
       agentName: ops-agent
       requestExpirationSeconds: 120   # how long the user has to approve
       tokenExpirationSeconds: 600     # how long the agent token lasts
       scopes:
       - name: read-pods
         description: Read pods in all namespaces
         rules:
         - apiGroups: [""]
           resources: ["pods"]
           verbs: ["get", "list"]
       - name: read-clusters
         description: List Rancher clusters
         rules:
         - apiGroups: ["management.cattle.io"]
           resources: ["clusters"]
           verbs: ["get", "list"]
   ```

   The names under `scopes` are what you type in the Request tab. The **Clients** tab shows the client
   afterwards, with each scope's rules.

3. **Get the client ID and secret.** The ID is the client's `status.clientID`
   (`kubectl get oidcclient ops-agent -o jsonpath='{.status.clientID}'`). The secret is shown only when it is
   created, in the Rancher UI or by an administrator reading the Secret named after the client ID in the
   `cattle-oidc-client-secrets` namespace.

4. **Get a login token** for the user who approves, see [The Rancher token](#the-rancher-token). It must be a
   login token, not an API key, and it must belong to the user the login hint names. An administrator's token
   also lets the Clients tab list the clients.

### 2. Your side: the environment and the command

Put the environment in a file of your own, for example `env.sh`, keep it out of version control, and source it.
It has to be **sourced** (`. ./env.sh`), not run, or the variables are gone when it ends. Every line starts
with a space, which keeps it out of your shell history in shells set to ignore commands that start with one
(`HISTCONTROL=ignorespace` in bash).

```bash
 export RANCHER_URL=https://rancher.example.com
 export RANCHER_CLIENT_ID=client-xxxxxxxxxx
 export RANCHER_CLIENT_SECRET=<the client secret>
 export RANCHER_TOKEN=<the login token of the approving user: token-xxxxx:...>
```

**Keep that file out of version control.** It holds a client secret and a login token that is as powerful as
your session: add it to your `.gitignore` (this repository's ignores only `/bin/`), and rotate both if it is
ever committed or shared. The token and the secret can be read from files instead with `--token-file` and
`--client-secret-file`, which keeps them out of the environment too.

Then build the tool (see [Build and run](#build-and-run)) and start it with the scopes and the user for the
demo:

```sh
. ./env.sh
bin/cibatest --scopes "read-pods read-clusters" --login-hint admin
```

`--scopes` fills in the Scopes field, here both scopes of the client above, and `--login-hint` the user who is
asked to approve, here `admin`: a Rancher username or user ID, matched exactly. Both can be changed in the
Request tab's form, and `RANCHER_SCOPES` and `RANCHER_LOGIN_HINT` do the same as the flags.

### 3. Try it

1. In the **Request** tab press `n`, check the fields (the client ID, secret and scopes come from the setup),
   and send. The request shows as pending.
2. Switch to **Pending** (`2`). The request is listed for the login token's user, with the scopes and the rules
   they would allow. Press `a`, then `y`, to approve.
3. Back in **Request** (`1`) the request turns approved within a poll, the agent token is collected, and the
   clusters are listed with that token alone. If you asked only for `read-pods`, the list is refused and the
   tab says which rule is missing.

If the Pending list stays empty, the login hint probably doesn't match the token's user: Rancher doesn't say so,
on purpose, so that nobody can find out which usernames exist.

## Using it with Keycloak (or another OpenID provider)

In generic mode `cibatest` is only the **client that triggers a CIBA request** and tells you when it succeeded.
It does not approve anything and knows nothing of Rancher: the approval is for whatever your provider has
configured, for Keycloak a separate approval service such as the sibling project at `../ciba-auth`. It works with
poll mode only. Everything it uses comes from the provider's discovery document.

### Prerequisites

- CIBA is enabled in the Keycloak realm (the realm's CIBA policy, in **poll** mode) and an authentication channel
  provider, which is what hands the request to the approval service, is installed and running. Keycloak answers
  `503 server_error` ("Failed to send authentication request") if it cannot reach it.
- A **confidential** client (client authentication on) with the **CIBA grant** enabled. A public client is
  refused, and so is a client without the grant (`invalid_grant`, "Client not allowed OIDC CIBA Grant").
- A user for the login hint: a Keycloak username or email, enabled.
- An approval service which answers the request. `cibatest` does not.
- The URL of the discovery document, `https://keycloak.example.com/realms/demo/.well-known/openid-configuration`
  (the realm's issuer followed by `/.well-known/openid-configuration`). The endpoints are used exactly as the
  document advertises them, which for Keycloak are `.../realms/demo/protocol/openid-connect/ext/ciba/auth` and
  `.../realms/demo/protocol/openid-connect/token`. If Keycloak is behind a tunnel such as ngrok, the document
  advertises the host it was asked on, so use the tunnel's URL for the document too (and Keycloak's
  hostname settings must agree, or it advertises its own).

### Commands

Put the secret in a file or the environment, not on the command line, and keep it out of version control:

```sh
 export CIBA_CLIENT_SECRET=<the client secret>
```

The screen, with the Request and Discovery tabs:

```sh
bin/cibatest --discovery-url https://keycloak.example.com/realms/demo/.well-known/openid-configuration \
  --client-id client-xxxx --login-hint alice
```

One request without the screen, for scripts and for a plain yes or no:

```sh
bin/cibatest request --discovery-url https://keycloak.example.com/realms/demo/.well-known/openid-configuration \
  --client-id client-xxxx --login-hint alice --binding-message Deploy-demo-1
echo $?
```

The progress goes to stderr, for example:

```
reading the discovery document https://keycloak.example.com/realms/demo/.well-known/openid-configuration
requesting approval from "alice" for scope "openid" as client client-xxxx
request accepted: expires in 120s, polling every 5s, giving up in 2m10s
pending, 1m55s left
approved: an access token was issued (type Bearer, expires in 300s, scope "openid profile", id_token yes, refresh_token yes)
```

and the last line on stdout is always one of these:

| Last line | Exit code | |
|---|---|---|
| `RESULT: APPROVED token_type=Bearer expires_in=300 id_token=yes` | 0 | the token endpoint returned an access token; `id_token=no` if there was none |
| `RESULT: DENIED` | 1 | the user denied it (`access_denied`) |
| `RESULT: EXPIRED` | 1 | `expired_token`, or no decision in the request's `expires_in` plus 10 seconds (or `--timeout`) |
| `RESULT: ERROR <code>: <description>` | 1 | the provider refused: see the errors below. Also `interrupted`, on ctrl+c |
| `RESULT: ERROR usage: ...` | 2 | bad flags: nothing was sent |
| `RESULT: ERROR unreachable: ...` | 3 | no discovery document, no connection, a gateway answering for a dead provider, or polls which kept failing |

The `auth_req_id` and the tokens are never printed, not even in part: the token is only said to have been issued.
A poll which could not be made (the network, a 5xx, an answer which is not JSON) is tried again up to 5 times
after 1, 2, 4, 8 and 16 seconds, and the progress says so; the request itself is never sent twice. The interval the
server gives is kept, and `slow_down` adds 5 seconds to it. ctrl+c stops cleanly (exit 1), and the request may then
still be pending at the provider.

The flags, as for Rancher mode, with `--discovery-url` (or `CIBA_DISCOVERY_URL`) instead of `--url`; giving both is
an error. The environment names are `CIBA_CLIENT_ID`, `CIBA_CLIENT_SECRET`, `CIBA_LOGIN_HINT` and `CIBA_SCOPES`
(the `RANCHER_` ones are read too, after them), or `--client-secret-file`. The scopes default to `openid`. Also for
`request`: `--binding-message`, `--requested-expiry SECONDS` and `--timeout DURATION`. `--insecure` / `-k` skips the
certificate check, and plain `http` is allowed, each with the warning in red (on the screen) or `warning:` (in the
progress). `--token` and `--token-file` are for Rancher mode and are refused here.

The screen has two tabs, **Request** and **Discovery** (keys `1` and `2`). The Request tab is the one of Rancher mode,
with a form for the client, secret, login hint, scopes and binding message, and help under each field for Keycloak.
When a request is approved it shows the first 15 characters of the access token, its type, lifetime and scope, and
whether an `id_token` and a `refresh_token` came with it, and then nothing more: there is no Rancher API to ask what
the token may do. The Discovery tab shows the document at the discovery URL, including its `issuer`.

### Keycloak's rules, and its errors

- **Binding message**: `^[a-zA-Z0-9-._+/!?#]{1,50}$`: 1 to 50 characters, no spaces. Anything else is refused with
  `invalid_binding_message`. `cibatest` does not check this itself, so the error you see is Keycloak's.
- **Scope** is required. Keycloak does not insist on `openid`, but without it no `id_token` is issued, so use it.
- **`user_code`** is refused by Keycloak ("User code not supported"), so there is no flag for it.

| Error | What it means |
|---|---|
| `invalid_request: invalid_user` | Keycloak has no enabled user for the login hint (a username or email), or the user is locked by brute force protection |
| `invalid_binding_message` | the binding message is not 1 to 50 characters from the set above |
| `invalid_client` (401) | the client ID or secret is wrong, or the client is public or bearer-only (CIBA needs a confidential client) |
| `unauthorized_client` | the client is public, at the token endpoint: CIBA needs a confidential client |
| `invalid_grant` ("Client not allowed OIDC CIBA Grant") | the CIBA grant is not enabled for the client |
| `invalid_scope` | a scope is not one the client may ask for |
| `server_error` (503) | Keycloak could not hand the request to the approval service |
| `access_denied` | the user denied the request (`RESULT: DENIED`) |
| `expired_token` | nobody approved in time (`RESULT: EXPIRED`) |

This was written from Keycloak's source and tested against a fake provider which behaves like it. It has not been
run against a real Keycloak.

## Build and run

```bash
go build -o bin/cibatest ./cmd/cibatest

export RANCHER_URL=https://rancher.example.com
export RANCHER_TOKEN=...                 # or --token-file FILE
export RANCHER_CLIENT_ID=client-abc
export RANCHER_CLIENT_SECRET=...         # or --client-secret-file FILE
export RANCHER_LOGIN_HINT=admin           # or --login-hint admin
bin/cibatest
```

Needs Go 1.26.4 or later (the `go` line of `go.mod`).

| Flag | |
|---|---|
| `--url`, `RANCHER_URL` | Rancher's URL (required in Rancher mode) |
| `--discovery-url`, `CIBA_DISCOVERY_URL` | generic mode instead: the URL of an OpenID provider's discovery document; see [Using it with Keycloak](#using-it-with-keycloak-or-another-openid-provider). Not with `--url` |
| `--insecure`, `-k` | do not check Rancher's certificate, for test clusters; the screen then says so in red |
| `--token-file`, `RANCHER_TOKEN`, `--token` | Rancher login token, for the Pending and Clients tabs. Prefer the file or the environment: a flag shows in process lists |
| `--client-id`, `RANCHER_CLIENT_ID` (`CIBA_CLIENT_ID`) | prefills the client ID in the Request tab |
| `--scopes`, `RANCHER_SCOPES` | prefills the scopes, instead of the example `read-pods` (edit it in the form) |
| `--client-secret-file`, `RANCHER_CLIENT_SECRET` | prefills the client secret (masked in the form) |
| `--login-hint`, `RANCHER_LOGIN_HINT` (`CIBA_LOGIN_HINT`) | prefills who approval is asked from: a Rancher username or user ID |

**Clients** lists the OIDC clients (`GET /v1/management.cattle.io.oidcclients`, then the Kubernetes-style path)
and shows the one selected: client ID, token lifetimes, redirect URIs, secrets (name, last five characters,
created and last used; the secrets themselves are never available) and, for a client that can make
backchannel requests, the agent name, the approval time, the agent token's lifetime and each scope with its
rules. It uses the login token, whose user must be allowed to list OIDCClients (an administrator).
Keys: up/down select, `r` refresh.

**Discovery** shows Rancher's OIDC discovery document (`GET /oidc/.well-known/openid-configuration`), which
needs no token: every key with its value, a list as comma separated values, wrapped to the window. The backchannel
(CIBA) keys are marked, so you can see whether Rancher advertises CIBA. Key: `r` refresh.

**Tokens** lists the ext tokens (`GET /ext/apis/ext.cattle.io/v1/tokens`) of the user the login hint names, the one
in the Request tab's form, so changing the hint there changes this list. A hint is a Rancher username or user ID,
matched exactly. Each shows its kind, agent, expiry and, selected, its lifetime, last use, and for an agent token the
agent and its rules. The list is read with the login token: an administrator sees every user's tokens, anyone
else only their own. The tokens' secrets are never shown (Rancher doesn't give them back). Keys: up/down select,
`r` refresh.

Under the tab bar, every tab shows which Rancher token is in use, redacted: only what comes before the colon
(its name) is shown. Next to it, in red, are the warnings: `TLS verification is OFF (--insecure)` when
`--insecure` is set, and `plain http: the token is sent unencrypted` when the URL is `http://`. Nothing refuses
either; the tool only makes sure it is not missed.

An issued agent token is shown as its first 15 characters and nothing more, so it can't be
copied from the screen. Text the server sends (binding messages, names, descriptions, error messages) is shown
as it is received, not sanitised: do not take what it says as more trustworthy than the server.

No token is printed in full, but some characters of them are shown, so that you can tell which one is in use:

| What | What is shown |
|---|---|
| The Rancher login token (under the tab bar) | only the part before the colon, its name; the secret after it is never shown |
| An issued agent token (Request tab) | its first 15 characters; the rest is never shown |
| The client secret (Request form) | masked, one dot per character |
| The `auth_req_id` | nothing of it; requests are labelled `request-N` with this tool's own number |

There is no username/password login. Without a token the Pending tab says how to give one, and the Request tab
still works, as it uses the client's credentials.

## The Rancher token

The approval endpoints need a **login token** of the approving user in the `Authorization: Bearer` header.
API keys and agent tokens are refused with a 401, whose message the tab shows. A login token is the value of
the `R_SESS` cookie in the browser's developer tools once you are logged in to Rancher, or the `token` in the
response of a login API call. It is as powerful as your session, so keep it out of shell history and logs.

## Keys

| Key | |
|---|---|
| `tab`, `shift+tab`, `1`-`5` | switch tab (`1`-`2` in generic mode) |
| `q`, `ctrl+c` | quit (only `ctrl+c` while typing in a field or at a confirmation, where `q` is not quit) |
| Request, form | `↑/↓` field, `enter` edit, `enter` again moves on (last field sends), `s` send, `esc` stop typing, `esc` again to the list |
| Request, list | `↑/↓` select, `n` new request, `x` remove |
| Pending | `↑/↓` select, `a` approve, `d` deny, `y` confirm, `r` refresh |

## Limitations

- Requests are kept only in memory, so they are lost on quit; a request being polled is not resumed.
- The cluster list is a quick check of what the token may do, not a client for the API.
- The Pending, Clients and Tokens tabs and the cluster list are Rancher only: the endpoints (`/oidc/ciba/requests`
  and others) are Rancher's own and may change. Generic mode does not approve anything.
- Rendering was not checked in a real terminal; the tests exercise the models, not the screen.

## Using the CIBA client package

The client side of CIBA (the backchannel authentication request and polling the token endpoint) is a separate
Go module, `github.com/bigkevmcd/cibatest/ciba`, in the `ciba/` directory. It uses only the standard library
(its `go.mod` has no requirements, and needs Go 1.21 or later) and knows nothing of Rancher. It supports poll
mode only (see its package documentation for what is not supported).

```go
c := &ciba.Client{
	BackchannelAuthenticationEndpoint: "https://rancher.example.com/oidc/bc-authorize", // or ciba.Discover(ctx, nil, issuer), or ciba.DiscoverURL(ctx, nil, documentURL)
	TokenEndpoint:                     "https://rancher.example.com/oidc/token",
	ClientID: "client-abc", ClientSecret: secret,
}
auth, err := c.Authorize(ctx, ciba.AuthorizeParams{LoginHint: "admin", Scope: "read-pods", BindingMessage: "List the pods"}) // RequestedExpiry: 90 asks for a lifetime
if err != nil { /* a *ciba.Error has the OAuth Code and Description */ }
for interval := time.Duration(auth.Interval) * time.Second; ; time.Sleep(interval) {
	p, err := c.PollToken(ctx, auth.ID)
	if err != nil { continue } // could not ask: ask again
	if p.State == ciba.SlowDown { interval += 5 * time.Second }
	if p.State == ciba.Approved { use(p.Token); break }
	if p.State == ciba.Denied || p.State == ciba.Expired || p.State == ciba.Failed { break }
}
```

This is a sketch: `ctx`, `secret` and `use` are yours, and a real loop also stops at `auth.ExpiresIn` and when
`ctx` is done. An approved `ciba.Poll` has `Token`, `TokenType`, `IDToken` (for the `openid` scope),
`RefreshToken`, `ExpiresIn` and `Scope`. The tokens are credentials: a `Poll` prints them as `[REDACTED]`
(`%v`, `%+v`, `%#v`, `log/slog`), but they are plain fields, so do not log them. An answer with a success status
which is not the expected one is an error whose text never includes the response body, since it may hold a token.

Nothing is published yet, so for now use it from a checkout with a `replace` directive in your `go.mod`:

```
require github.com/bigkevmcd/cibatest/ciba v0.0.0
replace github.com/bigkevmcd/cibatest/ciba => /path/to/cibatest/ciba
```

## Layout and tests

```
cmd/cibatest/                  main.go (flags, modes), command.go (`cibatest request`), provider.go (generic mode), app.go (tabs, keys, shared messages), request.go, pending.go, clients.go, discovery.go, tokens.go
ciba/                          its own module (go.mod): a standard-library-only CIBA client (see above)
internal/rancher/              HTTP client (Env), approvals, OIDC clients, discovery, ext tokens, cluster list;
                               adapts Env to the ciba package
internal/rancher/ranchertest/  a fake Rancher for the tests
internal/oidctest/             a fake Keycloak-like OpenID provider (httptest) for the tests
```

`ciba/` is a module of its own, so `./...` from the root does not include it. The root module `require`s it, with
a `replace` to `./ciba`. These are the two commands which together run everything, against the fake: no cluster,
no network:

```bash
go build ./... && go vet ./... && go test -race ./... github.com/bigkevmcd/cibatest/ciba/...   # root; the last pattern adds ciba
cd ciba && go test -race ./...                                                                   # ciba alone
```

A test checks that nothing logs in with a password or runs another program.

Because of the `replace`, `go install github.com/bigkevmcd/cibatest/cmd/cibatest@latest` does not work; build from
a checkout. The `replace` goes once `ciba` is tagged (`ciba/v0.1.0`) and published.

## License

Apache License, Version 2.0, see [LICENSE](LICENSE).
