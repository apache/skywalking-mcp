// Licensed to Apache Software Foundation (ASF) under one or more contributor
// license agreements. See the NOTICE file distributed with
// this work for additional information regarding copyright
// ownership. Apache Software Foundation (ASF) licenses this file to you under
// the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package swmcp

import (
	"bufio"
	"context"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/apache/skywalking-mcp/internal/config"
)

// proxiedHost stands in for the public Host a same-host reverse proxy
// forwards unchanged to a loopback backend.
const proxiedHost = "mcp.example.com"

// transportServer is a transport served over loopback, which is what arms the
// SDK's DNS rebinding protection, paired with the endpoint it answers on.
type transportServer struct {
	*httptest.Server
	endpoint string
}

// url addresses the endpoint the transport serves rather than the listener
// root, so requests take the route production routes them through.
func (s *transportServer) url() string {
	return s.URL + s.endpoint
}

func serveLoopback(t *testing.T, handler http.Handler, endpoint string) *transportServer {
	t.Helper()

	testServer := httptest.NewServer(handler)
	t.Cleanup(testServer.Close)
	return &transportServer{Server: testServer, endpoint: endpoint}
}

// postStatus posts a tools/list call with the given Host and Origin headers,
// omitting Origin when empty, and reports the response status.
func postStatus(t *testing.T, testServer *transportServer, host, origin string) int {
	t.Helper()

	return postStatusTo(t, testServer, testServer.url(), host, origin)
}

func postStatusTo(t *testing.T, testServer *transportServer, url, host, origin string) int {
	t.Helper()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	res, err := testServer.Client().Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}

type transportUnderTest struct {
	cmd  *cobra.Command
	http func() config.HTTPTransportConfig
}

// registeredTransports builds every subcommand the way main.go does, so the
// tests see the state production runs in: the transports share flag names, and
// a shared registry would let the subcommand registered last own them all.
func registeredTransports(t *testing.T) map[string]transportUnderTest {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)

	sseCmd, sseConfig := newSSECommand()
	streamableCmd, streamableConfig := newStreamableCommand()

	return map[string]transportUnderTest{
		"sse": {
			cmd:  sseCmd,
			http: func() config.HTTPTransportConfig { return sseConfig().HTTPTransportConfig },
		},
		"streamable": {
			cmd:  streamableCmd,
			http: func() config.HTTPTransportConfig { return streamableConfig().HTTPTransportConfig },
		},
	}
}

// The protection must stay on unless an operator opts out, so every transport
// has to register the flag, default it to false, and carry its own value into
// the config its handler is built from.
func TestLocalhostProtectionFlagDefaultsToEnabled(t *testing.T) {
	for name, transport := range registeredTransports(t) {
		t.Run(name, func(t *testing.T) {
			flag := transport.cmd.Flags().Lookup("disable-localhost-protection")
			if flag == nil {
				t.Fatal("disable-localhost-protection flag not registered")
			}
			if flag.DefValue != "false" {
				t.Fatalf("flag default = %q, want %q", flag.DefValue, "false")
			}
			if transport.http().DisableLocalhostProtection {
				t.Fatal("config reports the protection disabled before the flag is set")
			}

			if err := transport.cmd.Flags().Set("disable-localhost-protection", "true"); err != nil {
				t.Fatalf("set flag: %v", err)
			}
			if !transport.http().DisableLocalhostProtection {
				t.Fatal("setting the flag did not reach the transport's config")
			}
		})
	}
}

// Every transport must read its own --allowed-origins; a dropped value silently
// falls back to the loopback default instead of the origins the operator listed.
func TestAllowedOriginsReachesEachTransport(t *testing.T) {
	for name, transport := range registeredTransports(t) {
		t.Run(name, func(t *testing.T) {
			if err := transport.cmd.Flags().Set("allowed-origins", allowedOrigin); err != nil {
				t.Fatalf("set flag: %v", err)
			}

			got := transport.http().AllowedOrigins
			if len(got) != 1 || got[0] != allowedOrigin {
				t.Fatalf("allowed origins = %v, want [%s]", got, allowedOrigin)
			}
		})
	}
}

// The shared flags are also configurable through SW_* environment variables,
// which only works while each per-command viper applies the env conventions;
// dropping ConfigureEnv from bindHTTPTransportFlags would silently break it.
func TestEnvVarsReachEachTransport(t *testing.T) {
	t.Setenv("SW_ALLOWED_ORIGINS", allowedOrigin)
	t.Setenv("SW_DISABLE_LOCALHOST_PROTECTION", "true")

	for name, transport := range registeredTransports(t) {
		t.Run(name, func(t *testing.T) {
			got := transport.http()
			if len(got.AllowedOrigins) != 1 || got.AllowedOrigins[0] != allowedOrigin {
				t.Fatalf("allowed origins = %v, want [%s]", got.AllowedOrigins, allowedOrigin)
			}
			if !got.DisableLocalhostProtection {
				t.Fatal("SW_DISABLE_LOCALHOST_PROTECTION did not reach the transport's config")
			}
		})
	}
}

