# MCP and delegated access

PatchMon can expose reported inventory to MCP clients through an optional `/mcp`
endpoint in the existing server. Inventory tools remain read-only. This third-phase
branch also adds selected-update submission with separate, explicit write consent.
It does not expose reboot, scan, patch-all or agent-configuration tools.

The initial implementation is under review in PR #17 (`feature/mcp-oauth`).
PR #18 (`feature/mcp-management`) adds connection management and renewal.
This branch, `feature/mcp-patching`, builds on that branch for controlled update jobs.
It is disabled by default and is not a published release.

## Architecture and review guide

Both the MCP endpoint and OAuth authorization server run inside the existing
PatchMon Go server. No separate MCP service or AI model runs in PatchMon. An
external client connects to `/mcp`, opens the PatchMon consent flow in a browser,
and receives a scoped token after authorization-code exchange with PKCE.
PatchMon checks the token, granted scopes and current user permissions before
reading inventory or submitting selected updates in the resolved tenant.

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
3. `tools.go` and `fleet.go`: seven read-only tools, permission checks and returned fields.
4. Migrations `000068_v2-2-0_mcp_oauth` and `000069_v2-2-0_mcp_management`,
   `management.go`, router/config integration, and the Profile
   connection card. Go paths above are relative to `server-source-code/`.
5. `internal/mcpserver/patching.go`, `internal/handler/selected_patching.go`, the shared
   trigger in `internal/handler/patching.go`, and migration 70: preview binding,
   single-use submission claims, current permission checks and existing job dispatch.
6. Tests in `internal/mcpserver/*_test.go` and the verification sections below.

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


## Third phase: selected update operations

The three additional tools are `preview_selected_updates`,
`submit_selected_updates` and `get_patch_run`. The assembled server exposes ten
MCP tools. Existing inventory-only grants cannot submit updates; clients must
request additional scopes through fresh browser consent (refresh cannot expand scopes).

| Scope | Current PatchMon permission | Use |
| --- | --- | --- |
| `patching:read` | `can_view_hosts` | Preview and job status |
| `patching:write` | `can_view_hosts`, `can_view_packages`, `can_manage_patching` | Submit selected updates |

Preview additionally requires `hosts:read` and `packages:read`. Submission requires
all four scopes above, including the two inventory scopes. Job status requires
`hosts:read` and `patching:read`. Consent explicitly labels installation as changing
hosts. Existing example client configurations remain read-only unless changed.

### Workflow and execution boundaries

1. Use reported inventory to select a host UUID and 1–100 unique package names.
2. Call `preview_selected_updates` with `host_id` and `package_names`. This records
   a ten-minute preview but creates no patch run and contacts no agent. It returns
   the host, last report, package manager, agent version, recorded versions, known
   reboot flag, resolved Windows identities and effective scheduling policy.
3. Present that concrete preview for user authorization in the client. Call
   `submit_selected_updates` with the returned `preview_id` only after authorization.
   The server enforces OAuth consent and role permissions; it does **not** attest
   that the client displayed a per-operation confirmation. There is no separate
   browser approval ceremony for each run.
4. Poll `get_patch_run` with the returned `run_id`. `submitted` means dispatch
   succeeded; it does not mean installation finished. Status is read from normal
   PatchMon patch runs and includes bounded per-item outcomes, without shell output.

Submission reuses the UI's selected-package path, including platform/agent and
licence gates, policy scheduling, per-host active-run exclusion and the existing
queue/worker. There is no schedule override, arbitrary command, patch-all or
reboot input. Pacman selected updates remain unsupported. Windows WUA revisions
and WinGet IDs are resolved through the existing validator. macOS remains subject
to the existing licence and agent behavior; no live macOS acceptance is claimed.

Recorded versions are **not version pins or a package-manager dry run**. Dependency
resolution, newer available versions and service restarts remain package-manager
behavior. A selected-package operation may therefore affect dependencies. A reboot
requirement can emerge during execution; this tool does not request a reboot.

### Replay, drift and audit

Each preview is bound to its tenant database, user, client and OAuth grant. Before
job creation the shared execution path rechecks the host report, platform/agent,
selected package state, resolved targets and policy against the snapshot. A changed
snapshot is refused; obtain a fresh preview and review it. Policy lookup failures
and malformed schedules fail closed for these MCP operations. This is a submission
time check, not a lock on inventory or repositories until the agent executes.

