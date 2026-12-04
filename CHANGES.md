# Changes by Version

Release Notes.

## 0.3.0

### Features

* Migrated to the official `modelcontextprotocol/go-sdk`, adding support for MCP protocol version `2026-07-28`. Clients on earlier revisions keep working: the server answers both the per-request `_meta` model and the legacy `initialize` handshake on the same endpoint.
* Tool input schemas are now inferred from their Go request types instead of being declared separately, so a schema can no longer drift from the struct it describes.

### Changes

* **Breaking:** the HTTP transports no longer accept every browser origin by default. With `--allowed-origins` (or `SW_ALLOWED_ORIGINS`) unset, they accept only loopback origins (http or https on `localhost`, `127.0.0.0/8` or `[::1]`, any port) and answer any other `Origin`, including `null`, with `403 Forbidden` before the MCP handler runs. A configured list replaces that default. Requests without an `Origin` header, as sent by non-browser MCP clients, are unaffected. A browser client served from any other origin must now be listed; `*` restores the previous open behavior and logs a warning at startup.
* Removed the MQE documentation resources. The static documents were rarely read by clients, and `mqe://metrics/available` duplicated the `list_mqe_metrics` tool.
* `--log-command` now records the JSON-RPC message log provided by the SDK; its output format differs from previous releases. Sensitive-field redaction is preserved.
* Required tool parameters are now enforced: a call missing a required argument (for example `list_instances` without `start`) returns a validation error instead of silently falling back to a default time window.
* The HTTP transports now reject loopback requests carrying a non-loopback `Host`, as DNS rebinding protection; a reverse proxy that preserves the public `Host` needs the new `--disable-localhost-protection`.
* Fixed `--allowed-origins` being ignored by the `sse` transport, which then accepted every browser origin. `SW_ALLOWED_ORIGINS` was applied correctly.
* Bumped `golang.org/x/text` to v0.41.0 and `golang.org/x/sys` to v0.44.0 (pulling in `golang.org/x/sync` v0.22.0) to fix the vulnerabilities reported by `govulncheck`: GO-2026-6629, GO-2026-5970 and GO-2026-5024.
* Requires Go 1.26 to build.
* Packed the source and binary release tarballs with GNU tar on Linux. The 0.2.0 tarballs were packed on macOS and hold an AppleDouble `._*` file beside every file, with macOS extended-attribute headers that GNU tar warns about.

## 0.2.0

### Features

* TLS certificate verification is now enforced for OAP connections. Added `--sw-insecure` flag to opt out (development/self-signed certs only).
* Sensitive fields (`authorization`, `password`, `token`, `secret`) are redacted in `--log-command` output.
* Environment variable references (`${VAR}`) in `--sw-username`/`--sw-password` now log a warning when the variable is not set, preventing silent unauthenticated requests.
* URL scheme validation rejects non-http/https OAP URLs.
* Regex patterns supplied to `list_mqe_metrics` are validated for complexity before compilation.
* Added `--allowed-origins` flag to `sse` and `streamable` transports for CORS origin enforcement. When unset (default), any `Origin` is reflected back so all browser origins work out of the box. When set, only listed origins receive CORS headers; all others get `403 Forbidden`. Use `*` as an entry to send the wildcard header explicitly.
* Increased reliability of core CLI commands through expanded automated test coverage.
* Removed an unused CLI tool and its associated parameter to simplify the interface and avoid confusion.
* Added validation for tool configuration properties, returning clear errors when required values are missing or invalid.

## 0.1.0

### Features

* Initial release of the `swmcp` binary (SkyWalking MCP server).
* Support for three MCP transport modes: `stdio`, `sse`, and `streamable`.
* Integration with Apache SkyWalking OAP via GraphQL, including:
  * Traces, logs, metrics, topology, alarms, and events query tools.
  * MQE (Metrics Query Extension) tools using the OAP `/graphql` endpoint.
* Prompt support for trace and log analysis and utility workflows.
* Embedded documentation and dynamic metrics resources for MQE.
* Makefile targets for build, lint, license checks, and Docker image creation.

