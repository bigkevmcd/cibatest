// cibatest is a CIBA test tool with two modes. In Rancher mode (--url) it is a stand-in for the Rancher UI
// approval of agent requests, and a CIBA client: one terminal program with five tabs. Request makes
// backchannel requests and follows them; Pending approves or denies what is waiting for the user who owns
// a Rancher login token; Clients shows the OIDC clients; Discovery shows the OIDC discovery document; Tokens
// lists the ext tokens of the login hint's user. In generic mode (--discovery-url) it makes requests to any
// OpenID provider with CIBA in poll mode, Keycloak first, from the endpoints of its discovery document: the
// Request and Discovery tabs only. `cibatest request` makes one request without the screen, for scripts.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func main() {
	cmd := newRootCommand(os.Getenv, func(c config) error {
		if err := c.resolve(context.Background()); err != nil {
			return err
		}
		_, err := tea.NewProgram(newApp(c)).Run()
		return err
	}, realPacer)
	if err := cmd.Execute(); err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			os.Exit(ee.code)
		}
		os.Exit(1)
	}
}

// exitError is an error with the exit code of the program.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// options are the flags, which both commands have.
type options struct {
	url, discoveryURL, token, tokenFile, clientID, secretFile, hint, scopes string
	insecure                                                                bool
}

// newCommand makes the command, which reads the flags and the environment into a config and hands it
// to run.
func newCommand(getenv func(string) string, run func(config) error) *cobra.Command {
	return newRootCommand(getenv, run, realPacer)
}

func newRootCommand(getenv func(string) string, run func(config) error, clk pacer) *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:          "cibatest",
		Short:        "Make CIBA requests to Rancher or another OpenID provider, and approve what is waiting for you",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := buildConfig(getenv, o, cmd.Flags())
			if err != nil {
				return err
			}
			return run(c)
		},
	}
	addFlags(cmd.Flags(), &o)
	cmd.AddCommand(newRequestCommand(getenv, clk))
	return cmd
}

func addFlags(f *pflag.FlagSet, o *options) {
	f.StringVar(&o.url, "url", "", "Rancher's URL, for Rancher mode (or RANCHER_URL)")
	f.StringVar(&o.discoveryURL, "discovery-url", "", "full URL of an OpenID provider's discovery document, for generic mode, e.g. https://keycloak.example.com/realms/demo/.well-known/openid-configuration (or CIBA_DISCOVERY_URL)")
	f.BoolVarP(&o.insecure, "insecure", "k", false, "do not check the server's certificate")
	f.StringVar(&o.token, "token", "", "Rancher login token (prefer RANCHER_TOKEN or --token-file: flags show in process lists)")
	f.StringVar(&o.tokenFile, "token-file", "", "file with the Rancher login token")
	f.StringVar(&o.clientID, "client-id", "", "OIDC client ID (or RANCHER_CLIENT_ID or CIBA_CLIENT_ID)")
	f.StringVar(&o.secretFile, "client-secret-file", "", "file with the OIDC client secret (or RANCHER_CLIENT_SECRET or CIBA_CLIENT_SECRET)")
	f.StringVar(&o.hint, "login-hint", "", "who approval is asked from: a Rancher username or user ID, or the provider's username or email (or RANCHER_LOGIN_HINT or CIBA_LOGIN_HINT)")
	f.StringVar(&o.scopes, "scopes", "", "space separated scopes (or RANCHER_SCOPES or CIBA_SCOPES); openid in generic mode")
}

// build parses the arguments into a config without starting the program.
func build(args []string, getenv func(string) string) (config, error) {
	var c config
	cmd := newCommand(getenv, func(got config) error { c = got; return nil })
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := cmd.Execute()
	return c, err
}

// first is the first of the values which is not empty.
func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// buildConfig turns the flags and the environment into a config. It is Rancher mode, as it has always been,
// unless there is a discovery URL. A flag beats an environment variable of the other mode: --discovery-url
// with RANCHER_URL set is generic mode, --url with CIBA_DISCOVERY_URL set is Rancher mode. Both flags, or
// both variables, are an error.
func buildConfig(getenv func(string) string, o options, flags *pflag.FlagSet) (config, error) {
	urlFlag, discFlag := flags.Changed("url"), flags.Changed("discovery-url")
	rancherURL, discoveryURL := first(o.url, getenv("RANCHER_URL")), first(o.discoveryURL, getenv("CIBA_DISCOVERY_URL"))
	var generic bool
	switch {
	case rancherURL == "" && discoveryURL == "":
		return config{}, errors.New("--discovery-url or CIBA_DISCOVERY_URL (any OpenID provider), or --url or RANCHER_URL (Rancher), is needed")
	case urlFlag && discFlag, !urlFlag && !discFlag && rancherURL != "" && discoveryURL != "":
		return config{}, errors.New("--url (Rancher mode) and --discovery-url (generic OpenID provider mode) cannot be used together: give one")
	case discFlag:
		generic = true
	case urlFlag:
	default:
		generic = discoveryURL != ""
	}

	// The environment names of the mode come first; the other mode's are also read.
	envOf := func(rancherName, cibaName string) string {
		if generic {
			return first(getenv(cibaName), getenv(rancherName))
		}
		return first(getenv(rancherName), getenv(cibaName))
	}
	c := config{Insecure: o.insecure, Client: rancher.Client{ID: first(o.clientID, envOf("RANCHER_CLIENT_ID", "CIBA_CLIENT_ID")), Secret: envOf("RANCHER_CLIENT_SECRET", "CIBA_CLIENT_SECRET")},
		LoginHint: first(o.hint, envOf("RANCHER_LOGIN_HINT", "CIBA_LOGIN_HINT")), Scopes: first(o.scopes, envOf("RANCHER_SCOPES", "CIBA_SCOPES"))}
	var err error
	if generic {
		if o.token != "" || o.tokenFile != "" {
			return config{}, errors.New("--token and --token-file are for Rancher mode: generic mode (--discovery-url) has no login token")
		}
		if err = validDiscoveryURL(discoveryURL); err != nil {
			return config{}, fmt.Errorf("--discovery-url or CIBA_DISCOVERY_URL: %w", err)
		}
		c.Provider = &provider{DiscoveryURL: discoveryURL, HTTP: rancher.NewHTTPClient(o.insecure)}
		c.PlainHTTP = isPlainHTTP(discoveryURL)
	} else {
		if c.Env, err = rancher.NewHTTPEnv(rancherURL, o.insecure); err != nil {
			return config{}, fmt.Errorf("--url or RANCHER_URL: %w", err)
		}
		c.PlainHTTP = isPlainHTTP(rancherURL)
		c.Token = first(o.token, getenv("RANCHER_TOKEN"))
		if o.tokenFile != "" {
			if c.Token, err = readSecret(o.tokenFile); err != nil {
				return config{}, err
			}
		}
	}
	if o.secretFile != "" {
		if c.Client.Secret, err = readSecret(o.secretFile); err != nil {
			return config{}, err
		}
	}
	return c, nil
}

// isPlainHTTP is whether the URL is http, not https: the tokens would cross the network unencrypted.
func isPlainHTTP(rawURL string) bool {
	u, err := neturl.Parse(rawURL)
	return err == nil && u.Scheme == "http"
}

func readSecret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
