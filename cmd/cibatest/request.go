package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/ciba"
	"github.com/bigkevmcd/cibatest/internal/rancher"
)

const (
	fieldClientID = iota
	fieldSecret
	fieldHint
	fieldScopes
	fieldMessage
	numFields
)

// exampleScopes is what the scopes field starts with. It is an example for the user to edit: the names
// are the ones the OIDC client configures under spec.backchannel.scopes.
const exampleScopes = "read-pods"

// The pace of polling, which the headless command shares: the interval when the server gives none, and what
// slow_down adds (RFC 8628).
const (
	defaultInterval = 5 * time.Second
	slowDownStep    = 5 * time.Second
)

// fieldHelp says what each field is for. It is shown under the form for the field selected.
var fieldHelp = [numFields][]string{
	fieldClientID: {
		"The OIDC client in Rancher that makes the request, its status.clientID (RANCHER_CLIENT_ID or --client-id).",
		"The client's spec.backchannel decides the agent's name, the scopes it may ask for and the token's lifetime.",
	},
	fieldSecret: {
		"The client's secret. It authenticates the client to Rancher; it is not a user credential.",
		"Set it with RANCHER_CLIENT_SECRET or --client-secret-file.",
	},
	fieldHint: {
		"Who is asked to approve: a Rancher username or user ID. Only that user sees the request, in the Pending tab,",
		"and the token acts for them. A name Rancher doesn't know gives no error, the request just never shows up.",
	},
	fieldScopes: {
		"Space separated names from the client's spec.backchannel.scopes. Each one is a set of rules for the agent token.",
		"The example, read-pods, is the scope of the demo ops-agent client; edit it to one your client has.",
		"Once approved the tab lists the clusters with the issued token, which needs a scope with get and list on",
		"management.cattle.io clusters (for example read-clusters); other scopes show the rule that is missing.",
	},
	fieldMessage: {
		"Optional. Shown to the approver so they can tell what this request is for, e.g. \"List clusters for the demo\".",
	},
}

// providerFieldHelp is the same for generic mode, written for Keycloak.
var providerFieldHelp = [numFields][]string{
	fieldClientID: {
		"The client ID in the provider's realm (CIBA_CLIENT_ID or --client-id). It must be a confidential client with the",
		"CIBA grant enabled; a public client is refused.",
	},
	fieldSecret: {
		"The client's secret. It authenticates the client to the provider; it is not a user credential.",
		"Set it with CIBA_CLIENT_SECRET or --client-secret-file.",
	},
	fieldHint: {
		"Who is asked to approve: for Keycloak a username or an email of an enabled user. An unknown or disabled user",
		"is refused at once with invalid_request: invalid_user.",
	},
	fieldScopes: {
		"Space separated scopes. Include openid: without it Keycloak issues no id_token, and the CIBA specification",
		"requires it. Other scopes must be ones the client may ask for.",
	},
	fieldMessage: {
		"Optional, shown to the approver. Keycloak accepts only 1 to 50 characters of a-z A-Z 0-9 - . _ + / ! ? #: no spaces.",
		"This is not checked here: Keycloak's invalid_binding_message error is shown if it refuses.",
	},
}

var fieldLabels = [numFields]string{"Client ID", "Client secret", "Login hint", "Scopes", "Binding message"}

// stateSending is a request which Rancher has not yet accepted.
const stateSending ciba.PollState = "sending"

// item is one backchannel request this tool made, from asking to what the issued token could do.
type item struct {
	seq       int
	client    rancher.Client
	hint      string
	scope     string
	authReqID string // the receipt: no part of it is ever shown
	expiresAt time.Time
	interval  time.Duration
	nextPoll  time.Time
	polling   bool
	state     ciba.PollState
	err       string // why it failed, or the last poll which could not be made
	// noAnswer is set when the request is Expired by this tool, because Rancher said nothing of it after it
	// had expired.
	noAnswer bool

	token    string
	tokenTTL time.Duration
	// What else came with the token, in generic mode: only whether the others were issued, never them.
	tokenType, scopeGot string
	idToken, refresh    bool
	issuedAt            time.Time

	querying    bool // asking for the clusters with the issued token
	clusters    []rancher.Cluster
	clustersErr error
}

// id is the label of the request: this tool's own number for it. Nothing of the receipt is ever shown.
func (it *item) id() string { return fmt.Sprintf("request-%d", it.seq) }

// requestTab makes backchannel requests and follows them. Each is polled at the interval Rancher asks.
// Once approved, the agent token it is given is used, alone, to list the clusters.
type requestTab struct {
	cfg config
	env rancher.Env
	now func() time.Time

	fields  [numFields]string
	sel     int // the field
	editing bool
	form    bool // the form is showing, rather than the list
	formErr string

	items []*item
	cur   int
	seq   int
}