An atomic database claim changes `preview` to `submitting` before dispatch. Retrying
the **same preview ID** returns the recorded state and run ID, even after completion;
it never queues that intent again. An expired, unclaimed preview cannot submit.
A fresh consent grant cannot reuse previews belonging to the old grant.

There is deliberately no automatic re-dispatch after a crash, timeout or lost
response. A request left `submitting` may have an uncertain outcome: inspect its
stable run ID and the ordinary queue/run UI with an operator. Do not create a new
preview merely to retry an uncertain operation. This favors avoiding duplicate
host changes over automatic recovery; it is not an exactly-once delivery claim.

`/oauth/activity` shows selected-update requests alongside authorization decisions:
user/client, host, package selection, submission state, run ID and current run status.
The tenant-local `mcp_patch_requests` table retains snapshots and dispatch outcomes
independently of grant revocation. These records currently have no automatic purge;
operators must include them in retention policy. They contain intended package
selections and reported versions, not access tokens, agent credentials or shell
output. Agent execution remains recorded by the normal patch-run/item tables.

Migration 70 adds only this request table and its indexes. Its down migration
removes previews and their audit records; it **does not cancel jobs already queued**.
Disable MCP and inspect active patch runs before rolling it back. Migrations 68/69
must precede it; verify numbering against upstream before merge.

### Third-phase verification

The tests use an isolated PostgreSQL database, actual OAuth consent/code exchange,
MCP JSON-RPC calls, the real patch handler/stores and an Asynq queue backed by
miniredis. No host agent runs in this fixture and no lab host is modified.

Covered: six concurrent submissions producing one attributed job; replay after
completion; expired previews; version/policy drift; current permission and licence
revocation; read-only consent; cross-grant ownership; queue refusal; active-host
conflicts; uncertain claims; invalid/duplicate/unknown selections; Pacman refusal;
Windows WUA and WinGet identity preservation; policy-delayed queueing; status/output
filtering; manager audit rendering; and migration down/up without deleting patch jobs.

The full server `make check` passed. After the final snapshot fields and tests were
added, `make fmt-check vet lint` and the complete MCP race suite also passed. End-to-end Linux installation is now verified below. AI-client confirmation
acceptance is recorded separately; the first/second-phase client matrix below
does not cover these new write tools.

### Live selected-package installation (2026-11-12)

A separate local server built from this branch, separate Redis and a disposable
PostgreSQL database ran the normal worker. A Debian 13 container ran the actual
agent from this source checkout, stamped `2.1.8`; this was not a released-agent
binary test. The agent connected over its normal WebSocket and reported real apt
inventory. Its isolated network had no Internet route; its only apt source was a
local repository containing inert fixture packages with no dependencies or scripts.

Both `mcp-selected-fixture` and `mcp-unselected-fixture` started at `1.0`, with `2.0`
available. After an HTTP client completed session-authenticated OAuth consent and PKCE
exchange, MCP previewed
and submitted only `mcp-selected-fixture`. The existing queue delivered the job to
the agent, apt installed it, and the agent reported completion.

Verified independently with `dpkg-query`: selected package `2.0`, unselected package
`1.0`. `get_patch_run` returned `completed`; subsequent reported inventory contained
only the unselected update. Retrying the same preview returned the original run ID
with `replayed=true`; the database still contained exactly one patch run.

This verifies the assembled Linux execution path, not Windows/macOS execution,
real security-update dependencies, service restarts or reboot handling. No existing
lab hosts or the production PatchMon deployment participated.

### Live scheduling, restart and failure acceptance (2026-11-12)

A fresh isolated Debian agent, backend, Redis and PostgreSQL database exercised
three operational cases through real OAuth/MCP calls and the normal worker.
Only locally built fixture packages were available to apt.

- A two-minute policy delayed installation. The selected package remained at
  `1.0` while queued. A backend restart preserved the grant, preview and scheduled
  job; retry returned the original run. Execution started after `scheduled_at`
  and independently verified package version `2.0`.
- A fixture paused in its pre-install script while the backend was abruptly
  restarted with SIGKILL. After the backend recovered, retry returned the original
  run; releasing the fixture completed installation. A fixture-side attempt log
  recorded exactly one execution, and MCP returned `completed`.
