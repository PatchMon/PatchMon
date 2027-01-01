<div align="center">

# PatchMon: Open Source Linux Patch Management Platform

### Patch your whole server fleet on your schedule, including Windows and FreeBSD, with a licensed agent for macOS

[![Latest release](https://img.shields.io/github/v/release/PatchMon/PatchMon?style=flat-square&color=blue)](https://github.com/PatchMon/PatchMon/releases)
[![Licence: AGPL v3](https://img.shields.io/badge/Licence-AGPL%20v3-orange?style=flat-square)](#licence)
[![Discord](https://img.shields.io/badge/Discord-Join-5865F2?style=flat-square&logo=discord&logoColor=white)](https://patchmon.net/discord)
[![AI-DECLARATION: pair](https://img.shields.io/badge/AI--DECLARATION-pair-ffedd5?style=flat-square&labelColor=333333)](AI-DECLARATION.md)

[Website](https://patchmon.net) · [Documentation](https://patchmon.net/docs) · [Cloud](https://patchmon.net/cloud) · [Roadmap](https://feedback.patchmon.net/roadmap) · [Discord](https://patchmon.net/discord)

</div>

PatchMon is an open source patch management platform for Linux servers. It shows you what every server needs, then patches it when you say so. Install a small agent on each host and you get one place to see updates, plan maintenance windows, approve runs and check compliance.

It is built for Linux first: Ubuntu, Debian, Red Hat, Rocky, AlmaLinux, SUSE, Alpine, Arch and more. Windows, macOS and FreeBSD hosts sit in the same view. Agents connect out to your server, so monitoring and patching need no inbound ports on your hosts.

Patch management is open source and free to self-host, with no host limit. Enterprise features, such as CVE scanning, the macOS agent and MSP Mode, are available under licence.

![PatchMon Overview with favourite hosts, update counts, package trends and operating systems](docs/images/readme/overview.png)

## What's new in 2.2

**[Host Policies](https://patchmon.net/docs/patchmon-admin-guide#host-policies) let your hosts patch and reboot themselves.** Set a maintenance window, ask for approval first (from a second person, if you like), and roll updates out in rings: test hosts first, the rest once they pass.

**[The Linux agent runs without root](https://patchmon.net/docs/patchmon-operator-guide#agent-privilege-separation) on hosts that use systemd or OpenRC.** It has its own user, and a small helper does the jobs that need root, within limits you set on the host. Agents install a new agent version only if it carries a valid PatchMon signature.

Also in this release:

- a new Overview and host page
- a calendar
- Proxmox snapshots before patching
- compliance checks for Windows Server
- CVE scanning
- API credentials that can start patch runs
- access for AI assistants

> [!IMPORTANT]
> **Upgrading from 2.1.8?** Read [Before you upgrade](https://patchmon.net/docs/patchmon-operator-guide#before-you-upgrade-to-2-2-0) in the Operator Guide first, and back up your database.

## Quick start

You need Docker Engine 24 or later with Compose v2.

```bash
mkdir patchmon && cd patchmon
bash -c "$(curl -fsSL https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/docker/setup-env.sh)"
docker compose up -d
```

The script downloads the compose file, generates your secrets and asks for the address you will use. Open that address (`http://localhost:3000` by default) and create your admin account.

Plan for 2 vCPU, 2 GB of RAM and 15 GB of disk. Beyond a local test, put PatchMon behind a reverse proxy with TLS and WebSocket support.

The [Docker install guide](https://patchmon.net/docs/patchmon-operator-guide#installing-patchmon-server-on-docker) covers manual setup and updates.

### Add your first host

1. Go to **Inventory → Hosts** and click **Add Host**.
2. Choose the operating system and give the host a name.
3. Run the command PatchMon shows you on that host, as root or an administrator.

The host appears with its packages and pending updates after its first report. For many hosts at once, use [auto-enrolment](https://patchmon.net/docs/patchmon-api-integrations-guide#auto-enrolment-api-docs), including for [Proxmox LXC containers](https://patchmon.net/docs/patchmon-api-integrations-guide#proxmox-lxc-auto-enrollment-guide).

Agents are available for:

- **Linux:** amd64, arm64, arm and 386, with apt, dnf, yum, zypper, apk or pacman
- **FreeBSD:** amd64, arm64, arm and 386
- **Windows:** amd64 and arm64
- **macOS 13 or later:** Apple silicon; Intel builds are untested. [Needs a licence](#editions)

### Other ways to run it

- **[PatchMon Cloud](https://patchmon.net/cloud):** we host it, update it and back it up every day. You can start with a free account. AI assistant access and MSP Mode are not on Cloud yet.
- **Proxmox LXC:** use the [community script](https://community-scripts.org/scripts/patchmon).
- **Kubernetes:** follow the [Kubernetes guide](https://patchmon.net/docs/patchmon-operator-guide#installing-patchmon-on-kubernetes-helm).

## What you can do

Everything here is in the free Community edition, except CVE scanning and the macOS agent. See [Editions](#editions).

### Patch on your terms

Put a policy on a group of hosts and PatchMon patches them in their window. You can install everything or only security updates, and choose whether hosts reboot afterwards.

![A Host Policy that installs security updates in a window two days after Patch Tuesday](docs/images/readme/host-policies.png)

Patching by hand works too. Pick the packages, [see what a dry run would change](https://patchmon.net/docs/patchmon-admin-guide#running-a-patch), then approve it and watch the output live. The history shows how each run went, and a failed one tells you what went wrong.

![A finished patch run with its steps and the output from the host](docs/images/readme/patch-run.png)

The [calendar](https://patchmon.net/docs/patchmon-admin-guide#calendar) shows patch windows, runs, reboots and reports, and you can subscribe to it from Google, Outlook or Apple Calendar.

![Calendar with policy windows, patch runs, reboots and reports for the month](docs/images/readme/calendar.png)

On [Proxmox](https://patchmon.net/docs/patchmon-admin-guide#proxmox-patching), PatchMon runs the full upgrade that Proxmox recommends and links guests to their node. Once you allow it on the node, it can also [take a snapshot](https://patchmon.net/docs/patchmon-admin-guide#snapshot-before-patching) before it patches a guest.

### Know where you stand

[Compliance scans](https://patchmon.net/docs/patchmon-admin-guide#compliance-overview) check Linux hosts against CIS Benchmarks with OpenSCAP, container hosts with Docker Bench, and Windows Server against Microsoft's Azure security baseline. You see the result of every rule, and can fix many failed OpenSCAP rules from PatchMon.

![Compliance page with the latest scan result for each host](docs/images/readme/compliance.png)

CVE scanning for Linux and macOS hosts shows which vulnerabilities affect you and what to do first. Each CVE says whether a fix is available, missing from your repositories or waiting for a restart. It is off until you turn it on in Host Policies.

![Vulnerabilities page with the actions to take, most serious first](docs/images/readme/vulnerabilities.png)

### Connect your tools

- **[API credentials](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-documentation):** let scripts read your data and start dry runs, patch runs and reboots, only on the host groups you choose. Host Policies and second approvers still apply.
- **[AI assistants (MCP)](https://patchmon.net/docs/patchmon-admin-guide#ai-assistant-access-mcp):** connect Claude and others, and ask what needs attention or why a run failed. They act with your permissions, and access is off until you turn it on.
- **[Alerts](https://patchmon.net/docs/patchmon-admin-guide#notification-destinations):** send them by email, ntfy or webhook, including Slack and Discord.
- **More integrations:** [Ansible](https://patchmon.net/docs/patchmon-api-integrations-guide#ansible-dynamic-inventory) inventory and a [gethomepage](https://patchmon.net/docs/patchmon-api-integrations-guide#gethomepage-dashboard-card) card.

### And the daily work

- Package, repository and [Docker](https://patchmon.net/docs/patchmon-admin-guide#docker-inventory-tour) inventory
- An [SSH terminal](https://patchmon.net/docs/patchmon-admin-guide#web-ssh-terminal) in the browser, with an optional [AI assistant](https://patchmon.net/docs/patchmon-admin-guide#ai-terminal-assistant) that uses your own API key
- [Single sign-on](https://patchmon.net/docs/patchmon-operator-guide#setting-up-oidc-sso), [custom roles](https://patchmon.net/docs/patchmon-admin-guide#users-and-roles-rbac) and two-factor authentication
- Your own logo, and light and dark themes

## Editions

- **Community:** patching, Host Policies, compliance and everything else above, on as many hosts as you like.
- **Community Registered:** also free. Register your server to unlock CVE scanning and the macOS agent on up to 25 hosts.
- **PRO:** a licence for CVE scanning and the macOS agent on more hosts.
- **MSP Mode:** client logins and a fleet view for IT providers, with its own licence.

[Compare editions](https://patchmon.net/pricing), including what each Cloud plan covers.

## How it works

The server is a single Go binary with the React web interface built in. It stores its data in PostgreSQL 17 and runs background jobs through Redis 7. The agent is a Go binary too.

```mermaid
flowchart LR
    A[Your browser] -- HTTPS --> B[Reverse proxy]
    E[Agents on your hosts] -- HTTPS and WSS --> B
    B -- HTTP --> C[PatchMon server]
    C --> D[(PostgreSQL)]
    C --> R[(Redis)]
```

Agents always connect out to the server, never the other way round. Reports go over HTTPS, and a WebSocket carries live events such as patch output.

## Documentation

- [Admin Guide](https://patchmon.net/docs/patchmon-admin-guide): using PatchMon day to day
- [Operator Guide](https://patchmon.net/docs/patchmon-operator-guide): installing, upgrading and [environment variables](https://patchmon.net/docs/patchmon-operator-guide#patchmon-environment-variables-reference)
- [API and Integrations Guide](https://patchmon.net/docs/patchmon-api-integrations-guide): the API, auto-enrolment and integrations
- [Metrics and telemetry](https://patchmon.net/docs/patchmon-admin-guide#metrics-and-telemetry): what PatchMon sends us, and how to turn it off

## Support

- **Questions:** [Discord](https://patchmon.net/discord) or [GitHub Discussions](https://github.com/PatchMon/PatchMon/discussions)
- **Bugs:** [GitHub Issues](https://github.com/PatchMon/PatchMon/issues)
- **Ideas:** the [feedback portal](https://feedback.patchmon.net), where you can vote and follow the [roadmap](https://feedback.patchmon.net/roadmap)
- **Security reports:** privately, as described in [SECURITY.md](SECURITY.md)
- **Paid support:** see the [support plans](https://patchmon.net/support) or write to support@patchmon.net

## Contributing

Bug fixes, documentation and ideas are all welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md). If you want to build a feature, please get it accepted on the [feedback portal](https://feedback.patchmon.net) first, so your work doesn't go to waste.

We use AI in our own work and say so in our [AI Declaration](AI-DECLARATION.md). You can use it in yours, as long as you [disclose it](CONTRIBUTING.md#ai-assisted-contributions).

If PatchMon saves you time, a star helps others find it, and you can [buy us a coffee](https://buymeacoffee.com/iby___).

## Licence

PatchMon is an open source patch management platform with Enterprise features under licence. Patch management for Linux, Windows and FreeBSD, and everything else not listed as Enterprise Code, is open source under the [GNU AGPL v3](LICENSE).

Code in directories named `ee`, and the other files that [LICENSE](LICENSE) lists as Enterprise Code, is under the [PatchMon Enterprise Licence](LICENSE-ENTERPRISE). You can read that code here, but it is not open source, and using its features needs a PatchMon licence.

Copyright PatchMon LTD and 9 Technology Group Ltd. PatchMon is provided by 9 Technology Group Ltd under licence from PatchMon LTD.
