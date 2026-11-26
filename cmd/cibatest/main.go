// cibatest is a stand-in for the Rancher UI approval of agent requests, and a CIBA client: one terminal
// program with five tabs. Request makes backchannel requests and follows them; Pending approves or denies
// what is waiting for the user who owns a Rancher login token; Clients shows the OIDC clients; Discovery
// shows the OIDC discovery document; Tokens lists the ext tokens of the login hint's user.
package main

import (
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/bigkevmcd/cibatest/internal/rancher"
	"github.com/spf13/cobra"
)

func main() {
	cmd := newCommand(os.Getenv, func(c config) error {
		_, err := tea.NewProgram(newApp(c)).Run()
		return err
	})
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// newCommand makes the command, which reads the flags and the environment into a config and hands it
// to run.
func newCommand(getenv func(string) string, run func(config) error) *cobra.Command {
	var url, token, tokenFile, clientID, secretFile, hint, scopes string
	var insecure bool
	cmd := &cobra.Command{
		Use:          "cibatest",
		Short:        "Make CIBA requests to Rancher and approve what is waiting for you",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(*cobra.Command, []string) error {
			c, err := buildConfig(getenv, url, insecure, token, tokenFile, clientID, secretFile, hint, scopes)
			if err != nil {
				return err
			}
			return run(c)
		},
	}
	f := cmd.Flags()
	f.StringVar(&url, "url", getenv("RANCHER_URL"), "Rancher's URL (or RANCHER_URL)")
	f.BoolVarP(&insecure, "insecure", "k", false, "do not check Rancher's certificate")
	f.StringVar(&token, "token", "", "Rancher login token (prefer RANCHER_TOKEN or --token-file: flags show in process lists)")
	f.StringVar(&tokenFile, "token-file", "", "file with the Rancher login token")
	f.StringVar(&clientID, "client-id", getenv("RANCHER_CLIENT_ID"), "OIDC client ID, to prefill the Request tab (or RANCHER_CLIENT_ID)")
	f.StringVar(&secretFile, "client-secret-file", "", "file with the OIDC client secret (or RANCHER_CLIENT_SECRET)")
	f.StringVar(&hint, "login-hint", getenv("RANCHER_LOGIN_HINT"), "who approval is asked from (Rancher username or user ID), to prefill (or RANCHER_LOGIN_HINT)")
	f.StringVar(&scopes, "scopes", getenv("RANCHER_SCOPES"), "space separated scopes to prefill, instead of the example (or RANCHER_SCOPES)")
	return cmd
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

// buildConfig turns the flag values and the environment into a config.
func buildConfig(getenv func(string) string, url string, insecure bool, token, tokenFile, clientID, secretFile, hint, scopes string) (config, error) {
	env, err := rancher.NewHTTPEnv(url, insecure)
	if err != nil {
		return config{}, fmt.Errorf("--url or RANCHER_URL: %w", err)
	}
	c := config{Env: env, Insecure: insecure, PlainHTTP: isPlainHTTP(url), Token: token, Client: rancher.Client{ID: clientID, Secret: getenv("RANCHER_CLIENT_SECRET")}, LoginHint: hint, Scopes: scopes}
	if c.Token == "" {
		c.Token = getenv("RANCHER_TOKEN")
	}
	if tokenFile != "" {
		if c.Token, err = readSecret(tokenFile); err != nil {
			return config{}, err
		}
	}
	if secretFile != "" {
		if c.Client.Secret, err = readSecret(secretFile); err != nil {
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