- A separate fixture deliberately exited `42` from its pre-install script. The
  actual apt job failed, MCP returned `failed`, the installed version remained
  `1.0`, and retry returned the same failed run without another installation attempt.

The Linux execution path returned an empty `items` array for both successful and
failed jobs: it currently records overall status and normal patch-run output,
not structured per-package outcomes. MCP deliberately omits shell output, so use
PatchMon's existing run details for failure diagnostics. Windows per-item coverage
is documented separately below. Do not infer individual Linux package outcomes
from an empty array.

#### Completion reporting during an outage: reproduction and recovery fix

A further live test disconnected the disposable backend from its agent, database
and Redis network for 60 seconds while the fixture finished installing. The
package reached `2.0` exactly once, but the agent exhausted its HTTP completion
report retries. After reconnection, MCP correctly reflected the stored job as
`running`, with no completion timestamp. Replaying the preview returned the same
run and did not install again. A successful fresh inventory report removed the
installed update from pending inventory but did **not** reconcile the run status.

The reproduction used the original agent. Round three now includes a terminal
result outbox in the agent: results are written to private files under
`pending-patch-results` beside its config file before the final HTTP send. The
subdirectory is bound to the server URL, API version and enrollment API ID. It
contains run IDs, terminal payloads and shell output, but no API credentials.
A temporary file is synced and renamed into place; an acknowledged result is
removed. The service retries on startup and every 30 seconds, followed by an
inventory refresh when results are recovered. This resends results only, never
package-manager commands or MCP submissions.

The same live Linux outage was repeated with the changed agent. While disconnected,
the package reached `2.0` and one terminal receipt remained on disk. The agent
container was restarted before restoring connectivity. Recovery automatically
changed the original job to `completed`, refreshed inventory and removed the
receipt. The fixture logged one install attempt; the same MCP preview still
returned the same run ID. No manual result injection or database repair was used.

Agent regressions cover completed/failed/cancelled/dry-run terminal states, new
client recovery from disk, enrollment isolation, unacknowledged and malformed
receipt retention, private files and best-effort delivery when storage fails.
The complete agent test suite, client/command race tests, vet, formatting and lint
passed; the Windows agent cross-build passed.

Recovery requires the updated agent; updating only the server cannot repair old
lost results. Receipts are retained until acknowledged, including permanent server
rejections, so operators must inspect repeated delivery errors and account for
local output retention. Changing enrollment or server leaves old receipts isolated.
The outbox does not recover a crash before a terminal receipt is saved, resume
interrupted installs, persist Windows per-item reports, or establish power-loss
filesystem durability. The recovery test restarts the agent process/container,
not the host during package-manager execution. Existing server terminal guards
handle repeated result delivery; this is not an exactly-once delivery guarantee.

Windows 11 and Server 2022 acceptance are recorded below. Server 2022 testing
completed after its Proxmox node returned online. Existing
Windows guests were not altered. The disposable Linux environment was removed
after evidence capture.

### Goose/Ollama write approval acceptance (2026-11-12)

Goose CLI `1.57.0` used an isolated profile, `GOOSE_MODE=approve`, local Ollama
`qwen2.5-coder:14b` and its tool shim. The profile registered a separate OAuth client
and obtained the explicit patching scopes through fresh consent. Normal user client
settings were not changed. Goose's documented [permission modes](https://goose-docs.ai/docs/guides/managing-tools/goose-permissions/)
are client-side controls; this acceptance applies to the tested approval mode.

- A headless `goose run` refused the approval-required preview tool without
  invoking it, explaining that approval mode requires an interactive session.
- In an interactive session, Goose called the real preview tool, displayed its
  host/package/policy result, summarized the `1.0` to `2.0` update and asked whether
  to submit it. It did not install anything during the preview-only request.
- On a subsequent submission request, Goose displayed Allow / Always Allow /
  Deny / Cancel. Selecting **Deny** left the request in `preview`, the package at
  `1.0` and the total patch-run count at one (the earlier HTTP-client test). The
  model acknowledged the denial and stopped without retrying.
- After an explicit new instruction authorizing the disposable installation, Goose
  presented the permission prompt again. Selecting **Allow** submitted that same
  preview. The second job was attributed to `goose-patching`, the real agent
  installed the package to `2.0`, and `get_patch_run` confirmed `completed`.

