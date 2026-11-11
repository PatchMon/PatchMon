# MCP and delegated access

PatchMon can expose reported inventory to MCP clients through an optional `/mcp`
endpoint in the existing server. The initial implementation is read-only. It does
not initiate scans, install packages, reboot hosts or change agent configuration.

This is an opt-in implementation for maintainer review on `feature/mcp-oauth`.
It is disabled by default and is not a published release.

## Architecture and review guide

Both the MCP endpoint and OAuth authorization server run inside the existing
PatchMon Go server. No separate MCP service or AI model runs in PatchMon. An
external client connects to `/mcp`, opens the PatchMon consent flow in a browser,
and receives a scoped token after authorization-code exchange with PKCE.
PatchMon checks the token, granted scopes and current user permissions before
reading inventory from the resolved tenant database.

```text
AI client -> PatchMon /mcp -> scope + current role checks -> tenant inventory
    |              ^
    |              | scoped bearer token
    +-> browser -> PatchMon login and /oauth/authorize
    +-----------> /oauth/token (authorization code + PKCE verifier)
```

Suggested review order:

1. `internal/mcpserver/config.go`, `policy.go` and `server.go`: client registration,
   tenant/resource binding, discovery, OAuth endpoints and request authorization.
2. `consent.go`, `connections.go` and `storage.go`: browser session binding,
   consent, revocation, persistence and transactional code exchange.
3. `tools.go`: four read-only tools, permission checks and returned fields.
4. Migration `000068_v2-2-0_mcp_oauth`, router/config integration, and the Profile
   connection card. Go paths above are relative to `server-source-code/`.
5. Tests in `internal/mcpserver/*_test.go` and the verification sections below.

Migration 68 creates the OAuth storage even when the endpoint is disabled.
Single-instance startup uses the existing migration runner; multi-context tenant
rollout follows the existing tenant migration process. Disabling `MCP_ENABLED`
and restarting removes the routes without deleting grants. Re-enabling with the
same secret can restore access for unexpired, unrevoked tokens. Revoke grants or
rotate `MCP_SECRET` when existing credentials must remain unusable. Rolling back
the OAuth migration deletes its grants, codes and consent state; back up first.
The migration follows upstream migrations through 67. Earlier development builds
used 63; recreate disposable demo databases from those builds before testing this
branch. Do not relabel an existing database migration version to skip migrations.

## Enable the endpoint

Set these server environment variables and restart the server:

```dotenv
MCP_ENABLED=true
MCP_ISSUER_URL=https://patchmon.example.com
MCP_SECRET=<independent random secret of at least 32 bytes>
MCP_CLIENTS=[{"client_id":"codex","client_name":"Codex","redirect_uris":["http://127.0.0.1:5555/callback"]}]
```

Generate the secret with `openssl rand -hex 32`. Keep it outside version control
and separate from `JWT_SECRET`. Rotating it invalidates outstanding MCP tokens.
The issuer is an HTTPS origin without a trailing slash. HTTP loopback origins
are accepted for local development. Configure `CORS_ORIGIN` for the same external
address and preserve the existing trusted-proxy configuration.

MCP is disabled by default. Invalid MCP configuration leaves the endpoints
disabled and produces a server error log without printing credentials.

