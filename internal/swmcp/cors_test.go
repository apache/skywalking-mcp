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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

const (
	allowedOrigin = "http://allowed.example.com"
	// loopbackOrigin is where a local browser tool, such as MCP Inspector, runs.
	loopbackOrigin = "http://localhost:6274"
	foreignOrigin  = "https://evil.example.com"
)

// sentinelHandler is a simple handler that records whether it was called.
type sentinelHandler struct{ called bool }

func (s *sentinelHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.called = true
	w.WriteHeader(http.StatusOK)
}

func corsRequest(method, origin string, allowedOrigins []string) (*httptest.ResponseRecorder, *sentinelHandler) {
	sentinel := &sentinelHandler{}
	handler := corsMiddleware(allowedOrigins, sentinel)

	req := httptest.NewRequest(method, "/mcp", http.NoBody)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr, sentinel
}

// --- empty allowlist (loopback origins only) ---

func TestCORSEmptyAllowlistNoOriginHeader(t *testing.T) {
	rr, sentinel := corsRequest(http.MethodPost, "", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if !sentinel.called {
		t.Fatal("next handler not called")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO header should be absent without Origin, got %q", got)
	}
}

func TestCORSEmptyAllowlistAcceptsLoopbackOrigins(t *testing.T) {
	for _, origin := range []string{
		loopbackOrigin,
		"http://localhost",
		"https://localhost:8443",
		"http://127.0.0.1:3000",
		"http://127.0.0.2:3000",
		"http://[::1]:8080",
	} {
		t.Run(origin, func(t *testing.T) {
			rr, sentinel := corsRequest(http.MethodPost, origin, nil)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rr.Code)
			}
			if !sentinel.called {
				t.Fatal("next handler not called")
			}
			if got := rr.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Fatalf("ACAO = %q, want reflected origin", got)
			}
			if got := rr.Header().Get("Vary"); got != "Origin, Access-Control-Request-Headers" {
				t.Fatalf("Vary = %q, want Origin and Access-Control-Request-Headers", got)
			}
		})
	}
}

// An operator who never set --allowed-origins must not be serving remote web
// pages, including ones whose names only look local.
func TestCORSEmptyAllowlistRejectsOtherOrigins(t *testing.T) {
	for _, origin := range []string{
		foreignOrigin,
		"http://localhost.evil.example.com",
		"http://127.0.0.1.nip.io",
		"http://localhost@evil.example.com",
		"http://localhost:6274.evil.example.com",
		"http://0.0.0.0:8000",
		"http://192.168.1.10:3000",
		"ws://localhost:6274",
		"chrome-extension://abcdefghijklmnop",
		"file://",
		"null",
		"localhost",
	} {
		t.Run(origin, func(t *testing.T) {
			rr, sentinel := corsRequest(http.MethodPost, origin, nil)
			if rr.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rr.Code)
			}
			if sentinel.called {
				t.Fatal("next handler must not be called for a rejected origin")
			}
			if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("ACAO header should be absent for rejected origin, got %q", got)
			}
			if got := rr.Result().Header.Get("Vary"); !strings.Contains(got, "Origin") {
				t.Fatalf("Vary = %q on a rejected origin, want Origin so caches key on it", got)
			}
		})
	}
}

// --- non-empty allowlist ---

func TestCORSAllowedOriginReceivesHeaders(t *testing.T) {
	allowed := []string{allowedOrigin}
	rr, sentinel := corsRequest(http.MethodPost, allowedOrigin, allowed)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if !sentinel.called {
		t.Fatal("next handler not called")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != allowedOrigin {
		t.Fatalf("ACAO = %q, want reflected origin", got)
	}
}

func TestCORSDisallowedOriginRejects(t *testing.T) {
	allowed := []string{allowedOrigin}
	rr, sentinel := corsRequest(http.MethodPost, "http://attacker.invalid", allowed)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called for disallowed origin")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO header should be absent for rejected origin, got %q", got)
	}
}

// Setting a list replaces the loopback default rather than adding to it, so an
// operator who lists one origin has trusted that origin alone.
func TestCORSAllowlistReplacesLoopbackDefault(t *testing.T) {
	rr, sentinel := corsRequest(http.MethodPost, loopbackOrigin, []string{allowedOrigin})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for an unlisted loopback origin", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called for a rejected origin")
	}
}

func TestCORSNoOriginHeaderWithAllowlist(t *testing.T) {
	allowed := []string{allowedOrigin}
	rr, sentinel := corsRequest(http.MethodPost, "", allowed)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (non-browser requests without Origin pass through)", rr.Code)
	}
	if !sentinel.called {
		t.Fatal("next handler not called")
	}
}

// --- wildcard entry ---