The final tool-permission prompt displays `preview_id`, not host/package fields;
those details are in the preceding preview and review request. An opaque UUID alone
is insufficient context for an operator to review a new operation. Do not treat
this client prompt as server-enforced human confirmation, or assume autonomous
mode offers the same behavior. Other AI clients and their approval modes remain
untested for these write tools.

The disposable server, agent container, Redis, network and test database were
removed after verification. The existing first-phase demo and production deployment
were retained. Sanitized result summaries are retained with the local test evidence.

### Windows Server 2025 selected-update acceptance (2026-11-12)

A disposable VM was cloned from a clean pre-enrollment snapshot on Proxmox.
The clone booted with networking disconnected, was renamed before connecting,
and had DNS registration and automatic Windows updates disabled for test isolation.
Existing Windows VMs and production PatchMon were not reconfigured. A separate
backend, Redis and database served the source-built Windows agent stamped `2.1.8`.
WinGet used the existing Microsoft App Installer `1.26.510.0` package under SYSTEM.

The fixture installed 7-Zip `24.09` from an installer whose SHA-256 matched the
Microsoft WinGet manifest. The actual agent reported `26.06` available. Through the
real MCP endpoint and OAuth grants:

- Preview resolved exactly one WinGet target, `7zip.7zip`.
- A read-only grant was refused when it attempted submission.
- The write-enabled grant queued the existing selected-package execution path.
- The agent upgraded the package; the job completed with one `installed` item,
  exit code `0` and `reboot_required=false`.
- Independent guest inspection read `26.06` from the installed `7z.exe` version.
  At that immediate check, unselected Edge remained at `143.0.3650.139`.
- Repeating the same preview returned the same run ID with `replayed=true`.

A separate preview selected only Defender intelligence update KB2267602,
version `1.463.271.0`, using its actual WUA GUID and revision `200`. Submission
completed with one `installed` WUA item, result code `2`, HRESULT `0x00000000`,
and no reboot required. Independent `Get-MpComputerStatus` inspection confirmed
signatures changed from `1.437.1.0` to `1.463.271.0`. Repeating that preview also
returned the original run with `replayed=true`.

The guest remained on Windows build `26100.32230`; the newer cumulative update
was not selected. Edge later changed to `157.0.4341.46` outside either selected
job. Application background updaters were not disabled, so the early Edge check
is not evidence that all unselected software remained unchanged throughout the
session. Both PatchMon jobs contained only their respective selected target.
The post-install agent report succeeded; both selected updates disappeared from
pending inventory while the unselected cumulative updates remained pending.

This section records Server 2025 evidence; Server 2022 has a separate test below.
Windows 11 has a separate test below.
The AI-client approval test above was on Linux; this Windows run used an HTTP MCP
client. macOS remains untested.

After capturing results, the disposable VM and its disks, test backend/Redis,
test database, temporary network and binary download server were removed.
Existing lab guests and the separate MCP demonstration environment were retained.

### Windows Server 2022 native-update acceptance (2026-11-12)

A disposable full clone of Kerplunk's pre-PatchMon-install snapshot ran on
Proxmox03 with 4 GiB RAM. The clone was renamed with its NIC disconnected and DNS
registration disabled, then used its own DHCP address and a separate test backend,
Redis, database and enrollment. The source VM and domain controller remained running.

The source-built Windows agent with terminal-result persistence connected as a
service and reported real native Windows Update inventory. WinGet was absent from
this clean baseline; this test does not claim Server 2022 WinGet coverage.

- Preview selected only Defender KB2267602, version `1.463.271.0`, using the
  reported WUA GUID and revision `200`.
- A separate read-only OAuth grant could not submit the preview.
- Authorized submission completed with one `installed` WUA item, result code `2`,
  HRESULT `0x00000000` and `reboot_required=false` in the PatchMon result.
- Independent `Get-MpComputerStatus` inspection confirmed signatures advanced
  from `1.321.69.0` to `1.463.271.0`; Windows Update history recorded success.
- The OS remained on build `20348.587`, and the unselected cumulative updates
  remained pending. The post-patch report removed Defender from pending inventory.
- Retrying the preview returned the original run with `replayed=true`.

The disposable clone/disks and test backend resources were removed after evidence
capture. This verifies native updating with the changed Windows agent; the induced
outage/agent-restart recovery test was performed on Linux, not Windows.