// Setting a flag on one transport must not leak into another.
func TestTransportFlagsAreIndependent(t *testing.T) {
	transports := registeredTransports(t)

	if err := transports["streamable"].cmd.Flags().Set("disable-localhost-protection", "true"); err != nil {
		t.Fatalf("set flag: %v", err)
	}

	if !transports["streamable"].http().DisableLocalhostProtection {
		t.Fatal("streamable did not pick up its own flag")
	}
	if transports["sse"].http().DisableLocalhostProtection {
		t.Fatal("streamable's flag leaked into sse")
	}
}

// A flag on one transport overrides SW_ALLOWED_ORIGINS for that transport only;
// the other keeps reading the environment.
func TestAllowedOriginsFlagOverridesEnvPerTransport(t *testing.T) {
	const envOrigin = "https://env.example.com"
	t.Setenv("SW_ALLOWED_ORIGINS", envOrigin)

	for _, flagged := range []string{"sse", "streamable"} {
		t.Run(flagged, func(t *testing.T) {
			transports := registeredTransports(t)
			if err := transports[flagged].cmd.Flags().Set("allowed-origins", allowedOrigin); err != nil {
				t.Fatalf("set flag: %v", err)
			}

			for name, transport := range transports {
				want := envOrigin
				if name == flagged {
					want = allowedOrigin
				}
				if got := transport.http().AllowedOrigins; len(got) != 1 || got[0] != want {
					t.Fatalf("%s allowed origins = %v, want [%s]", name, got, want)
				}
			}
		})
	}
}

// Both transports must apply the origin policy in front of the MCP handler:
// a rejected origin gets the policy's 403, and an accepted one reaches the
// handler with the CORS header a browser needs to read the answer.
func TestOriginPolicyOnEachTransport(t *testing.T) {
	transports := map[string]struct {
		serve func(*testing.T, config.HTTPTransportConfig) *transportServer
		// accepted is the handler's answer to a sessionless tools/list POST.
		accepted int
	}{
		"sse":        {serve: serveSSE, accepted: http.StatusBadRequest},
		"streamable": {serve: serveStreamable, accepted: http.StatusOK},
	}
	cases := []struct {
		name      string
		allowed   []string
		origin    string
		forbidden bool
	}{
		{name: "unset list, no origin", origin: ""},
		{name: "unset list, loopback origin", origin: loopbackOrigin},
		{name: "unset list, foreign origin", origin: foreignOrigin, forbidden: true},
		{name: "unset list, null origin", origin: "null", forbidden: true},
		{name: "listed origin", allowed: []string{allowedOrigin}, origin: allowedOrigin},
		{name: "unlisted loopback origin", allowed: []string{allowedOrigin}, origin: loopbackOrigin, forbidden: true},
		{name: "listed host on another port", allowed: []string{allowedOrigin}, origin: allowedOrigin + ":8443", forbidden: true},
		{name: "wildcard, foreign origin", allowed: []string{"*"}, origin: foreignOrigin},
	}

	for name, transport := range transports {
		t.Run(name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					testServer := transport.serve(t, config.HTTPTransportConfig{AllowedOrigins: tc.allowed})
					res := originRequest(t, http.MethodPost, testServer.url(), tc.origin, nil)
					if tc.forbidden {
						assertOriginRejected(t, res)
						return
					}
					if res.status != transport.accepted {
						t.Fatalf("status = %d, body = %q, want %d", res.status, res.body, transport.accepted)
					}
					if res.allowOrigin != tc.origin {
						t.Fatalf("Access-Control-Allow-Origin = %q, want %q", res.allowOrigin, tc.origin)
					}
				})
			}
		})
	}
}

// The loopback-only policy applies only while --allowed-origins is unset, so
// every transport has to leave it empty by default; a default of "*" would
// reopen every server nobody configured.
func TestAllowedOriginsDefaultsToUnset(t *testing.T) {
	t.Setenv("SW_ALLOWED_ORIGINS", "")

	for name, transport := range registeredTransports(t) {
		t.Run(name, func(t *testing.T) {
			flag := transport.cmd.Flags().Lookup("allowed-origins")
			if flag == nil {
				t.Fatal("allowed-origins flag not registered")
			}
			if flag.DefValue != "" {
				t.Fatalf("flag default = %q, want empty", flag.DefValue)
			}
			if got := transport.http().AllowedOrigins; len(got) != 0 {
				t.Fatalf("allowed origins = %v before the flag is set, want none", got)
			}
		})
	}
}