func newRequestTab(c config) *requestTab {
	t := &requestTab{cfg: c, env: c.Env, now: c.Now, form: true}
	t.fields[fieldClientID], t.fields[fieldSecret], t.fields[fieldHint] = c.Client.ID, c.Client.Secret, c.LoginHint
	t.fields[fieldScopes] = c.scopesOrDefault()
	return t
}

// who is what is asking about, in the words of the screen.
func (t *requestTab) who() string {
	if t.cfg.generic() {
		return "the provider"
	}
	return "Rancher"
}

// text is server text as shown: as received for Rancher, as it always was, and with anything which is not
// printable replaced for a provider, which may be any server.
func (t *requestTab) text(s string) string {
	if t.cfg.generic() {
		return clean(s)
	}
	return s
}

func (t *requestTab) Title() string {
	n := 0
	for _, it := range t.items {
		if it.state == ciba.Pending || it.state == stateSending {
			n++
		}
	}
	return fmt.Sprintf("Request (%d in flight)", n)
}

func (t *requestTab) Capturing() bool { return t.form && t.editing }

func (t *requestTab) Help() string {
	switch {
	case t.form && t.editing:
		return "type · enter next field (last: send) · esc stop typing"
	case t.form:
		return "↑/↓ field · enter edit · s send · esc to the list"
	}
	return "↑/↓ select · n new request · x remove"
}

func (t *requestTab) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tickMsg:
		return t.poll()
	case tea.PasteMsg:
		if t.Capturing() {
			t.fields[t.sel] += strings.NewReplacer("\n", "", "\r", "").Replace(msg.Content)
		}
	case tea.KeyPressMsg:
		if t.form {
			return t.formKey(msg)
		}
		t.listKey(msg.String())
	case authMsg:
		return t.authorized(msg)
	case pollMsg:
		return t.polled(msg)
	case clustersMsg:
		if it := t.find(msg.seq); it != nil {
			it.querying, it.clusters, it.clustersErr = false, msg.clusters, msg.err
		}
	}
	return nil
}

func (t *requestTab) find(seq int) *item {
	for _, it := range t.items {
		if it.seq == seq {
			return it
		}
	}
	return nil
}

func (t *requestTab) formKey(msg tea.KeyPressMsg) tea.Cmd {
	s := msg.String()
	if t.editing {
		switch s {
		case "esc":
			t.editing = false
		case "enter":
			if t.sel == numFields-1 {
				t.editing = false
				return t.submit()
			}
			t.sel++
		case "backspace":
			if r := []rune(t.fields[t.sel]); len(r) > 0 {
				t.fields[t.sel] = string(r[:len(r)-1])
			}
		default:
			t.fields[t.sel] += msg.Key().Text
		}
		return nil
	}
	switch s {
	case "up", "k":
		if t.sel > 0 {
			t.sel--
		}
	case "down", "j":
		if t.sel+1 < numFields {
			t.sel++
		}
	case "enter", "e", "i":
		t.editing = true
	case "s":
		return t.submit()
	case "esc":
		if len(t.items) > 0 {
			t.form = false
		}
	}
	return nil
}

func (t *requestTab) listKey(s string) {
	switch s {
	case "up", "k":
		if t.cur > 0 {
			t.cur--
		}
	case "down", "j":
		if t.cur+1 < len(t.items) {
			t.cur++
		}
	case "n":
		t.form, t.formErr = true, ""
	case "x":
		if t.cur < len(t.items) {
			t.items = append(t.items[:t.cur], t.items[t.cur+1:]...)
			t.cur = max(0, min(t.cur, len(t.items)-1))
		}
	}
}

// submit sends the form as a new request.
func (t *requestTab) submit() tea.Cmd {
	f := t.fields
	for i, label := range fieldLabels {
		if i != fieldMessage && strings.TrimSpace(f[i]) == "" {
			t.formErr = label + " is needed"
			return nil
		}
	}
	t.seq++
	it := &item{seq: t.seq, client: rancher.Client{ID: f[fieldClientID], Secret: f[fieldSecret]},
		hint: f[fieldHint], scope: strings.Join(strings.Fields(f[fieldScopes]), " "), state: stateSending}
	t.items = append(t.items, it)
	t.cur, t.form, t.formErr = len(t.items)-1, false, ""
	client, hint, scope, message := t.cfg.cibaClient(it.client), it.hint, it.scope, f[fieldMessage]
	return func() tea.Msg {
		auth, err := client.Authorize(context.Background(), ciba.AuthorizeParams{LoginHint: hint, Scope: scope, BindingMessage: message})
		return authMsg{it.seq, auth, err}
	}
}