func TestCORSWildcardEntryReflectsOrigin(t *testing.T) {
	allowed := []string{"*"}
	rr, sentinel := corsRequest(http.MethodPost, "http://anything.example.com", allowed)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if !sentinel.called {
		t.Fatal("next handler not called")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != "http://anything.example.com" {
		t.Fatalf("ACAO = %q, want reflected origin for wildcard entry", got)
	}
}

// A page with an opaque origin, such as a sandboxed iframe, sends Origin "null".
// A list accepts it like any other origin, by an exact "null" entry or by "*".
func TestCORSNullOriginMatchesLikeAnyOrigin(t *testing.T) {
	cases := []struct {
		allowed  []string
		accepted bool
	}{
		{allowed: []string{allowedOrigin}, accepted: false},
		{allowed: []string{"null"}, accepted: true},
		{allowed: []string{"*"}, accepted: true},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.allowed, ","), func(t *testing.T) {
			rr, sentinel := corsRequest(http.MethodPost, "null", tc.allowed)
			wantStatus, wantACAO := http.StatusForbidden, ""
			if tc.accepted {
				wantStatus, wantACAO = http.StatusOK, "null"
			}
			if rr.Code != wantStatus || sentinel.called != tc.accepted {
				t.Fatalf("status = %d, handler called = %v, want %d and %v", rr.Code, sentinel.called, wantStatus, tc.accepted)
			}
			if got := rr.Header().Get("Access-Control-Allow-Origin"); got != wantACAO {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, wantACAO)
			}
		})
	}
}

// The startup warning is what keeps "*" from reopening the server unnoticed.
// The hook sees log entries before formatting, which differs on a terminal.
func TestCORSWildcardLogsWarning(t *testing.T) {
	logger := logrus.StandardLogger()
	prevHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	prevOut, prevLevel := logger.Out, logger.GetLevel()
	logger.SetOutput(io.Discard)
	logger.SetLevel(logrus.InfoLevel)
	hook := logtest.NewLocal(logger)
	t.Cleanup(func() {
		logger.ReplaceHooks(prevHooks)
		logger.SetOutput(prevOut)
		logger.SetLevel(prevLevel)
	})

	warnings := func() int {
		n := 0
		for _, entry := range hook.AllEntries() {
			if entry.Level == logrus.WarnLevel {
				n++
			}
		}
		return n
	}

	corsMiddleware([]string{allowedOrigin}, &sentinelHandler{})
	if got := warnings(); got != 0 {
		t.Fatalf("a list without * logged %d warnings, want 0", got)
	}
	corsMiddleware([]string{allowedOrigin, "*"}, &sentinelHandler{})
	if got := warnings(); got != 1 {
		t.Fatalf("a list with * logged %d warnings, want 1", got)
	}
}

// --- preflight (OPTIONS) ---

func TestCORSPreflightAllowedOrigin(t *testing.T) {
	allowed := []string{allowedOrigin}
	rr, sentinel := corsRequest(http.MethodOptions, allowedOrigin, allowed)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called for preflight")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != allowedOrigin {
		t.Fatalf("ACAO = %q, want reflected origin on preflight", got)
	}
	if got := rr.Header().Get("Access-Control-Allow-Methods"); got == "" {
		t.Fatal("Access-Control-Allow-Methods should be set on preflight")
	}
}

func TestCORSPreflightDisallowedOriginRejects(t *testing.T) {
	allowed := []string{allowedOrigin}
	rr, sentinel := corsRequest(http.MethodOptions, "http://attacker.invalid", allowed)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called")
	}
}

func TestCORSPreflightEmptyAllowlistLoopbackOrigin(t *testing.T) {
	rr, sentinel := corsRequest(http.MethodOptions, loopbackOrigin, nil)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called for preflight")
	}
	if got := rr.Header().Get("Access-Control-Allow-Origin"); got != loopbackOrigin {
		t.Fatalf("ACAO = %q, want reflected origin on loopback preflight", got)
	}
}

func TestCORSPreflightEmptyAllowlistRejectsForeignOrigin(t *testing.T) {
	rr, sentinel := corsRequest(http.MethodOptions, foreignOrigin, nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rr.Code)
	}
	if sentinel.called {
		t.Fatal("next handler must not be called")
	}
}

// Protocol 2026-07-28 clients send Mcp-Param-* headers derived from tool
// parameters, so a preflight declaring them must be allowed as-is.
func TestCORSPreflightReflectsRequestedHeaders(t *testing.T) {
	sentinel := &sentinelHandler{}
	handler := corsMiddleware(nil, sentinel)

	req := httptest.NewRequest(http.MethodOptions, "/mcp", http.NoBody)
	req.Header.Set("Origin", loopbackOrigin)
	req.Header.Set("Access-Control-Request-Headers", "mcp-method, mcp-name, mcp-param-region")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if got := rr.Header().Get("Access-Control-Allow-Headers"); got != "mcp-method, mcp-name, mcp-param-region" {
		t.Fatalf("Allow-Headers = %q, want the requested headers reflected", got)
	}
}

func TestCORSPreflightDefaultAllowsMCPHeaders(t *testing.T) {
	rr, _ := corsRequest(http.MethodOptions, loopbackOrigin, nil)

	got := rr.Header().Get("Access-Control-Allow-Headers")
	for _, header := range []string{"Mcp-Protocol-Version", "Mcp-Method", "Mcp-Name", "Mcp-Session-Id"} {
		if !strings.Contains(got, header) {
			t.Fatalf("Allow-Headers = %q, missing %q", got, header)
		}
	}
}

// --- parseAllowedOrigins ---

func TestParseAllowedOrigins(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "empty", in: "", want: nil},
		{name: "single", in: "http://a.example.com", want: []string{"http://a.example.com"}},
		{name: "multiple", in: "http://a.example.com,https://b.example.com", want: []string{"http://a.example.com", "https://b.example.com"}},
		{name: "trims spaces", in: " http://a.example.com , https://b.example.com ", want: []string{"http://a.example.com", "https://b.example.com"}},
		{name: "wildcard", in: "*", want: []string{"*"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseAllowedOrigins(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("len = %d, want %d: %v", len(got), len(tc.want), got)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}