// Every route and method a transport serves has to pass the origin policy
// first. The targets come from the served fixture, so SW_BASE_PATH or
// SW_ENDPOINT_PATH in the environment moves them with the routes.
func TestEveryRouteEnforcesOriginPolicy(t *testing.T) {
	transports := map[string]struct {
		serve   func(*testing.T, config.HTTPTransportConfig) *transportServer
		targets func(*transportServer) []string
	}{
		"sse": {serve: serveSSE, targets: func(s *transportServer) []string {
			// The stream advertises its message endpoint as this URL plus a
			// session id; the handler also answers every other path under the
			// base path.
			base := strings.TrimSuffix(s.endpoint, "/sse")
			return []string{s.url(), s.url() + "?sessionid=unknown", s.URL + base + "/message"}
		}},
		"streamable": {serve: serveStreamable, targets: func(s *transportServer) []string {
			if s.endpoint == "/" {
				return []string{s.url()}
			}
			return []string{s.url(), s.url() + "/"}
		}},
	}
	methods := []string{http.MethodGet, http.MethodPost, http.MethodDelete, http.MethodOptions}

	for name, transport := range transports {
		t.Run(name, func(t *testing.T) {
			testServer := transport.serve(t, config.HTTPTransportConfig{})
			for _, target := range transport.targets(testServer) {
				for _, method := range methods {
					t.Run(method+" "+strings.TrimPrefix(target, testServer.URL), func(t *testing.T) {
						var preflight http.Header
						if method == http.MethodOptions {
							preflight = http.Header{
								"Access-Control-Request-Method":  {http.MethodPost},
								"Access-Control-Request-Headers": {"content-type"},
							}
						}
						assertOriginRejected(t, originRequest(t, method, target, foreignOrigin, preflight))
					})
				}
			}
		})
	}
}

type originResponse struct {
	status      int
	allowOrigin string
	header      http.Header
	body        string
}

// originRequest sends method to target the way a browser would, with origin
// unless empty: a POST carries a tools/list call, other methods no body. It
// reports the first response. Redirects are not followed, so a route that only
// redirects to a guarded one cannot pass for it; the timeout fails a route that
// skipped the policy and opened an event stream instead of hanging.
func originRequest(t *testing.T, method, target, origin string, extra http.Header) originResponse {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var body io.Reader = http.NoBody
	if method == http.MethodPost {
		body = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, values := range extra {
		req.Header[name] = values
	}

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("status %d, reading body: %v (an open event stream means the request got past the policy)", res.StatusCode, err)
	}
	return originResponse{
		status:      res.StatusCode,
		allowOrigin: res.Header.Get("Access-Control-Allow-Origin"),
		header:      res.Header,
		body:        string(raw),
	}
}

// assertOriginRejected checks for this middleware's 403 in particular; the
// SDK's Host check answers 403 too.
func assertOriginRejected(t *testing.T, res originResponse) {
	t.Helper()

	if res.status != http.StatusForbidden || !strings.Contains(res.body, "origin not allowed") {
		t.Fatalf("status = %d, body = %q, want the origin policy's 403", res.status, res.body)
	}
	if res.allowOrigin != "" {
		t.Fatalf("Access-Control-Allow-Origin = %q on a rejected origin, want none", res.allowOrigin)
	}
}

// A local browser tool has to get through what a browser sends before its JSON
// POST: the CORS preflight, which must name POST and echo the headers asked for.
func TestLoopbackPreflightOnEachTransport(t *testing.T) {
	serve := map[string]func(*testing.T, config.HTTPTransportConfig) *transportServer{
		"sse":        serveSSE,
		"streamable": serveStreamable,
	}
	const requested = "content-type, mcp-protocol-version"

	for name, serveTransport := range serve {
		t.Run(name, func(t *testing.T) {
			testServer := serveTransport(t, config.HTTPTransportConfig{})
			res := originRequest(t, http.MethodOptions, testServer.url(), loopbackOrigin, http.Header{
				"Access-Control-Request-Method":  {http.MethodPost},
				"Access-Control-Request-Headers": {requested},
			})
			if res.status != http.StatusNoContent || res.allowOrigin != loopbackOrigin {
				t.Fatalf("status = %d, Access-Control-Allow-Origin = %q, want 204 and %q", res.status, res.allowOrigin, loopbackOrigin)
			}
			if got := res.header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, http.MethodPost) {
				t.Fatalf("Access-Control-Allow-Methods = %q, want POST", got)
			}
			if got := res.header.Get("Access-Control-Allow-Headers"); got != requested {
				t.Fatalf("Access-Control-Allow-Headers = %q, want %q", got, requested)
			}
		})
	}
}

// On sse a browser tool first opens the event stream the server answers on;
// it has to open for a loopback origin, readable, and announce the endpoint.
func TestSSEStreamOpensForLoopbackOrigin(t *testing.T) {
	testServer := serveSSE(t, config.HTTPTransportConfig{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, testServer.url(), http.NoBody)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Origin", loopbackOrigin)
	req.Header.Set("Accept", "text/event-stream")

	res, err := testServer.Client().Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != loopbackOrigin {
		t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, loopbackOrigin)
	}
	if mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); mediaType != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream, which EventSource requires", res.Header.Get("Content-Type"))
	}
	line, err := bufio.NewReader(res.Body).ReadString('\n')
	if err != nil || line != "event: endpoint\n" {
		t.Fatalf("first stream line = %q (err %v), want the endpoint event", line, err)
	}
}