func (t *requestTab) authorized(msg authMsg) tea.Cmd {
	it := t.find(msg.seq)
	if it == nil {
		return nil
	}
	if msg.err != nil {
		if t.cfg.generic() {
			it.state, it.err = ciba.Failed, "the provider refused the request: "+providerError(msg.err)
			return nil
		}
		it.state, it.err = ciba.Failed, "Rancher refused the request: "+msg.err.Error()
		return nil
	}
	it.state, it.authReqID = ciba.Pending, msg.auth.ID
	if msg.auth.ExpiresIn > 0 { // no lifetime from the server: no expiry, which is also never given up on
		it.expiresAt = t.now().Add(time.Duration(msg.auth.ExpiresIn) * time.Second)
	}
	it.interval = time.Duration(msg.auth.Interval) * time.Second
	if it.interval <= 0 {
		it.interval = defaultInterval
	}
	it.nextPoll = t.now().Add(it.interval)
	return nil
}

// poll polls each pending request whose time has come.
func (t *requestTab) poll() tea.Cmd {
	var cmds []tea.Cmd
	for _, it := range t.items {
		if it.state == ciba.Pending && !it.polling && t.gaveUp(it) {
			it.state, it.noAnswer, it.err = ciba.Expired, true, "no answer from "+t.who()+" after it expired"
			continue
		}
		if it.state != ciba.Pending || it.polling || t.now().Before(it.nextPoll) {
			continue
		}
		it.polling = true
		client, id, seq := t.cfg.cibaClient(it.client), it.authReqID, it.seq
		cmds = append(cmds, func() tea.Msg {
			p, err := client.PollToken(context.Background(), id)
			return pollMsg{seq, p, err}
		})
	}
	return tea.Batch(cmds...)
}

// answerGrace is how long past its expiry a request is still polled, for Rancher to say expired_token.
const answerGrace = 30 * time.Second

// gaveUp is whether the request is so far past its expiry that Rancher is not going to say anything.
func (t *requestTab) gaveUp(it *item) bool {
	return !it.expiresAt.IsZero() && t.now().After(it.expiresAt.Add(answerGrace))
}

func (t *requestTab) polled(msg pollMsg) tea.Cmd {
	it := t.find(msg.seq)
	if it == nil {
		return nil
	}
	it.polling = false
	now := t.now()
	if msg.err != nil { // not a decision: ask again
		it.err = "poll failed, will try again: " + t.text(msg.err.Error())
		it.nextPoll = now.Add(it.interval)
		return nil
	}
	it.err = ""
	switch p := msg.poll; p.State {
	case ciba.Pending:
		it.nextPoll = now.Add(it.interval)
	case ciba.SlowDown: // Rancher asks for polls further apart: RFC 8628 adds 5 seconds
		it.interval += slowDownStep
		it.nextPoll = now.Add(it.interval)
	case ciba.Approved:
		it.state, it.token, it.issuedAt = ciba.Approved, p.Token, now
		it.tokenTTL = time.Duration(p.ExpiresIn) * time.Second
		if t.cfg.generic() { // there is no Rancher API to ask: the token is the whole result
			it.tokenType, it.scopeGot, it.idToken, it.refresh = p.TokenType, p.Scope, p.IDToken != "", p.RefreshToken != ""
			return nil
		}
		it.querying = true
		env, token, seq := t.env, p.Token, it.seq
		// Only the token the request was given is used from here on, as an agent would.
		return func() tea.Msg {
			clusters, err := rancher.ListClusters(env, token)
			return clustersMsg{seq, clusters, err}
		}
	case ciba.Denied, ciba.Expired:
		it.state = p.State
	default:
		it.state, it.err = ciba.Failed, t.text(p.Detail)
		if t.cfg.generic() && p.Err != nil {
			it.err = providerError(p.Err)
		}
	}
	return nil
}

func (t *requestTab) View(width int) string {
	var b strings.Builder
	line := func(format string, args ...any) { b.WriteString(clip(fmt.Sprintf(format, args...), width) + "\n") }
	if t.form {
		t.viewForm(line)
		return b.String()
	}
	now := t.now()
	t.cur = clampSel(t.cur, len(t.items))
	for i, it := range t.items {
		mark := "  "
		if i == t.cur {
			mark = "▸ "
		}
		line("%s%-12s %-9s for %-10s %s", mark, it.id(), it.state, it.hint, t.progress(it, now))
	}
	if t.cur < len(t.items) {
		line("")
		t.viewDetail(t.items[t.cur], now, line, &b)
	}
	return b.String()
}