### Windows 11 selected-update acceptance (2026-11-12)

A disposable full clone of a pre-review Windows 11 Pro snapshot ran on Proxmox02
with 4 GiB RAM and OS build `26200.9457`. Its inherited domain membership was
removed locally with networking disconnected, without deleting the source computer
account. The clone was renamed, DNS registration disabled, and the previous agent
configuration isolated before connecting with DHCP and a fresh test enrollment.
The original guest remained running and unchanged. A separate backend, Redis and
database served the Windows agent built from `f6b5cf8a`, including terminal-result
persistence, stamped `2.1.8`.

Through the real HTTP MCP endpoint and separate OAuth grants:

- WinGet preview selected only `7zip.7zip`; installation upgraded the official
  fixture from `24.09` to `26.06`. The job completed with one installed item,
  exit code `0`, and no reboot required. Independent executable inspection
  confirmed `26.06`.
- Native Windows Update preview selected only Defender platform KB4052623,
  version `4.18.26100.4`, Current Channel (Preview), using its reported WUA GUID
  and revision `200`. The job completed with one installed item, result code `2`,
  HRESULT `0x00000000`, and no reboot required. `Get-MpComputerStatus` independently
  confirmed the platform advanced from `4.18.26080.4` to `4.18.26100.4`, and
  Windows Update history recorded success.
- Read-only grants were refused submission for both previews. Repeating each
  authorized submission returned its original run with `replayed=true`.
- The post-patch inventory removed both selected updates while unselected
  cumulative updates remained pending. The OS build remained `26200.9457`;
  immediate independent checks showed Edge at `154.0.4258.37`.

Defender definitions updated in the background before the native test, despite
Windows automatic-update policy being disabled. That signature change is not
attributed to MCP; the native test verifies the separately selected platform update.
This uses an HTTP MCP client, not Windows AI-client approval testing. Induced
outage/restart recovery was tested on Linux, not Windows. macOS remains untested.

Sanitized previews, job results, retries, authorization denial, inventory and guest
version/history evidence were retained locally. The disposable VM/disks, transfer
backup, backend, Redis, database, network and download server were removed after
verification; existing lab guests and the separate MCP demo were retained.

## Second-phase management and renewal

Migration 69 adds refresh-token storage, last-use timestamps, tenant-local client
registrations and tool authorization activity. It follows the initial OAuth
migration 68. The feature remains opt-in; no patch/install/reboot tools are added.

### Client registration

Open **Manage application access → Manage MCP clients** (or `/oauth/clients`).
The signed-in user's current role must have `can_manage_settings`. Register a
public client ID, display name and up to ten callback URLs. The same callback
validation and loopback-port rules apply to both environment and database clients.
`MCP_CLIENTS=[]` enables administration without pre-registering an environment
client. Environment clients remain read-only in this UI and take precedence over
matching database IDs. Database clients belong only to the resolved tenant.

Disabling a database client revokes its connections. Enabling it again allows
new consent but does not restore old grants. Callback changes deliberately
require disabling the old registration and creating a new client ID. No public
self-registration endpoint or client secrets are introduced.

### Persistent connections

Request `offline_access` alongside the inventory scopes to obtain a refresh token.
Consent explicitly describes continued access. Access tokens last at most one
hour, refresh tokens rotate at every use, and the connection expires no later than
30 days after consent. Renewal cannot extend that absolute deadline. Clients must
save the replacement refresh token and serialize renewal attempts: simultaneous
reuse causes the entire connection to be revoked, including access tokens.