Clients are explicitly registered by the operator. Only public clients using
Authorization Code with S256 PKCE are supported. Callback URLs are matched
exactly, except that HTTP loopback IP callbacks (`127.0.0.1` and `[::1]`) may
use an available port, following [RFC 8252 section 7.3](https://www.rfc-editor.org/rfc/rfc8252.html#section-7.3). The scheme, IP address
and callback path remain fixed; HTTPS and `localhost` callbacks match exactly. Dynamic registration, client metadata document registration,
confidential clients and refresh tokens are not implemented in this first slice.

In multi-context deployments, the verified registry entry determines the HTTPS
issuer and MCP resource for that tenant. Grants, consent intents and token state
live in the resolved tenant database. `MCP_CLIENTS` and `MCP_SECRET` currently
apply at the process level. Apply migration 68 to tenant databases using the
existing tenant migration process before enabling MCP there.

## Connect with Codex

With the sample registered client above, configure:

```toml
[mcp_servers.patchmon]
url = "https://patchmon.example.com/mcp"
scopes = ["hosts:read", "packages:read"]

[mcp_servers.patchmon.oauth]
client_id = "codex"
callback_url = "http://127.0.0.1:5555/callback"
callback_port = 5555
```

Run `codex mcp login patchmon`. Sign in to PatchMon using the existing login page,
then return to the connection page and choose Continue. Review the application,
account, requested permissions and callback address before choosing Allow access.
Existing SSO and account setup requirements continue to apply.

Access tokens last one hour. Connect again after expiry. In PatchMon, open
**My Profile → Connected accounts → Connected applications → Manage application access**
to view active connections and revoke access. The card is shown only when MCP
routes are available. The management page is also available directly at
`https://patchmon.example.com/oauth/connections` while signed in. Revocation applies immediately to subsequent
requests. Browser logout and application revocation are separate operations.

## Connect with Claude Code CLI

Verified with Claude Code 2.1.318. Register this public client alongside the
other entries in `MCP_CLIENTS`:

```json
{"client_id":"claude-code","client_name":"Claude Code","redirect_uris":["http://localhost:5556/callback"]}
```

Configure and authenticate it:

```sh
claude mcp add-json patchmon '{"type":"http","url":"https://patchmon.example.com/mcp","oauth":{"clientId":"claude-code","callbackPort":5556,"scopes":"hosts:read packages:read"}}'
claude mcp login patchmon
claude mcp get patchmon
```

Use `--no-browser` on the login command for a headless terminal. The registered
`localhost` callback port must match `callbackPort`. A client secret is not used.
Explicit scopes avoid relying on client-specific scope discovery defaults.
See [Claude Code MCP authentication](https://code.claude.com/docs/en/mcp#authenticate-with-remote-mcp-servers).

Claude Code connects directly to the server; this test needs no public endpoint.
Its PatchMon OAuth login is separate from the Anthropic account sign-in needed
for an AI conversation.

## Connect with Goose and local Ollama

Goose CLI 1.57.0 supports pre-registered public clients. Register a client:

```json
{"client_id":"goose","client_name":"Goose","redirect_uris":["http://127.0.0.1:3334/oauth_callback"]}
```

Add the following extension to Goose's `config.yaml`:

```yaml
extensions:
  patchmon:
    name: patchmon
    type: streamable_http
    enabled: true
    uri: https://patchmon.example.com/mcp
    client_id: goose
    scopes: [hosts:read, packages:read]
    timeout: 300
```

Goose selects an available loopback callback port; PatchMon allows that port to
vary while matching the registered IP and path. No client secret is required.
Sign in and approve access when Goose opens the authorization page. OAuth login
and discovery were verified against the local demo. Choose a local Ollama model
with tool support and verify actual tool execution: text that merely resembles a
tool call is not a successful MCP request.

For an isolated test, set `GOOSE_PATH_ROOT` to an absolute directory; Goose stores
its config in `<directory>/config/config.yaml`. A recipe listing only the PatchMon
extension avoids loading the default development extensions. Local inference uses
`GOOSE_PROVIDER=ollama` and `OLLAMA_HOST=http://127.0.0.1:11434`.

## Connect with OpenCode

OpenCode 1.19.5 was verified with local Ollama and Qwen3 4B Instruct. Register a
public client with callback `http://127.0.0.1:19876/mcp/oauth/callback`, then add:

```json
{
  "mcp": {
    "patchmon": {
      "type": "remote",
      "url": "https://patchmon.example.com/mcp",
      "enabled": true,
      "oauth": {
        "clientId": "opencode",
        "scope": "hosts:read packages:read",
        "callbackPort": 19876
      }
    }
  }
}
```

Use the same client ID in `MCP_CLIENTS`. Run `opencode mcp auth patchmon` to sign
in and `opencode mcp list` to check the connection. This is the V1 configuration
format used by the tested binary; V2 configuration differs.

The local acceptance test completed OAuth, called `list_hosts` and
`list_host_updates` with the discovered UUID, and accurately reported versions
and security flags without a tool shim. This verifies one model/client scenario,
not every model supported by OpenCode.

Follow-up tests exercised all four tools through OpenCode and a separate actual
missing-host call. Direct requests using its OAuth token verified pagination and
invalid input rejection. Revocation returned 401 and OpenCode reported that
authentication was needed; explicit logout/auth recovered access while the old
token remained invalid. The auth command prompted about a revoked-but-unexpired
cached credential, so this does not claim automatic reauthorization. In a combined
prompt, the local model skipped a requested missing-host call and inferred the
error instead; the focused follow-up verified actual execution. Its urgency
language also exceeded the available security-flag data.

## Tools and permissions

| Tool | OAuth scopes | Current role permissions |
| --- | --- | --- |
| `list_hosts` | `hosts:read` | `can_view_hosts` |
| `get_host` | `hosts:read` | `can_view_hosts` |
| `list_host_packages` | `hosts:read`, `packages:read` | `can_view_hosts`, `can_view_packages` |
| `list_host_updates` | `hosts:read`, `packages:read` | `can_view_hosts`, `can_view_packages` |

Host details deliberately exclude agent credentials, API identifiers, notes and
other unrelated fields. Collection tools default to 50 results and accept at
most 100 per page, with an offset. Inventory and security-update flags reflect
agent reports, not a fresh scan. Reporting state uses PatchMon's existing overdue
and stale thresholds.

Tool availability is advertised consistently. Every execution checks scopes and
current database permissions. Disabled accounts, missing roles and outstanding
mandatory account setup requirements are refused. Tool calls and consent events
produce structured server logs with user, client and resource identifiers, never
access tokens or authorization codes.

## Protocol and storage

- Official Go MCP SDK with stateless Streamable HTTP and JSON responses.
- Ory Fosite for authorization-code, S256 PKCE, token validation and revocation.
- Protected resource metadata at `/.well-known/oauth-protected-resource/mcp`
  and `/.well-known/oauth-protected-resource`.
- Authorization metadata at `/.well-known/oauth-authorization-server`.
- `/oauth/authorize`, `/oauth/token` and `/oauth/revoke` implement the delegated
  authorization flow. Resource indicators must name the exact tenant `/mcp` URL.
- Issuer identification is included on authorization callbacks.
- OAuth credentials cannot authenticate browser or agent routes. MCP accepts
  bearer credentials only, never browser cookies.
- Consent and connection pages use `Referrer-Policy: strict-origin`: native
  browser form POSTs preserve Origin for CSRF checks without sharing URL paths
  or OAuth query parameters. `no-referrer` would produce `Origin: null`.
  Consent's `form-action` also allows the validated callback origin because
  Chromium checks the POST redirect chain. Unregistered callbacks remain rejected.
- Consent intents expire after ten minutes and are one-use, bound to the user
  and browser session. Consent POSTs require the issuer's Origin.
- Authorization codes expire after five minutes. Token exchange is transactional;
  concurrent exchanges cannot both succeed, and code replay revokes the grant.
- Opaque token signatures and request state are stored, not plaintext bearer
  tokens. Expired grants and consent intents are removed during new consent flows.

## Development verification

Run `make check` from `server-source-code` with `PATCHMON_TEST_DATABASE_URL` set
to a disposable PostgreSQL instance and `TZ=UTC`. The MCP tests exercise real
storage and migrations; without a database URL they skip locally and fail in CI.
Run `go test -race ./internal/mcpserver` with the same environment for concurrent
exchange coverage.

Tests cover consent binding and refusal, PKCE, authorization-code replay and
concurrent redemption, OAuth scope and current role checks, disabled accounts,
expiry, revocation, resource binding and tenant database isolation. Populated
inventory tests cover update filtering, pagination, host isolation and permission
changes after token issuance. Loopback callback tests cover changing local ports
without changing the registered address or path. The official Go MCP client exercises
initialization, tool discovery and a tool call.

Live local checks additionally exercise the assembled PatchMon server with
PostgreSQL and Redis, normal admin setup, host registration, OAuth consent,
all four tools and the connection revocation page. Codex CLI OAuth login and
Codex authenticated tool discovery have been verified. Claude Code 2.1.318 also
completed its own OAuth login and reported Connected. Separate HTTP calls using
the token acquired by Claude verified all four tools with populated package
inventory (three packages, two updates, one security update). Revoking that grant
returned HTTP 401 and Claude then reported Needs authentication. These HTTP calls
were protocol checks, not model-driven Claude tool calls. A model-driven Codex conversation subsequently called all four tools and correctly
reported the three installed packages, two available updates, their versions, and
the security-update flag. Its event trace showed no shell commands or file changes.
Conversational Claude tool calls still need acceptance testing and eligible
Anthropic account access. Claude Desktop remains untested. Goose CLI 1.57.0 also completed OAuth and discovered the tools using local Ollama
0.14.3. Qwen 2.5 Coder 14B with Goose's local tool shim using the same model
completed a conversation with exactly two successful calls: `list_hosts` and
`list_host_updates`, using the discovered host UUID. The answer correctly reported
both available versions and security flags, with no tool errors. Native tool
calling was unreliable in the tested configuration; a smaller shim model also
invented extra calls after answering. The successful setup explicitly uses the
larger model for both generation and interpretation. This is a single acceptance
case, not a broad evaluation of local-model reliability.

MCP Inspector 2.14.0 (Node 24.22.1) independently completed OAuth and discovered
all four tools. Its CLI strict schema check and all four tool calls passed with
populated fixtures; its browser UI also connected and executed `list_hosts`.
Inspector is a protocol testing client, so these checks require no AI account.
For an operator-registered Inspector client, configure `oauth.clientId`, scopes
`hosts:read packages:read`, and `requestRefreshToken: false`. Register its actual
loopback callback path (CLI default `/oauth/callback`) in `MCP_CLIENTS`.

## Remaining product decisions

Before proposing a release, review the OAuth library and its dependency footprint,
client registration administration, refresh-token support, tenant-specific client
configuration, and integration of consent/connection pages into the main UI.
Passkeys and agent privilege separation are independent work. Future write tools
must retain PatchMon's patching approvals and host-side policy enforcement.

Full browser consent was verified through Inspector: test-account
sign-in, Allow access, callback, token exchange and Connected status. This exposed
and fixed the native form Origin and cross-origin redirect CSP regressions that
scripted OAuth helpers had missed.

The Profile connection card and its link to the management page were verified in
the browser, including the empty-connections state. Automated server regressions
cover grant ownership isolation, immediate revocation, and exclusion of raw
authorization codes, PKCE verifiers, and access tokens from stored request JSON.

### Manual browser regression checklist

Run against a disposable local instance with a registered Inspector client:

1. Start OAuth from Inspector, sign in, and confirm the consent page shows the
   intended application, account, permissions, and callback.
2. Allow access and verify the browser reaches Inspector and reports Connected;
   execute `list_hosts` against synthetic inventory.
3. Open My Profile → Connected accounts and follow Manage application access.
   Verify the application appears; revoke it and verify a subsequent MCP request
   returns HTTP 401.
4. Reconnect, cancel consent, and verify no new grant is created. Reconnect again
   and allow access to verify the client recovers.

This is a manual checklist, not an automated browser suite. The latest browser
pass verified expired-credential reconnection, Cancel returning `access_denied`
without an active grant, approval, revocation through the native browser form,
and a subsequent tool call requiring authorization again. Reapproval restored a
successful `list_hosts` result. Earlier HTTP and automated checks verify the exact
401 response; Inspector automatically starts reauthorization in the browser.

Final review also corrected two management details: the grant expiry is set to
its access token's actual expiry after exchange, and browser/API revocation logs
are emitted only when a grant changes from active to revoked. Regression tests
cover both interfaces, repeated revocation, nonexistent grants, and ownership.
The MCP race suite and full server `make check` passed after these changes. The
migration passed an isolated SQL up/down/up round trip (rolled back); normal test
fixtures also exercise migration up against the full application schema.

### Review preparation validation

The local branch passed a fresh full server test run against disposable databases
on PostgreSQL 17, MCP race tests, Go formatting/vet/golangci-lint, the frontend
production build, and Biome checks on the two changed frontend files. These
checks do not replace human review of authorization and storage. The frontend
build reports its existing large-chunk advisory. Client/browser acceptance
results above describe the earlier live checks; they were not all repeated for
this documentation preparation.