func (t *requestTab) viewForm(line func(string, ...any)) {
	if t.cfg.generic() {
		line("New request: POST %s, then poll %s", t.cfg.Provider.Endpoints.BackchannelAuthenticationEndpoint, t.cfg.Provider.Endpoints.TokenEndpoint)
	} else {
		line("New request: POST /oidc/bc-authorize, then poll /oidc/token")
	}
	line("")
	for i, label := range fieldLabels {
		value := t.fields[i]
		if i == fieldSecret {
			value = strings.Repeat("•", len([]rune(value)))
		}
		mark, cursor := "  ", ""
		if i == t.sel {
			mark = "▸ "
			if t.editing {
				cursor = "▏"
			}
		}
		line("%s%-16s %s%s", mark, label, value, cursor)
	}
	line("")
	help := fieldHelp
	if t.cfg.generic() {
		help = providerFieldHelp
	}
	for _, h := range help[t.sel] {
		line("\x1b[2m%s\x1b[0m", h)
	}
	line("")
	if t.formErr != "" {
		line("\x1b[31m%s\x1b[0m", t.formErr)
	}
}

func (t *requestTab) progress(it *item, now time.Time) string {
	switch it.state {
	case ciba.Pending:
		if it.expiresAt.IsZero() {
			return fmt.Sprintf("no expiry given, next poll in %s", left(now, it.nextPoll))
		}
		if now.After(it.expiresAt) {
			return "past its expiry; waiting for " + t.who() + " to say"
		}
		return fmt.Sprintf("expires in %s, next poll in %s", left(now, it.expiresAt), left(now, it.nextPoll))
	case ciba.Approved:
		switch {
		case t.cfg.generic():
			return "token issued"
		case it.querying:
			return "listing clusters…"
		case it.clustersErr != nil:
			return "token issued; clusters refused"
		}
		return fmt.Sprintf("token issued; %d clusters", len(it.clusters))
	case ciba.Failed:
		return it.err
	case ciba.Expired:
		if it.noAnswer {
			return it.err
		}
	}
	return ""
}

func (t *requestTab) viewDetail(it *item, now time.Time, line func(string, ...any), b *strings.Builder) {
	line("  request  %s as %s for %q  (poll every %s)", it.id(), it.client.ID, it.scope, it.interval)
	switch it.state {
	case ciba.Pending, stateSending:
		line("  waiting for %s to approve", it.hint)
	case ciba.Denied:
		line("  %s denied the request", it.hint)
	case ciba.Expired:
		line("  the request expired before %s decided it", it.hint)
		if it.noAnswer {
			line("  \x1b[33m%s\x1b[0m", it.err)
		}
	case ciba.Failed:
		line("  \x1b[31mfailed: %s\x1b[0m", t.text(it.err))
	case ciba.Approved:
		line("  approved: agent token, expires in %s (at %s)", left(now, it.issuedAt.Add(it.tokenTTL)), it.issuedAt.Add(it.tokenTTL).Format("15:04:05"))
		line("  token    %s", firstChars(it.token, tokenShown))
		if t.cfg.generic() {
			line("  type     %s, scope %q", clean(it.tokenType), clean(it.scopeGot))
			line("  id_token %s, refresh_token %s (never shown)", yesNo(it.idToken), yesNo(it.refresh))
			break
		}
		t.viewClusters(it, line)
	}
	if it.err != "" && it.state == ciba.Pending {
		line("  \x1b[33m%s\x1b[0m", it.err)
	}
}

func (t *requestTab) viewClusters(it *item, line func(string, ...any)) {
	switch {
	case it.querying:
		line("  clusters  asking with the agent token…")
	case it.clustersErr != nil:
		line("  \x1b[31mclusters  %s\x1b[0m", it.clustersErr)
		if se, ok := it.clustersErr.(*rancher.StatusError); ok && (se.Status == 401 || se.Status == 403) {
			line("  The agent token is not allowed to list clusters. The approved scopes need a rule")
			line("  with verbs get,list on apiGroups management.cattle.io, resources clusters.")
		}
	default:
		line("  clusters  (listed with the agent token)")
		for _, c := range it.clusters {
			line("    %-12s %-16s %s", c.Name, c.DisplayName, c.State)
		}
	}
}

// tokenShown is how much of an issued agent token is displayed. The rest is never shown.
const tokenShown = 15

// firstChars is the first n characters of a secret, and an ellipsis if there is more.
func firstChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
