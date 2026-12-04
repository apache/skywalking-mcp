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
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/sirupsen/logrus"
)

// defaultAllowedHeaders covers the fixed headers the MCP transports read:
// Mcp-Protocol-Version, Mcp-Method, and Mcp-Name are required by protocol
// 2026-07-28; Mcp-Session-Id and Last-Event-ID are sent by clients on
// earlier protocol revisions.
const defaultAllowedHeaders = "Content-Type, Authorization, Accept, " +
	"Mcp-Protocol-Version, Mcp-Method, Mcp-Name, Mcp-Session-Id, Last-Event-ID"

// corsMiddleware is the origin policy both HTTP transports share. A request
// whose Origin the policy does not accept is rejected with 403 before it
// reaches the MCP handler; an accepted one gets CORS response headers.
//
// A request without Origin passes. Every message an MCP client sends is a POST
// and browsers attach Origin to every POST by default, so a web page cannot
// send one without it. A browser GET may omit Origin, but a GET only opens the
// stream the server answers on; a request on it still needs a POST.
func corsMiddleware(allowedOrigins []string, next http.Handler) http.Handler {
	logOriginPolicy(allowedOrigins)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every answer here depends on Origin, a 403 or one to a request without
		// it included, so a shared cache must not serve it to another origin.
		w.Header().Set("Vary", "Origin, Access-Control-Request-Headers")
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !isOriginAllowed(origin, allowedOrigins) {
				http.Error(w, "forbidden: origin not allowed, see --allowed-origins", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			// Protocol 2026-07-28 mirrors tool parameters annotated with
			// x-mcp-header into dynamic Mcp-Param-* request headers, so the
			// allowed set cannot be enumerated statically; reflect whatever
			// the preflight declares. Origin validation above remains the
			// security gate.
			if requested := r.Header.Get("Access-Control-Request-Headers"); requested != "" {
				w.Header().Set("Access-Control-Allow-Headers", requested)
			} else {
				w.Header().Set("Access-Control-Allow-Headers", defaultAllowedHeaders)
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isOriginAllowed reports whether a browser at origin may use the server.
// Without an allowlist only loopback origins are accepted, so a server nobody
// configured serves local browser tools but no remote web page. A configured
// list replaces that default; its "*" entry accepts every origin.
func isOriginAllowed(origin string, allowed []string) bool {
	if len(allowed) == 0 {
		return isLoopbackOrigin(origin)
	}
	for _, a := range allowed {
		if a == "*" || a == origin {
			return true
		}
	}
	return false
}

// isLoopbackOrigin reports whether origin is an http(s) origin on localhost or
// a loopback IP, on any port. DNS rebinding cannot forge one: it changes the
// address a name resolves to, not the Origin the page carries.
func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func logOriginPolicy(allowed []string) {
	switch {
	case len(allowed) == 0:
		logrus.Info("--allowed-origins is not set: browser requests are accepted from loopback origins only")
	case slices.Contains(allowed, "*"):
		logrus.Warn(`--allowed-origins includes "*": any web page opened in a browser that can reach this server ` +
			"can query SkyWalking through it")
	}
}

// parseAllowedOrigins splits a comma-separated list of origins.
func parseAllowedOrigins(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