Current user status, role permissions, client registration and tenant/resource
binding are checked again during renewal. Revoking a connection invalidates both
token types. Requests without `offline_access` retain the original one-hour flow.
Refresh can omit `resource` and inherit the grant's single bound resource; it
cannot request another resource. Scope changes during renewal are not supported;
request new consent to change permissions. Clients must protect refresh tokens as
credentials. See [OAuth refresh-token protection](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.14)
and [resource indicators](https://www.rfc-editor.org/rfc/rfc8707.html#section-2.2).

Connection management displays scopes, last use and connection expiration. The
expiration shown for a renewable connection is its 30-day deadline, not the
expiry of the current one-hour access token.

### Inventory and activity

`list_hosts` adds literal, case-insensitive `search` over name/hostname, exact `os`
and `group_id` filters. `summarize_updates` counts pending host-package pairs and
security updates, optionally in a group. Counts reflect stored reports and can
include stale hosts; the newest package-check time is not proof of fleet freshness.
`list_host_groups` returns paginated names and member counts. Repository reporting
requires the new `repositories:read` scope; existing grants do not gain it.
Repository URLs and descriptions are omitted to avoid exposing embedded secrets.

Managers can inspect `/oauth/activity`: the latest 200 tool authorization decisions
within 30 days, with user ID, client ID, tool, time and allowed/denied. This is an
access log, not a record of successful inventory retrieval: an allowed call can
still fail validation or database access. Arguments, responses and tokens are not
stored. Old rows are removed on subsequent authenticated MCP requests; deployments
with no further traffic retain old rows until traffic resumes. Failure to persist
an access decision prevents the tool from retrieving data.

### Second-phase verification

PostgreSQL-backed regressions cover refresh rotation, replay and concurrent reuse,
absolute expiry, raw-credential exclusion, revoked/disabled/wrong-client requests,
management permissions and Origin checks, registration validation, disabling and
re-enabling clients, activity visibility, host filters, group counts, repository
scope and secret exclusion, and fleet summaries. A standard Go OAuth client
renews an expired token automatically and the official MCP Go client discovers
seven tools and executes a tool through that transport; revoked renewal fails.

The full server `make check` and MCP race suite passed against the second-phase
code. Migration 69 passed a transactional down/up/rollback check.

An independent disposable server with PostgreSQL and Redis passed HTTP checks
for initial admin setup, tenant client registration, consent, code exchange,
refresh rotation, all seven tools, management/activity/connection pages and both
access-token and refresh-token refusal after revocation. Handler tests use
populated inventory; the independent server's fixture host starts with empty
package/repository inventory. The HTTP checks were followed by browser and real-client acceptance on a separate
disposable instance, described below. Client acceptance results later in this
guide describe the first phase unless explicitly marked otherwise. Maintainer
policy review, Claude Desktop testing and a real-time expiry soak remain
follow-up work. Renewal-specific checks in the CLI clients are recorded below.

#### Browser and client acceptance (2026-11-11)

The native browser completed admin sign-in, client registration, disable/enable,
renewable consent, callback, connection revocation and fresh consent. Connection
pages displayed granted scopes, last use and the fixed connection deadline. The
activity page showed the tool decision. Disabling an Inspector client with an
active grant removed that connection; re-enabling the client left its previous
access and refresh tokens invalid (HTTP 401 and 400 respectively).

MCP Inspector 2.14.0 completed browser OAuth and discovered all seven tools. To
exercise renewal without waiting an hour, only its access-session expiry was
moved into the past in the disposable database. The unmodified CLI automatically
renewed, saved different access and refresh tokens, and called `summarize_updates`.
Browser revocation then made Inspector request fresh consent; approving restored
connection and discovery. This verifies response-to-expiry behavior, not an
hour-long wall-clock soak test.

OpenCode 1.19.5 used a separate temporary profile with `offline_access` and local
Ollama/Qwen3 4B Instruct. After the same server-side expiry injection, `mcp list`
automatically renewed and saved rotated tokens. Revocation through `/oauth/revoke`
with its refresh token invalidated the access token too. Explicit `mcp logout`
and `mcp auth` recovered access; the old token remained HTTP 401. This does not
claim automatic interactive recovery after revocation in OpenCode.

A model-driven OpenCode conversation correctly called `summarize_updates`,
`list_host_groups` and filtered `list_hosts`: one fixture host, two pending
updates, one security update, one group. It then substituted `host-12345` for the
returned UUID when calling repositories. PatchMon rejected that ID; the model
incorrectly concluded the named host did not exist. A focused follow-up supplied
the actual discovered UUID and successfully called `list_host_repositories`,
reporting `Fixture repository` of type `apt`. This is a recorded model limitation,
not a passing claim for the combined four-step prompt. No patch/install/reboot
operations or production inventory were involved.

#### Additional renewal acceptance (2026-11-11)

| Client | Renewal after forced access-session expiry | Revocation and recovery | AI conversation coverage in this round |
| --- | --- | --- | --- |
| Codex CLI 0.166.0-alpha.6 | New access and refresh sessions; authenticated discovery restored automatically | App-server reported `notLoggedIn` and no tools after revocation; explicit MCP login restored access and renewal | No new model conversation; app-server connection/discovery checks |
| Claude Code 2.1.318 | `mcp get` renewed automatically and reported Connected | Reported Needs authentication after revocation; explicit MCP login restored access and renewal | No Anthropic model conversation or account sign-in required for these MCP checks |
| Goose CLI 1.57.0 | New access and refresh sessions; actual `summarize_updates` call succeeded | Revocation triggered fresh consent; subsequent authorization restored tool execution and renewal | Local Ollama/Qwen2.5 Coder 14B with the same-model tool shim reported one host, two updates and one security update |

These used separate temporary registrations/profiles and synthetic inventory.
Codex configuration was supplied via per-command overrides rather than changing
its normal configuration. Authorization used the real registered-client/PKCE
flow and consent endpoint. Access sessions alone were expired in the disposable
database; refresh sessions and grant deadlines were left intact. Renewal was
verified by the stored session counts changing from one access/one refresh to
two access/two refresh sessions with exactly one active refresh session. Consumed
refresh signatures remain for replay detection. The same checks passed after
fresh authorization following revocation. No client implementation was patched.

Codex's app-server was exercised only for connection/discovery, not inference.
Claude's MCP health check similarly proves transport/authentication behavior,
not model-driven tool use. The Goose success applies to this local-model/tool-shim
configuration and this focused summary prompt. Claude Desktop and hour-long
wall-clock expiry behavior remain untested. Refer to the
[official Codex MCP configuration documentation](https://learn.chatgpt.com/docs/extend/mcp?surface=cli)
for CLI connection configuration; the test observations above come from local runs.

#### Boundary review and natural-expiry soak

Follow-up regressions verify that refresh scope comparison is set-based: changing
scope order or whitespace does not change the requested permissions. Actual
scope changes still require fresh consent. Token requests accept only the
advertised public-client authentication method (`none`), with `client_id` in the
form. Unsupported Authorization headers or missing client IDs are rejected before
any replay-related storage changes. Tests verify that a request attributed to a
different client cannot invalidate another connection's refresh family.

The MCP race suite and full server checks are rerun for these changes. Real Codex
and Claude Code renewal checks are repeated against the updated test binary.
A separate Inspector soak waits for normal one-hour access-token expiry, without
altering expiry timestamps or shortening the token lifetime, then verifies an old
token receives 401 and the client rotates both credentials and calls a tool.
The server was restarted with the boundary fixes during the wait, preserving the
database and grant. The soak passed on 2026-11-11 at 23:25 UTC (18:25 Eastern), after starting at
22:24:40 UTC. The original access token returned HTTP 401 after natural expiry;
Inspector automatically rotated the access and refresh tokens and successfully
called the summary tool. No expiry timestamps were altered for this grant.

Claude Desktop's remote connector remains outside this localhost acceptance
setup. [Anthropic's network requirements](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp)
state that remote connectors originate in its cloud. A local Desktop extension
or a separately approved publicly reachable test deployment would be a distinct
acceptance configuration; neither is claimed as tested here.

Migration 69 down removes managed clients and activity, revokes/removes renewable
grants, and removes refresh storage and last-use timestamps. Back up before
rollback. Existing one-hour grants for environment clients remain compatible
with the first-phase implementation.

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
and callback path remain fixed; HTTPS and `localhost` callbacks match exactly. Dynamic registration, client metadata document registration and confidential
clients are not implemented. Refresh tokens require
explicit `offline_access` consent as described below.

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

Access tokens last one hour. Without `offline_access`, connect again after expiry.
With that scope, compatible clients can renew for up to 30 days after consent. In PatchMon, open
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
| `summarize_updates` | `hosts:read`, `packages:read` | `can_view_hosts`, `can_view_packages` |
| `list_host_groups` | `hosts:read` | `can_view_hosts` |
| `list_host_repositories` | `hosts:read`, `repositories:read` | `can_view_hosts`, `can_view_packages` |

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
  authorization flow. Authorization and code-exchange resource indicators must name the exact tenant
  `/mcp` URL. Refresh can omit the resource and inherit that same stored audience;
  an explicit different resource is rejected.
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
the final administration UI and tenant-specific environment configuration, and integration of consent/connection pages into the main UI.
Passkeys and agent privilege separation are independent work. Additional write tools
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
