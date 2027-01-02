---
title: "PatchMon Admin Guide"
description: "Day-to-day usage guide for PatchMon administrators and operators working in the web UI."
---

# PatchMon Admin Guide

This is the day-to-day usage guide for PatchMon administrators and operators working in the web UI. For installing or running the PatchMon server itself, see the **Operator Guide**. For integrations and the REST API, see the **API & Integrations Guide**.

## Table of Contents

- [Chapter 1: Welcome to PatchMon](#welcome-to-patchmon)
- [Chapter 2: Settings in the Web UI](#settings-in-the-web-ui)
- [Chapter 3: Adding a Host](#adding-a-host)
- [Chapter 4: Host Detail Page](#host-detail-page)
- [Chapter 5: Managing Host Groups](#managing-host-groups)
- [Chapter 6: Package Inventory](#package-inventory)
- [Chapter 7: Repository Tracking](#repository-tracking)
- [Chapter 8: Patching Overview](#patching-overview)
- [Chapter 9: Running a Patch](#running-a-patch)
- [Chapter 10: Patch Policies and Scheduling](#patch-policies-and-scheduling)
- [Chapter 11: Patch History and Live Logs](#patch-history-and-live-logs)
- [Chapter 12: Enabling Docker Integration](#enabling-docker-integration)
- [Chapter 13: Docker Inventory Tour](#docker-inventory-tour)
- [Chapter 14: Compliance Overview](#compliance-overview)
- [Chapter 15: Running Compliance Scans](#running-compliance-scans)
- [Chapter 16: Compliance Results and Remediation](#results-and-remediation)
- [Chapter 17: Alerts Overview](#alerts-overview)
- [Chapter 18: Notification Destinations](#notification-destinations)
- [Chapter 19: Notification Routes and Delivery Log](#notification-routes-and-delivery-log)
- [Chapter 20: Scheduled Reports](#scheduled-reports)
- [Chapter 21: Web SSH Terminal](#web-ssh-terminal)
- [Chapter 22: AI Terminal Assistant](#ai-terminal-assistant)
- [Chapter 23: Users, Roles, and RBAC](#users-and-roles-rbac)
- [Chapter 24: Two-Factor Authentication](#two-factor-authentication)
- [Chapter 25: Metrics and Telemetry](#metrics-and-telemetry)
- [Chapter 26: AI Assistant Access (MCP)](#ai-assistant-access-mcp)
- [Chapter 27: Calendar and Subscriptions](#calendar)

---

## Chapter 1: Welcome to PatchMon {#welcome-to-patchmon}

[PatchMon](https://patchmon.net) is an open source patch management and infrastructure monitoring platform, with Enterprise features under licence, that gives sysadmins and IT teams centralised visibility over patches, packages, compliance, and remote access across their entire server fleet.

It covers Linux (**apt**, **dnf**, **yum**, **zypper**, **apk** and **pacman**), FreeBSD, Windows and macOS hosts, and requires no inbound ports on them for monitoring and patching.

---

### How It Works

PatchMon uses a lightweight agent model:

1. **Deploy the Server.** Self-host PatchMon using Docker or the native installer, or use the managed [PatchMon Cloud](https://patchmon.net).
2. **Install the Agent.** Add a host in the dashboard and run the one-liner install command on your Linux server.
3. **Monitor.** The agent sends system and package data outbound to PatchMon on a schedule. No inbound ports need to be opened on your servers.

> **Network requirements:** Agents only need outbound access on port 443 (HTTPS). If your systems are behind firewalls that inspect SSL/DNS traffic or are air-gapped, adjust your rules accordingly.

---

### Key Features

| Area | Details |
|------|---------|
| **Dashboard** | Customisable per-user card layout with fleet-wide overview |
| **Host Management** | Host inventory, grouping, and OS detail tracking |
| **Package Tracking** | Package inventory, outdated package counts, and repository tracking per host |
| **Compliance Scanning** | OpenSCAP CIS Benchmark scans and Docker Bench for Security (scheduled or on-demand) |
| **Docker Monitoring** | Container discovery and status tracking across your hosts |
| **Patching** | Install updates by hand, after approval, or on a schedule with Host Policies |
| **Alerts and Reports** | Alerts, notifications by email, chat and webhook, and scheduled reports |
| **Agent System** | Lightweight agents with outbound-only communication. No inbound ports needed for monitoring. |
| **Remote Access** | In-browser SSH terminal with AI-assisted analysis |
| **AI Analysis** | AI-powered assistance inside the SSH terminal |
| **Users & Auth** | Multi-user accounts with roles, permissions, and RBAC |
| **OIDC SSO** | Single Sign-On via external identity providers (e.g. Authentik, Keycloak, Entra ID) |
| **TOTP 2FA** | Time-based one-time password two-factor authentication |
| **Auto-enrolment** | Hosts that enrol themselves with a token, among them Proxmox LXC containers and Macs |
| **API** | REST API with JWT authentication under `/api/v1` |
| **Rate Limiting** | Configurable rate limits for general, auth, and agent endpoints |

---

### Quick Links

- Installing PatchMon Server on Docker
- Installing the PatchMon Agent
- Proxmox LXC Auto-Enrolment Guide
- PatchMon Environment Variables Reference
- [Metrics and Telemetry](#metrics-and-telemetry)
- [Feature Roadmap](https://feedback.patchmon.net/roadmap) (request and vote on features)
- [Report a Bug](https://github.com/PatchMon/PatchMon/issues) (bugs are tracked in GitHub, not the feedback portal)
- [System Status](https://feedback.patchmon.net/status) (status of patchmon.net, PatchMon Cloud and the update check)
- [YouTube](https://www.youtube.com/@patchmonTV)
- [Discord Community](https://patchmon.net/discord)
- [GitHub Repository](https://github.com/PatchMon/PatchMon)
- [Trust Centre](https://trust.patchmon.net) (security and compliance documentation)
- [Client portal](https://portal.patchmon.net) (your licences, invoices and support requests)

The same links, plus the community channels, support email and Buy Me a Coffee, are one click away inside the app: click **Links** in the left sidebar, just above your username (in the mobile menu it is above your profile as well). **Licences and source code** in the same window opens a page with the licences of PatchMon, the licences of the software in it and the link to the source code. Every signed-in user can open it.

### Finding Your Way Around

- **Sidebar**: the left sidebar lists every module. Under **Assets**, **Inventory** groups **Hosts**, **Repos** and **Packages**, and **Docker** sits next to it. Collapse the sidebar with the arrow on its edge; hovering a collapsed sidebar expands it temporarily.
- **Top header**: shows the page's section tabs, or its search and filter controls where the page has them (for example on **Hosts**), and on the right the page's actions (for example **Add Host** and **Refresh**). An action that belongs to one tab, such as **Add destination** on **Reporting**, is shown only while that tab is open. Hover an icon-only button to see what it does. The **Links** button is not in the header; it sits at the bottom of the left sidebar, above your username. On a phone, the header also shows the name of the page you are on.
- **Dashboard tabs**: the **Dashboard** has tabs for **Overview** (your customisable card grid, see [The Overview Tab](#overview-tab)), **Patching**, **Compliance**, **Vulnerabilities** and **Alerts**. Each module tab is the fleet-wide overview that used to open first on that module's own page; the module pages now open on their first working tab (for example **Patching** opens on **Runs & History**). You only see the tabs your role can view, and the **Alerts** tab is hidden when alerting is turned off. The **Overview** tab needs the dashboard permission; a role that can view hosts or reports but not the dashboard still gets the Dashboard, opening on its first module tab. The selected tab is kept in the address (for example `/?tab=compliance`), and old links to a module's Overview tab open the matching Dashboard tab. The calendar icon at the end of the tabs opens the [Calendar](#calendar).
- **Backup password reminder** (PatchMon Cloud): if the client portal is your only way to sign in, a reminder above the dashboard asks you to set a password. See [Set a Backup Password](#backup-password)
- **Needs attention**: one line at the top of the **Overview** tab says what needs you, for example "2 hosts need you: web-01 failed to patch, db-02 is offline.", or "All 40 hosts are up to date." when nothing does. Click **Details** to open the list behind it; it stays open or closed until you close the browser tab. The line is red for an offline host, a failed run or a critical alert, amber for everything else, such as security updates alone, and green when nothing needs you. A host that has not yet sent its package list is never counted as up to date. The list has up to eight rows, most urgent first: an offline host with an unacknowledged host agent down alert, a critical alert no one has acknowledged, an offline host, a patch run waiting for your approval, an unacknowledged error alert, a patch run or dry run that failed in the last 24 hours (unless a later run on that host succeeded), a host with security updates (most first), a host that needs a reboot, and a patch run waiting for someone else to approve it. Each host appears once, with all of its reasons on one line, and an alert already explained by a host or run row is not repeated. When PatchMon could not count everything, the sentence says "At least" before the number; when there are more rows than fit, the list says how many it shows. Click a row to open the host, the run, or the Alerts list filtered to alerts no one has acknowledged. What you see depends on your role: host and patch run rows need permission to view hosts, and alert rows need permission to view reports with alerting turned on. A run only says it needs *your* approval when you can manage patching, its patch window has not closed, and the host's policy does not require someone other than the requester to approve it. A host counts as offline when its agent is not connected and it has not reported for twice the update interval; if you can also see alerts, a host with an unacknowledged host agent down alert of any severity counts as offline too. An alert counts as acknowledged once someone has acknowledged, investigated, escalated, silenced, marked done or resolved it; an alert assigned automatically still counts as not acknowledged. An alert someone has acted on stays acknowledged even if it is later reopened or unsilenced, so check the **Alerts** tab for alerts that have come back. The list refreshes every minute and with the dashboard's **Refresh** button.
- **Page sections**: on pages with several sections (for example **Reporting**, **Compliance** and **Docker**), the section tabs are in the top header, as on the **Dashboard**. When there is not enough room for all of them, the row scrolls sideways: use the arrows at its ends, or swipe on a phone, where the tabs are on a second line of the header. The host page is the exception: on a phone it has no tabs. On most pages the selected tab is kept in the address, so a link or bookmark opens the same section.
- **Selecting rows**: on pages that support bulk actions, ticking one or more rows brings up a bar floating at the bottom of the screen. It shows how many items are selected and the actions you can take on them. Click **Clear** or press **Esc** to clear the selection. On the Hosts page, once at least one host is selected you can also click the empty space of any other row to add or remove it, and **Ctrl**- or **Cmd**-click a row to start a selection without using the checkbox. Clicks on links, buttons and switches inside a row do not change the selection. On a phone or narrow window, where the table becomes a list of cards, a **Select all** button above the cards does what the header checkbox does on a wider screen.
- **Search**: click the magnifying glass in the sidebar (next to **Dashboard**), or press **Cmd+K** (macOS) or **Ctrl+K** (Windows and Linux) anywhere. Search needs permission to view hosts; without it, the magnifying glass and the shortcut are not available. Type at least 2 characters. Search can cover hosts, packages, repositories, host groups, users, Docker containers and Docker images, showing up to 10 matches per category, but only includes the categories your role can see: users need permission to view users, and packages need permission to view packages. Use the arrow keys and **Enter** to open a result, **Esc** to close. **See all in ...** opens that list page filtered by your search, so you can see every match.
- **What's New**: the first time you open PatchMon after an upgrade, a window shows the release notes of the new version, if it has any. On a self-hosted server a second step, **Stay Updated**, lets you turn on security and release emails if you do not get them yet. Closing the window at any step marks the version as read, and it does not open again for you until the next version.
- **Keyboard shortcuts**: press **?** anywhere to see the list, or click **Shortcuts** at the bottom of the sidebar (the keyboard icon when the sidebar is collapsed). The list closes with **Esc** or a click outside it.
  - **1** to **9** open the main sections in the order the main sidebar menu lists them (also while the sidebar is showing the settings menu), top to bottom, counting each top-level entry once (for example **1** Dashboard, **2** Inventory, **3** Docker, **4** Patching). Which section a number opens depends on what your role can see, so the list under **?** always shows your own numbering. Entries after the ninth have no number.
  - **R** refreshes everything on the page you are looking at, the same as the refresh button next to **Updated** at the bottom of the sidebar.
  - **Cmd+K** or **Ctrl+K** opens search, as above.
  - Single-key shortcuts do nothing while you are typing in a field, while a dialog, popover or menu is open, anywhere in the SSH terminal window, or when **Ctrl**, **Cmd** or **Alt** is held, so browser shortcuts such as **Cmd+R** and **Ctrl+1** keep working as usual. Holding **R** down refreshes once, and it does nothing while a refresh is still running.

---

### The Overview Tab {#overview-tab}

Until you change it, the **Overview** tab shows these cards. Each one appears only if your role may see its data.

| Card | What it shows |
|------|---------------|
| **Total Hosts**, **Not Reporting**, **Needs Updating**, **Security Updates**, **Needs Reboots**, **Compliance** | One number each. Click one to open the list behind it. **Not Reporting** counts the hosts that have not reported for twice the update interval. |
| **Favourite hosts** | The hosts you starred: status, updates, security updates, whether a reboot is needed, and the last report. Hosts that need attention come first. |
| **Package Trends** | Outdated packages over time. |
| **OS Distribution** | How many hosts run each operating system. |
| **PatchMon** | Whether PatchMon's own database and Redis are healthy. With `can_manage_settings` on a server you run yourself, also the server's version and how long it has been running, whether an update is available (click it to open **Settings → Server Version**), how fast the database and Redis answer, the size of the database and the memory Redis uses. **Not checked** means that PatchMon knows of no newer version, but no version check has succeeded in the last two days. The daily check runs only while alerts are turned on. The database size is up to ten minutes old. With permission to manage the licence, and a licence that includes CVE lookups, also how many of them you have used this month. |
| **Recent Alerts**, **Recent Runs**, **Recent Users** | The latest alerts, the latest patch runs and the users who signed in last. |

**To choose favourite hosts,** click the star next to a host's name in the host list or on the host's page, or click **Add hosts** on the **Favourite hosts** card (an empty card shows the search box straight away). You can have up to 50. Click the star again to remove a host. Your favourites are your own: other users do not see them. A host that is deleted disappears from the card. MSP client users have no favourites.

**To change the cards,** click **Edit dashboard** (not on a phone). You can show or hide each card, move it and change its width. **Reset to Defaults** returns to the set above.

The **Inventory** card is off until you show it. It shows how many hosts are up, stale or down, and your operating systems with their versions. Click a system to list its hosts. A host is stale after twice the update interval without a report, and down after three times.

**If you saved your own layout in an earlier version,** it stays as it was. The **Favourite hosts** card appears once you star your first host. The other new cards, **Not Reporting**, **Inventory** and **PatchMon**, are off until you show them under **Edit dashboard**.

---

### When a List Could Not Be Loaded {#list-not-loaded}

If the server is busy with other large requests, PatchMon asks up to two more times. If a list still cannot be loaded, the page says so, shows the server's reason and offers **Try again**. A figure that could not be loaded shows `-`, not 0. This does not mean that the list is empty, so do not create its entries again. If a list was loaded before, it stays on screen.

The same applies to settings: while the stored values cannot be loaded, the page shows no form, so nothing stored is overwritten. A new event rule or scheduled report cannot be saved while its hosts or groups cannot be loaded, because it would cover all hosts.

If the reason is that the list or host is too large to show at once, trying again does not help. Narrow the list with a filter, or delete entries you no longer need. For event rules, scheduled reports and tokens, the page names the largest ones, each with a **Delete** button.

---

### Architecture

PatchMon is a **single Go binary** that serves both the API and the embedded React frontend. There is no separate frontend container or web server. The binary also runs database migrations automatically on startup.

```
End Users (Browser)  ──HTTPS──▶  Reverse Proxy (optional)
                                        │
                                        ▼
                               patchmon-server (Go binary)
                               - REST API (/api/v1)
                               - Embedded React frontend
                               - Background job worker (asynq)
                               - Database migrations
                                        │
                               ┌────────┴────────┐
                               ▼                 ▼
                          PostgreSQL 17       Redis 7
                                         (job queues)

                                        ▲
Agents on your servers  ──HTTPS──▶  patchmon-server
     (outbound only)
```

| Component | Technology |
|-----------|-----------|
| **Server** | Go single binary (API + embedded frontend + migrations) |
| **Frontend** | React + Vite (embedded in the server binary) |
| **Database** | PostgreSQL 17 |
| **Job Queue** | Redis 7 (via asynq) |

---

### Support

- **Discord:** [patchmon.net/discord](https://patchmon.net/discord)
- **Email:** support@patchmon.net
- **GitHub Issues:** [Report a bug](https://github.com/PatchMon/PatchMon/issues)

### License

PatchMon is open source under the [AGPLv3](https://github.com/PatchMon/PatchMon/blob/main/LICENSE), with Enterprise features under the PatchMon Enterprise Licence.

---

## Chapter 2: Settings in the Web UI {#settings-in-the-web-ui}

### Overview

Most day-to-day tuning happens in the **Settings** area of the web UI rather than in the container's `.env`. From here you manage users and roles, host groups, agent update cadence, server-level toggles, branding, integrations, and authentication providers. Settings are stored in the database and the server re-reads them on every request (with a brief in-memory cache for hot paths), so most changes take effect without restarting the container.

> **Env vars beat DB values.** When the same setting is present both as an environment variable and as a Settings UI value, the environment variable wins. The Environment page shows a yellow ".env" source badge on those variables, marks them **Set in .env**, and does not let you edit them there, because a database value would be ignored. See PatchMon Environment Variables Reference for the full priority model.

This page is the map of the Settings area: what each page does, which permission unlocks it, and which deeper chapter to read if you need more detail.

---

### How to reach Settings

Click **Settings** in the **System** section of the left sidebar, or go directly to `/settings`. **Automation**, the page of scheduled background jobs, is under **Settings > Server** (its address is still `/automation`, and the sidebar shows the settings menu while you are on it); it is listed for roles that can view hosts, packages or reports, and not on PatchMon Cloud. **Last Run** and **Next Run** are in the organisation's time zone, which is named above the list where it differs from yours. Daily jobs run at a fixed time in UTC, whatever that time zone is. The `/settings` address takes you to the first settings page you can use: **Server URL** if you have `can_manage_settings` (**Branding** on PatchMon Cloud), **Users** if you can view users, **Host Groups** if you can manage hosts, and **My Profile** otherwise.

While you are in Settings, the left sidebar shows the settings menu in place of the main menu, and settings pages use the full width of the screen. To leave Settings, click **Main Menu** at the top of the sidebar: it takes you back to the page you were on before you opened Settings, or to the Dashboard. Each section of the settings menu opens and closes with its heading; the section holding the page you are on starts open, and PatchMon remembers which sections you open or close in this browser. The heading of the section that contains the current page is highlighted, whether the section is open or closed. When the sidebar is collapsed to icons, each section shows as one icon: it opens the page you are on if you are already in that section, and otherwise the section's first page. On a phone, the settings menu is in the slide-out sidebar (open it with the menu button at the top left). Search stays available from anywhere with **Cmd+K** or **Ctrl+K**.

The settings menu groups pages into four sections, and only shows the pages your role can use:

1. **Users**: your own profile (everyone), users and roles, and social/SSO authentication
2. **Hosts**: host groups (`can_manage_hosts`) and agent update behaviour
3. **Integrations**: API integrations (auto-enrolment tokens), AI Terminal, calendar feeds, and AI assistants (MCP) where the server has it enabled
4. **Server**: server URL, environment variables, branding, server version, metrics, automation, licence, billing and support

Some pages with more than one part, such as **Users** and **Roles** or **Agent Updates** and **Agent Version**, also show those parts as tabs in the top header.

Some items only appear depending on your deployment. For example, **Server URL**, **Environment**, **Server Version** and **Metrics** are only shown on the self-hosted version. **Roles**, **Branding** and **AI Terminal** are part of every edition, including Community.

---

### Settings Pages: Quick Reference

| Page | Path | Purpose | Required permission |
|---|---|---|---|
| Users | `/settings/users` | Create, edit, and disable accounts | `can_view_users` / `can_manage_users` |
| Roles | `/settings/roles` | Create and edit custom RBAC roles | `can_manage_settings` |
| My Profile | `/settings/profile` | Your own name, email address, look of the app, password, two-factor authentication, sessions, trusted devices and connected accounts | Any authenticated user |
| Discord Auth | `/settings/discord-auth` | Configure Discord OAuth sign-in | `can_manage_settings`, and `can_manage_superusers` for everything but the button text |
| OIDC / SSO | `/settings/oidc-auth` | Configure OpenID Connect single sign-on; on PatchMon Cloud, also the **Continue with your PatchMon account** switch | `can_manage_settings` |
| Host Groups | `/settings/host-groups` | Organise hosts into groups for policy and visibility | `can_manage_hosts` |
| Agent Updates | `/settings/agent-config` | Update interval, package cache refresh, automatic agent updates, apt download retries, uninstall commands | `can_manage_settings` |
| Agent Version | `/settings/agent-version` | Check and manage bundled agent binary versions | `can_manage_settings` |
| API integrations | `/settings/integrations` | Auto-enrolment tokens, Proxmox LXC, getHomepage, etc. | `can_manage_settings` |
| AI Terminal | `/settings/ai-terminal` | Configure AI provider for SSH terminal assist | `can_manage_settings` |
| AI assistants (MCP) | `/settings/mcp` | Let AI assistants such as Claude connect to PatchMon; clients and activity. Shown only when the server has MCP enabled | `can_manage_settings` |
| Calendar feeds | `/settings/calendar` | Allow calendar subscriptions and set the highest detail level a feed may use; list and delete the feeds of users your role covers | `can_manage_settings` for the settings, `can_manage_users` for the feed list |
| Server URL | `/settings/server-url` | Protocol, host, and port agents use to connect back | `can_manage_settings` |
| Environment | `/settings/environment` | Read and edit server environment variables from the UI | `can_manage_settings` |
| Branding | `/settings/branding` | Upload custom logo and favicon | `can_manage_settings` |
| Server Version | `/settings/server-version` | Show the running version; check for updates | `can_manage_settings` |
| Metrics | `/settings/metrics` | Usage telemetry, on by default; switch it off here | `can_manage_settings` |
| Licence | `/settings/licence` | Edition, licence status, limits and usage; add, renew or remove a licence | `can_manage_license`; on PatchMon Cloud also `can_manage_billing` |
| Billing | `/settings/billing` | Your plan and hosts used, with buttons that open plans, packs, payment methods and invoices in the PatchMon client portal; on PatchMon Cloud also your payment method and invoices, where connecting your PatchMon account is available | `can_manage_billing` |
| Support | `/settings/support` | What support your plan includes, a button to raise a request in the client portal, or your tickets where that is available on PatchMon Cloud, documentation and Discord | `can_use_support` |

Notifications, alert channels, alert settings, and patch management policies live outside the Settings area in 2.0, see [Where alerts and patch policies live](#where-alerts-and-patch-policies-live) below.

---

### User Management

#### Users

**Path:** `/settings/users`

Central directory of all PatchMon accounts. From here you can:

- Create new users (local username/password or OIDC-matched)
- Assign a role (`superadmin`, `admin`, `host_manager`, `user`, `readonly`, or any custom role you've created)
- Reset a user's password (admin-initiated reset, not self-serve)
- Enable, disable, or delete an account
- See when each user last logged in

To let people create their own accounts, turn on **Enable user self-registration** under **User Registration Settings**. It is off by default and not available on PatchMon Cloud. Anyone who can reach the login page can then sign up and gets the default role.

#### Roles

**Path:** `/settings/roles`

The Roles editor is where custom roles are authored. A role is a named bundle of permission flags:

- `can_view_dashboard`, `can_view_hosts`, `can_view_users`, `can_view_packages`, `can_view_reports`, `can_view_notification_logs`, `can_view_calendar`, `can_subscribe_calendar`
- `can_manage_hosts`, `can_manage_users`, `can_manage_settings`, `can_manage_alerts`, `can_manage_notifications`, `can_manage_compliance`, `can_manage_patching`, `can_reboot_hosts`, `can_manage_policies`, `can_manage_approval_rules`, `can_manage_automation`, `can_manage_docker`, `can_manage_license`, `can_manage_billing`, `can_manage_superusers`, `can_manage_packages`
- `can_export_data`
- `can_use_remote_access` (SSH terminal)
- `can_use_support` (the Support page), on by default for a new role

There can be up to 200 roles, and the name of a new one can have up to 100 characters.

The `superadmin`, `admin` and `user` roles cannot be edited. The other two built-in roles, `host_manager` and `readonly`, can be edited like custom roles but cannot be deleted. The editor lets you create and edit additional roles alongside them and assign users to them, within the limits described under role escalation protection below.

#### My Profile

**Path:** `/settings/profile`

Your own account settings. Every authenticated user has access. The tabs in the top header:

- **Profile**: your username, email address and name. If your account is linked to SSO, these come from your identity provider and cannot be changed here. On a self-hosted server, **Subscribe** under **Email notifications** signs you up for emails about new releases and product updates; to unsubscribe, email support@patchmon.net. Below them is **Appearance**:
  - light or dark mode
  - **Interface style**: **Glass**, the default, with frosted panels, a softly moving colour backdrop tinted by your colour theme, and gentle motion, or **Classic**, the original look. In Glass, **Reduce motion** turns off its animations. Glass also respects your operating system's reduced-motion setting. Both are saved to your account, so they follow you between browsers
  - the colour theme
- **Password**: change your password (rate-limited; by default 5 attempts per 15-minute window). On PatchMon Cloud, an account that signs in only through the client portal sees **Set a Password** instead, with no current-password field, until it has a password. It needs a sign-in within the last 15 minutes (otherwise sign in again with **Continue with your PatchMon account**; within 20 minutes you come back to this page, also when the sign-in opens in a new tab) and your authenticator code if two-factor authentication is on; setting it signs you out on your other devices, as a password change does. The dashboard reminds you to do this: see [Set a Backup Password](#backup-password)
- **Multi-factor**: turn two-factor authentication on or off, and regenerate backup codes. Not shown if your account is linked to SSO
- **Sessions**: where you are signed in. End one session, or all the others with **Revoke All Other Sessions**
- **Trusted devices**: devices that skip the two-factor code. Forget one, or all of them. Not shown if your account is linked to SSO
- **Connected accounts**: link or unlink Discord
- **Connected applications**: AI assistants you connected to PatchMon. Shown only when the server has [MCP](#ai-assistant-access-mcp) enabled

Password policy rules are live: you cannot save a password that fails the server's policy. Spaces at the start or end of a password are ignored, both when it is set and when you sign in, and the policy is checked on the password without them. See PatchMon Environment Variables Reference: Password Policy.

#### Discord Auth

**Path:** `/settings/discord-auth`

Configure a Discord application as a sign-in provider. Each user can link their Discord identity from their profile page; once linked, they can sign in via the Discord button on the login page instead of typing a password. A user who has two-factor authentication on is asked for their code after Discord, unless they chose to remember the device.

Turning Discord sign-in on or off, and changing the client ID, client secret or redirect URI, needs `can_manage_superusers` as well as `can_manage_settings`, because these settings decide who Discord can sign in. The button text needs only `can_manage_settings`. A refused change shows the reason and saves nothing.

To link Discord, a user opens **My Profile**, then **Connected accounts**, and clicks **Link** next to Discord. PatchMon asks for their current password, and also for the code from their authenticator app if two-factor authentication is on, and then sends them to Discord. An account without a password is asked only for the code, and an account with neither goes straight to Discord. A user who signs in with SSO but also has a PatchMon password is asked for that password; if they do not know it, an administrator can [reset it](#resetting-a-users-password), which signs them out, and they then sign in with SSO again and use the new password to link Discord. The user must have signed in during the last 15 minutes; if not, PatchMon asks them to sign in again first and brings them back to the page.

> Resetting a user's password does not remove a linked Discord account. After a suspected compromise, reset the password and then unlink Discord, as described in [Resetting a User's Password](#resetting-a-users-password).

Discord Auth is intentionally less feature-rich than OIDC SSO. There is no group-to-role mapping and no enforced-SSO mode. If **Enable user self-registration** is on in **Settings > Users**, anybody who signs in with Discord and has no PatchMon account gets a new one with the default role. With it off, and always on PatchMon Cloud, Discord only signs in people who already have an account. Use Discord for communities and small teams; use OIDC SSO for everything else.

When **Disable local auth** is on in **OIDC / SSO**, Discord sign-in is turned off as well, so SSO is the only way in. The Discord button is hidden, and Discord logins are refused before any account is created. Users can still link a Discord identity to their profile, but cannot sign in with it until local authentication is enabled again.

#### OIDC / SSO

**Path:** `/settings/oidc-auth`

Full OpenID Connect configuration: issuer URL, client ID and secret, redirect URI, scopes, button text, auto-provisioning, group-to-role mapping, and enforced-SSO toggle. When SSO is configured through `OIDC_*` variables, a **Load from .env** button copies those values into the database. Until you remove the variables from `.env`, they still win over what you save here.

The toggles at the top of the page that control password sign-in:

- **Disable local auth**: once SSO is fully configured, the login page shows only the SSO button and the server refuses password sign-in and self-service signup. On PatchMon Cloud it also blocks **Continue with your PatchMon account**, so PatchMon refuses to turn it on (or to turn SSO on while it is set) until at least one active superadmin has signed in with SSO: otherwise an instance whose superadmins use only the client portal would have no way in. If the stored client secret can't be decrypted with the server's encryption key (for example after the operator changes `AI_ENCRYPTION_KEY`), PatchMon treats SSO as not configured, so password sign-in and, on PatchMon Cloud, **Continue with your PatchMon account** work again and admins aren't locked out. Enter the client secret again to restore SSO. On PatchMon Cloud, while **Disable local auth** is on and no active superadmin has signed in with SSO, PatchMon refuses the secret: turn **Disable local auth** off, enter the secret, sign in with SSO as a superadmin, then turn it back on. See [SSO stops working after the encryption key changes](https://patchmon.net/docs/patchmon-operator-guide#sso-after-encryption-key-change) in the operator guide.
- **Superadmin password login if SSO is down**: only matters while **Disable local auth** is on. Off by default. When on, superadmins who have two-factor authentication set up can sign in with their PatchMon password while your identity provider cannot be reached (a network failure, or the provider returning a server error). Nobody else can. Each such sign-in raises a `sso_fallback_login` event. Changing this setting needs the Manage Superusers permission. Anyone who can cut PatchMon off from your provider and holds a superadmin's password and second factor can get in this way, so only enable it if that risk is acceptable. See [Password Login When the SSO Provider Is Unreachable](https://patchmon.net/docs/patchmon-operator-guide#sso-provider-unreachable-password-login) in the operator guide.

On PatchMon Cloud, connecting your own identity provider depends on your plan. If your plan does not include it, this page shows a notice and its settings cannot be changed. Sign-in through a provider that is already set up keeps working, and you can still switch SSO off, but you cannot change it or switch it back on. Discord sign-in is not affected. On PatchMon Cloud, `superadmin` as the default role counts as `user`: to make somebody a superadmin through SSO, use the superadmin group. On a self-hosted server SSO is always available. See [SSO on PatchMon Cloud](https://patchmon.net/docs/patchmon-operator-guide#sso-on-patchmon-cloud) in the operator guide.

On PatchMon Cloud the page also starts with a **PatchMon account sign-in** panel. Its **Continue with your PatchMon account** switch is on by default: the sign-in page then shows a **Continue with your PatchMon account** button, which signs users in with the account they use for the client portal (see [Signing In with Your PatchMon Account](#signing-in-with-your-patchmon-account)). **Open PatchMon** in the client portal starts this sign-in by itself, so users arrive signed in; if it is cancelled or fails, they see the normal sign-in page. Turning the switch off hides the button and refuses any sign-in that has already started from the client portal. Only a superadmin can change it; anyone else who can open this page sees it read-only. The button is never offered while **Disable local auth** is on, whatever the switch says. The panel is not shown on a self-hosted server, and is not affected by whether your plan includes your own identity provider. PatchMon refuses to turn the switch off while no active superadmin could sign in another way (with SSO, or with a PatchMon password while **Disable local auth** is off), with the message "Sign-in through the client portal cannot be turned off while no active superadmin could sign in another way. Connect a superadmin to SSO first, or set a PatchMon password for one if local authentication is not disabled."

For a step-by-step walk-through (Authentik, Keycloak, Entra ID, Okta), see Setting up OIDC SSO.

---

### Host Management

#### Host Groups

**Path:** `/settings/host-groups`

Groups are the primary way to organise hosts for patching policies, alert routing, and dashboard filtering. Each host can belong to many groups; groups are purely organisational (no hierarchy, no nesting) and are referenced by name from policies, scheduled reports, and notification routes.

#### Agent Updates

**Path:** `/settings/agent-config`

Controls how and when PatchMon agents talk to the server and update themselves. Each setting has its own card. **Save and deploy** below the cards saves them all, and connected agents get the new interval, refresh and apt settings straight away.

- **Agent Update Interval (minutes)**: how often agents perform a check-in (default: 60 minutes). Choose a preset, use the slider or type the minutes: a number between two allowed intervals moves to the nearest one when you leave the box. From v2.0.3 each tick is a hash-gated check-in: the agent ships content hashes per section, and the server only requests full content for sections whose hash has changed. Steady-state cycles are a few KB instead of a few MB.
- **Host Package Cache Refresh**: whether agents refresh the host's package lists, as `apt update` does, before they collect package data. **Refresh every time** is the default and the most accurate. **Refresh if stale** refreshes only when the lists are older than the **Maximum cache age** you set. **Don't refresh** relies on the host's own update schedule, so the data may be old. The choice is meant for apt hosts. Other package managers refresh in their own way; there, only **Don't refresh** changes anything, and only on dnf, yum and zypper hosts where the agent runs as the `patchmon` user.
- **Enable Automatic Agent Updates**: the master switch for automatic agent updates. Each host also has its own switch, on the host's page and in the hosts list. If you turn a host's switch on while the master switch is off, PatchMon asks whether to turn on both.
- **Disable apt download retries**: on by default. On apt-based hosts (Debian, Ubuntu and derivatives) running agent 2.1.8 or later, PatchMon patch runs call `apt-get --with-new-pkgs upgrade` (`apt-get dist-upgrade` on Proxmox) and `apt-get --only-upgrade install` with `-o Acquire::Retries=0`, so apt does not retry a failed or redirected download. This protects patch runs against CVE-2026-109518; you still need to update `apt` itself. Turn it off only if your mirrors are unreliable: with retries off, a transient download failure fails the patch run instead of being retried. Connected agents receive a change straight away and every agent picks up the current value when it starts, replacing any per-host `apt.disable_retries` in `config.yml`. `apt-get update`, dry runs and manual or unattended-upgrades runs are not affected. The compliance scanner install always runs with retries off, whatever this setting says. On Univention Corporate Server, **Patch all** runs `univention-upgrade`, which this setting does not cover; patching selected packages is covered.

The **Agent Uninstall Command** card at the bottom has the commands that remove the agent from a host, with your server's address filled in. Choose **Linux / macOS / Unix** or **Windows**. On Windows, **Standard Removal** keeps the configuration and logs, and **Complete Removal** deletes them too. See [Agent Removal](https://patchmon.net/docs/patchmon-operator-guide#agent-removal) in the operator guide.

#### Agent Version

**Path:** `/settings/agent-version`

See the agent version bundled with this server and the latest release. **Check for Updates** at the top right only checks: the agents come with the server image, so upgrade the server to get newer ones. Agents then pick up the new version through auto-update. No manual distribution is needed.

From agent 2.1.4, each host's page also shows a **Config Version** next to the agent version. An upgraded agent updates its `config.yml` to the new release when it restarts, so the two match once the host has reported after the upgrade. See [Overview](#host-overview).

See Managing the PatchMon Agent for how agents consume this information.

---

### Integrations

#### API integrations

**Path:** `/settings/integrations`

Auto-enrolment tokens and per-integration API credentials:

- **Auto-enrolment tokens**: tokens that let enrolment scripts register new hosts without a human in the loop. Each has a daily host limit, and can have an expiry date, allowed IP addresses and one default host group. A token is for Proxmox LXC containers or for direct hosts.
- **Scoped credentials**: for scripts and other tools that use the Integration API. You choose what each may read and change, and which host groups it can reach. A credential with **Create** under **Hosts** can add hosts, up to its own daily limit. One with **Run** under **Patching** or **Reboot** under **Reboots** can start patch runs and reboots. See [Integration API Documentation](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-documentation).
- **GetHomepage keys**: for the dashboard widget. They only read its numbers.

Neither of these works with the enrolment scripts; create an auto-enrolment token for that.

Most permissions of a scoped credential work only while the user who created it is active and their role still has the matching permission. Before you disable a user or change a role, check which scripts use credentials that this user created.

When you disable or delete a credential, the patch runs and reboots it started that are still waiting do not start. The same applies when it expires or loses the scope, when its owner is disabled, deleted or loses the permission, and when the host leaves its host groups. Runs that a person approved go on.

Creating any of them raises the **API credential created** alert (`api_credential_created`), which appears on the Alerts page by default. Everyone who can see the Alerts page (`can_view_reports`) can read in it the new credential's scopes, allowed IP addresses, the names of its host groups and who created it, also without `can_manage_settings`. See [Alert types](#alerts-overview).

##### macOS configuration profiles {#macos-configuration-profile}

On the **Auto-enrolment (direct)** tab you can download a macOS configuration profile (`.mobileconfig`) for a direct host token (other token types are refused), to deploy through your MDM (Jamf, Intune, Kandji and similar) together with `PatchMonAgent.pkg`. Macs with the profile enrol themselves with that token when the agent starts. The profile also pre-approves the agent's background service, so users do not get a prompt they could decline.

PatchMon stores only a hash of a token's secret, so the profile can only be built while you have the secret:

- **When you create a token**, the confirmation that shows the secret has a **macOS configuration profile** section. Click **Download macOS profile**.
- **For an existing token**, click **macOS profile** on the token's row, paste the secret you saved when the token was created into **Token secret**, and click **Download macOS profile**. PatchMon checks the secret against the token and does not store it. A wrong secret, or an inactive or expired token, is refused.

If the secret has been lost, create a new token.

**Lock enrolment.** Above the download button is a **Lock enrolment** checkbox, ticked by default. A profile downloaded with it ticked stops local administrators re-enrolling the Mac with another server or uninstalling the agent with PatchMon's tools, until the profile is removed through your MDM. A Mac that is not enrolled yet can still enrol, but only with the server in the profile. Untick it if local administrators should stay free to move or remove the agent. The lock blocks PatchMon's own commands, not someone with root who deletes the agent's files by hand, so pair it with the **Host re-enrolled** and **Host agent down** alerts. The Operator Guide section *Enrolment lock* lists exactly what it blocks.

**The profile contains the auto-enrolment secret, and any local user on a managed Mac can read it.** Treat the profile as a credential. The worst case is rogue host enrolments, up to the token's limits, until you disable or delete the token; existing hosts cannot be taken over with it. Use a dedicated token for macOS and set **max hosts per day**, an **expiry** and **allowed IP ranges** on it.

The profile uses the server URL from **Settings → Server URL** and your **Ignore SSL self-signed** setting. Requires `can_manage_settings`.

#### AI Terminal

**Path:** `/settings/ai-terminal`
**Requires:** `can_manage_settings`

Configure the AI provider used by the in-browser SSH terminal's assist feature. Supported providers: OpenAI, Anthropic, Google Gemini, OpenRouter. Credentials are encrypted at rest using `AI_ENCRYPTION_KEY` (see Environment Variables Reference). Save the key first, then use **Test Connection** to confirm it works.

#### AI assistants (MCP)

**Path:** `/settings/mcp`
**Requires:** `can_manage_settings`

Lets users connect AI assistants such as Claude and Claude Code to PatchMon, controls whether they may patch, and lists clients and activity. The page appears only when the server operator has set `MCP_ENABLED=true`. See [Chapter 26: AI Assistant Access (MCP)](#ai-assistant-access-mcp).

#### Calendar feeds

**Path:** `/settings/calendar`
**Requires:** `can_manage_settings` for the two settings below, `can_manage_users` for **All feeds**

Controls whether users can subscribe to their PatchMon calendar from an external calendar app. A subscription copies PatchMon data onto the calendar provider's servers (Google, Microsoft, Apple) and onto every device that syncs that calendar, so decide how much of it you are happy to leave your install.

- **Allow calendar subscriptions** (on by default): turning it off stops every feed straight away. Feeds are kept, and work again if you turn it back on.
- **Highest detail level allowed** (Minimal by default): **Minimal** feeds carry the event type, the policy or group name, the time, the host count, the status and a link. **Full** also allows host names and run notes. Users choose a level per feed, up to this limit.

These are stored in the database for this PatchMon instance.

**All feeds** lists the feeds of every user whose role holds no permission you lack, apart from the two calendar permissions, with their owner. Delete one to stop it straight away. See [Calendar and Subscriptions](#calendar).

---

### Server

#### Server URL

**Path:** `/settings/server-url`
**Hidden on:** PatchMon Cloud

Three fields (protocol, host, port) that together define the base URL agents use to reach the server. This is the same URL the first-time setup wizard asked you to confirm, persisted in the database so the UI can generate correct install commands for every new host you add.

If you change the URL later, existing agents keep using whatever URL they were installed with; only new agents pick up the change. Rerun the install command on any host you want to retarget.

#### Environment

**Path:** `/settings/environment`
**Requires:** `can_manage_settings`

New in 2.0: every tunable environment variable that can be safely changed at runtime is listed here with its **effective value**, **source** (env / database / default), **default**, and a one-line description. Editable variables have an **Edit** button; sensitive or bootstrap-only variables (like `DATABASE_URL`, `JWT_SECRET`, `REDIS_PASSWORD`, `AI_ENCRYPTION_KEY`, `SESSION_SECRET`) show **Configure via .env** and must still be changed in `.env`.

A variable that would normally be editable but already has a value in `.env` (or the container environment) shows **Set in .env** instead of an Edit button. The `.env` value takes priority, so anything saved here would be ignored. To change it, edit or remove it in `.env` and restart the server. If the database also holds a value for it, the row says the database value is ignored and a **Misconfiguration detected** banner appears at the top of the page. The stock Docker `env.example` sets `CORS_ORIGIN`, so on a default Docker install that variable is managed in `.env`.

Variables are grouped by category: Database, Server, Logging, Authentication, Password policy, Server performance, Rate limits, Redis, Encryption, Deployment, Patching, Reporting.

When you save a value, the UI writes it to the database, reloads the table so it shows the value the server resolved, and shows the server's confirmation. Most settings take effect straight away and the confirmation says "Saved. The new value is in effect." Settings that are wired in at startup (`CORS_ORIGIN`, `ENABLE_LOGGING`, `LOG_LEVEL`, `ENABLE_HSTS`, `DB_TRANSACTION_LONG_TIMEOUT`) say "Saved. Restart the application for this change to take effect." instead; for those, run `docker compose restart server`.

> **Tip:** If you've been managing PatchMon from `.env` files for a long time and want to move configuration into the database, clear a variable from `.env` first, then change it here. Otherwise the env value keeps winning.

Full reference: PatchMon Environment Variables Reference.

#### Branding

**Path:** `/settings/branding`
**Requires:** `can_manage_settings`

Upload a custom logo and favicon. The assets are stored in the database and served via `GET /api/v1/settings/logos/{type}`, so they live through container restarts without a persistent volume. Both dark-mode and light-mode variants can be uploaded separately. The read path is public, so the login page can show your branding before the user authenticates.

Logos can be PNG, JPEG or SVG, up to 5 MB. SVG files are cleaned on upload: scripts, event handlers, embedded HTML, animation elements, external links and editor metadata (for example Inkscape or Illustrator data) are removed, and an SVG that is not well-formed XML is rejected with "Invalid SVG file". If your logo looks different after uploading, export it again as a plain SVG.

#### Server Version

**Path:** `/settings/server-version`
**Hidden on:** PatchMon Cloud

Shows the running PatchMon server version, the latest upstream version (checked daily by the `version-update-check` automation job, see Background jobs and automation), and a manual "Check for updates" button. It does not perform the upgrade. To upgrade, PatchMon is a container-image swap (see Installing PatchMon Server on Docker).

The **Show GitHub Version / Release Notes on Login Screen** toggle controls the release panel on the login page. When the installed version is older than the latest release, the panel shows both, labelled **Installed version** and **Latest version**. Turning it off also stops the login page from revealing the installed server version to anyone who is not signed in.

#### Metrics

**Path:** `/settings/metrics`
**Hidden on:** PatchMon Cloud

Usage telemetry, on by default. PatchMon sends a small heartbeat (server version, number of hosts and a random instance ID) to the upstream metrics endpoint once a day. The instance ID is created the first time somebody opens this page; until then nothing is sent. You can turn this off, regenerate your instance ID, or send a one-off payload immediately. See [Metrics and telemetry](#metrics-and-telemetry) for exactly what is sent.

#### Licence {#licence}

**Path:** `/settings/licence`
**Requires:** `can_manage_license` (**Manage licence**), or on PatchMon Cloud `can_manage_billing`

Shows which edition this server runs, the licence status, its limits and usage, and which modules are on. From here you add, renew or remove a PatchMon PRO licence.

**What Community includes.** Without a licence PatchMon runs as **Community**: monitoring, patching and host policies, compliance scanning, Docker, the SSH terminal and AI assist, AI assistant access (MCP), alerts and notifications, custom roles, branding, SSO, reports, the API and integrations. Community has no host limit.

**PRO modules.** The **macOS agent** and **CVE scanning** come only from a licence that includes them. On a new install, CVE scanning also stays off until you turn it on in **Host Policies**; the steps are under *Vulnerabilities (PatchMon PRO)* in [Host Detail Page](#host-detail-page). Without an active macOS module, PatchMon does not enrol Macs, serve the macOS agent or installer package, issue macOS enrolment codes or configuration profiles, or start patch runs on Macs. Those requests are refused with HTTP 402. Auto-enrolment refuses a Mac straight away, because the agent and the enrolment script report the operating system when they enrol. A host added any other way is refused when its first report shows it is a Mac; it stays in the host list as pending until you delete it. PatchMon does not start patch runs, including queued and scheduled ones, on a host whose last report or check-in the licence refused.

**Licence in the main menu.** The left sidebar shows only the logo; your edition is shown by **Licence** in the **System** section of the main menu, which opens **Settings > Licence**. Next to the word it names your edition: **Community** when there is no licence, **Registered** for the free registered licence (Community Registered), **PRO trial** during a trial, **PRO** for a licence without a name that holds a PRO module, otherwise the licence's own name; on PatchMon Cloud your licence's label, such as **Cloud Free** or **Cloud Pro**, or **Cloud** when it has none. A long name is cut short with an ellipsis. Under it, a status appears only when it needs attention: **Trial: N days left** (amber in the last 7 days), **Expires in N days** (for an online licence, only once the licence service reports that the term is ending, so a licence that renews automatically never shows it; for an offline licence file, in its last 30 days; red in the last 7 days), **Grace: N days left** (red) when an offline licence file has ended and is in its grace period, **Over limit** (red), **Trial ended** (red) when a trial has ended, and **Read-only** (red) when a licence has become read-only. The item has no payment status. When the sidebar is collapsed, the item is an icon with a small amber or red dot for a warning; hover over it for the edition and status. The item is shown to everyone who can see **Settings**. For users who can open the Licence page (`can_manage_license`, or on PatchMon Cloud also `can_manage_billing`) it is a link; for everyone else it is plain text showing the edition. Only `can_manage_license` sees the status, because it comes from the licence status, which needs that permission.

**A server that an IT provider looks after.** If this server has joined a provider's fleet and has no working licence of its own, the page says **Managed by** and the provider's name, and shows no plans or offers. The menu says **Managed**. See the Operator Guide, [Joining your IT provider's fleet](https://patchmon.net/docs/patchmon-operator-guide#fleet-join-code).

**macOS options without a licence.** When macOS is not licensed, the macOS options in **Add Host**, the host credentials window and **Integrations** stay visible with a **No licence** badge. Pressing one opens **Settings > Licence** for licence managers. Anyone else sees a message asking them to contact an administrator.

On a self-hosted install the page has these parts.

**Status bar** (top). The licence status (**Community**, **Active**, **Trial** with days left, **Grace period**, **Read-only** or **Not valid**), the name of your licence (for example **Community Registered** or **Pro**), how many hosts were active in the last 30 days, and the server's **Install ID** with a copy button. A licence is bound to this ID; the install fingerprint sent to the licence service also includes the Postgres cluster identifier, so restoring the database into a new Postgres cluster changes the fingerprint but not the install ID. On the right:

- **Apply licence** opens a dialog with three tabs:
  - **Licence key**: enter your licence key (`PMK1-...`) and click **Activate**. The server then renews the licence in the background. This needs outbound HTTPS from the server to the PatchMon licence service (by default `license.verify.patchmon.cloud`, port 443). If the server can't reach it, the dialog says why and what to change.
  - **Offline file**: for a server that has to stay offline. Click **Download licence request**, upload that file on this server's page in the PatchMon portal, then use **Upload licence file** to install the licence file you get back. See *Offline licence files* below.
  - **Claim code**: paste or type a claim code from the PatchMon portal and click **Install**. PatchMon shows what the code installs and asks you to confirm, as described below.
- **Buy PRO** takes you to the PatchMon client portal (see *Getting a licence from the portal* below). Once a licence is installed, this becomes **Manage in portal**, which opens the client portal in a new tab. During a trial, both show.

In the last 30 days of its term, an online licence that does not renew automatically shows a notice with the end date under the status bar. A trial always shows it; Community Registered never does. For a trial the notice also says when PRO features stop: CVE scanning, patching Macs and adding Macs. That is when the trial ends, or the later date in the notice if the trial has a grace period. Patching your other hosts carries on with no limit on hosts, CVE results you already have stay readable, and nothing is deleted. The server does not move to the free 25 hosts by itself: after the trial, register it for free in the client portal, or buy PRO.

When the licence is **Read-only** or **Not valid**, the page offers no prices or packs. **Refresh licence now** fetches a renewed online licence, **Apply licence** installs another one, and **Manage in portal** opens the client portal. When the licence's term has ended, there is more to choose from:

- **A trial whose term has ended**: **Buy PRO** takes you to the client portal to buy a licence for this server. **Register free** goes to the same place, to unlock CVE scanning and the macOS agent on 25 hosts for free.
- **A paid licence whose term has ended**: **Pay or renew** opens this licence's invoices in the client portal in a new tab, and PatchMon waits for the change as described under [Billing](#billing). The portal shows invoices only to your company's Primary or Billing contact. If that is not you, or the subscription was cancelled, use **Manage in portal**.

A licence can also turn **Read-only** before its term ends, for example when the server has not been able to reach the licence service. None of these buttons shows then: use **Refresh licence now**.

When the licence is **Not valid**, no plan is marked as yours in **Compare plans**.

**Suspended or revoked licences.** When the licence service refuses to renew a licence because it is suspended or revoked, the **Licence**, **Billing** and **Support** pages say so at the top, and **Suspended** or **Revoked** replaces the status or the name of your plan. Only users with `can_manage_license` see this. The notice gives the date PRO features stay on until, or says that they have stopped. Core features carry on, and nothing is deleted.

| Notice | Button |
|---|---|
| **Your licence is suspended** | **Open the portal**, where you can check your account |
| **Your licence has been revoked** | **Get a new licence**, which opens the client portal in the same tab |

On PatchMon Cloud a revoked licence is normally removed from the workspace, so that notice does not appear there. PatchMon Cloud accounts still paid by card through our previous payment provider see **Raise a request** instead of **Open the portal**. While the notice shows, the Licence page offers no other purchase. PatchMon asks the licence service again about once a day, and the notice goes when a renewal succeeds or another licence is installed. On your own server, **Refresh licence now** asks straight away. The Licence page also says so if this server's clock is wrong, if checks are failing and the licence has not renewed for more than 7 days, or if the licence is in use on another server. In that last case PatchMon stops asking by itself.

Under the status bar: the customer, the term end (not on a Community plan licence, which does not end), how long the current copy is or was valid and when it was last checked, the grace period left, the support your plan includes, in the same words as the [Support](#support-page) page (**Community support** when it has no paid support) and the end of your licence key. Other licence limits, such as **macOS agents** on a licence without the shared allowance, show as tiles. When online renewals are failing and the licence has not renewed for more than 7 days, a notice says so and gives the reason if PatchMon knows it. Warnings about the licence appear here too, including the over-limit notice: when the shared allowance is exceeded, the page says "Hosts with CVE scanning or macOS are over your licence's allowance: extra hosts aren't scanned. Add a pack to cover more." with a link to the PatchMon client portal.

**Unlock security on 25 hosts for free** (Community, a server with no licence). **Register free** registers the server, which unlocks CVE scanning and the macOS agent on 25 hosts; patching stays free on unlimited hosts.

**Security is unlocked on 25 hosts** (Community Registered). The number comes from your licence. **Add packs** opens the client portal in a new tab, where you can buy packs of 10 hosts.

**Compare plans**. One table with three columns, **Community**, **Community Registered** and **PRO**; your current one is marked **(you)** and highlighted. The rows are patching and automation (unlimited on all three), CVE scanning (locked, unlocked on 25 hosts with one scan a day, or packs of 10 hosts with unlimited scans), **CVE live updates** (No, No, Coming soon), **CVE lookups a month** (None, 100,000, or per your licence), the macOS agent (locked, unlocked on the same 25 hosts, or within your packs) and support. Each column ends with its action: **Register free** and **See prices** open the PatchMon client portal, which shows prices and PRO trials; PatchMon itself shows no prices. On a licensed install the current column also shows your usage, for example "18 of 40 hosts used" (in red when the allowance is exceeded), and **CVE scans per host per day** from your licence, for example "3 scans per host a day"; on Community Registered that reads "Free: one scan per host a day". On a licensed install the current column shows what this server has now instead of the general description: your licence's own numbers for CVE scanning and Macs, and your support. When the licence is **Read-only**, it shows what is left. On a licensed install the current column also shows the state of **CVE live updates** (**Coming soon** while your licence includes them but our CVE service does not offer them yet, then **On**; **Off** when your licence does not include them) and your monthly CVE lookups with their usage, for example **100,000** and "0 of 100,000 used" with the reset date, plus **Over by** and the amount when over (in red), **No monthly limit** when the licence has no monthly number, or **No usage reported yet** until the CVE service reports usage. Only opening a CVE's full record uses a lookup. Scans use none, so "0 of 100,000 used" is normal after a scan. The figure is updated each time the CVE service answers this server. When the lookups run out, a licence that refuses use over its limits gets no new full CVE records until the reset, and the CVE service can refuse scans too; hosts keep the results they already have (see *When the monthly CVE limit is reached* in [Host Detail Page](#host-detail-page)). Once a licence is installed, **See prices** opens the client portal's self-hosted setup page for this server's licence in a new tab, where you can change or add to it. On a phone the columns become stacked cards.

**Included usage** (only when the licence has allowances other than CVE lookups, which are in the table): allowances counted by another service, with the amount included, how much has been used, when it resets and how far over it is. A licence without a monthly number shows **No monthly limit**: usage is still counted and shown, but never runs out. Until the service reports usage, the page says **No usage reported yet**. PatchMon never blocks on these.

**Hosts with CVE scanning and macOS agents.** These are two separate figures, and a Mac with CVE scanning is in both. Most licences with a number of hosts share it between the two: the shared allowance, **Hosts with CVE scanning or macOS**, counts each host once, whether it is a Mac, has a CVE scanning place, or both. So the two figures can add up to more than the allowance shows as used. On PatchMon Cloud the page shows the allowance and both figures as tiles. On your own server the shared allowance is in **Compare plans**, without a separate **macOS agents** tile. A licence without a shared number, such as one with no limit on either, shows only the two figures, and the page does not mention a shared allowance.

Users with **Manage licence** also see **Unlock security on 25 hosts for free**, with a **Register free** button, as a banner on the dashboard of an unlicensed self-hosted install; **Dismiss** hides it for that user in that browser for 30 days.

**Getting a licence from the portal.** **Buy PRO**, **Register free**, **See prices** and, on the Billing page, **Register to connect** take you to the PatchMon client portal, where you sign in or create an account. The link carries this server's install ID, the address you opened PatchMon at, so the portal can send you back, and the number of hosts active in the last 30 days and of enrolled macOS agents, so the portal can size the licence. Trials of PRO start in the portal. When you choose **Connect my server** in the portal, it returns you to **Settings > Licence** and the licence installs automatically. If you started from another browser tab or window, or reconnect a server from the portal, PatchMon first asks you to confirm. The dialog names the plan and the licensee, for example **Install the Pro licence for Example Ltd?**. When the server already holds a licence, it also says **This replaces your current licence** with that licence's plan and licensee. Only click **Install** if you started this from the PatchMon portal just now; otherwise click **Cancel** and nothing changes. If the link cannot be used, PatchMon shows why and offers no **Install** button. If your session has expired, sign in again and PatchMon returns you to **Settings > Licence** to finish. A link works once and expires: if it has expired or was already used, go back to the portal and choose **Connect my server** again. If PatchMon is on an http address, the portal shows a code to paste into **Apply licence**, **Claim code** instead of sending you back.

**If this server can't reach the licence service.** When you click one of these buttons, PatchMon first checks whether the server can reach the licence service. The check takes 5 seconds at most and runs only when it is needed, never in the background. If the server can't reach it, PatchMon says so before you leave, with the reason, what to change and the address that CVE scanning needs as well. **Continue to the portal** goes there all the same, and **Stay here** closes the message.

The server needs two outgoing connections, both https on port 443. PatchMon names the addresses your server is set up to use; these are the defaults:

| Address | What it is for |
|---|---|
| `license.verify.patchmon.cloud` | The licence: installing and renewing it |
| `api.cve.ms` | CVE scanning |

If the server can't reach the licence service, PatchMon says one of these:

| What PatchMon says | What to do for the licence |
|---|---|
| Contact with the licence service is turned off on this server | Allow outbound HTTPS to `license.verify.patchmon.cloud`, port 443, then remove `PATCHMON_LICENSE_ONLINE` from the server's environment and apply the change (`docker compose up -d server`; a plain restart keeps the old values) |
| `PATCHMON_LICENSE_SERVER_URL` is set to an address this server can't use | Allow outbound HTTPS to `license.verify.patchmon.cloud`, port 443, then remove `PATCHMON_LICENSE_SERVER_URL` from the server's environment and apply the change (`docker compose up -d server`; a plain restart keeps the old values) |
| This server got no answer | Allow outbound HTTPS to `license.verify.patchmon.cloud`, port 443. If a proxy is the only way out of your network, set `HTTPS_PROXY` in the server's environment (for example `HTTPS_PROXY=http://proxy.example.com:3128`) and apply the change; if it is set already, check that the proxy works. It applies to the server's other https connections too, so list internal addresses it should reach directly in `NO_PROXY` |
| This server doesn't trust the certificate it gets | Exclude the address from HTTPS inspection for this server |
| The certificate isn't valid at this server's date and time | Check the server's clock |
| The licence service isn't working right now | Wait a few minutes |

If you come back from the portal and the licence can't be installed, the Licence page says **Your licence is registered, but it couldn't be installed on this server**, with the same advice. Your browser tab keeps the portal's code, also when you reload the page. When the connection works, click **Try again**. If the licence on this server has changed in the meantime, PatchMon drops the code and replaces nothing. Signing out forgets the code too. The code lasts only a short time, normally 10 minutes: if it has expired, go back to the portal and choose **Connect my server** again. **Dismiss** forgets the code. If the server has to stay offline, the same notice shows the steps for an offline licence file; see *Offline licence files* below.

On a self-hosted install, the first-time setup wizard offers the same plan table in its last step, **Activate**; see the Operator Guide, *First-Time Admin Setup*.

On PatchMon Cloud the page keeps its simpler layout: the status card, included usage and a **Modules** table listing each module with **On**, **Read-only** or **Locked** and where it comes from. On **Cloud Free** it also shows how many hosts your plan includes and **Add packs**. A role with `can_manage_billing` but not `can_manage_license` sees only the name of the plan, **Add packs** on Cloud Free, and a link to **Billing**.

**Refresh licence now**, shown for an online licence, fetches the current licence from the licence service straight away instead of waiting for the daily renewal. Use it after your licence has been changed, for example when a trial becomes a paid licence: the server keeps its activation, so there is no key to enter.

**Remove licence**, a small link at the bottom of the **Apply licence** dialog (shown only when the licence can be removed here), asks you to confirm, then turns the PRO modules off on this server; their data is kept and core features are unaffected. For an online licence it also releases the licence so you can activate it on another server. If the licence service cannot be reached, PatchMon offers **Remove from this server only**; you may need to contact us before using that licence elsewhere.

**Offline licence files.** An offline licence is a signed file (`.pmlic`) that PatchMon checks on its own, without contacting the licence service. It is for a server that has to stay offline, and covers the licence only. Offline files come with a paid licence, not with the free one.

1. In **Settings > Licence**, open **Apply licence > Offline file** and click **Download licence request**.
2. Send us that file without editing it, from any computer with internet access. If you bought the licence in the PatchMon client portal, a Primary or Billing contact uploads it on the server's page there, under **Offline licence file**, and ticks the box to switch the licence to offline files. Otherwise send it to your PatchMon contact.
3. We sign each file by hand, so it is not ready at once. When it is, download it from the same page, or use the file we send you. Portal customers get an email.
4. Back in **Apply licence > Offline file**, click **Upload licence file**. If the operator has set `PATCHMON_LICENSE_FILE`, there is no upload button: the operator replaces that file instead.

The file works only on the server that made the request. A request made with an older version of PatchMon may be refused: make a new one after you upgrade. A file lasts 12 months or until the licence's term ends, whichever is sooner. After an order for PRO or for extra packs in the client portal, the first file is a short one, because you can still withdraw from the order: it runs until 14 days after your last day to withdraw. Once that day has passed, we email you to send a new request, and that file covers the rest of the term. A file does not renew by itself, and it does not pick up changes to your licence: after a renewal or a plan change, repeat the steps with a new request. From 30 days before the file ends, users with `can_manage_license` see a notice on the Licence page asking them to get a new one, and **Expires in N days** under **Licence** in the main menu. If the licence's term ends within 30 days after the file, renew the licence first and then request the new file: a file made before the renewal cannot run past the end of the term, and none can be made once the term has ended. During the grace period the menu shows **Grace: N days left**. You can upload the new file before the old one ends or after it; it replaces the old one straight away. Uploading an offline file on a server with an online licence replaces the online licence, and activating a licence key replaces the file. A file that is past its end date and any grace period, has not started yet, was edited or damaged, or was made for another server is refused with the reason, and the licence you already have stays in place.

With an offline licence:

- The macOS agent and the licence's limits work as they do with an online licence.
- **CVE scanning** also needs a CVE service your server can reach and an API key for it, because the PatchMon CVE service does not accept offline licences. Without both, every scan fails and finds nothing, and the **Scans** tab shows why. Until your server operator sets `CVEAPI_API_KEY`, the Licence page says the key is needed; after that, until `CVEAPI_URL` is set, it says a server without internet access needs that too. See the Operator Guide, *18. Licensing*, *CVE scanning*.
- **CVE live updates** and the count of CVE lookups used are not available.
- PatchMon cannot tell which support plan you have, because the file does not say. Any support you bought still applies: raise a request in the client portal or email support@patchmon.net. The **Support** page shows both.

If the operator has set `PATCHMON_LICENSE_FILE`, the page shows **Supplied by PATCHMON_LICENSE_FILE** and the licence cannot be changed here. On PatchMon Cloud the page is read-only and says **Your licence is managed by PatchMon Cloud**. Payment is on its own page, [Billing](#billing). The **Licence** item in the main menu shows your licence's label, such as **Cloud Pro** or **Cloud Free**, or **Cloud** when the licence has no label. See the Operator Guide, *PatchMon Environment Variables Reference*, *18. Licensing*.

**When a licence ends.** After the expiry date a licence with a grace period keeps working until that period ends. A trial may have no grace period: its PRO features then stop as soon as it ends. After that, PRO modules turn **Read-only**: nothing is deleted and core features are unaffected, including patching on any number of hosts, and the licence's limits no longer apply. Macs that are already enrolled keep reporting, but new Macs cannot enrol and Macs cannot be patched. A Mac that has not reported for 30 days is treated like a new one when it comes back.

**Over a limit.** A licence never limits the core hosts of a self-hosted install, whatever the licence says: a trial or paid licence only adds PRO modules and their limits. Only PRO module limits, such as **macOS agents**, apply. When a module limit is reached, new hosts that would use that module are, depending on the licence, either refused with HTTP 402 (`module_limit_reached`) or accepted with a warning in the server log. Hosts already enrolled keep working either way, and the Licence page names the module limit you are over.

On PatchMon Cloud, your plan's host limit counts as a seat every host active in the last 30 days (a pending host counts from when it was created), plus any deleted machine that reported in the last 30 days. Re-enrolling a deleted machine within those 30 days does not take a new seat. A host that has not reported for 30 days (or a pending host older than 30 days) gives up its seat; when it reports again it needs a free seat, like a new host. Once the limit is reached, new hosts are refused with HTTP 402 (`host_limit_reached`) and hosts above the limit become **Read-only** (see below). Remove hosts you no longer use, or raise the limit.

**Read-only hosts.** On PatchMon Cloud, when the host limit is lower than the number of working hosts, for example when a trial ends and the plan's allowance drops, PatchMon keeps the hosts that were enrolled first, up to the limit, and makes the rest read-only, starting with the most recently enrolled. Two hosts enrolled at the same moment are ordered by host ID. Self-hosted installs never have read-only hosts, with or without a licence; any left from an earlier version return to service at the next check.

- A read-only host stays in the Hosts list with the data from its last accepted report. It shows a **Read-only** badge in place of its connection and reporting status, and its Host Detail page says so in a banner.
- PatchMon accepts no reports, check-ins, Docker, compliance or CVE scan data from it, closes its agent connection, and refuses patch runs, scans, reboots, SSH terminal sessions and other commands for it. It raises no **Host agent down** alert.
- The agent stops contacting the server on its schedule: after a refusal it waits for the time the server asks (6 hours) before trying again, instead of retrying every check-in. Agents older than this release keep retrying at their normal interval and are refused each time.
- Users with **Manage licence** and **View Hosts** see a banner on every page with the number of read-only hosts.

A read-only host returns to service by itself, earliest enrolled first, as soon as there is room: when the limit is raised, or when working hosts are deleted. Deleting a host frees its place for a read-only host straight away. The server checks this when a host is added or deleted, when the licence changes, and every 15 minutes. The agent then comes back at its next attempt, within 6 hours; to bring it back at once, restart the agent service on the host. Deleting a read-only host and enrolling it again does not move it ahead: it counts as the newest host.

A host that had given up its seat by not reporting for 30 days, and reports again while the limit is full, also becomes read-only and waits its turn in the same way.

**Removal of read-only hosts.** If the operator has switched it on (see the Operator Guide, *18. Licensing*; it is off by default), a host that has been read-only for 30 days is deleted with all its data, and the banner and the host's page show the date. Each removal is written to the audit log as `license.read_only_host_removed`. A host that returns to service before then is not removed, and the 30 days start again if it becomes read-only later.

#### Billing {#billing}

**Path:** `/settings/billing`
**Requires:** `can_manage_billing` (**Manage billing**)

Shows the name of your plan beside the page title, with **Open portal** on the right, and below them a **Plan** card and a card for your payment method and invoices. Prices, invoices and card details are in the PatchMon client portal. On PatchMon Cloud, your payment method and invoices can also appear on this page if connecting your PatchMon account is available: see [Billing details in PatchMon](#billing-details-in-patchmon). Portal buttons open in a new tab.

| Your plan | What the **Plan** card shows |
|---|---|
| Community, not registered | There is no card. **Register to connect** registers this server for free, as **Register free** does on the Licence page, and **See prices** opens the prices. Both need `can_manage_license` as well; without it, the page says that someone who can manage the licence needs to register the server first |
| Community Registered | The plan and **Buy packs** |
| Trial on your own server | **Trial in progress**, the days left and the end date. Users who also have `can_manage_license` see **Buy PRO** |
| Any other self-hosted licence | The plan and the date the licence term ends |
| A licence that is read-only or not valid | **Not active**, and the label **Licence not active** beside the page title. When a trial's term has ended the card says **Trial ended**, and users who also have `can_manage_license` see **Buy PRO** |
| A suspended or revoked licence, for users with `can_manage_license` | The plan, with no purchase. A notice above it says what to do (see [Licence](#licence)) |
| Cloud trial | **Trial in progress**, the days left, the end date and **Choose a plan**. Without a plan the workspace goes on with Cloud Free |
| Cloud Free | The plan and **Add packs** |
| Cloud paid | The plan and **Change plan**. If your account is connected, also how often it is billed and when it renews |

Users who also have `can_manage_license` see dates and **Hosts used** on the card: the hosts active in the last 30 days and, if the plan has a limit, that limit. The number turns red when you are over it.

Until PatchMon can show your payment method and invoices, the second card has **Payment methods** and **Invoices**, which open them in the client portal. The portal shows them only to your company's Primary or Billing contact; anyone else is told to ask their main contact.

PatchMon Cloud accounts still paid by card through our previous payment provider see **Manage payment details** instead, until they move to the client portal.

##### Billing details in PatchMon {#billing-details-in-patchmon}

This applies only to PatchMon Cloud, and only where connecting your PatchMon account is switched on. If you see none of **Connect**, **Show that it's you** and your billing details on the page, it is not available to you at the moment: use the portal buttons. Self-hosted servers do not have it.

**Connecting.** Press **Connect**. The client portal opens, you sign in if you are not signed in already, and you come straight back to the Billing page. If the portal emails you a sign-in link, open it in the same browser within 20 minutes of pressing **Connect**; a new tab is fine. While you are not connected, the dashboard also offers **Connect** to users with `can_manage_billing`. Dismiss it with the **X** and it stays away for you in that browser; **Connect** on the Billing and Support pages stays. Signing in to PatchMon with **Continue with your PatchMon account** normally connects you as well, unless you had to enter a two-factor code or confirm your account on the way in; then press **Connect** or **Continue to the portal**, whichever the page shows. Connecting does not change how you sign in to PatchMon. Each user connects their own account, and does so once in each browser: see [Once in each browser](#once-in-each-browser).

If the email address of your PatchMon account is different from the one you use in PatchMon, the page asks **Connect as** that address before it goes on. Choose **Connect** only if that account is yours. If it belongs to another user of this PatchMon, it is refused: sign out of the client portal, then connect with your own account.

**What it shows.** Three parts, each with its own button that opens the right page of the client portal. Nothing can be changed here.

| Part | What you see | Button |
|---|---|---|
| **Plan** | Your plan, how often it is billed and when it renews | **Choose a plan**, **Change plan** or **Add packs**. There is no button when our team manages your paid plan |
| **Payment method** | The brand, last four digits and expiry date of your card, or Direct Debit. **None yet** if you have neither | **Add payment method** or **Manage** |
| **Invoices** | The invoices for this workspace, with their date, due date, amount and status | **View in portal** |

An invoice that also covers other services says **Part of a larger invoice**, and its amount is the part for this workspace. A small line at the bottom says which PatchMon account you are connected as.

| The page says | What to do |
|---|---|
| **Cancelled, will not renew** | The plan has been cancelled. If you can also manage the licence (`can_manage_license`), the end date is shown when the licence has one |
| **As of** a date and time | The client portal did not answer, so these are the last known figures. Press **Try again** to look for newer ones; after too many attempts the page says how long to wait. Figures more than 24 hours old are not shown |
| **Your billing details could not be loaded** | There are no recent figures to show. Press **Try again**, or open the portal |
| **Ask your company's main contact** | Only your company's Primary or Billing contact can see billing. When you have been given access, press **Connect** if it is shown. In a browser PatchMon does not know yet, this takes two presses: the first shows that it is you, the second adds billing |
| **Billing is not part of your connection** | Your account is connected, but the client portal does not give PatchMon billing details for it at the moment. Use the portal buttons |
| **Your billing details are not available here** | The client portal refused to show them in PatchMon. Use the portal buttons |
| **Connect again** | The connection has ended, for example because your email address changed or somebody else reset your password. Press **Connect** |
| **Sign in to PatchMon first**, after you come back from the client portal | Your PatchMon session ended while you were away, so nothing was connected. Sign in, then press **Connect** again |
| **Show that it's you** | This browser is not remembered yet, or its 180 days are over. Press **Continue to the portal**: see [Once in each browser](#once-in-each-browser) |
| **See your billing at the main address** | You opened PatchMon at your own domain. Press **Open Billing there** |
| **Open PatchMon at its main address** | You opened PatchMon at another address, such as a custom domain. Follow the link and connect from there |
| **This server cannot connect** | PatchMon found that its database is a copy of another server's. Use the portal buttons |

##### Once in each browser {#once-in-each-browser}

On PatchMon Cloud, your billing details and tickets are shown only in a browser where you have gone through the client portal in the last 180 days. In any other browser the page says **Show that it's you**. Press **Continue to the portal**, sign in there if you are not signed in already, and you come straight back to the same page. Knowing your PatchMon password is not enough to see your billing or tickets in another browser.

Signing in to PatchMon with **Continue with your PatchMon account** normally counts as going through the portal. If you had to enter a two-factor code on the way in, you are signed in as usual, but the page still asks for this step once.

Where the Support page offers **Email me a code**, a code does the same for tickets: see [Joining with a code](#joining-with-a-code). It never opens billing.

- The 180 days start when you come back from the portal, or when your code is accepted. Using PatchMon does not extend them.
- Your password, two-factor authentication, SSO and the way you sign in to PatchMon stay as they are.
- The buttons that open the client portal work in every browser. Some sign you in there, but only in a browser that is remembered: see [Portal buttons that sign you in](#portal-buttons-that-sign-you-in).

These end it in every browser before the 180 days are over:

- the email address of your PatchMon user changes
- an administrator resets your password or your two-factor authentication
- your client portal sign-in or your SSO identity is unlinked
- a new SSO or Discord sign-in is linked to your user
- you connect as a different client portal person

**Shared computers.** Signing out of PatchMon does not end it, and does not sign you out of the client portal either. Anybody who can sign in to PatchMon as you in that browser then sees your billing and tickets without going through the portal. On a computer you share, use a private window and close it when you have finished.

**Your own domain.** If your workspace also opens at a domain of your own, billing details and tickets are shown only at the workspace's main address. At your own domain, the Billing and Support pages have a button that opens the same page at the main address, where you may have to sign in.

##### Portal buttons that sign you in {#portal-buttons-that-sign-you-in}

This applies only to PatchMon Cloud, and only where it is switched on. Then these open their page of the client portal in a new tab with you already signed in there:

| Page | What opens signed in |
|---|---|
| Billing | **Choose a plan**, **Change plan** and **Add packs**, **Add payment method**, **Manage** and **Payment methods**, **View in portal** and **Invoices**, and **Open in portal** beside each invoice |
| Support | **Raise a request**, **See support plans** or **Add support**, and **Open in portal** on a ticket |
| Licence | **Add packs** |

**Open portal** at the top of the Billing and Support pages does the same, once the client portal supports it: it opens your workspace's PatchMon page there, or the form for a new request if you don't have access to billing. The other portal buttons open the portal as usual.

It works only when all of these are true. Otherwise the same button opens the portal as usual, where you sign in yourself, so it always leads somewhere:

- Your PatchMon account is connected, and PatchMon knows this browser: see [Once in each browser](#once-in-each-browser). At your own domain the buttons open the portal as usual.
- You connected after this was switched on. If you were connected before, nothing asks you to do it again: it starts the next time you press **Connect** or **Continue to the portal**, or sign in to PatchMon with **Continue with your PatchMon account**.
- You connected through the portal. If you [joined with a code](#joining-with-a-code), the buttons open the portal as usual until you connect or sign in through it.
- You have `can_manage_billing` for billing, packs and support plans, or `can_use_support` for requests and tickets. Billing, packs and support plans also need the Primary or Billing role in the portal.
- The portal answers within a few seconds, and you have not pressed these buttons many times in a short while.

**When the portal still asks you something**

| The portal asks | Why |
|---|---|
| To sign in | You may be asked to sign in again after 30 days, because the portal remembers a browser for a shorter time than PatchMon does. It also asks after you have signed out of the portal. Once you have signed in, the page you chose opens |
| For a code sent to your email | You are changing something, such as a payment method, or opening a page that shows more than your PatchMon workspace, such as an invoice that also covers other services |
| Whether to go on as somebody else | You are signed in to the portal with another account in this browser |

Signing out of PatchMon does not sign you out of the client portal. On a shared computer, sign out of both.

Each press makes a new address that works once and only for a short time. To open the page again, press the button again. A middle click, or a click with a key held down to choose where the link opens, opens the portal as usual.

##### Waiting for confirmation {#waiting-for-confirmation}

After you press a button that buys or changes a plan, packs or support, or **Pay or renew** on the Licence page, PatchMon stays open and shows **Waiting for confirmation**. It checks for the change every 15 seconds for up to 10 minutes while the page is visible, and once more when you come back to the tab. Press **Check now** to check straight away, or **Dismiss** to stop. If you can manage an online licence, coming back to the tab and **Check now** also fetch it from the licence service, up to three times in all; after that they only look for a change already on this server. If nothing has changed when PatchMon stops checking and you have an online licence on a self-hosted server, use **Refresh licence now** on the Licence page, or ask your admin to. **See support plans** on a server that is not registered does not start this wait. When your plan, licence, its end date, support level or limits change, or a licence that was not active becomes active, the page says **Your plan has been updated**. Without `can_manage_license` PatchMon can only see a change of plan or support level, so extra packs on the same plan do not show as a change.

#### Support {#support-page}

**Path:** `/settings/support`
**Requires:** `can_use_support` (**Use Support**), on for every role by default

Shows the name of your plan beside the page title, and what support it includes. **Raise a request** opens the PatchMon client portal in a new tab. On PatchMon Cloud, **Open portal** beside the title opens the portal itself, and you may be able to raise and follow tickets on this page instead: see [Tickets in PatchMon](#tickets-in-patchmon).

| Your plan | What the page says |
|---|---|
| Community and Community Registered | Locked |
| PRO without paid support, and trials on your own server | Locked |
| Standard support (self-hosted) | **Standard Support, 6 tickets a year** |
| Priority support | **Priority Support, unlimited tickets, 4-hour response in business hours** |
| Cloud trial | **Unlimited support tickets**. If the workspace moves to Cloud Free when the trial ends, it has 6 a year |
| Cloud Free | **6 support tickets a year, best effort** |
| Cloud paid | **Unlimited support tickets, 1 business day response** |
| PRO with an offline licence file | That the file does not say which support plan you have, and how to reach us |
| A licence that is read-only or not valid | Locked, because the licence is not active on this server |

The Licence page shows the same words for the same plan.

When support is locked, users with `can_manage_license` or `can_manage_billing` see **See support plans** or **Add support**, which open the client portal. This works before the server is registered too. Everyone else is told to ask their admin to add support.

When the licence is read-only or not valid, the page offers no purchase, because your licence may already include support. Any support it includes comes back when the licence is active again. Users with `can_manage_license` see **Open Licence settings**; everyone else is told to ask their admin to check the licence. Support carries on as normal during a grace period.

Links to the documentation and to Discord are always on the page, whatever your plan.

##### Tickets in PatchMon {#tickets-in-patchmon}

This applies only to PatchMon Cloud, and only where tickets in PatchMon are switched on. If the page shows none of **New ticket**, **Connect**, **Email me a code** and **Show that it's you**, it is not available to you at the moment: use **Raise a request**. Self-hosted servers do not have it.

**Connecting.** Tickets use your own PatchMon account, the one you use for the client portal. If the page shows **Connect**, press it: the client portal opens, you sign in if you are not signed in already, and you come straight back. If the portal emails you a sign-in link, open it in the same browser within 20 minutes of pressing **Connect**. Signing in to PatchMon with **Continue with your PatchMon account** normally connects you as well. If you connected before tickets were available here, the page shows **Add your tickets**: press **Connect** once more. You do this once in each browser: see [Once in each browser](#once-in-each-browser).

###### Joining with a code {#joining-with-a-code}

If you have no account in the client portal, you can join for support tickets with a code sent by email. This is there only where it is switched on, where your plan includes support tickets and where your company lets people join; otherwise the page shows **Connect** as described above.

1. Press **New ticket**, write your ticket and press **Continue**. You can also skip this and write it afterwards.
2. Press **Email me a code**. The code goes to the email address of your PatchMon account. You cannot type another address here.
3. Enter the 6 digits and press **Confirm and send ticket**, or **Confirm** if you have not written one. A code normally works for 15 minutes and five tries. **Send me a new code** replaces it.

PatchMon then remembers the browser for 180 days, for tickets only. In another browser you need a new code, or the client portal if you have an account there.

**When your company's main contact has to agree.** If an administrator set your email address, you normally join straight away and your main contact is told by email. Otherwise the page says **Waiting for your company's main contact** after a right code: they have been asked by email and have 14 days to answer in the client portal. If they approve, you get an email. Come back to the Support page then, press **Send me a new code** and enter that code. The page does not change by itself.

**Your ticket meanwhile.** Its text and files are kept in that browser tab only. They are lost when you reload or close the tab, sign out or continue to the portal, so copy the text while you wait for an answer.

| The page says | What to do |
|---|---|
| **Your company doesn't let people join from PatchMon** | Ask your main contact to add you in the client portal |
| **Your main contact declined this request** | Ask them, if you think that is a mistake. You cannot ask for another code until a main contact chooses **Let them ask again** on the PatchMon page in the client portal |
| **You already have a full account in the PatchMon portal** | Press **Continue to the portal** |
| **We can't send a code to the email address of your PatchMon account** | Change the address in your profile, or ask an administrator to |
| **No new code can be sent at the moment** | Try again after the time shown. A code you already have still works until it ends |
| **Nobody else can join for your company at the moment** | Try again after the time shown, or ask your main contact to add you. The page says whether your code still works by then |

**For administrators.** PatchMon records who set each email address. For an account from before this was recorded, open **Settings > Users**, click the **Edit** (pencil) icon and use **Confirm this email** if you know that the address belongs to that person. They can then normally join without waiting for the main contact. It does nothing else: it does not show them billing and does not change how they sign in. The button needs `can_manage_users`, appears only for users whose role is below yours, and never for yourself. If somebody changed the user in the meantime, nothing is confirmed: open the user again.

**For the main contact.** You are told by email about everybody who joins, or asked first as described above. You approve or decline in the client portal. Somebody who joins can raise and follow their own tickets for this workspace, and can sign in to the client portal for support. If somebody joins with an address that raised tickets for your company before, they can read those earlier tickets too. Deleting their PatchMon user does not remove that access: remove it in the client portal.

###### Using tickets {#using-tickets}

**Tickets used.** The page shows how many tickets this workspace has used in its licence year, and when that year starts and ends. Going over the number in your plan never blocks a ticket. Replies do not count. If the count cannot be read, the page says so; with unlimited tickets it leaves the number out.

**Your tickets.** The list shows the tickets you raised for this workspace, open ones or all of them. It does not show tickets raised by your colleagues or tickets about anything else: those are in the client portal. Open a ticket to read its messages, download its files and reply. Files are downloaded, never opened in PatchMon. If support joins a colleague's ticket to yours, PatchMon leaves out that colleague's messages and files. If support joins your ticket to another one, it shows as **Closed** and the page says so. A closed ticket cannot be answered: raise a new one. If your plan no longer includes support tickets, you cannot raise a new one here, but your earlier tickets stay in the list and you can still reply to them.

**Raising a ticket.** Press **New ticket** and fill in a subject (up to 250 characters) and a description (up to 20,000). You can say who is affected and attach up to 10 files, 20 MB each and 25 MB in total. Do not include passwords or keys. The ticket has been sent only when PatchMon shows its reference.

| The page says | What to do |
|---|---|
| **Your ticket was not sent**, or **Your reply was not sent**, with a reason | Your text and files are still on the page. Correct what it names, press **Try again**, or use **Open in portal** |
| **PatchMon could not confirm that your ticket was sent** (or your reply) | Press **Try again**. It cannot be sent twice, even if you change it first. After a day PatchMon can no longer tell, so it asks you to look in your tickets, or in the messages for a reply, before it offers **Send as a new ticket** |
| **An earlier version of this ticket was already sent** (or this reply) | Find it in your tickets, or in the messages for a reply. If you still need to send your changed text, press **Send as a new ticket** or **Send as a new reply** |
| **As of** a date and time | The client portal did not answer, so this is the last known list or count. Press **Try again** if it is offered |
| **Your tickets could not be loaded** | You can still raise a ticket here or in the portal |
| **The download failed** | Nothing was saved. Try again, or open the ticket in the portal |
| **Connect again** | The connection has ended. Press **Connect** |
| **Show that it's you** | This browser is not remembered yet, or its 180 days are over. Copy any text you have not sent, then press **Continue to the portal** |
| **See your tickets at the main address** | You opened PatchMon at your own domain. Press **Open Support there** |

PatchMon asks before you follow a link, press **Connect** or **Continue to the portal**, sign out or close the tab with text you have not sent. The browser's **Back** button does not ask, but the text is still there when you return to the form. It stays in that browser tab until you send it, sign out, go to the portal with **Connect** or **Continue to the portal**, or reload the page. Sending continues while you use other pages in PatchMon, and a message tells you how it ended. If tickets stop being available while you are writing, the Support page keeps a notice with **Copy text** and the names of your files, so you can finish in the client portal.

---

### Where Alerts and Patch Policies Live

In 1.4.x these lived inside Settings. In 2.0 they've moved to more natural homes:

- **Alerts (Open alerts, History)**: `/reporting` → **Alerts** tab
- **Alert Lifecycle**: `/reporting` → **Alert Lifecycle** tab (retention, auto-resolve, cleanup jobs)
- **Destinations** (SMTP, webhook, ntfy): `/reporting` → **Destinations** tab
- **Event Rules** (routing alerts to destinations): `/reporting` → **Event Rules** tab
- **Delivery Log**: `/reporting` → **Delivery Log** tab
- **Scheduled Reports**: `/reporting` → **Scheduled Reports** tab
- **Host Policies** (patch schedules, approval, reboots): `/policies`, **Host Policies** in the sidebar
- **Patch policies from before Host Policies**: no longer shown. The old address `/patching?tab=policies` opens **Host Policies**. The API can still read them for one release: the write endpoints (`POST/PUT/DELETE /patching/policies/*`) answer 410 `legacy_patch_policies_read_only`

The Settings sidebar doesn't list them because the pages where you actually use them (Reporting and Patching) are the right home for them. Opening **Reporting** needs `can_view_reports`. **Alert Lifecycle** also needs `can_manage_settings`; **Destinations**, **Event Rules** and **Scheduled Reports** need `can_manage_notifications`; **Delivery Log** needs `can_view_notification_logs`; acting on alerts needs `can_manage_alerts`; changing **Host Policies** needs `can_manage_policies`.

---

### Troubleshooting

#### "I changed a setting but nothing happened"

Check the Environment page for the variable you changed. If its row says **Set in .env**, the value comes from `.env` or the container spec and overrides the database, which is why the page does not let you edit it. Change it in `.env`, or remove it from `.env` and restart the server so the database value takes over.

#### "I saved a setting and the UI says 'Restart to take effect'"

Some settings that you can edit here are read only when the server starts: `CORS_ORIGIN`, `ENABLE_LOGGING`, `LOG_LEVEL` and `ENABLE_HSTS`. Restart the `server` container after you change them (a change in `.env` needs `docker compose up -d server` instead):

```bash
docker compose restart server
```

Most Environment page settings (rate limits, password policy, lockout and session timeouts, body limits) are re-resolved on every request and don't require a restart. The confirmation shown after saving tells you which case you are in.

#### "A Mac cannot enrol" or "the Licence page is missing"

macOS agents need a licence with the macOS module; see [Licence](#licence). The **Licence** page only appears for roles with `can_manage_license` (**Manage licence**), which `superadmin` and `admin` have by default.

---

### See Also

- First-time admin setup
- PatchMon Environment Variables Reference
- Managing the PatchMon Agent
- Setting up OIDC SSO
- Background jobs and automation

---

## Chapter 3: Adding a Host {#adding-a-host}

### Overview

"Adding a host" is a two-sided operation. On the server side, you pre-register the host in the web UI: give it a friendly name, pick its operating system family, optionally place it in host groups, and receive a unique API ID and API key. On the host side, run the one-line install command that downloads and configures the agent using those credentials.

This page walks through the Add Host wizard, the install command, the Waiting for Connection screen, and what to do if the agent never shows up.

The server side is **UI-only**. You do not need shell access to the PatchMon server. Installing the agent on the target host is a separate job; see Installing the PatchMon Agent for distribution-specific prerequisites.

**Permission required:** `can_manage_hosts`. Users with only `can_view_hosts` see the Hosts list but not the **Add Host** button.

### Before You Start

You will need:

- A **PatchMon user account** with `can_manage_hosts` (typically Admin or a custom role).
- **Console or SSH access** to the host you are adding, with root / `sudo` (Linux/FreeBSD) or Administrator (Windows).
- **Outbound HTTPS** from the host to the PatchMon server on port 443. No inbound ports are opened on the host.
- If your PatchMon server uses a **self-signed certificate**, decide up front whether to install the CA into the host's trust store or to bypass TLS verification in the install command.

### Opening the Add Host Wizard

1. In the left navigation, open **Inventory** and click **Hosts**. The Hosts page loads with the **Total Hosts**, **Needs Updates**, **Needs Reboots**, **Online** and **Offline** summary cards at the top.
2. In the top header, click the blue **Add Host** button (icon: `+`). A modal titled **Add New Host** opens. When no hosts exist yet, the same button is also in the middle of the page. The button is only shown to users with `can_manage_hosts` (**Manage Hosts**); if you cannot see it, ask an administrator to add that permission to your role.

Before the first host is added, the Dashboard's **Overview** tab shows an **Add your first host** panel instead of the empty cards. Its button opens the same wizard, and it links to **Create a host group** (with `can_manage_hosts`) and **Set up a host policy** (with `can_manage_policies`). Once one host exists, the Overview shows your usual cards.

The wizard has four steps:

| Step | What happens |
|------|--------------|
| **1. Choose OS** | Pick Linux, Proxmox, FreeBSD, Windows or macOS |
| **2. Host details** | Name the host, pick groups, toggle integrations |
| **3. Copy command** | Copy the install one-liner, run it on the host |
| **4. Connection** | The wizard waits for the agent to connect and report |

Step indicators at the top highlight where you are. You can go **Back** from steps 2 and 3. Do not go back from step 3 and click **Next** again: that creates a second host. Press **Esc** or click the **X** to close the wizard.

### Step 1: Choose OS

You pick one of five tiles:

- **Linux**: Ubuntu, Debian, CentOS, RHEL, Rocky, Alma, Fedora, Alpine, etc.
- **Proxmox**: Proxmox VE, Proxmox Backup Server and Proxmox Mail Gateway. The install command is the Linux one without `sudo`, which Proxmox does not install, so run it as root. See [Proxmox patching](#proxmox-patching).
- **FreeBSD**: FreeBSD 13 / 14. The agent also recognises pfSense and reports it as pfSense. Patching pfSense through PatchMon has not been tested, so update it with pfSense's own updater.
- **Windows**: Windows 10/11 (amd64 or ARM64) and Windows Server 2019 / 2022 / 2025.
- **macOS**: macOS 13 Ventura or later. Apple silicon is tested; Intel Macs are untested. See [macOS hosts](#adding-a-macos-host).

The choice controls which install command the wizard generates and which download URL the server uses. You do **not** pick an architecture (amd64 / arm64 / arm / 386) here. The install script detects it automatically on the target host and downloads the matching binary.

Click **Next** to continue.

### Step 2: Host Details

This form creates the host record on the server. Three groups of fields:

#### Friendly Name (required)

A human-readable label such as `web-01.prod` or `billing-db`. It appears in the Hosts list, dashboards, alerts, and the URL bar (`/hosts/<id>`). It is editable later from the Host Detail page, so don't worry about getting it perfect.

The placeholder `server.example.com` is **not** used as the system hostname. The real hostname is detected when the agent first reports.

#### Host Groups (optional)

A checkbox list of existing groups with coloured dots next to each name. Tick any group you want the host to belong to; a host can belong to multiple groups. You can change membership later from the Hosts table or the Host Detail page.

If you have no groups yet, this section is empty. Create groups first from **Settings → Host Groups**, see [Managing Host Groups](#managing-host-groups).

#### Integrations (optional)

Two toggles:

- **Docker**: enables container, image, volume, and network discovery via the Docker socket.
- **Compliance**: enables OpenSCAP CIS benchmark scanning.

These toggles write the initial `docker_enabled` / `compliance_enabled` state on the host record. The agent picks them up on its first connection and updates `config.yml` accordingly. If you're not sure, leave them off; you can switch them on later in **Policies**, for the host's policy or as an override for this host; the host's **Policy** tab shows what it has. See [Enabling Docker Integration](#enabling-docker-integration).

Click **Next**. PatchMon creates the host in **Pending** state and generates a unique API ID and API key. The key is displayed **only once** (in the command on the next step). If you close the wizard without copying it, you will need to regenerate credentials from the Host Detail page.

### Step 3: Copy the Install Command

The wizard now shows a read-only command tailored to:

- The chosen OS (Linux / FreeBSD / Windows).
- Your server's configured URL.
- The new host's API ID and API key.
- Your global TLS setting (`ignore_ssl_self_signed`): if it is on, the Linux command uses `curl -sk` and Windows toggles default to SSL bypass.

#### Linux / FreeBSD

```
curl -s "https://patchmon.example.com/api/v1/hosts/install" \
  -H "X-API-ID: patchmon_xxxxxxxx" \
  -H "X-API-KEY: xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" | sudo sh
```

On FreeBSD the script drops `sudo`, because root usually runs the command directly.

#### Host permissions

On Linux, FreeBSD and macOS (the Terminal command), two toggles above the command add settings to the host's root-owned `policy.yaml`:

- **Allow reboot** is on by default, matching the agent's own default. On, it adds `PATCHMON_ALLOW_REBOOT=1` (`allow_reboot: true`), so PatchMon can reboot the host. Off, it adds `PATCHMON_ALLOW_REBOOT=0` (`allow_reboot: false`), so PatchMon cannot.
- **Allow Docker socket** adds `PATCHMON_ALLOW_DOCKER=1`, which writes `allow_docker_socket: true`, so the agent can read Docker for the Docker integration. It starts on when you turned on **Docker** in step 2.

The command runs the installer as `sudo env PATCHMON_ALLOW_REBOOT=1 sh`, with `PATCHMON_ALLOW_DOCKER=1` added when **Allow Docker socket** is on (`env ... sh` on FreeBSD). With **Allow Docker socket** off no Docker flag is added, so the host keeps its existing or default setting. On macOS they change the Terminal command only, not the installer package. They only take effect at install time: PatchMon cannot turn these permissions on later, and only someone with root on the host can change `policy.yaml` afterwards. Running the command again on a host whose agent is installed and connecting changes nothing, even with `--force`: the installer stops with "Existing configuration is working - skipping installation". To change a permission there, edit `policy.yaml` as root. If the installer does reinstall, for example after you regenerate the credentials, a command from the wizard overwrites `allow_reboot`. If the installer cannot edit `allow_reboot` safely, for example when `policy.yaml` is written as a one-line flow mapping (`{allow_reboot: true}`), the install stops with the line it could not change; fix that line by hand and run it again. The toggles are not shown for Windows.

#### Windows

On Windows the command is a PowerShell snippet that downloads the installer via `Invoke-WebRequest` and executes it. Two checkboxes adjust it:

- **Self-signed certificate (SSL bypass)**: prepends code that forces TLS 1.2 and disables certificate validation for the download. Use only on lab or internal-CA environments.
- **Use curl instead of Invoke-WebRequest (if download fails)**: switches to `curl.exe` for the download, useful when corporate endpoint-protection tooling breaks `Invoke-WebRequest`.

The Windows command must be run in an **elevated PowerShell** (Run as Administrator).

#### macOS hosts {#adding-a-macos-host}

Macs need a PatchMon PRO licence with the macOS module. Without it, the **macOS** tile shows **No licence**. Clicking it opens the **Licence** settings if you can manage the licence; otherwise you are told to ask an administrator to add one. See [Licence](#licence).

For a Mac, step 3 shows three install methods instead of one command. The wizard starts waiting for the agent as soon as this step opens and moves on by itself when the agent connects, so you do not need to copy anything to reach the waiting screen. **Install Homebrew** is ticked by default: the agent then installs Homebrew if it is missing. Untick it if you do not want that.

**Installer package.** Click **Download installer (PatchMonAgent.pkg)** and open it on the Mac. It installs the agent and the PatchMon Agent menu bar app. Then click **Get enrolment code**:

- The code is valid for **5 minutes**, with a countdown underneath. When it expires it is struck through and the buttons are disabled; click **Regenerate** for a fresh one.
- **Open in PatchMon Agent** opens the app with the code filled in. It only works when this page is open on the Mac itself.
- Otherwise click **Copy code**, click the PatchMon icon in the Mac's menu bar, choose **Enrol this Mac…** and paste it. The app asks for an administrator password.

Check the server address the enrolment window shows before you continue. A code opened from a link never replaces a code you have already pasted. The window warns that the code came from a link and names its server, **Enrol** is not the default button (pressing Return does not enrol), and if the code turns off certificate checking you must tick a box acknowledging that first.

To move an enrolled Mac to another server or host record, use **Re-enrol…** in the menu bar app. You must tick a confirmation that it replaces the current enrolment. The Mac's current PatchMon server then raises a **Host re-enrolled** alert (see [Alerts Overview](#alerts-overview)). When a configuration profile locks the Mac's enrolment, **Re-enrol…** still opens, but the Mac can only be re-enrolled with the server set in the profile.

An enrolment code needs the host's plaintext API key, so it is only available while the key is on screen: in the wizard straight after the host is created, or under **Actions > API keys** after **Regenerate**. Without it the section reads "An enrolment code needs this host's API key, which is only available straight after the host is created. Regenerate the credentials to get a code." If the server has no installer package, the download says so; use the Terminal method instead.

**Terminal.** Copy the command and run it in Terminal on the Mac. It asks for an administrator password and installs the agent, plus the menu bar app when the server has the installer package. If the package is missing or fails its signature checks, the agent is still installed and the script says why the app was not. The command contains the host's API key and works until you regenerate the credentials, so treat it as a secret. The script it downloads must finish enrolling within 5 minutes.

**Fleet / MDM.** For many Macs, create a direct host auto-enrolment token and download its macOS configuration profile (see [macOS configuration profiles](#macos-configuration-profile)). Deploy the profile and the package through your MDM, or install the package silently with `sudo installer -pkg PatchMonAgent.pkg -target /`.

The **Compliance** toggle in step 2 works for Macs too: it turns on macOS benchmark scanning with NIST mSCP (see *The Scanners* in [Compliance Overview](#compliance-overview)). On Windows Server it turns on scanning against Microsoft's Azure security baseline.

macOS shows a **Background Items Added** notification when the agent's service is installed. That is expected. The Operator Guide chapter *Installing the PatchMon Agent* covers the install methods, file locations and limitations in full.

**Actions > API keys** on a Mac's Host Detail page opens the same installer package and enrolment code section, and its install command targets macOS.

#### Copy

Click the **Copy command** button (or the **Copy** icon). The command is placed in your clipboard and the wizard advances to Step 4. If your browser blocks clipboard access, the wizard falls back to a `prompt()` dialog with the command pre-selected; copy from there.

> **Tip:** Store the command somewhere safe only if you need it for later re-use. The API key is not shown again from this screen. If you lose it, open the host, choose **Actions > API keys**, and choose **Regenerate** on the **Quick Install** tab.

### Step 4: Waiting for Connection

After you copy the command, the wizard flips to a progress screen. It polls the server every 2 seconds and walks through four stages:

| Stage | Icon | What it means |
|-------|------|---------------|
| **Waiting for connection** | Pulsing Wi-Fi | Host record exists; no agent has connected yet. Run the command now. |
| **Connected** | Green tick | The agent has opened a WebSocket to the server. The initial report is still in flight. |
| **Receiving initial report** | Animated download | The agent is sending its first system / package inventory. |
| **Done** | Green tick | Initial report received. The wizard redirects you to the new Host Detail page. |

Run the copied command on the target host. Within a few seconds the status flips to **Connected**, and shortly after to **Done**. At **Done**, the modal closes and the URL changes to `/hosts/<hostId>`.

If you need to see the command again (for example because you pasted it into the wrong terminal), click **View command again** to jump back to Step 3. The command and credentials are preserved.

> **Note:** Closing the wizard before the agent connects does **not** cancel the host. The host remains in **Pending** state and you can finish enrolment later from the Host Detail page. However, the **plaintext API key** is cleared from memory once the modal closes. If enrolment is not complete, open the host, choose **Actions > API keys**, and choose **Regenerate** on the **Quick Install** tab to get a fresh command. That command carries no permission settings, so on a new Linux host Docker stays blocked until its `policy.yaml` allows it.

### After Enrolment

Once the agent connects and sends its first report:

- The host moves from **Pending** to **Active**.
- The OS type, OS version, architecture, hostname, IP, kernel, and package list populate automatically.
- The **WebSocket** column on the Hosts page shows a green **WSS** badge (or **WS** if you are running without TLS).
- Packages, repositories, and any enabled integrations (Docker, compliance) start reporting on the configured interval.

### Troubleshooting: The Host Doesn't Check In

If the wizard sits on **Waiting for connection** for more than a minute or two, run through the checks below on the target host.

#### Check the install command actually ran

On Linux / FreeBSD the install script is verbose. Look for:

- `Creating configuration files...`
- `Downloading PatchMon agent binary...`
- `Testing API credentials and connectivity...`
- `PatchMon Agent service started successfully`
- `PatchMon Agent installation completed successfully!`

If the script aborted early, re-run it. If `apt-get` fails because of broken packages, open the host again from the Hosts page, choose **Actions > API keys**, tick **Force install (bypass broken packages)** on the **Quick Install** tab, and use the regenerated command.

#### Confirm the service is running

**Linux (systemd):**

```bash
sudo systemctl status patchmon-agent
```

**Alpine (OpenRC):**

```bash
sudo rc-service patchmon-agent status
```

**Windows:**

```powershell
Get-Service -Name PatchMonAgent
```

**macOS:**

```bash
/usr/local/libexec/patchmon/patchmon-agent service status
```

On a Mac the agent log is `/Library/Logs/PatchMon/agent.log`.

For detailed service management, see Managing the PatchMon Agent.

#### Test the connection manually

On the host, run the agent's built-in connectivity and credential test:

```bash
sudo patchmon-agent ping
```

A successful response looks like:

```
API credentials are valid
Connectivity test successful
```

If this fails, the agent log is the next stop:

```bash
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

Common causes:

- **HTTP 401**: the API key on the host does not match the one stored on the server. Usually this means the wizard was closed and the host was re-created, or credentials were rotated. Regenerate the credentials: on the host's page, choose **Actions > API keys**, then **Regenerate** on the **Quick Install** tab.
- **TLS / certificate error**: the host does not trust the server's TLS certificate. Either install the CA into the host trust store, or set `skip_ssl_verify: true` in `/etc/patchmon/config.yml` (lab only).
- **Connection refused / timeout**: firewall, DNS, or reverse-proxy issue. From the host, `curl -I https://patchmon.example.com` should return an HTTP response.

See Managing the PatchMon Agent for a full diagnostic walkthrough and the `patchmon-agent diagnostics` command.

#### Nothing wrong on the host: still "Waiting"?

Open the host record regardless: from the Hosts page, click the host's friendly name (even while it's in **Pending**). Choose **Actions > API keys** (or **Deploy agent**) at the top right to open the install command, and try again.

If the host has been **Pending** for a long time and you want to start over, select it on the Hosts page and click **Delete**, or use **Actions > Delete** on the host's own page, then add it again from scratch.

### Bulk / Automated Enrolment

The Add Host wizard is designed for one host at a time. For automated enrolment:

- **Proxmox LXC:** PatchMon can auto-enrol all containers on a Proxmox host. See Proxmox LXC Auto-Enrolment Guide.
- **Scripted deployments:** Use the Integration API to create hosts, then deploy the install command via configuration management (Ansible, Salt, Chef, cloud-init). See [Creating a Host From a Script](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-example-create-host).

### Related Pages

- [Managing Host Groups](#managing-host-groups): create groups before (or after) adding hosts.
- [Host Detail Page](#host-detail-page): guided tour of the page you land on after enrolment.
- Installing the PatchMon Agent: full agent-installer documentation.
- Managing the PatchMon Agent: post-install CLI, logs, diagnostics.
- Agent Configuration Reference: every `config.yml` field explained.

---

## Chapter 4: Host Detail Page {#host-detail-page}

### Overview

The **Host Detail** page is the single-host workbench in PatchMon. Reach it by clicking any host's friendly name from the **Hosts** page, or navigate directly to `/hosts/<hostId>`. Every action, statistic, and tab for a specific host lives here: connection status, package counts, repositories, integrations, patch runs, agent queue, credentials, and (when the relevant modules are enabled) Docker inventory and compliance results.

This page is a guided tour of the layout: what to click and what each tab is for.

**Permission required:** `can_view_hosts` to open the page. A control is shown only to users who hold the permission its action needs, so a read-only user sees the host's details and **Refresh** in the **Actions** menu but no editing pencils or action buttons. `can_manage_hosts` covers renaming, the hostname and IP, groups, notes, agent auto-update and **Update Now**, **Fetch report**, **API keys**, Docker **Re-sync**, the policy tab's **Refresh status** and **Delete**. **Patch all** needs `can_manage_patching`, **Reboot** needs `can_reboot_hosts`, and the compliance tab's **Install scanner** and **Run scan now** need `can_manage_compliance`.

### Page Header

The top of the page has four main areas:

#### Identity strip

- **Friendly name** (large heading). With `can_manage_hosts` you edit the name, hostname and IP on the **Overview** tab. The star next to it adds the host to your [favourite hosts](#overview-tab).
- **Status sentence**: one line under the name that sums up the host from the same information as the pills, most important fact first, for example "web-01 is online and up to date." or "web-01 has been offline for 3 hours; at its last report 3 security updates were waiting (12 in total)." It leads with the host's state, in this order: waiting for its first report, rebooting, offline (and for how long), being patched, patched and waiting for its next report, reconnecting, the server refusing its package reports, report overdue, then online. It then adds the waiting updates (security updates first, with the total), whether the host needs a reboot, and a reboot that is queued or scheduled, or that failed, was refused or timed out in the last seven days. While the host is offline, or its reports are being refused, the update counts are given in the past tense, because they come from the last report the server accepted. While a patch run is in progress, or the host has been patched and its next report has not arrived, the counts are left out because they are out of date.
- **Status pills** (four independent indicators, each with a hover tooltip explaining what it means). A host that is read-only because the host limit is exceeded shows a single **Read-only** pill in place of **WS** and **Reporting** (see [Licence](#licence), *Read-only hosts*):
  - **WS**: WebSocket control channel state. Green when connected, amber while disconnected within the configured grace window, red once the grace window elapses. The grace window is the `host_down` alert threshold: the one in the host's policy, or the global one (default 30 seconds, see [Per-alert-type configuration](#per-alert-type-configuration)).
  - **Reporting**: agent report freshness. Grey ("Awaiting report") until the agent sends its very first report, then green when the agent has reported within its update interval, amber when overdue but the WebSocket is still connected (agent is alive, just hasn't pushed yet), red ("Stale") when overdue *and* the WebSocket is also disconnected.
  - **Report rejected**: only shown when the server has refused the host's package report because it is too large (over the `AGENT_UPDATE_BODY_LIMIT` body size, more than 10,000 packages, or another list or text that is too long). The agent is still checking in, so **Reporting** can stay green, but the host's package data is out of date. See [Package report refused as too large](#package-report-refused-as-too-large).
  - **Reboot pending**: only shown when the host has flagged a pending reboot (e.g. `/var/run/reboot-required`, kernel updates). For users with `can_reboot_hosts`, clicking the pill opens the reboot dialog, which explains why if the host cannot be rebooted.
  - **Updates**: grey "No package data" until PatchMon has the host's packages, then green "Up to date", amber "Updates pending" (non-security only), red "Security patches required" when one or more security updates are available.
- **Next**: one line next to the status sentence with what happens next to the host: its patching, or a reboot that comes first. Times of runs and reboots are in the organisation's time zone, with your own time behind it where the two differ. It shows the first of these that applies:
  - **Next: patch run waiting for approval**, with the time it must be approved by if there is one. A preview that nobody approved does not hold up the host's policy, so it is shown only when nothing else is planned.
  - **Next: patch run ...**, a run that is scheduled, being validated or waiting to start. While a host has one its policy starts no other run, so the run is shown even if a patch window opens earlier.
  - **Next: reboot ...**, a reboot that is planned or queued. It is shown when it comes before the run or the patch window that is planned, or when no patching with a known time is. **Not before** means that a coordination rule covers the host.
  - **Next: patch window Sunday 3 January, 02:00 to 04:00 (Europe/London, policy Production)**, the next window of the host's [host policy](#host-policies) in the policy's time zone, or **Patch window open until ...** while it is open and the host has not had its run. **Not before** means the start can move to later: the policy patches in [rollout rings](#host-policies), or a coordination rule covers the host. **Runs need approval** means that the window only creates a run that someone has to approve. **Security updates only** means that the window passes without a run when the host has no security updates waiting.
  - **Next: patching when updates are available**, for a policy without a window.
  - **Next: no patching until the halted rollout is resumed or cancelled**.
  - **Next: nothing planned**, for example with the **Manual** trigger.

  Click it to open the run, the host's reboots on the **Activity** tab, or the **Policy** tab. The line is refreshed every minute.
- **Uptime** and **Last updated** relative timestamps.

**Suspended machines catch up on their own.** A laptop or VM does not run its report timer while it is asleep, so it wakes up with an amber Reporting pill (red, while it was still asleep and its WebSocket was down). When an agent connects and the host has not reported within its update interval, the server asks it for a fresh report within the following minute, so the pill clears without anyone pressing **Fetch report**. The same applies to a host that was powered off, or cut off by a network outage. Hosts that keep reporting on schedule are unaffected.

If there's a pending patch run awaiting a fresh post-patch report, you'll see an **Awaiting inventory report** chip that links to the run.

#### Package report refused as too large

When the server refuses a host's report for its size, the host page shows a **Package data is out of date** warning under the header, with the time of the first refusal, the server's reason, and when the package list on the page was last updated. The **Hosts** list shows a red **Report rejected** badge next to the host's reporting status (an icon-only pill on mobile).

- **Over the body size limit:** raise `AGENT_UPDATE_BODY_LIMIT` in **Settings → Environment** (and the body size limit on any reverse proxy in front of PatchMon), then press **Fetch report** to send a new report at once.
- **More than 10,000 packages:** one report cannot hold that many packages; raising the body limit does not help.
- **Too many entries in another list:** the message names the list and its limit, for example `networkInterfaces`. The limits are fixed and far above what a host normally sends, so look for the cause on the host, such as thousands of network interfaces or mounts that something left behind. Remove them, then press **Fetch report**.
- **A text is too long:** one text in a report, such as a package description, can have 1 MB. The message names the field. The [Operator Guide](https://patchmon.net/docs/patchmon-operator-guide) lists the limits under *Upload / Body-Limit Errors*.

After a refusal the agent keeps checking in but holds back its package report, retrying after 1 hour and then at doubling intervals up to every 12 hours, instead of uploading it on every check-in. **Fetch report** and restarting the agent both retry straight away. The warning and badge clear as soon as a report with the package list is accepted. A refused check-in, Docker upload or compliance scan does not raise this warning: it appears as an error, with the reason, in the host's [Agent Activity](#agent-activity). To be notified, route the **Host report rejected** event (see [Alerts Overview](#alerts-overview)).

#### Action buttons (top right)

| Button | What it does | Requires agent online? |
|--------|--------------|:---:|
| **Patch all** | Opens the Patching wizard pre-scoped to this host. Shown only with `can_manage_patching`. Disabled, with **Nothing to patch** in its tooltip, when the host has no outdated packages; it is highlighted only when there is something to patch. On Windows hosts it needs agent 2.1.4 or later (see [Windows patching](#windows-patching)). | Yes |
| **Apply** | Appears only when pending config changes (e.g. integration toggles) need to be pushed to the agent. | No, it is queued |
| **Actions** | Opens the menu below. | |

The **Actions** menu has:

| Item | What it does | Requires agent online? |
|------|--------------|:---:|
| **Fetch report** | Asks the agent to collect and submit a fresh report now. Shown only with `can_manage_hosts`. | Yes |
| **Reboot** | Asks you to confirm, with an optional delay, then reboots the host. Shown only with `can_reboot_hosts`. When the host cannot be rebooted now, the reason is written under the item. See [Rebooting hosts](#rebooting-hosts). | Sent when the agent is online |
| **Refresh** | Re-fetches host data from the PatchMon server (UI only). | No |
| **API keys** (**Deploy agent** before the first report) | Opens the Credentials modal with the install command and API credentials. Shown only with `can_manage_hosts`. | No |
| **Delete** | Opens a confirmation dialog and then removes the host record. Shown only with `can_manage_hosts`. | No |

#### Package statistics cards

Four clickable cards:

- **Total Installed** → opens **Packages** filtered by this host.
- **Outdated Packages** → **Packages** filtered to this host with only those needing updates.
- **Security Updates** → **Packages** filtered to this host with only security updates.
- **Repos** → opens **Repositories** filtered to this host.

Use these as quick jump-offs, with the host pre-selected. The **Packages** page you land on stays scoped to that host: its heading names the host, its own summary cards count only that host, and a **Clear filter** button widens it back out to the whole fleet.

### The Tab Strip

On a wider screen the tabs are in the bar at the top of the page. On a phone there are no tabs: the sections are stacked as cards.

The tab strip is context-aware. Some tabs only appear under certain conditions:

| Tab | Always visible? | Notes |
|-----|:---:|-------|
| **Overview** | Yes | Default landing tab: the host's details, recent patch runs, compliance, alerts and notes. |
| **System** | Yes | Hardware, operating system, network and reboot status. |
| **Policy** | Yes | The host's effective policy, where each value comes from, integration status, and whether the host raises [host agent down alerts](#host-down-setting). |
| **Vulnerabilities** | Yes | Shows a padlock unless the licence includes CVE scanning. |
| **Activity** | Yes | Timeline of the agent's reports and the jobs sent to it. |
| **Patching** | Yes | |
| **Docker** | Conditional | When the Docker integration is turned on for the host. |
| **Compliance** | Conditional | When compliance is turned on for the host, even before the first scan. |
| **Guests** | Conditional | On a hypervisor node that reports to PatchMon. |
| **Terminal** | Conditional | Needs `can_use_remote_access`. Browser-based SSH. Windows hosts need OpenSSH Server enabled. |

Older links to the Host Info, Notes, Network and Reporting tabs open the tab that now has that content.

Each tab below is described as what you see and what you can do.

### Overview {#host-overview}

The host at a glance, in cards. On a wide screen a long value is cut to one line: point at it, tap it or move to it with Tab to see all of it. Host groups that do not fit are counted, for example **+3**, and shown in the same way.

- **Host information**, **Agent information** and **Enabled integrations**. The fields are described below. **Enabled integrations** shows Docker, compliance and **Vulnerabilities** (CVE scanning) with **On** or **Off**, and in small text where each value comes from: the name of a policy, **Default** (the default policy), **This host** (its own override) or **Blocked on the host** (its `policy.yaml`). Point at the text, or move to it with Tab, for the details. OpenSCAP and Docker Bench are named on the **Compliance** row, and have a row of their own when OpenSCAP is off or Docker Bench is on. **Vulnerabilities** says **Locked** without a licence for it and **Not supported** on Windows and FreeBSD. **Runs on** names the hypervisor and guest of this host; click it to open [Linked hypervisor](#linked-hypervisor). On a Proxmox VE node, **Hypervisor** opens its **Guests** tab. The arrow opens the host's policy.
- **Recent patch runs**: the last runs (up to four), each with a link to its details, and a line that says how many runs are waiting for approval. **Patch security updates** starts a run with only the security updates. The arrow opens **Patching** filtered to this host.
- **Compliance**, when compliance is on for the host: scanner status, last result, content file in use, and whether scans are scheduled. **Run scan** uses the profile named on the card; choose another one on the **Compliance** tab.
- **Recent alerts**: the newest alerts about this host (up to three). Needs `can_view_reports`, and is hidden when alerts are turned off in **Settings**. The arrow opens the alerts of this host in **Reporting**.
- **Notes**: click the box to make it larger. See [Notes](#notes).

The fields include:

- **Friendly Name**: inline-editable.
- **IP Address**: inline-editable; if the agent has picked a primary interface, this field is read-only and tagged *from eth0* (or whatever the interface is).
- **Hostname**: inline-editable.
- **Machine ID**: read-only unique hardware identifier.
- **Host Groups**: coloured multi-select chips. Add or remove groups, then click the green tick (**Save**). Clicking away closes the list without saving.
- **Operating System**: icon plus OS type and version (detected by the agent).
- **Agent Version**: version of `patchmon-agent` currently reporting.
- **Config Version**: the version of the agent's `config.yml` layout, as last reported (agent 2.1.4 and later). The agent sets it to its own version whenever it loads its configuration, so it normally matches **Agent Version**. The field shows:
  - the version alone when the two match;
  - an **out of date** warning when they differ, usually because the agent could not save its `config.yml` after an upgrade;
  - a **not reported** warning when the agent is 2.1.4 or later but no config version has been recorded;
  - a note that agent 2.1.4 is required when the agent is older.
- **Agent Auto-update**: per-host toggle, on by default for new hosts so the global setting alone decides whether agents update. Turn it off to keep a single host on its current agent version. If global auto-update is disabled, a yellow warning badge is shown with a tooltip pointing to **Settings → Agent Updates**.
- **Force Agent Update**: the **Update Now** button sends an immediate upgrade command via WebSocket. Disabled when the agent is offline. While a patch run is queued, validating or running on the host, it is refused with "A patch run is in progress on this host. Try again when it finishes.", and automatic agent updates wait until the run is over, so an agent restart never cuts a patch run short.

See Managing the PatchMon Agent for what the agent does when it receives an upgrade command.

#### Reboot card {#reboot-card}

On the **System** tab, the **Reboot** card answers whether the host needs a reboot and what happened to the last one:

- **Reboot needed**: **Yes**, with the reason the agent gave (or, when the running kernel is older than the installed one and the agent gave no reason, that the new kernel only takes effect after a reboot), **No**, or **Not known yet** until the first report.
- **Last booted**: when the host last started, from the boot time the agent reports.
- **Kernel**: the running and installed kernel, shown only when they differ.
- **Last reboot request**: the status of the latest reboot requested through PatchMon (for example **Completed**, **Failed**, **Timed out**, or **Scheduled** with its time), when it happened, where it came from (**Manual**, **After patching**, **Policy** or **Rollout**), and its reason and error, if any.
- **Reboot history** opens the host's reboots in Agent Activity, where an active reboot can be cancelled.

To reboot the host, use **Actions > Reboot**. When the agent is offline you can schedule a reboot there.

#### Host identity warnings

From PatchMon 2.1.4 every agent knows the ID of its host record (`host_id` in its `config.yml`) and reports it. The host page uses this to warn about agents that are not what they seem. Neither warning blocks the agent: reports keep arriving and are filed under the host the agent's credentials belong to.

- **Host ID mismatch**: the agent's `config.yml` names a different host than its credentials belong to. Usually the file was copied from another machine or edited by hand. Fix it on the machine with `sudo patchmon-agent config sync-host-id` (which adopts this host's ID), or reinstall the agent with the install command from this host's page. The warning clears on the agent's next check-in. See the operator guide's Agent Troubleshooting chapter for details.
- **Possible clone**: two different machines appear to be reporting with this host's credentials, typically because a VM or container was cloned after the agent was installed. Their data alternates on this one host. Give each clone its own host (the operator guide's Agent Troubleshooting chapter has the steps), then either:
  - **Dismiss** the warning (requires `can_manage_hosts`). It comes back if the machines keep alternating.
  - **Regenerate credentials** (see [API Credentials](#api-credentials)) and apply them to the original machine. Any copy still using the old credentials is locked out, and the warning is cleared.

#### Linked hypervisor {#linked-hypervisor}

When the PatchMon agent runs on your Proxmox VE nodes, PatchMon matches their virtual machines and containers to your hosts, by hardware UUID or MAC address. The **Runs on** row in the **Enabled integrations** card on the host's **Overview** then shows which node and guest this host runs on, and whether the link is **Linked**, **Verified** or **Needs attention**. It needs attention when the link may be wrong, when it could not be verified, when the hypervisor's agent is offline or its guest list is older than an hour, and when a snapshot task is stuck. Click the row to open **Linked hypervisor** with the details, warnings, PatchMon's snapshot of the host and the actions below. A host without a link shows the row only when at least one Proxmox VE node reports to PatchMon, also a node that does not share its guest list. A node has the row only when it is a guest of another node itself.

With `can_manage_hosts` you can correct the link:

- **Choose** or **Change** picks a guest by hand.
- **Unlink** removes the link. The host stays unlinked until you choose a guest or detect again.
- **Detect again** replaces the link when exactly one guest matches the host. Otherwise the link stays as it was.

If a second guest matches the host too, the link stays and **Linked hypervisor** names the other guest, so that you can choose the right one. It does not do that for a guest you chose by hand. A copied virtual machine is a common cause. An exact copy on another node can take up to two hours to show, because a guest that moves is also listed by both nodes for a while. If two guests match a new host, PatchMon links neither and asks you to choose. A container that runs inside a virtual machine can be linked to that machine by mistake: link it by hand, or unlink it. If you choose a guest although the host matches another one, **Linked hypervisor** says so. When nothing matches, the host is simply not linked, which is normal for a physical machine.

If no node lists the linked guest any more, for example because its node has been silent for 7 days, the row says **Needs attention**. A link that you chose usually comes back by itself when its hypervisor lists the guest again. You can also detect again, choose another guest, or unlink the host.

A node's own host page has a **Guests** tab. It lists every guest on the node with its state and the PatchMon host it is linked to.

> **Who sees guest names:** everyone with `can_view_hosts` sees the names of all guests on a node, including guests without a PatchMon agent. The list is on by default. To stop a node sending it, set `allow_guest_inventory: false` in `/etc/patchmon/policy.yaml` on that node. See "Guest list of a Proxmox VE node" in the Operator Guide for what is sent.

On the Hosts page, turn on the **Hypervisor** and **VMID** columns under **Columns**, and filter by hypervisor or guest type.

### Network

On the **System** tab. Two sections:

- **DNS Servers**: grid of resolvers the host uses.
- **Network Interfaces**: one card per NIC with:
  - Name, type, and UP/DOWN status.
  - MAC address, MTU, and link speed / duplex.
  - All `inet` and `inet6` addresses with netmask and gateway.
  - A **star** icon to mark one interface as the **primary**. PatchMon will use that interface's primary address as the host's IP everywhere in the UI, overriding auto-detection.

Clearing the primary flag re-enables auto-detection.

### System

Hardware and OS specifics collected on each report:

- **Architecture**, **running and installed kernel**, **SELinux status** (Linux hosts only) and **package manager**.
- **CPU** model and number of cores.
- **RAM installed** and **swap size**.
- **System uptime** and **load average**.
- **Disk usage**.

These values are read-only and come from the agent report. The host's network and its [Reboot card](#reboot-card) are on the same tab.

### Activity {#agent-activity}

Unified timeline of every agent comm cycle for this host. Each row is one of:

- **Ping**: hash-gated check-in (every cycle, even when nothing changed).
- **Full / Partial**: `/hosts/update` with the full inventory or just the sections the server flagged as stale.
- **Docker / Compliance**: integration-specific submissions.
- **Job**: outbound queue jobs the server sent to the agent (fetch report, patch run, integration setup, etc.).
- **Reboot**: every reboot PatchMon requested for the host, with its status, what asked for it (**Manual**, **After patching**, **Policy** for a run a host policy started, or **Rollout** for a run in a ring rollout), who requested it, the delay, the boot times before and after, any error, the reason, and a link to the patch run that led to it. A reboot that is **Queued**, **Sent** or **Rebooting** can be cancelled from its row. Filter on the **Reboot** type to see only reboots; reboots count as outbound.

The four queue stat cards (Waiting / Active / Delayed / Failed) sit above the table and reflect in-flight server-to-agent jobs. The auto-refresh interval is 30 seconds.

Each report row also shows a chip for every section of the report. A struck-through chip was skipped because the server already had the same data. Use this tab to:

- Confirm a host is actively checking in (look for recent `Ping` rows).
- Audit when a package, repo, network interface, or hostname change last propagated.
- Trace a "my Fetch Report click didn't do anything" complaint by following the job row through `Waiting → Active → Completed` (or `Failed` with the error message).

Retention is governed by the `AGENT_REPORTS_RETENTION_DAYS` environment variable (default 30 days, range 7..365). The daily cleanup sweep at 02:00 deletes anything older. See the operator guide for tuning details.

> Earlier releases split this view across two tabs (Package Reports and Agent Queue). Bookmarks against the old `?tab=history` and `?tab=queue` query params redirect to `?tab=activity`.

### Notes

A free-text area on the **Overview** tab for operator notes: change windows, ownership, special configuration, support contacts. Click into the text area to edit, then **Save Notes**.

Notes are visible to any user with `can_view_hosts` on this PatchMon deployment.

### Policy

The host's effective policy: every value it gets for its schedule, reboots, run options, integrations (Docker, compliance, OpenSCAP, Docker Bench, CVE scanning), approval and host agent down alerts, each with where it comes from:

- **Host override**: the host's own override in **Policies**.
- **Policy *name* (assigned to host)**: a policy assigned directly to the host.
- **Group *group* via *policy***: the winning policy among the host's groups.
- **Default policy** or **Built-in default**.
- **Global alert settings**: no policy sets it, so **Reporting > Alert Lifecycle** decides.
- **Locked by host's policy.yaml**: the host forbids it, so it stays off whatever a policy says. The row says which `policy.yaml` key blocks it and how to allow it (for example `allow_docker_socket: true` in `/etc/patchmon/policy.yaml`, or reinstalling with `PATCHMON_ALLOW_DOCKER=1`).

A policy badge links to that policy. The tab has no switches of its own: change the values in **Policies** (**Edit in Policies** opens the host's override editor). Per-host Docker and compliance switches used to sit on this tab and needed only `can_manage_hosts`; they are now in the host's override under **Host Policies > Host overrides**, which needs `can_manage_policies` as well as `can_manage_hosts`. A role with Manage Hosts but not Manage Policies can no longer change them in the UI. A card at the bottom lists each `policy.yaml` key the agent reported and whether the host allows it. Older links to `?tab=integrations` open this tab.

Status rows sit above the values:

- **Pending configuration changes**, with **Apply** for users with `can_manage_hosts`. Connected agents get the changes now; offline agents get them the next time they check in, and hosts that are being patched when the run has finished.
- **Queued for the next check-in**, when Apply was pressed while the agent was offline or a patch run was active, and **Settings will be sent again**, when a delivery failed and the host needs a re-apply.
- **Docker** access as the agent reports it: **ready**, **unavailable**, or **blocked by policy.yaml on host** with the fix.
- The compliance tools install state (Installing, Ready, Partial, Error) with per-component status.
- On a Mac, a note that the App Store update lookup is on by default and is turned off with `lookup_enabled: false` under `app_store:` in `/etc/patchmon/config.yml`.

**Refresh status** asks the agent to report its current integration readiness immediately, for example after installing OpenSCAP or Docker on the host. It needs the agent to be connected.

### Host-down alerts {#host-down-setting}

The **Reporting** card of the **Policy** tab shows whether this host raises host agent down alerts, after how long the regular check counts it as down, and where each value comes from. If alerts, or the **Host agent down** alert type, are turned off for the whole server, the card says so.

To change it for this host, click **Edit in Policies** and set **Host agent down alerts** in the **Reporting** section of its override:

- **Inherit** (default): the host's policy decides and, where no policy sets it, the global alert settings.
- **On**: raise the alert when this host's agent goes down, even if its policy turns it off. It has no effect while the alert is turned off for the whole server.
- **Off**: never raise the alert for this host, even if its policy or the global setting is on.

This needs both `can_manage_policies` and `can_manage_hosts`. A user without `can_manage_policies` sees **View in Policies** and a note saying who can change the values. The API route `PATCH /hosts/{id}/host-down-alerts` still accepts `can_manage_hosts` alone. To set it for many hosts at once, use the **Reporting** section of a policy; see [Host Policies](#host-policies).

Use **Off** for hosts that are expected to be intermittent (dev laptops, ephemeral CI runners) so they don't spam your alert channels.

### Docker (conditional)

Appears when the Docker integration is turned on for the host. The tab is a compact per-host version of the fleet-wide [Docker Inventory Tour](#docker-inventory-tour).

Sub-tabs: **Stacks**, **Containers**, **Images**, **Volumes**, **Networks**. Each sub-tab shows counts in a badge next to its name.

The containers and images lists show an update status for each row, and users with `can_manage_hosts` get a **Check for updates** button that runs the image update check on this host straight away. See [Image Update Checks](#image-update-checks).

### Patching

Per-host patch run history and trigger point. Shows:

- A **Pending updates** panel, for users with `can_manage_patching`, showing how many security updates and how many updates in total the host has pending, with two buttons:
    - **Patch security updates (N)** opens the Patch Wizard for this host with every pending security update selected, as a `patch_package` run, so you can trim the list, validate and approve it. On Windows only the updates PatchMon can patch are included.
    - **Patch all updates (N)** opens the same wizard as the **Patch all** button in the header. On a Windows host N counts only what Patch all installs. What it leaves out is listed below the buttons, for example "1 driver update isn't included. Choose it with Patch selected."; the link opens the host's packages with those updates selected.

  When only such updates are left, the sentence at the top of the page says so: "win-01 is online and up to date with Patch all; 1 optional update is left." If one of them is a security update it says instead: "Patch all installs none of the waiting updates; 1 is a security update. Choose it with Patch selected." The button stays on, because the agent looks for updates again when the run starts. The **Packages** page of the host shows the same hint. The **Outdated** figure still counts these updates.

  On a phone the same panel is at the top of the host page. Both buttons are disabled while the agent is offline or when there is nothing to patch, and the reason is shown under them. **Patch security updates** is also disabled on Arch Linux hosts, which do not support partial upgrades; use **Patch all updates** there.
- A filterable, sortable, paginated list of runs for this host.
- Status chips (queued, running, completed, failed, approval pending).
- Inline output for completed runs.
- The **Patch all** button at the top of the Host Detail page starts the same run as **Patch all updates** from any tab.
- A link to the host's reboots, which are listed in [Agent Activity](#agent-activity) under the **Reboot** type.

### Compliance (conditional)

Appears when compliance is turned on for the host. Shows the totals of the latest scan and the state of the scanner; **View Full Details** opens the failed rules. The agent installs OpenSCAP automatically when the integration is enabled; this tab surfaces that install's progress plus scan output.

On a Mac the tab shows NIST mSCP results. There is no scanner to install, the profile picker lists the mSCP baselines (CIS Level 1 and 2 via the NIST mSCP mapping, NIST 800-53r5, NIST 800-171, CMMC, DISA STIG), and results are report-only.

On Windows Server the tab shows results against Microsoft's Azure security baseline. There is no scanner to install, there is one profile, and results are report-only.

### Vulnerabilities (PatchMon PRO)

Every host has this tab. Without a licence that includes CVE scanning it shows a padlock and a licence notice. With one it shows the CVEs of Linux and macOS hosts with the package or program each one is in, the fixed version and whether this host can install it, plus the host's findings: firewall state, open ports, local accounts (empty passwords, unused administrators, accounts that never logged in), expiring certificates and running programs that no package manager updates.

The tab shows, without scrolling in a usual desktop window:

- The risk score, the critical CVEs, the updates you can install, whether the host needs a restart, and the last scan.
- **What to do on this host**: the most important actions, each with its button. The arrow opens all of them on the Vulnerabilities page.
- **Reachable from the network**: the ports other machines can reach, the program behind each and its CVEs. The number of findings and the arrow open everything about the host's exposure: findings, listening ports, firewall rules, users, websites and programs that belong to no package.
- **CVEs on this host**: search, sort and filter them, and click one for its details. The arrow opens the same list on the Vulnerabilities page.

Notes about the last scan stand above these lists. **Read all** shows them in full.

**CVE scanning is off until you turn it on.** On a new install the **Default** policy has **CVE scanning** set to **Off**, so no host is scanned, even with a licence that includes it. To turn it on you need `can_manage_policies` and `can_manage_hosts`:

1. Click **Host Policies** in the sidebar and, on the **Policies** tab, open the **Default** policy. To turn it on for some hosts only, open the policy that is assigned to them, or pick one host on the **Host overrides** tab.
2. Under **Integrations**, set **CVE scanning** to **On**.
3. Click **Save**. CVE scanning does not need **Apply**.

The Default policy's value reaches every host, unless the host's own policy or override sets **CVE scanning** itself. If your licence covers fewer hosts than you have, turn it on only for the hosts you want scanned: a host takes one of the licence's places at its first scan and keeps it (see **CVE scanning limits** below). PatchMon then asks each connected Linux and macOS agent to scan straight away, up to that limit. Windows and FreeBSD hosts are not scanned, even where their policy says **On**. To check a host, open its **Policy** tab: under **Integrations**, **CVE scanning** shows **On** and where that value comes from. The results appear on its **Vulnerabilities** tab once the agent has sent its inventory. Scanning stays off if the host's `policy.yaml` sets `allow_vuln_inventory: false`, or if its `mode` is `security-only` or `report-only` and `allow_vuln_inventory: true` is not written there.

If you upgraded from a version without Host Policies, hosts that had already been scanned keep CVE scanning on: the upgrade gave each of them a host override with **CVE scanning** set to **On**. Changing the Default policy does not turn it off on those hosts; change their overrides instead.

The fleet overview is the **Dashboard → Vulnerabilities** tab. It fits in the window: the risk trend, **Can it be fixed?** and the top vulnerable packages on top, the threat map with your hosts by risk and **What to do next** below. Larger windows show more hosts, and the arrow in the corner of a card opens the full list. **Patch everything with a fix** opens the patch wizard with every host and package that has an update to install. Nothing starts until you finish the wizard.

The **Vulnerabilities** page in the sidebar, next to Compliance, opens on its **Actions** tab: one line for each thing to do, in the recommended order, starting with what is known to be exploited.

- **Find an action**: use the buttons above the table (**Patch now**, **Restart needed**, **Fix not in your repos**, **Not known yet** if there are any, **No fix yet**, **Ports and firewall**, **Software to check**), search for an action, host, package or CVE, or filter by severity, host or host group. Click a column name to sort and the funnel next to it to filter. The address keeps your filters, so you can share or bookmark it.
- **See the details**: click a line. A panel shows why it matters, the CVEs, the hosts with their installed version and their next patch window. The up and down arrow keys go through the list while the panel is open.
- **Patch**: **Patch** opens the patch wizard for that line. Or tick several lines and choose **Patch selected**. Each host gets only the packages it needs, and with a filter by host or group only the hosts of that filter are patched. One run can install at most 100 chosen packages: for a host that needs more, PatchMon says so first and offers to install all of its pending updates instead. One run can take at most 500 hosts: with more, PatchMon asks you to choose a host group first. Patching needs the *Manage Patching* permission and keeps to your approval rules and patch windows.
- **Reboot**: for installed updates that are not in use yet. It needs the *Reboot Hosts* permission.
- **Columns** chooses which columns the table shows, in which order. Your browser remembers it.

The **Fix** column uses the same words on every Vulnerabilities page; they are explained below the tabs.

Five more tabs of the **Vulnerabilities** page show the details. Their tables work like the Actions table: sort, filter, choose columns, and click a line for a panel with the details.

- **CVEs**: every open CVE once, with one line on what it is, its severity, CVSS and EPSS scores, packages, hosts and fix. Search by CVE ID, package, host or summary. Filter by severity, fix, host or group, or with **Exploit public**, **Known exploited** and **On an open port**. The panel shows the full details and the affected hosts. **All CVEs** on a host's own tab opens this list for that host.
- **Packages**: the packages with known CVEs, with the worst severity, the number of CVEs and hosts, the fixed version and the fix. The panel shows the installed packages behind a name, its CVEs and its hosts. **Patch** opens the patch wizard for a package that has a fix, and **Patch selected** for the packages you tick. Both need **Manage Patching**.
- **Exposure**: findings other than CVEs: **Ports** (exposed or risky listening ports), **Firewall** (hosts without an active firewall), **Firewall per host** (the state on each host), **Users** (stale or insecure accounts), **Websites** (website and certificate problems), **Blind spots** (running programs that belong to no package, except the PatchMon agent builds your server offers) and **Kernel** (hosts that do not run their newest installed kernel).
- **Hosts**: every host with its risk, CVEs, restart state, exposure and firewall. Filter with **Exposed**, **Restart needed** and **Not scanned**, or tick hosts and choose **Scan selected**.
- **Scans**: every scan of the last 90 days, with its status, how long it took, what it looked up and a note if something was left out.

Each CVE on a host has one status:

- **Fix available**: this host's repositories offer an update that fixes it, confirmed by a fixed version at or below the offered one or by the update's own changelog or advisory.
- **Restart to apply**: the fix is installed (usually a newer kernel) but not running yet. Kernel CVEs keep this status until the host runs a kernel with the fix: what is installed never closes them. If the newer kernel is removed again, they show whether its update is available. If PatchMon cannot tell which kernel runs, for example one you built yourself, or if the fix is for another vendor's kernel (as on Raspberry Pi OS), they show **Not known yet**. Updates can move on to a newer kernel series, as Ubuntu's HWE and cloud kernels and Debian backports do. The CVEs then show **Fix available** while the newer kernel is on offer and **Restart to apply** once it is installed. They close only after the restart, when the next scan has checked the new kernel. When a host changes to another kind of kernel, its CVEs are those of the new kernel after the next complete scan. On Debian and Ubuntu the agent also reads the changelog of the newest installed kernel of the same series and kind, so that a host whose first scan comes after the kernel update shows them too. Some Debian kernel updates replace the installed kernel under the same name. A host with an agent older than 2.2.0 that reports no boot time can then keep **Restart to apply** after the restart: update the agent, and the next scan clears it. If the changelog is missing or does not go back to the running kernel, the host still shows that it runs an older kernel than it has installed (**Exposure**, **Kernel**) and needs a restart.
- **Fix not in your repositories** (**Fix not in your repos** in the tables): a fixed version exists, but this host's repositories do not offer it. Refresh the package lists, or enable the security or ESM repository that has it. A package that the host holds (`apt-mark hold`), locks or excludes has this status too, until you release it. So do components of programs that no package manager owns, and macOS applications: PatchMon can't install those updates, so update the program itself. An application whose update Homebrew, the App Store or Software Update offers on that Mac has **Fix available**.
- **Not known yet**: a fixed version exists, but PatchMon cannot tell yet whether this host is offered it, for example because the host has not sent a package report. Or the distribution lists the package as affected, but has not confirmed it or published a fix. Those CVEs are shown separately: they do not count towards the risk score or the CVE totals. The **Open CVEs** tile shows their number beside the count when there is room, and always in its tooltip, and the CVEs table lists them too, so its total is the sum of both.
- **No fix yet**: nobody has published a fixed version.

**Counts with a plus.** A count such as **489+** is a lower limit: the CVE service does not list every CVE of a package, or a scan could not check everything. Point at the plus or the information icon, tap it or reach it with the Tab key to read why. The host's page names the packages, for example "linux has 5,845 CVEs, 200 are listed." When the host has another version of that package since, or runs another kernel, those numbers go, because they were for the old version. The plus stays until the next scan that brings results, because nobody has checked the new version yet: the page says "linux has another version since the last scan, so more CVEs can apply." Until then an empty list says **No CVEs found so far**. A package that you remove loses its plus at once. The risk score counts only the listed CVEs.

A CVE that affects several hosts or packages counts once, in the best of these states. The CVEs, Packages, Actions and Hosts tabs, a host's own tab and the Dashboard all use the same states. They follow each new package report from the host, for example after a patch run, without waiting for the next scan: a CVE whose fixed version is now installed disappears. New CVEs are found by the next scan.

**The PatchMon agent itself.** PatchMon recognises its own agent by the SHA-256 of the agent builds your server offers, and does not report it as an unmanaged program. An agent that reports an older version than your server offers is no finding either: update it. If a program at the agent's path has the current version but another SHA-256, a finding says that it "is not a PatchMon agent build this server knows": check where it came from. CVEs in the components of an older agent lead to the action **Update the PatchMon agent**.

An empty result never stands alone. Wherever a vulnerability page shows nothing to report (**No actions needed**, **No open CVEs**, **No vulnerable packages**, **Nothing to fix here**, and the **What to do next**, fixability and top packages panels on the Dashboard), it also says what was checked: how many of the enrolled hosts have been scanned (for example "Checked 38 of 40 hosts. 2 hosts have not been scanned yet, so nothing is known about them."), when the most recent scan finished, that only software matched against known CVE records is covered, and how many unconfirmed matches are left out of the count. A host's own **Vulnerabilities** tab says when that host was last scanned. Hosts that have not been scanned are listed on the **Hosts** tab of the Vulnerabilities page and can be scanned from there if their policy has CVE scanning on.

On a Mac the scan covers macOS itself, applications in `/Applications`, and Homebrew formulae, matched against the NVD by product name and version. Coverage is narrower than on Linux:

- Only a curated list of common applications and formulae is matched: browsers, Apple's own apps, Teams, OneDrive, Zoom, Docker Desktop, 1Password, VS Code, JetBrains IDEs, VLC and similar, plus formulae such as OpenSSL and curl. Other applications are listed in the inventory but never get CVEs.
- Microsoft Office is not matched, because the NVD does not record Office for Mac versions in a form that can be compared.
- CVEs that the NVD lists only for Windows, Linux or mobile versions of an application are left out.
- Application CVEs are fixed by updating the application itself (its own updater, the App Store, Homebrew or Software Update), so their actions cannot be sent to patching. Homebrew formula upgrades can.
- There is no check for running programs outside a package manager, and no web server certificate check.
- Findings cover the macOS application firewall (or pf), open ports, administrators and local accounts. Password states come from Directory Services and never from password hashes.

Where CVE scanning is on, the agent collects its inventory once a day and when you click **Scan now**. After **Scan now** has started a scan, the page refreshes itself every 10 seconds for 3 minutes. Hosts whose agent is too old to collect an inventory are skipped with the message "Please update agent first"; update the agent and the host can be scanned once it reconnects. A host whose policy has CVE scanning turned off is skipped with "CVE scanning is turned off in the host's policy": **Scan now** does not turn it on. The server also refuses its uploads, so the agent pauses its scheduled scans for a week. Turning CVE scanning back on asks each connected agent to scan straight away, which also resumes its scheduled scans; a host that was offline at the time is asked when it reconnects. A skipped host does not use any of the licence's host or daily scan allowance.

**CVE scanning limits.** The licence sets one allowance of hosts including Macs, and how many scans each host gets per day. A host counts once if it is a Mac that has reported in the last 30 days, holds a CVE scanning place, or both, so the 25 hosts that Community Registered unlocks include your Macs. A Mac that is already counted can always be scanned. Once the allowance is used, other hosts are not scanned from **Scan now** or by a host policy, whatever the licence's over-limit mode, and new Macs cannot enrol on a licence that refuses hosts over its limits. These limits never affect other hosts: enrolment of Linux, Windows and FreeBSD hosts, patching and every other feature carry on as normal. Hosts take a scanning place the first time they are scanned and keep it, so the hosts scanned first stay scanned; a place is freed when its host is deleted, or when a Mac has not reported for 30 days. A limit the licence does not set is unlimited. Scans started from **Scan now** or by a host policy always respect CVE limits; the agent's daily uploads beyond a limit are refused only on a licence that refuses hosts over its limits, and otherwise accepted with a warning in the server log. Once every place is taken, other hosts are not scanned. The **Hosts** tab shows them as **Not scanned: host limit**, with a note such as "Your licence covers 25 hosts including Macs. Add a pack to cover more." (using your licence's number), and the host's vulnerability page says the same. When a host has used its scans for the day (counted per UTC day), further scans from **Scan now** are skipped, and so are the agent's daily uploads on a licence that refuses hosts over its limits, without an error, and PatchMon says, for example, "Your licence allows 1 CVE scan per host a day. The next scan is possible on 2 January at 00:00." The time is midnight UTC, shown in your browser's time zone. The limit is per host: a host that has used its scan does not stop another one. Each message links to the Licence page (**Get a licence**) on an unlicensed self-hosted install, and to the PatchMon client portal otherwise. Viewing the page needs **View hosts**; starting a scan needs **Manage hosts**. Opening a CVE's full record uses one CVE lookup from the licence's monthly allowance, once per CVE. The CVE service also limits how much can be looked up per minute. If a scan reaches that limit, PatchMon tries again shortly, and otherwise with the host's next inventory. Until then, results can be incomplete.

**Proxmox kernels.** The kernel of Proxmox VE, Proxmox Backup Server and Proxmox Mail Gateway hosts is not checked for CVEs yet. Their Debian packages are checked. CVEs in packages that Proxmox builds itself, such as `pve-qemu-kvm`, can be missed.

**Programs without a version.** Some programs, such as Go programs built from source, report no version. PatchMon checks the Go version and the libraries of such a Go program, but not its own code. The host's **Vulnerabilities** tab says so and names the program by its path.

**Scans that brought no result.** A scan does not count towards the day's limit when it failed, when the CVE service left more than half of the host's packages unanswered, or when the service has no data for the host's operating system. You can start another one 10 minutes later. This applies to two scans per host a day; a third one counts. A scan refused because of the monthly CVE limit does count. The host's **Vulnerabilities** tab and the **Scans** tab say what happened and what you can do:

| What PatchMon says | What it means | What to do |
|---|---|---|
| **PatchMon could not reach the CVE service** | The service was unreachable, or busy after three tries | Scan again in a few minutes. If it keeps happening, check that the PatchMon server can reach the CVE service |
| **The CVE service has no data for** your host's system | The CVE service this server uses has no source for this operating system. If the service says so in advance, the page shows it before the first scan. The host shows **Not checked yet**, never **No known vulnerabilities**, unless CVEs were found in other software | Scanning again does not change it. Ask PatchMon support about the system |
| **The CVE service did not recognise** 12 of 310 packages | The system is covered, but these packages are not, for example because they come from your own repository | Check them with their vendor. Scanning again does not help |
| **The CVE service gave no answer for** 200 of 310 packages | The answer was incomplete | Scan again |
| **The CVE service did not accept the licence**, or **has no access to the CVE service** | The server's licence or API key is the cause | Check **Settings → Licence**, then scan again |
| **Monthly CVE limit reached** | See below | Wait for the date shown, or change the licence |

If the host has results from an earlier, answered scan, such a scan does not replace them: they stay with their date, and the host is marked **Last scan incomplete** in the lists. CVEs, packages and actions that rest on such results carry a small clock in their lists: point at it, or click the line, to see from which scan they are. The same goes when later scans fail, for example while the server cannot reach the CVE service. Nothing is deleted: after 7 days the host also says **Not checked since** with the date, and it stays in the risk score and the trend with its last known risk. Only when the host moves to another operating system or to a release with its own security data, such as from Debian 12 to 13 or from Rocky Linux 9 to 10, do its old results end at once. An update within a release, such as from Rocky Linux 9.5 to 9.6, changes nothing. After such a change the host shows **Not checked since** without CVEs, outside the score, until a scan brings new results. A host without earlier results shows **Not checked yet**, and does not count as scanned, in the risk score or in the trend. If the CVE service lacks single sources, the host's page names them.

**Scan now** reads **Scan again** after such a scan. While a scan cannot start, the button is disabled and the reason is next to it, with the time if there is one: a scan is running, the limit is used, the agent is offline or too old, or the policy has CVE scanning off.

**The first scan starts by itself.** When CVE scanning is turned on for a host, in a policy or an override, PatchMon asks its agent to scan, and that scan counts towards the day's limit. The override page shows beside the setting, and the host's **Vulnerabilities** tab shows, that the scan was requested, that it runs, and what it found, without a reload. The pages watch for up to 15 minutes, then say so and offer **Refresh**. If the limit is then used, **Scan now** answers with the time of that scan, the number of CVEs found and when the next one is possible. CVE scanning is not supported on Windows and FreeBSD: turning it on has no effect there, and both places say so.

**CVEs without a severity.** New CVEs are often published before they have a score. PatchMon asks for such a CVE again about once a day, with the host's next scan. This uses none of the monthly CVE lookups.

**Incomplete scans.** A scan is marked **Partial** when it could not check everything. The CVE service lists at most 200 CVEs of a package, which a kernel usually exceeds. That does not make a scan partial, but the counts of that host are then a lower limit, and the page says so. CVEs that an earlier scan listed for the same version stay, so a CVE does not disappear only because the service lists others. For the same reason the number of CVEs, the risk score and the trend can rise although nothing on the host has changed. A scan is partial, for example, because the details of some CVEs could not be loaded. If the last scan was partial or did not finish and the list is empty, the host's **Vulnerabilities** tab shows **No CVEs found so far**, because CVEs can be missing.

**When the monthly CVE limit is reached.** This concerns only licences with a monthly CVE limit. If the CVE service refuses a scan because that limit is reached, the host's **Vulnerabilities** tab says **Monthly CVE limit reached**, when new results start again if PatchMon knows it, and the date of the results it still shows. The host keeps its earlier results, still counts as scanned on the overview, and is marked **Last scan incomplete**. If no CVE is left on it, for example after you patched it, it says **No CVEs found so far** instead of **No known vulnerabilities**, because its software may have changed since. While the limit lasts, results older than 7 days keep this mark and their date, without **Not checked since**. A host that was never checked shows **Not checked yet**, and does not count as scanned. PatchMon tries again with the host's next inventory.

**What one scan can hold.** For each host the server keeps up to 60,000 entries (one CVE in one package) and 5,000 other findings, looks up 20,000 packages, and reads 10,000 CVEs from the changelogs of one source. That is far more than a usual host has: a Debian 12 server with 10,000 packages that was never updated has about 59,000 entries. Beyond a limit, the known exploited, most severe and newest CVEs stay, the scan is marked **Partial**, and the host's **Vulnerabilities** tab and the **Scans** tab say what is left out. A scan that runs while the server restarts continues afterwards. If the server ends without a proper stop (a crash or a power cut) while it matches a host, that scan is marked **Failed** and is not repeated; the next inventory from the host, or **Scan again**, starts a new one.

**CVE live updates (coming soon).** Our CVE service does not offer live updates yet. Until it does, **Settings → Licence** shows **Coming soon** for a licence that includes them, neither of the two alerts below is raised, and CVE records change only when a scan fetches them again. Once the service offers them, the page changes to **On** by itself, within about a day, on a server with an online licence. A server with an offline licence never asks for live updates, so its page keeps saying **Coming soon**. From then on a server with an online licence asks the PatchMon CVE service every 15 to 20 minutes which of the CVEs it has seen have changed, and updates them without waiting for the next scan. Only CVEs open on at least one of your hosts can raise an alert, and only when the change makes them worse than what PatchMon already holds:

- The CVE is added to the CISA Known Exploited Vulnerabilities catalogue, or becomes known to be used in ransomware: **CVE risk raised**, critical.
- A public exploit appears, or a new exploit source is listed: **CVE risk raised**, error.
- The severity rises to high or critical: **CVE risk raised**, warning (error when it reaches critical).
- A fix becomes available where there was none: **CVE fix available**, informational. The affected hosts are rescanned.

Each alert names the CVE and the hosts it is open on (up to 20, then a count). A CVE that live updates report as withdrawn (rejected) is closed on every host without an alert, once the CVE service confirms the rejection. At most 50 are closed this way per poll, and each batch is recorded in the audit log (`vuln_cves_rejected`, or `vuln_cve_rejections_skipped` for any left open). Scans drop rejected CVEs too, with or without live updates: when a scan learns that a CVE has been rejected, its findings are closed on that host and the scan writes one `vuln_cves_rejected` audit entry with the count. A rejected CVE that is later reinstated comes back at the next scan. Other changes, such as a lower severity or a new vendor advisory, update the record silently. Every change rescans the affected hosts from their last inventory, without contacting the agent and without using the daily scan allowance; these scans show as **CVE update** on the **Scans** tab. Both alerts are on by default and routed to Internal Alerts; see [Alert types implemented today](#alert-types-implemented-today). Without live updates on the licence, or while they are coming soon, CVE records change only when a scan fetches them again.

### Terminal

Browser-based SSH session to the host. **Direct** is the default: the PatchMon server connects to the host's SSH port. **Proxy via Agent** goes through the agent's existing connection, so the host needs no inbound port. Typical workflow:

1. Open the **Terminal** tab and choose **Direct** or **Proxy via Agent**.
2. PatchMon fetches a short-lived SSH ticket and opens the session.
3. In Proxy mode, the agent connects to SSH on its own host and relays the session.
4. AI-assisted analysis is available within the terminal UI.

On a Mac the connection form shows a **Connecting to a Mac** panel: turn on Remote Login, enable the agent's SSH proxy, and sign in with your macOS user name. See [Web SSH Terminal](#web-ssh-terminal).

**Proxy via Agent** also needs `ssh-proxy-enabled: true` in the agent's `config.yml`. **Direct** does not. This is **not** a UI toggle, due to its security implications. See the SSH section of Agent Configuration Reference.

On Windows hosts the tab connects to the Windows OpenSSH Server, which is not enabled by default. See [Windows hosts](#web-ssh-terminal-windows).

### Credentials Modal

Choose **Actions > API keys** in the page header to open the modal. Two tabs:

#### Quick Install

A copy-ready install command for this host, pre-populated with its API ID and API key. Options:

- **Force install (bypass broken packages)**: Linux / FreeBSD only.
- **Self-signed certificate (SSL bypass)**: Windows only.
- **Use curl instead of Invoke-WebRequest**: Windows only, workaround for hosts where PowerShell's downloader is blocked.

On a Mac the tab also has a **macOS installer package** section with the package download and the enrolment code. The code needs the plaintext API key, so regenerate credentials first if the key shows as hashed. See [macOS hosts](#adding-a-macos-host).

Click **Copy**. You're automatically moved to the **Waiting for Connection** screen, which polls until the agent connects and sends its first report. This is identical to step 4 of the Add Host wizard.

#### API Credentials

- **API ID**: copyable.
- **API Key**: obscured by default. The plaintext key is **only** available if it was just created or regenerated; otherwise the field shows *(hashed - not usable)*: the stored key is a hash.
- **Regenerate** (on the **Quick Install** tab, in the **API Key Not Available** notice): creates a new API ID and key and invalidates the old ones. Use this if credentials have been lost or compromised. The agent on the host will need to be reconfigured or the install command re-run. Regenerating also clears the host's **Host ID mismatch** and **possible clone** warnings.
- **Re-issued by auto-enrolment**: shown when an auto-enrolment script issued a new API key for this host, with the date. This happens only for a host that the same enrolment token created and that has never reported, typically when a script is rerun after an install failed part-way.

### Common Actions: Where to Click

Quick reference for the most-asked "how do I…" questions:

| Goal | Where |
|------|-------|
| Trigger an immediate report | **Actions** → **Fetch report** |
| Force the agent to self-update | **Overview** tab → **Update Now** |
| Open a shell in the browser | **Terminal** tab |
| See what the agent is doing right now | **Activity** tab |
| Change which host groups the host is in | **Overview** tab → **Host Groups** field (or the Hosts table inline edit) |
| Turn Docker monitoring on / off | **Policies** (the host's policy or an override), then **Apply** in the header; check it on the **Policy** tab |
| Run CIS scans | **Policies** → compliance mode **Scheduled** or **On demand**, then **Apply** |
| Re-copy the install command | **Actions** → **API keys** → **Quick Install** |
| Rotate the API key | **Actions** → **API keys** → **Quick Install** → **Regenerate** |
| Patch this single host | Page header → **Patch all** (opens wizard scoped to host) |
| Permanently remove the host | **Actions** → **Delete** |

### Mobile Layout

On a phone the tabs are replaced with stacked cards: the Overview cards first, then **Network**, **System**, **Reboot** and **Policy**. The **Actions** menu is the same. The arrow on **Enabled integrations** goes to the host's policy card, and the arrow on **Compliance** opens the full compliance details.

Phones do not show the Activity, Docker, Vulnerabilities and Terminal sections, or the full Patching tab. Use a wider screen for those.

### Related Pages

- [Adding a Host](#adding-a-host): how a host gets here in the first place.
- [Managing Host Groups](#managing-host-groups): editing group membership.
- Managing the PatchMon Agent: CLI equivalents of the actions on this page.
- [Enabling Docker Integration](#enabling-docker-integration): what turning on the Docker toggle actually does.
- [Docker Inventory Tour](#docker-inventory-tour): the fleet-wide view of the data surfaced on the Docker tab.

---

## Chapter 5: Managing Host Groups {#managing-host-groups}

### Overview

Host groups are the primary way to organise your fleet in PatchMon. A group is a named bucket with a colour and an optional description. Each host can belong to any number of groups. Groups appear as a column and filter on the Hosts page, as a scope for host policies, and as a filter in the Integration API.

This page covers creating, editing, and deleting groups, assigning hosts to them, and how groups feed into other parts of PatchMon.

**Permission required:** `can_manage_hosts` to open the Host Groups page, to create / edit / delete groups, and to change which groups a host belongs to. You do not need `can_manage_settings`: a role with `can_manage_hosts` sees **Host Groups** in the settings menu even if it has no other settings pages.

All host groups together can have 8 MB of names and descriptions, and so can all host policies with their settings. That is room for thousands of each. A new one beyond the limit is refused with a message. What is stored stays and can be edited; above 16 MB it can only stay as long or get shorter.

### Where to Find Host Groups

Groups are managed on **Settings → Host Groups** (`/settings/host-groups`): a table of groups with their host counts and create / edit / delete actions. A search box above the table filters the list by group name or description; the search is kept in the address (`?search=`), so you can bookmark or share a filtered view.

The old **Options** page address (`/options`) now redirects to **Settings → Host Groups**, keeping anything after the `?` in the address, so existing bookmarks still work.

### Creating a Group

1. In the left navigation, open **Settings**. The sidebar switches to the settings menu.
2. Click **Host Groups** in the settings menu. The page opens with a table listing existing groups, and a **Create Group** button appears in the top header.
3. Click **Create Group**. A modal titled **Create Host Group** opens.

The form has three fields:

| Field | Required? | Notes |
|-------|-----------|-------|
| **Name** | Yes | Short identifier such as `Production`, `Web servers`, `DB tier`. Shown in the UI and in API output. |
| **Description** | No | Free-text note shown in the group list. Use it for scope or ownership information. |
| **Color** | Yes | A hex value used for the coloured dot next to the group name. Picker + text input; defaults to `#3B82F6` (blue). |

Click **Create Group** to save. The new group appears immediately in the table with a **0 hosts** count.

### Assigning Hosts to a Group

Groups are assigned on the host, not on the group. You have three paths:

#### During enrolment

On step 2 of the **Add Host** wizard (**Host details**) tick each group the host should belong to. See [Adding a Host](#adding-a-host).

#### Inline from the Hosts page

1. Open **Hosts** from **Inventory** in the left navigation.
2. Find the row for the host you want to change.
3. Hover over the **Group** cell and click the pencil (**Edit groups**).
4. Tick or untick groups, then click the green tick (**Save**). Clicking away closes the list without saving.

#### Bulk assign

1. Open **Hosts**.
2. Select multiple rows using the checkboxes in the **Select** column.
3. A bar floats at the bottom of the screen showing how many hosts are selected, with **Fetch Reports**, **Assign to Group** and **Delete** (with `can_manage_hosts`), **Patch selected** (with `can_manage_patching`), **Reboot selected** (with `can_reboot_hosts`) and **Clear**. Users with none of these permissions do not get the **Select** column. On a phone the buttons show icons only. Press **Esc** (or click **Clear**) to clear the selection. **Patch selected** and **Reboot selected** are described in [Patch several hosts at once](#patch-several-hosts) and [Rebooting hosts](#rebooting-hosts).
4. Click **Assign to Group**. A modal lists every group with a checkbox.
5. Tick one or more groups and click **Add to Groups**. The button stays disabled until a group is ticked. All selected hosts are updated in a single call.

> **Note on bulk behaviour:** the bulk assign modal **adds** the ticked groups to each host. The host keeps the groups it is already in. To take a host out of a group, use the inline edit on the Hosts table or the Host Groups selector on the Host Detail page.
>
> The modal calls `POST /api/v1/hosts/bulk/groups/add` with `hostIds` and `groupIds`. It refuses a request that is missing either list, or where either is empty, with `400`. `PUT /api/v1/hosts/bulk/groups` takes the same two lists and replaces the whole group list of each host.

#### From the Host Detail page

Open any host (**Hosts** → click friendly name). On the **Overview** tab, the **Host Groups** field is a multi-select identical to the one on the Hosts list. Tick or untick groups, then click the green tick (**Save**).

### Editing a Group

From **Settings → Host Groups**:

1. Click the pencil icon in the **Actions** column of the group you want to change.
2. A modal titled **Edit Host Group** opens with the current **Name**, **Description**, and **Color** pre-filled.
3. Change whatever you need and click **Update Group**.

Editing a group's name or colour updates it **everywhere**: the Hosts table, the host's detail page, the Patching targets, and the API all pick up the new value immediately.

### Deleting a Group

Deleting a group cannot be undone. PatchMon does not stop you deleting a group that still has hosts.

1. From **Settings → Host Groups**, click the pencil icon in the **Actions** column of the group, then click **Delete Group** at the bottom left of the **Edit Host Group** modal.
2. The **Delete Host Group** modal opens.
3. If the group has hosts, a blue note lists them and says they will be moved to "No group".
4. Click **Delete Group** to confirm.

The hosts stay in PatchMon and keep their other groups. Policies and coordination rules that covered them through this group stop applying to them, and an event rule limited to the group no longer matches. Move the hosts, their policy and any rules to another group first.

> **Note:** Deleting a group does **not** delete hosts. Hosts that were only in that group become **ungrouped** and still appear in the Hosts list. They can be reassigned to another group later.

### Filtering by Group

#### On the Hosts page

The Hosts search and its **Filters**, **Columns**, grouping, **Hide Stale** and **Export** controls sit in the top header (on a phone, in a row under the page name). On a wider screen the search starts as a compact **Search hosts** button: click it to expand the box, which pushes the other controls to the right. It stays open while a search is active and closes again when you click away with the box empty or press Escape.

1. Click **Filters** in the header. A filters popover opens under the button.
2. Open the **Host Group** dropdown. It lists every group plus an **Ungrouped** option.
3. Pick a group. The table reloads showing only hosts in that group.
4. Click **Done** or anywhere outside the popover (or press **Esc**) to close it. **Clear filters** in the popover resets every filter.

Each active filter is shown as a chip above the table (for example `Group: Production` or `Connection: Offline`), and the **Filters** button shows how many are active. Click a chip to remove just that filter, or **Clear all** to remove them all.

You can also deep-link by visiting `/hosts?group=<groupId>`; group-clicks from other parts of the UI (for example the Host Groups page's host count badge) do exactly this.

Every filter on the Hosts page is kept in the address bar: the search box, Host Group, Reporting, Connection, Operating System and OS Version, the column filters, the grouping, **Hide Stale**, and the column sort. Reloading the page, using the browser's back and forward buttons, or sharing or bookmarking the link brings back the same view. Filters left at their default are not added to the address.

#### Filtering by column

Most column headers on the Hosts table have a small funnel next to the column name. Click it to filter that column; the filter runs on the server, so it covers every host in your inventory, not just the page on screen.

- **Value columns** (Group, OS, OS version, Agent, Config version, SSG version, Auto-update, Reboot, Integrations) open a list of the values your hosts actually have, most common first, with a host count beside each. Tick one or more values to show hosts with any of them. Type in the search box to find a value that is not in the first 50. **(Blanks)** matches hosts with no value, and **No group** in the Group list matches hosts that are in no group.
- **Text columns** (Name, Hostname, IP address, Notes) take a "contains" search. Hostname, IP address and Notes also offer **Only (blanks)**.
- **Reporting** and **WebSocket** offer the same choices as the Reporting and Connection filters in the **Filters** popover, with a host count next to each choice. They use each agent's live connection. While either filter is applied, the list refreshes when the number of connected agents changes and at least every 30 seconds while the tab is visible; when showing all hosts it refreshes once a minute instead, not when the count changes. Between refreshes the result can briefly differ from the status pills while an agent connects or drops.

Filters on different columns combine (a host must match all of them), and the counts in each list already take your other filters into account. A filled funnel marks a column with an active filter, and each one also appears as a chip above the table, for example `OS: Ubuntu, Debian`. Click **Clear** in the funnel, the chip, or **Clear all** to remove it.

Column filters are not available on a phone, where the table is shown as cards; their chips still appear and can be removed there. Uptime, Updates, Security, Last update, Last patched and Last patch status have no column filter yet: use the dashboard cards or the **Needs Updates** stat for those.

#### Exporting the host list

Click **Export** in the header to download the hosts as a CSV file named `patchmon-hosts-<date>.csv`. The export:

- includes every host matching your current search and filters, across all pages, not just the rows on screen,
- keeps your current sort order,
- contains the columns you have made visible, in the same order (the selection checkbox and actions column are left out),
- writes counts as numbers, groups and integrations as a `;` separated list, and Last update and Last patched as ISO 8601 timestamps.

Cells that start with `=`, `+`, `-` or `@` are prefixed with an apostrophe so that a spreadsheet application does not run them as formulas. The file is UTF-8 with a byte order mark so that Excel shows non-English characters correctly.

#### Default columns

By default the Hosts table shows, in this order: Name, WebSocket, Reporting, Updates, Security, Reboot, Last patched, Last patch status, Group, OS, Last update, Agent, Integrations and Actions, so the status and update columns fit on a laptop screen. Hostname, IP address, OS version, Config version, Auto-update, Uptime, SSG version, Notes, Hypervisor and VMID are hidden; turn any of them on with **Columns**. If you have already arranged the columns yourself, your layout is kept, and a column added by an update appears in it: **Last patched** and **Last patch status** come straight after **Reboot**. **Reset to Default** in **Columns** switches to this layout.

#### Last patched and Last patch status

- **Last patched** is the date and time the host's most recent successful patch run completed. A host with no completed run shows **Never**.
- **Last patch status** is the status of the host's newest patch run, whatever its outcome, so it can read **Failed** or **Scheduled** while **Last patched** still shows an earlier success. Click it to open that run. A host with no patch run shows a dash.

Dry runs count for neither column. Both can be sorted; hosts without a value always come last. On a phone both appear on the host's card.

#### Scrolling the table

The column headers stay in place while you scroll down the Hosts table. When the table is wider than the window, a scrollbar runs along the bottom of the table and a soft shadow appears on the side that has more columns; scroll sideways with the scrollbar, a trackpad, or Shift and the mouse wheel. The other tables in PatchMon behave the same way. On the Hosts table the select checkbox and the Name column stay pinned on the left while you scroll sideways, as long as they are the first columns.

#### Grouping the table

In the header, next to **Columns**, the **No Grouping** dropdown lets you group rows by **Group**, **Status**, or **OS**. Picking **By Group** splits the Hosts table into sections, one per group, each with a count header. Hosts in multiple groups appear under each of their groups. This is a visual grouping, not a filter.

#### Hiding stale hosts

The **Hide Stale** toggle in the Hosts header can be combined with a group filter to narrow a view down to "active hosts in the production group", for example.

### How Groups Feed Other Features

Groups are a **selector** across the product. Wherever a workflow asks "which hosts?" you can usually answer "this group".

#### Patching

- To patch a group, filter **Hosts** by the group, select the hosts and click **Patch selected**.
- Host policies can be assigned to a host group, so a host added to the group picks up that policy. If the policy's trigger is anything but **Manual**, PatchMon starts patch runs on the host by itself, and the policy may also reboot it. Check the group's policy before you add hosts. See [Host Policies](#host-policies).

For the full patching flow, see the Patching chapter.

#### Integration API

The Integration API uses host groups in three ways:

- **Filter**: list only the hosts of one or more groups.
- **Limit**: a credential can be limited to host groups. It then sees and changes only their hosts. If you delete all its groups, it reaches no host.
- **Manage**: a credential with the matching permission can create, change and delete groups, and change the groups of a host.

See [Integration API Documentation](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-host-groups) for the exact endpoints and parameters.

#### Alerts and Reporting

Some alert channels and scheduled reports support scoping by host group so that, for example, the platform team only receives notifications for `Production` hosts while the dev team owns `Staging`. See the Alerts & Notifications chapter for specifics.

#### Dashboards

Dashboard cards and the Hosts summary counts are fleet-wide by default. Individual host-centric views (Host Detail) show the groups a host belongs to as coloured chips.

### Good Practice

A few patterns worth knowing:

- **Keep group names short.** They show up in chips, tables, and filter dropdowns with limited width.
- **One group per purpose.** Environment (`Production`, `Staging`), role (`Web`, `DB`, `Cache`), location (`EU-West`, `US-East`), or owner (`Platform`, `Billing`) are all reasonable axes. Combine them by giving a host multiple memberships instead of creating compound groups like `Prod-Web-EU`.
- **Use colour consistently.** For example: red for production, yellow for staging, green for development. Consistent colours make the chips in the Hosts table and on dashboards readable at a glance.
- **Empty is fine.** Groups with zero hosts are valid; they are often created ahead of time while planning policies. PatchMon lets you delete a group that still has hosts, so check its host count first.

### Related Pages

- [Adding a Host](#adding-a-host): assign groups during enrolment.
- [Host Detail Page](#host-detail-page): edit a single host's group memberships.
- Integration API Documentation: query hosts by group programmatically.

---

## Chapter 6: Package Inventory {#package-inventory}

### Overview

The **Packages** page is PatchMon's fleet-wide package inventory. It aggregates every package reported by every agent across your fleet into a single searchable list, with one row per unique package name, showing how many hosts have it installed, how many need updates, whether any of those updates are security-flagged, and which repositories supply the latest version.

This page walks through the Packages list, the filters, the per-package detail page, and how the inventory ties into the **Outdated Packages** card on the Dashboard.

**Permission required:** `can_view_packages` to view packages. `can_manage_patching` to trigger patch runs from this page.

### Getting There

Open **Inventory** in the left navigation and click **Packages**. The page shows a summary row and a paginated table; the search, **Filters** and **Columns** controls sit in the top header, as on Hosts, with a row of removable chips above the table for every active filter.

You can also deep-link:

- `/packages?host=<hostId>`: pre-filter to a specific host.
- `/packages?filter=outdated`: only packages with at least one pending update.
- `/packages?filter=security` or `/packages?filter=security-updates`: only packages with security updates available.
- `/packages?filter=regular`: only packages with non-security updates.

The Dashboard's **Outdated Packages** card and the Host Detail cards use these query-string shortcuts.

### Summary Cards

The cards count either your whole fleet or one host, depending on the host filter.

Arriving without a host filter, five cards summarise your whole fleet:

| Card | Meaning | Click behaviour |
|------|---------|-----------------|
| **Packages** | Unique package names across the fleet | – |
| **Installations** | Sum of per-host installs across all listed packages | – |
| **Outdated Packages** | Packages with at least one host needing an update | Filters to **Packages Needing Updates** |
| **Security Packages** | Packages with at least one host needing a security update | Filters to **Security Updates Only** |
| **Outdated Hosts** | Distinct hosts that appear in the "needs update" side of those packages | Jumps to **Hosts** filtered to hosts needing updates |

Security update counts only include hosts that have reported their packages. When some hosts have not reported yet, the **Security Packages** card here and the **Security Updates** card on the Dashboard add "N not reported" next to the figure (on a narrow card it moves under the figure rather than being hidden), and hovering the card gives the full sentence (for example "Counted on 38 of 40 hosts. 2 hosts have not reported their packages yet, so their updates are unknown."), so a zero is never read as "the whole fleet is patched".

Arriving with a host filter, for example by clicking **Outdated Packages** on a Host Detail page, a line above the cards reads "Packages on <host>. Every figure below counts this host only." and has a **Clear filter** button that returns you to the fleet view. Three cards are shown, and every figure counts that host alone:

| Card | Meaning | Click behaviour |
|------|---------|-----------------|
| **Packages** | Packages installed on this host | – |
| **Outdated Packages** | Packages on this host needing an update | Filters to this host's packages needing updates |
| **Security Packages** | Packages on this host needing a security update | Filters to this host's security updates |

**Installations** and **Outdated Hosts** are hidden when a host filter is active. Both are fleet measures: on a single host each package is installed exactly once, so Installations would only restate Packages, and Outdated Hosts is not a per-host figure at all.

The **Outdated Packages** and **Security Packages** cards keep whatever host filter is active, so clicking them narrows the list rather than resetting your scope. The **Outdated Hosts** card jumps you out to the Hosts page rather than filtering in-place.

> **Note:** the fleet-wide figures come from a periodic statistics snapshot rather than a live query, so shortly after an agent reports they can trail the table by a few minutes. The host-scoped figures are read live and always agree with the list beneath them.

### The Filter Toolbar

Above the table:

- **Search**: free-text search across package names (debounced, matched server-side).
- **Category**: package category as reported by the underlying package manager (only populated for managers that expose categories, primarily apt/dpkg).
- **Update Status**: the main filter. Four options:
  - **All Packages**
  - **Packages Needing Updates**
  - **Security Updates Only**
  - **Regular Updates Only**
- **Host**: limits the list to packages present on a single host. When set, the page shows only that host's packages and unlocks the **Patch all** button to run a patch on just that host.
- **Deprecated only**: shown when you have Macs. Lists only packages that Homebrew has marked as deprecated or disabled on them.
- **Requested only**: shown when the **Host** filter is set to a Mac. Hides Homebrew dependencies that were not installed on request.
- **Columns**: customise which columns are visible and in which order.

> **Note:** The toolbar filters by a single **host**, not by **host group**. To review packages across a group, open the **Hosts** page, filter by group, bulk-select the hosts, and review their packages via the individual host links or patch wizards. Group-wide patching is driven from the Patching page, not from here.

### Reading the Table

Default columns:

| Column | Content |
|--------|---------|
| **(select)** | Checkbox. Tick to include the package in a multi-host patch run. |
| **Package** | Package name with a `Package` icon. Click the name to open the Package Detail page. An `Info` bubble appears when the package has a description; click it to see the description in a modal. |
| **Installed On** | Number of hosts with the package. When some (but not all) of those hosts need an update, the column shows `N/M hosts` (for example `3/12 hosts` means 3 of 12 are outdated). Clicking the cell opens the relevant set of hosts on the Hosts page. |
| **Status** | One of three badges: **Up to date** (green), **Update Available** (amber), **Security Update Available** (red, with a shield icon). |
| **Latest Version** | The newest version PatchMon has seen reported across all hosts for this package. |
| **Source Repos** | Repo chips. If more than three sources are reported, the overflow is shown as `+N`. |

With a host filter active, **Installed On**, **Status** and **Latest Version** describe that host alone: Installed On reads `1 host` and opens that host, Status is that host's own update state, and Latest Version is the version available to that host (or its installed version when it is up to date).

The **Columns** button lets you hide any column except the select checkbox, drag to reorder, and reset to default. The column layout is persisted locally in your browser.

#### How "Installed On" is calculated

The count includes every host PatchMon has seen reporting the package, regardless of version. The "needs updates" part of `N/M hosts` is hosts whose currently installed version is older than the latest version available from their configured repositories.

#### Security vs Regular updates

A package is "security" when at least one host sees a security-flagged update for it (typically because the update is pulled from a distribution's security channel such as `*-security` on Debian/Ubuntu or a vendor advisory on RHEL). Regular updates are non-security package upgrades. The **Status** column surfaces whichever priority is higher.

### Sorting and Pagination

- Click any sortable column header to toggle sort direction.
- The status sort uses a priority: **Security Update Available** first, then **Update Available**, then **Up to date**, so ascending order puts the highest-risk packages at the top.
- The page size selector (bottom of the table) supports 25, 50, 100, or 200 rows. Your choice is remembered per browser.

### Clicking into a Package

Clicking a package name (or using the filter chip from a host's detail page) opens `/packages/<id>`, the **Package Detail** page. Two tabs:

#### Hosts tab (default)

Lists every host where the package is installed. Key elements:

- Top summary cards: **Updates Needed**, **Latest Version**, **Updated** (when PatchMon last saw a report for the package), **Hosts with Package**, **Up to date**.
- A **Source Repositories** strip showing every repo across the fleet that supplies this package (click through to a repo detail).
- **Description** panel: the package description as reported by the host's package manager.
- **Only pending update** filter: ticked by default; untick to see every host, including ones already up to date.
- **Search**: filters the host list.
- Per-row actions: you can trigger a targeted patch of this one package on any host. On Windows hosts, Windows Updates and apps that winget can upgrade are patchable; apps winget does not recognise are marked **Not patchable** (see [Windows patching](#windows-patching)).
- Select multiple rows and use **Patch selected** to run the same upgrade across many hosts in one patch run.

#### Activity tab

Completed patch runs that included this package, with host and time. Useful for "when was this update installed across the fleet?" questions.

### Bulk Patch from the Packages Page

Two flows produce a patch run from the Packages page:

#### Patch selected packages across chosen hosts

1. Tick the checkbox on each package to include. A bar floats at the bottom of the screen showing `N packages selected`.
2. Click **Patch selected** in that bar. Press **Esc** (or click **Clear**) to clear the selection instead.
3. The **Patch wizard** opens in multi-host mode, discovers which hosts have the selected packages installed and need updates, and lets you pick which to include.
4. If the **Host** filter is already set to a single host, the wizard locks to that host to avoid offering unrelated hosts.

Arch Linux hosts are listed as **Not patchable** in the wizard, and **Patch selected** is disabled when the Host filter is an Arch host. Use **Patch all** on those hosts. See [Arch Linux patching](#arch-patching).

#### Patch all on a single host

1. Set the **Host** filter to one host.
2. Click **Patch all** in the top header (it only appears when a single host is filtered).
3. Confirm in the wizard to upgrade every outdated package on that host.

Both flows route you into the Patching chapter. See the patch-run pages there for what happens next.

### The Outdated Packages Dashboard Card

The Dashboard can show an **Outdated Packages** card. It is hidden in the default layout; to add it, click **Edit dashboard** on the **Overview** tab and use **Show card** on it. The number shown is the fleet-wide count of packages with at least one host needing an update, which is the same figure as the **Outdated Packages** card on the Packages page when that page is not filtered to a single host.

Clicking the Dashboard card navigates to `/packages?filter=outdated`, which:

- Sets the **Update Status** filter to **Packages Needing Updates**.
- Clears the **Category** filter.
- Leaves other filters at their defaults.

From there, you can drill into individual packages, set up a patch run, or narrow to a specific host.

### Tips

- **Live list, periodic backing data.** Rows are fetched from the PatchMon server and reflect the most recent reports submitted by each host. To refresh a host's data immediately, open the host's detail page and click **Fetch report**. The Packages list picks up the new state on its next refetch (or click **Refresh** on the Packages page).
- **Drilling down into patch state.** The **Hosts** page is the better starting point when you care about which *hosts* are behind on updates. Use the Packages page when you care about which *packages* expose the fleet.
- **Windows hosts.** Package reporting covers installed applications (enriched with winget update data) and Windows Updates; Chocolatey is not used. **Patch all** and **Patch selected** work on Windows hosts running agent 2.1.4 or later. Windows Update rows show a **Windows Update** source and apps a **winget** source; apps winget does not recognise are listed as **Not patchable**. See [Windows patching](#windows-patching).
- **Arch Linux hosts.** Only **Patch all** is available. On a package's detail page an Arch host shows **Patch all only** instead of a **Patch** button. See [Arch Linux patching](#arch-patching).

### Related Pages

- [Host Detail Page](#host-detail-page): per-host package summary and fetch-report actions.
- [Repository Tracking](#repository-tracking): see which repositories each package comes from.
- Managing the PatchMon Agent: how the agent collects package data.
- [Integration API Documentation](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-packages): fetch the same inventory programmatically.

---

## Chapter 7: Repository Tracking {#repository-tracking}

### Overview

Every Linux host configures one or more **package repositories**: `sources.list` entries on Debian/Ubuntu, `.repo` files under `/etc/yum.repos.d/` on RHEL-family, `repositories` on Alpine, `pacman.conf` entries on Arch, and `pkg` sources on FreeBSD. PatchMon's agent inventories those repositories on every report and sends them up alongside the package list. The server aggregates the results into a single fleet-wide view on the **Repositories** page.

This page walks through the Repositories list and detail view, the filters, how security is determined, and how repository data is kept current.

**Permission required:** `can_view_hosts` to read repositories; `can_manage_hosts` to edit or delete repository records.

### What a Repository Entry Represents

A repository record in PatchMon corresponds to a package source as reported by a host's package manager:

| Package manager | Repository source |
|-----------------|-------------------|
| **apt** (Debian, Ubuntu) | Each entry in `/etc/apt/sources.list` and `/etc/apt/sources.list.d/*.list` or `*.sources` |
| **yum / dnf** (CentOS, RHEL, Rocky, Alma, Fedora) | Each enabled entry in `/etc/yum.repos.d/*.repo` |
| **apk** (Alpine) | Each line in `/etc/apk/repositories` |
| **pacman** (Arch) | Each `[repo]` section in `/etc/pacman.conf` |
| **zypper** (openSUSE, SLES) | Each configured zypper repository |
| **pkg** (FreeBSD) | Each configured pkg repository |
| **Windows Update** (Windows) | Windows Update, Microsoft Update or the configured WSUS server |

Hosts configured with the same URL, distribution and components share a **single repository record** in the fleet view, so you can see at a glance which hosts pull from a given source. The per-host relationship is tracked separately so you can drill in and see exactly where a repo is in use.

Key fields on a repository entry:

- **Name**: a human-friendly identifier (often the repo's `Label` or `id`).
- **URL**: the base URL the package manager fetches from.
- **Distribution / release codename**: e.g. `jammy`, `el9`, `3.19`.
- **Is Secure**: `true` when the URL starts with `https://`, `false` for plaintext `http://`.
- **Is Active**: set each time a host reports the repository.
- **Host count**: number of hosts currently configured with this repo.

### Getting to the Repositories Page

Open **Inventory** in the left navigation and click **Repos**. You can also deep-link:

- `/repositories?host=<hostId>`: pre-filter to a single host's repositories.
- `/repositories?stale=true`: only repositories assigned to no host.
- The **Repos** card on the Host Detail page and the source-repo chips on the Packages page both use these query-string shortcuts.

### Summary Cards

Five cards at the top:

| Card | Meaning |
|------|---------|
| **Total Repositories** | Unique repositories across the fleet |
| **Active Repositories** | Repositories marked active |
| **Secure (HTTPS)** | Count of repositories whose URL uses HTTPS |
| **Security Score** | `secure ÷ total` as a percentage |
| **Stale Repositories** | Repositories assigned to no host (the same set the orphaned-repository cleanup job on the **Automation** page removes). Click to list only those |

A low Security Score is a quick signal that you still have HTTP-only repositories in the fleet, which is a good target for remediation.

### Search and Filters

These controls sit in the top header. Every active filter also shows as a removable chip above the table, with **Clear all**.

- **Search**: a compact **Search repositories** button that expands into the search box; free-text search across the repository name and URL (debounced, matched server-side). It stays open while a search is active.
- **Filters**: a panel with **Security** (**All Security Types** / **HTTPS Only** / **HTTP Only**), **Status** (**All Statuses** / **Active Only** / **Inactive Only**) and a **Stale (no hosts)** switch for repositories assigned to no host.
- **Host filter**: when `?host=<id>` is set, a chip shows *Host: <friendly name>* with an `X` to clear.
- **Columns**: customise visible columns and their order.

### Reading the Table

Default columns:

| Column | Content |
|--------|---------|
| **Repository** | Name, with a Database icon. Click to open the detail page. |
| **URL** | Full URL. For Debian-family repos, the `deb-` / `deb-src-` prefix is stripped from display names for readability. |
| **Distribution** | Distribution / codename / release. |
| **Security** | **Secure** (HTTPS) with a lock icon, or **Insecure** (HTTP) with an open-lock icon. |
| **Status** | Active or Inactive. |
| **Hosts** | Count of hosts currently configured with this repo. |
| **Actions** | Delete icon (requires `can_manage_hosts`). |

Column visibility and order are persisted per browser.

### Clicking into a Repository

Clicking a repository opens `/repositories/<id>`, the **Repository Detail** page. It has three main sections stacked vertically:

#### Repository Information

- **URL**, **Distribution**, **Repository Type**, **Security**, **Priority**, **Description** and **Created**.
- With `can_manage_hosts` you can edit the name, priority, description and active flag, or delete the repository.

Editing or deleting a repository changes the **PatchMon record** only, never the host. The next full report from any host that uses it restores the name, description, priority and active flag, and brings back a deleted record.

#### Hosts Using This Repository

A searchable, paginated list of every host that has this repository configured. Each row shows:

- **Host** (link to the Host Detail page).
- **Operating System**.
- **Last Checked** and **Last Update**.
- **Reboot Required**.

Use this view to answer "who's still pulling from this old mirror?" questions.

#### Packages from this Repository

A searchable, paginated list of every package PatchMon has seen delivered through this repository. Each row shows:

- Package name (link to the Package Detail page).
- Latest version.
- Status badge: **Up to date**, **Update Available**, or **Security Update**.
- Source repo chip.

This is the easy way to audit "which packages on my fleet come from this third-party repository?"

### How Repositories Are Kept Up-to-Date

Agents collect their repository configuration on every report cycle:

1. The agent reads the repository files (`pkg -vv` on FreeBSD, `zypper repos` on SUSE).
2. The result is serialised and sent alongside the package inventory and system info.
3. The PatchMon server upserts repository records and updates the per-host link table:
   - New repositories appear.
   - Removed repositories are unlinked from the host. A repository no host uses is deleted by the daily **Orphaned Repo Cleanup** job.
   - URL or distribution changes are reconciled. If you change a URL in `/etc/apt/sources.list`, the next report updates it.

Because updates are **report-driven**, the Repositories page reflects the last known state. To force an immediate refresh for one host, open the host and click **Fetch report**.

### Security Filter in Practice

The **HTTPS Only** / **HTTP Only** filter is the quickest audit tool for enforcing secure package sources:

1. Set **Security** to **HTTP Only**.
2. The list now shows every plaintext repository in the fleet. WSUS servers always count as secure, even over `http://`, so check those separately.
3. For each, click into the repo and use the **Hosts Using This Repository** list to see who needs reconfiguring.
4. Fix on the host (swap URL to HTTPS in the relevant `.list` / `.repo` / `apk repositories` file, update the distribution's certificate stores if needed), then run **Fetch report** on the host.
5. The next report will move the host off the insecure record and onto the HTTPS one.

Some legitimate setups (for example, local intranet mirrors, or signed-but-insecure-transport repos such as classic Debian archives protected purely by GPG) are unavoidably HTTP. PatchMon does not keep a lasting note on a repository, so record approved HTTP repositories elsewhere.

### Deleting a Repository Record

From the Repositories table or detail page, operators with `can_manage_hosts` can delete a record. The confirmation dialog lists the impact:

- The repository record is removed from PatchMon.
- Per-host links to that record are removed.
- The underlying host configuration is **not** changed; no file on the host is modified.

Because the agent re-reports every cycle, a delete is only permanent if no host actually has the repo configured any more. Use **Stale (no hosts)** to find records no host uses. They are also removed automatically once a day.

### Related Pages

- [Package Inventory](#package-inventory): browse packages, and use the repository chips there to jump to the repo detail.
- [Host Detail Page](#host-detail-page): per-host repositories surface through the **Repos** summary card.
- Managing the PatchMon Agent: how the agent collects repository data on each report.
- [Integration API Documentation](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-repositories): list repositories, and the hosts that use them, from a script.

---

## Chapter 8: Patching Overview {#patching-overview}

### What Patching Is

Patching is the PatchMon feature that lets you deploy package and security updates to your Linux, FreeBSD, Windows and macOS hosts on demand or on a schedule, with validation, approval, stop, retry, and live log streaming over WebSocket. You drive it from the **Patching** page in the web UI, or from the **Patching** tab on any Host Detail page.

Patching in 2.0 is a first-class module rather than a side-feature. Runs are persisted, queued through Redis/asynq, executed by the agent on the host, and streamed back to the browser live.

---

### Availability

Patching and host policies are part of every edition, including Community. Patching Macs needs a PatchMon PRO licence with the macOS module; without it, a patch run on a Mac is refused with HTTP 402. See [Licence](#licence).

---

### Who Can Use It

Patching uses these RBAC permissions:

| Action | Permission | Route pattern |
|---|---|---|
| View dashboard, list runs, open a run, watch the live stream | `can_view_hosts` | `GET /patching/*` |
| Trigger a run, approve, retry validation, stop, delete a run | `can_manage_patching` | `POST /patching/trigger`, `POST /patching/runs/{id}/approve`, etc. |
| View policies | `can_view_hosts` | `GET /patching/policies` |
| Change patch policies from before Host Policies | Not possible, they are read-only | `POST/PUT/DELETE /patching/policies/*` answers 410 |
| View host policies, a host's override and its effective policy | `can_view_hosts` | `GET /policies/*`, `GET /hosts/{id}/policy-override`, `GET /hosts/{id}/effective-policy` |
| Create, edit, reorder, delete and assign host policies, set host overrides | `can_manage_policies` | `POST/PUT/DELETE /policies/*`, `PUT/DELETE /hosts/{id}/policy-override` |
| Remove the second approver requirement (four-eyes) from any host, by policy, assignment, reorder, override or group change | `can_manage_approval_rules` | The same routes; refused with 403 `approval_rules_permission_required` and the hosts affected |
| Reboot a host, reboot several hosts, cancel a queued reboot | `can_reboot_hosts` | `POST /hosts/{id}/reboot`, `POST /hosts/bulk/reboot`, `POST /hosts/reboots/{id}/cancel` |
| See a host's reboot history | `can_view_hosts` | `GET /hosts/{id}/reboots` |

Choosing **Reboot after patching** (anything other than **Never**) needs `can_reboot_hosts` as well as `can_manage_patching`. Without it, the choice is fixed to **Never** in the wizard and the server refuses a patch request that asks for a reboot.

If your role has `can_view_hosts` but not `can_manage_patching`, you will see the Patching page read-only. The action buttons (Patch all, Approve, Stop, Delete) either do not appear or return a 403.

---

### The Three Core Concepts

Everything in the Patching module revolves around three concepts:

#### 1. Patch Run

A **patch run** is one unit of patching work against a single host. Every time you click "Patch all" on a host, approve a submission, or retry a validation, a run row is created in the database.

Each run has:

- A **type**: `patch_all` (install all available package updates) or `patch_package` (install a specific package or set of packages).
- A **dry-run flag**: if `dry_run=true`, the agent reports what *would* change without actually installing anything. On Linux and FreeBSD this only applies to `patch_package`; `patch_all` cannot be dry-run there because the agent's bulk upgrade path does not support `--dry-run` faithfully. Windows and macOS hosts support a dry run for both types.
- A **status** that moves through the run lifecycle (see below).
- A persisted **shell output** that captures every line of stdout/stderr produced by the package manager. Live subscribers get it streamed over WebSocket; everyone else gets the full blob on completion.
- Optional **policy metadata**: the effective host policy is snapshotted onto the run at trigger time, so you can see in run detail "which policy was in effect when this was queued".

#### Run statuses

The server moves a run through these statuses, visible as badges in the Runs & History table and in the run detail header:

| Status | Meaning |
|---|---|
| `queued` | The execution task has been enqueued on the asynq queue, waiting for the worker to pick it up. |
| `pending_validation` | A dry-run was queued for validation but has not completed yet (the host may be offline). |
| `validated` | The dry-run finished successfully; the run is waiting for an operator to approve it. |
| `pending_approval` | A patch run was submitted for approval without a dry-run (e.g. a `patch_all` that cannot be dry-run). Someone with `can_manage_patching` has to approve it before the run is queued: that can be the person who asked for it, unless the host's policy requires a [second person](#host-policies). |
| `approved` | The original validation run after someone approved it. A new execution run (linked by `validation_run_id`) is created alongside this row and queued. |
| `scheduled` | The run has been accepted but is waiting for its `run_at` timestamp (delayed or fixed-time policy). Scheduled runs do not block other runs on the host; when the window arrives the run moves to `queued`, or is cancelled if another run is still active on the host. |
| `running` | The agent is currently executing the package manager command on the host. This is the status that opens the live WebSocket stream. |
| `completed` | The run finished successfully. The persisted `shell_output` is now authoritative. |
| `failed` | The run finished with a non-zero exit status or the host reported an error. On Linux, FreeBSD and macOS the agent also stops a run, and reports it failed, when the package manager has printed nothing for 30 minutes (longer when the run waits for the apt lock) or the run has lasted 6 hours. The error says which limit was reached. A package manager that is changing packages finishes first; see [Stopping a running patch](#stopping-a-running-patch). |
| `cancelled` | The run was stopped by an operator clicking **Stop Run**, or a scheduled run was skipped because another run was active on the host when its window arrived. The cancel is applied authoritatively in the database first; if the agent is connected the server also sends a courtesy `patch_run_stop` so the running subprocess is interrupted. With this ordering, an offline or unresponsive agent can't leave the row stuck in `running`. |
| `timed_out` | The periodic patch-run cleanup found this run in `running` state with no progress from the agent for longer than the configured stall timeout (`PATCH_RUN_STALL_TIMEOUT_MIN`, default 30 minutes) and marked it as timed out. Agents from 2.2.0 report every two minutes while a run is working, even when the package manager prints nothing, so a working run is not timed out; this status means the agent stopped reporting. The cleanup also marks a `scheduled`, `queued` or `pending_validation` run timed out when it was not dispatched within 24 hours of becoming due (72 hours for a run waiting its turn in a multi-host patch). The cleanup sweep runs every 10 minutes. |
| `declined` | Someone with `can_manage_patching` declined a run that was waiting for approval (`pending_approval`, `validated` or `pending_validation`), with a reason. Nothing is installed and the run is kept, with who declined it, when and why, as a record. A declined run cannot be approved, retried or deleted. |
| `agent_disconnected` | The agent's WebSocket dropped while this run was `running`. The server marks every in-flight run for that host as `agent_disconnected` so the row doesn't sit at `running` indefinitely. If the agent reconnects and posts a late `completed` / `failed` / `cancelled` for the same run, the server will update the row to that final state. An agent keeps a run's result on disk until the server has it, and from agent 2.2.0 that includes the per-update results of Windows and macOS runs, so they arrive with the late result if the server is reachable again within seven days. If the agent itself stopped during the run, because it crashed, was restarted or the host went down, there is no result: an agent from 2.2.0 reports that once it is back and nothing of the run can still be at work, and the run becomes `failed` with the output received so far. It can tell that after a restart of the host, and where systemd runs the agent's service also without one. Until one of these reports arrives, PatchMon does not reboot the host; see [Rebooting hosts](#rebooting-hosts) for how long. |

#### 2. When a Run Starts

Automatic patching and maintenance windows are set in [Host Policies](#host-policies). A run you start yourself starts at once, unless the host's policy sets a delay or a fixed time for runs people start: see [When a run you start begins](#manual-run-timing). To start such a run at once, choose **Now** in the review, or **Override: Run immediately** in the wizard.

#### 3. Dry-Run / Validation

A **dry-run** (also called a validation run) asks the agent to simulate the package installation without applying it. It exists to catch problems *before* you touch the host:

- For `apt-get`, the agent runs `apt-get -s install <packages>` and parses the simulation output.
- For `dnf`/`yum`, the agent runs `dnf upgrade --assumeno <packages>` (or `yum`), which prints the transaction plan and stops before committing. Every package in the plan, including dependencies, is listed in the validation result.
- For `pkg` on FreeBSD, the agent runs `pkg install -n <packages>`.
- `pacman` (Arch Linux) has no validation step, because selected patching is not available on Arch and `patch_all` cannot be dry-run. See [Arch Linux patching](#arch-patching).
- For `apk` on Alpine, the agent runs `apk upgrade --simulate <packages>`, which opens the package database read-only. A validation fails if apk reports an error (for example an unknown package or a conflict with `/etc/apk/world`), or if the plan would downgrade or replace a package, or remove one listed in `/etc/apk/world`.

When the dry-run completes the run transitions to `validated` and shows you the list of packages that *would* be installed, including dependencies that were pulled in. If more packages would be installed than you originally asked for, the UI badges the run with **Extra deps** (Linux and FreeBSD `patch_package` runs only) and surfaces the full list in the run detail "Packages affected" panel so you can review before approving.

**Packages a run removes.** Updating one package can make apt remove another that conflicts with it. This can happen on any apt host with **Patch selected**, a security-only policy run or package clean-up. PatchMon does not block it, except for the packages it protects on [Proxmox hosts](#proxmox-patching). From agent 2.2.0 every apt run works out the removals first and names them in its output: `[patchmon] Packages to be removed: oldlib`. The same names appear in the wizard's **Validate** step, in **Review before approving** and in a notice on the run page. Package clean-up first names its plan (`[patchmon] Clean-up plans to remove: oldlib`) and lists the packages as removed only once it has succeeded. **Patch all** cannot be dry-run on Linux, so whoever approves one does not see its removals first: they are shown once the run has started.

**Approval** is the step that turns a validated dry-run into a real patching run. By default the person who asked for a run may also approve it. Only a host policy with [four-eyes approval](#host-policies) on requires a second person. On approval:

1. The validation run is marked `approved` (terminal) and preserved with its output for audit.
2. A **new** patch run is created with `dry_run=false`, linked to the validation via `validation_run_id`.
3. The new run is enqueued against the effective policy (so "Approve & Patch" at 14:00 on a host with a `03:00` fixed-time policy produces a `scheduled` run, not an immediate one).
4. You can start the run at once by picking **Override: Run immediately** in the approve wizard, which bypasses the delay of the host's policy.

---

### Multi-OS Coverage

The agent chooses the patching back-end by detecting the host's package manager. Linux, FreeBSD, Windows and macOS are supported; Windows and macOS have their own paths.

| Package manager | OSes | Supported for patching |
|---|---|:---:|
| `apt-get` | Debian, Ubuntu, Raspbian | Yes |
| `apt-get` (full upgrade) | Proxmox VE, Proxmox Backup Server, Proxmox Mail Gateway | Yes, with agent 2.2.0 or later. See [Proxmox patching](#proxmox-patching). |
| `dnf` | RHEL 8+, Rocky, AlmaLinux, Fedora | Yes |
| `yum` | RHEL 7, CentOS 7 | Yes |
| `pacman` | Arch Linux, Manjaro | **Patch all** only. See [Arch Linux patching](#arch-patching). |
| `pkg` | FreeBSD 13+ | Yes. **Patch all** upgrades packages only. To update the base system, select `freebsd-base` with **Patch selected**; the agent then runs `freebsd-update`. |
| `apk` | Alpine Linux 3.21 and later (apk-tools 2 on 3.21 and 3.22, apk-tools 3 from 3.23) | Yes, with agent 2.1.4 or later. See [Alpine patching](#alpine-patching). |
| `zypper` | openSUSE Leap 15.6 and 16.0, openSUSE Tumbleweed and Slowroll, SLES 15 and 16 | Yes, with agent 2.1.4 or later. See [openSUSE and SLES patching](#zypper-patching). |
| `apt-get` and `univention-upgrade` | Univention Corporate Server 5.0 and 5.2 (tested on 5.0-10 and 5.2-7) | Yes, with agent 2.1.4 or later. See [Univention Corporate Server patching](#ucs-patching). |
| Windows Update Agent (WUA) + winget | Windows 10/11, Server 2019/2022/2025 | Yes, with agent 2.1.4 or later (separate path) |

**Version locks and excludes on dnf and yum.** On RHEL-family hosts (dnf 4) and on `yum` hosts such as Amazon Linux 2, a `dnf versionlock`, a `yum versionlock` or an `exclude=` / `excludepkgs=` entry (`exclude=` only on `yum`) used to make **Patch all** fail with nothing installed whenever another package's update needed the locked one. When the host has such a lock or exclude, PatchMon first plans the upgrade with them set aside, and shows that command in the run output: first with `--disableexcludes=main`, then with `--disableexcludes=all`. If either plan works, Patch all runs with `--nobest` (dnf) or `--skip-broken` (yum), installs everything the locks and excludes do not hold back (with `--nobest`, dnf may instead install an older update that fits the lock), succeeds, and names each skipped package: `[patchmon] Not updated, held back by a local version lock or exclude: curl, libcurl-minimal`. If neither works, the host has a dependency problem of its own, so PatchMon skips nothing, notes the first error, and the run goes ahead as normal and fails with the package manager's error, as before. Hosts that need their excludes to keep repositories apart (for example `exclude=postgresql*` for the PostgreSQL repository) can fail that check and then also run as before. A package held back this way still shows as an update available; dnf and yum leave the locked package itself out of the update list, so it does not appear in the inventory. Hosts without locks or excludes, Fedora (dnf 5, which already skips held-back packages) and **Patch selected** behave as before.

#### Arch Linux patching {#arch-patching}

Arch Linux does not support partial upgrades: syncing the package databases and then upgrading only some packages can leave a package linked against libraries that are not installed yet. The Arch Wiki explains this under [System maintenance: Partial upgrades are unsupported](https://wiki.archlinux.org/title/System_maintenance#Partial_upgrades_are_unsupported). Upgrading `curl` this way on an out-of-date host can stop `pacman` itself from starting, and then the host cannot be patched at all.

PatchMon therefore offers only **Patch all** on hosts that use `pacman`. It runs `pacman -Syu --noconfirm`, which syncs the databases and upgrades every package in one transaction.

**Patch selected** is refused at every step, all with the same message: "Arch Linux does not support partial upgrades, so PatchMon cannot patch selected packages on this host. Use Patch all."

- The UI disables it for Arch hosts and explains why.
- The server rejects a new `patch_package` run for an Arch host.
- A `patch_package` run for an Arch host that was queued or scheduled before you upgraded PatchMon is marked **failed** with the same message when it comes due. It is never sent to the agent.
- The agent refuses one if it still receives it, before running any `pacman` command. It also refuses a dry run on Arch, because `pacman -Syu -p` syncs the package databases without upgrading.

**Older pending runs.** An Arch `patch_package` run left waiting for validation or approval from before the upgrade can no longer be approved or retried. Delete it from **Patching → Runs & History** and use **Patch all** instead.

#### Alpine patching {#alpine-patching}

Alpine hosts are patched with `apk` on Alpine 3.21 and later, with agent 2.1.4 or later: apk-tools 2 on 3.21 and 3.22, apk-tools 3 from 3.23. Every run, real or dry, plans before it changes anything:

1. `apk update --force-refresh` refreshes the package indexes, bypassing any caching proxy between the host and the mirror.
2. `apk upgrade --simulate` works out the transaction. On a real run, if apk says the plan is unreliable because apk-tools itself has an update, the agent installs that update first (`--self-upgrade-only` on apk-tools 2, `--preupgrade-only` on apk-tools 3), says so in the run output, and plans again. If it cannot tell which apk-tools version is installed, it stops instead.
3. The agent refuses the run, before changing anything, if the plan would **downgrade** or **replace** a package, **remove** a package listed in `/etc/apk/world`, or contains a step it does not recognise. The error names each step and its likely cause. Review the plan with `apk upgrade --simulate` on the host.

   apk also removes packages that nothing needs any more, for example a library a newer package no longer depends on. That is normal clean-up, so the agent lets it happen when the package is not in `/etc/apk/world`, and names each one in the run output: `Removing gdbm 1.26-r0: no longer required by any package and not in /etc/apk/world.` A dry run says `Would remove` instead. Removed packages are listed under the run's affected packages.
4. A real run then applies the plan with `apk upgrade`. If apk reports `package mentioned in index not found` (apk-tools 2) or `HTTP 404: Not Found` (apk-tools 3) for a package, the mirror changed after the indexes were refreshed. The agent then repeats every step above once, including the checks in step 3, and says so in the run output. If the second attempt fails too, the run fails; retry later, or use another mirror in `/etc/apk/repositories`. Packages upgraded before the failure stay upgraded.

**Patch selected** runs `apk upgrade <packages>`, never `apk add`, so `/etc/apk/world` is not changed. Packages built from the same source as a selected package are upgraded with it: selecting `libssl3` also upgrades `libcrypto3`, because apk will not upgrade one without the other. If apk still leaves a selected package alone, the run output says so; select the packages it needs as well, or use **Patch all**.

**Held packages.** A version constraint in `/etc/apk/world` (for example `busybox=1.37.0-r29`) holds a package at that version. apk skips held packages, and so does PatchMon: the run succeeds and its output names each one, for example `Held by /etc/apk/world: busybox=1.37.0-r29 (1.37.0-r30 available)`, along with any package held back with it. Held packages are reported as up to date in the package inventory rather than offered for patching.

If the installed version of a package breaks its own constraint in `/etc/apk/world`, apk refuses every upgrade. PatchMon then fails the run before changing anything and names the line to correct, for example change `busybox<1.0` to `busybox=1.37.0-r29` or remove the version, then retry.

**Security updates** on Alpine come from the Alpine security database (`secdb.alpinelinux.org`). An update is marked as a security update when it moves the package past a version that fixed a published issue. The agent fetches the database for the branch in `/etc/apk/repositories` at most every 6 hours. If it cannot reach it, it tries again after an hour, and meanwhile the report still goes through, using the last copy it fetched or, without one, marking no updates as security updates. See `apk_secdb` in the Operator Guide to turn the lookup off.

**Reboot required** is set when the installed kernel package (`linux-lts`, `linux-virt` and so on) is newer than the running kernel. Alpine containers (Docker or LXC) run the host's kernel, so they never report a reboot as required.

#### Proxmox patching {#proxmox-patching}

Proxmox VE, Proxmox Backup Server and Proxmox Mail Gateway are built on Debian. With server and agent 2.2.0 or later, PatchMon recognises them from the installed product package (`pve-manager`, `proxmox-backup-server` or `pmg-api`) and lists them under the product's name, version and logo. A Debian host with only `proxmox-backup-client` stays Debian. If Proxmox VE and Backup Server are on one host, it is listed as Proxmox VE.

An existing host changes from Debian to its Proxmox name with the first report after its agent updates. It keeps its history, groups and policies. Until then its host page shows "Update the agent to use full upgrade on this host" under **Upgrade method**, and Patch all runs a standard upgrade. The operating system filter is exact, so a bookmarked **Debian GNU/Linux** filter no longer includes these hosts: choose the Proxmox name as well. Compliance scanning, vulnerability matching and rollout rings still treat the host as the Debian release it is built on.

| Run | Command |
|---|---|
| **Update list** | `apt -s dist-upgrade`, so it shows every update Patch all installs |
| **Patch all** | `apt-get dist-upgrade`, which Proxmox calls a full upgrade |
| **Patch selected** | `apt-get --only-upgrade install <packages>`, as on Debian |

**Why a full upgrade.** Proxmox updates sometimes replace one package with another. A standard upgrade never removes a package, so it leaves such updates behind and can leave the host partly upgraded. Proxmox's documentation says to use a full upgrade. PatchMon detects this on the host, and it is not a setting: the host page shows it under **Upgrade method**, and so does `patchmon-agent config show`.

**Before anything changes**, Patch all works out the plan and names each package it would remove. It stops, with nothing changed, if:

- the plan would remove a package the host needs: `proxmox-ve`, `pve-manager`, `qemu-server`, `pve-container`, `pve-cluster`, `corosync`, `proxmox-backup`, `proxmox-backup-server`, `pmg-api`, `pmg-gui`, `proxmox-mailgateway`, `proxmox-mailgateway-container`, `ifupdown2`, `zfsutils-linux`, `openssh-server` or a Ceph service (`ceph`, `ceph-base`, `ceph-exporter`, `ceph-immutable-object-cache`, `ceph-mds`, `ceph-mgr`, `ceph-mon`, `ceph-osd`, `ceph-volume`, `cephfs-mirror`, `libcephfs-daemon`, `radosgw`, `rbd-mirror`)
- the plan would remove the kernel that is running
- the plan cannot be read.

apt then checks its final list of changes against the same rules just before it installs anything, in case the repository changed after the plan was made.

The usual cause is a wrong or missing package repository. Check the repositories, then run `apt-get dist-upgrade` on the host to see the full plan. The same check applies to **Patch selected**, and package clean-up is skipped if it would remove one of these packages.

**Patch selected and security-only policies** install only some updates, which Proxmox does not support as a way to keep a host up to date. PatchMon runs them, and says so in the patch wizard and in the output. Use **Patch all** for regular patching.

**Rollout rings.** Only ring 1 runs Patch all. Later rings install selected versions, so a Proxmox host in ring 2 or later never gets a full upgrade from a rollout. Put Proxmox hosts in ring 1, or give them a policy without rings.

**Holds.** Packages held with `apt-mark hold` are left alone, along with any update that needs them to change.

**Without a subscription.** A new Proxmox installation uses the enterprise repository, which refuses hosts that have no subscription key. Runs then fail with "the Proxmox enterprise repository refused this host (401 Unauthorized)". Add a key, or open **Repositories** in the Proxmox web interface, disable the enterprise repositories (including Ceph) and add the no-subscription one. PatchMon never changes repository files.

**Major upgrades**, such as Proxmox VE 8 to 9, are not done by PatchMon. Follow Proxmox's upgrade guide.

**Reboots.** Rebooting a Proxmox VE host stops the virtual machines and containers running on it. The reboot dialog, the patch wizard and the policy editor say so.

#### Univention Corporate Server patching {#ucs-patching}

Univention Corporate Server (UCS) hosts use the Linux agent: choose **Linux** in the Add Host wizard. With PatchMon 2.1.4 or later, server and agent, they are listed as Univention Corporate Server with their release, patch level and errata level, for example `5.2-7 errata606`. Older agents show UCS 5.0 as Debian 10 and UCS 5.2 without its patch level, but report and patch through apt as they do on Debian.

**Inventory** comes from apt, as on Debian, so the outdated packages are the errata updates published for the installed release.

| Run | Command |
|---|---|
| **Patch all** | `univention-upgrade --noninteractive --disable-app-updates --updateto <installed release>`, for example `--updateto 5.2-7` |
| **Patch selected** | `apt-get --only-upgrade install <packages>`, as on Debian |

**Patch all** installs every errata update for the installed release through Univention's own updater, which also clears the "updates available" notice in the Univention Management Console. It never starts a release update, such as 5.2-7 to 5.2-8 or 5.0-10 to 5.1-0, and never updates App Center apps. Neither appears in the package list PatchMon shows, and a release update can need preparation and a maintenance window. Install them from the Univention Management Console, or by running `univention-upgrade` on the host. When a release update is waiting, the run output says so: `5.1-0 is available but updater has been instructed to stop at version 5.0-10.`

**Security updates.** Univention publishes fixes as errata updates, not through a separate security repository, so PatchMon does not mark UCS updates as security updates.

**Compliance scanning.** UCS 5.2 is scanned with the Debian 12 OpenSCAP content and CIS profiles, which needs agent 2.1.4 or later. UCS 5.0 is based on Debian 10, for which no current OpenSCAP content is published, so compliance scanning is not supported on it.

**Reboot required** is set when an update installs a newer kernel than the one running.

#### openSUSE and SLES patching {#zypper-patching}

openSUSE and SLES hosts report inventory and are patched with `zypper`, with agent 2.1.4 or later. Older agents fail every report on these hosts with `unsupported package manager: unknown`; update the agent to fix it.

**Inventory.** Installed packages come from `rpm`, and available updates from `zypper list-updates`, which leaves out packages locked with `zypper addlock`. An update is marked as a security update when a needed patch in the `security` category updates that package. Tumbleweed and Slowroll publish no patches, and an unregistered SLES host has no update repositories, so neither shows security updates. The repositories list shows each enabled zypper repository, without credentials or the registration token that SUSE Customer Center repositories carry in their URL.

**Every run, real or dry, plans before it changes anything:**

1. `zypper refresh` refreshes the repositories. If a repository cannot be reached, the run says so and carries on with the metadata zypper already has, so one unreachable repository does not block patching.
2. The agent asks zypper for the plan with `--dry-run` and prints it in the run output. It refuses the run, before changing anything, if the plan would **downgrade** a package or change its **architecture** or **vendor**. Removals are allowed, because an update can obsolete or replace a package, and each one is named in the run output: `Removing libcurl-mini4: zypper's plan removes it, usually because an update obsoletes or replaces it.` A dry run says `Would remove` instead.
3. A real run applies the plan.

| Run | openSUSE Leap and SLES | Tumbleweed and Slowroll |
|---|---|---|
| **Patch all** | `zypper patch --with-update`: every needed patch, then any update that no patch covers, such as packages from third-party repositories | `zypper dist-upgrade`, the only supported way to update a rolling release |
| **Patch selected** | `zypper update <packages>` | `zypper update <packages>`, with a warning that a partial update of a rolling release is not supported upstream |

**Tumbleweed with Packman or other OBS repositories.** `zypper dist-upgrade` keeps each package with the vendor it came from, and PatchMon refuses any plan that changes a package's vendor. If you switch packages to Packman or another vendor, run `zypper dup --allow-vendor-change` once by hand to make that move deliberately; later runs keep the new vendor and patch normally.

Patch runs include patches that suggest a reboot, such as kernel updates, and accept licence prompts, so an unattended run does not silently skip them.

**zypper updating itself.** When a patch updates zypper or libzypp, zypper installs that first and asks to be run again. The agent does so, with up to three passes in one run, and says so in the run output; if zypper asks again after that, the run fails. A dry run cannot see past that step: it shows only zypper's own update and says that a real run will apply more.

**Locked packages.** Packages locked with `zypper addlock` are left alone, and the run output names them. Selecting only locked packages fails the run before anything changes; remove the lock with `zypper removelock` to patch them. If a **Patch all** plan on Leap or SLES fails because a needed patch conflicts with something, and the host has a lock, the agent plans it again with the locks set aside (a temporary copy of `zypp.conf` and its `zypp.conf.d` files, created under `/run` and pointing at an empty lock file; the host's locks are not changed). If that plan works, the conflict comes only from the locks, so the agent runs `zypper patch --with-update --skip-not-applicable-patches`: patches that would change a locked package are skipped and everything else is installed. The run succeeds and says `Skipped the needed patches that conflict with a zypper lock. They stay needed until the lock is removed.`, and those patches stay needed, so the host keeps showing the update. If the plan still fails with the locks set aside, something other than a lock is in the way: nothing is skipped and the run fails with zypper's problem, as before. zypper 1.13 (SLES 12) cannot skip patches, so there the run fails as before.

**The zypp lock.** If another process holds the zypp lock, for example PackageKit or an administrator running zypper, the agent waits 30 seconds and then fails the run, naming the cause. Retry when it has finished.

**Exit codes** are reported in plain words. A run that needs a reboot (zypper exit code 102) or skipped a repository it could not refresh (106) succeeds with a note in the output. A run where packages were installed but an RPM script failed (107) is marked failed, so that someone checks the output and runs `zypper verify` on the host.

**Dependency problems.** If zypper cannot plan an update without a choice, for example removing a package or skipping patches that do not touch a lock, PatchMon does not choose for you. The run fails and quotes zypper's problem and the solutions it offers. Resolve it once on the host with zypper, then run the patch again.

Leap 16.0 containers made from the stock Proxmox template hit this on their first Patch all. The template ships `systemd-sysvcompat`, which the Leap 16.0 repository no longer carries, and the systemd update conflicts with it. Run `zypper rm systemd-sysvcompat` once on the container, then patch.

**Transactional hosts.** openSUSE MicroOS, Leap Micro and SUSE Linux Micro have a read-only root filesystem and are updated with `transactional-update`. They report inventory, but patch runs are refused with an explanation, and nothing is changed.

**Reboot required** is set when libzypp flags it after installing a kernel or another package that needs a reboot (`zypper needs-rebooting`), or when the running kernel is older than the newest installed one.

#### Windows patching {#windows-patching}

Windows hosts are patched from the same places as Linux hosts: Host Detail, the Packages page and the Patch wizard. The agent on the host must be **2.1.4 or later**. For an older agent the server refuses the run with "Update the PatchMon agent on this host to v2.1.4 or later to patch Windows"; update the agent first (**Host Info → Update Now**).

##### What can be patched

| Item | Installed by | Shown as |
|---|---|---|
| Windows Updates: cumulative, security, .NET, definition, driver and optional updates, and feature upgrades | The Windows Update Agent on the host, from the host's configured update source (Microsoft Update or WSUS) | Source **Windows Update** |
| Applications that winget can upgrade | winget, by the app's exact winget Id, from the winget source winget matched the app to | Source **winget**, or the name of that source |
| Applications found only in the registry | Nothing | **Not patchable** |
| Microsoft Store apps, on a host running agent 2.2.0 or later | The Microsoft Store install service on the host, asked by the agent | Source **winget**; selectable with **Patch selected** |
| Microsoft Store apps, on a host running an older agent | Nothing | The available update, with a **Microsoft Store app** badge; not selectable |
| Apps pinned with `winget pin` | Nothing until the pin is removed | The available update, with a **Pinned in winget** badge; not selectable |

The agent reads installed applications from the Windows registry and matches them against winget. PatchMon only ever asks winget to upgrade a package by its exact winget Id. An app that winget has no match for has no Id, so there is no safe way to tell winget which package to upgrade. These apps still report their available version, but they cannot be selected; the tooltip reads "Not patchable: this app was not found in winget. Update it with its own updater." Use the vendor's updater or your software deployment tool for them.

**Private winget sources.** If you add your own source to winget for the Local System account (for example an internal mirror), the agent upgrades each app from the source winget matched it to, as shown in the **Source** column of `winget list`, and the run log says "using winget source <name>" when that is not the public `winget` source. An app winget matches to no source, or to `msstore`, is upgraded from the public `winget` source as before. The source must be registered for Local System, the account the agent runs as.

Hosts without winget (it ships with the App Installer package, which Windows Server 2019 and 2022, Server Core and LTSC editions often do not have) list every app as Not patchable. Windows Updates still patch. Windows Server 2025 includes winget as standard.

**Windows Server 2019** needs agent 2.2.0 or later for application patching. An older agent lists the apps but shows them all as up to date, even when winget has an update. Update the agent on the host, then wait for its next report.

**Microsoft Store apps** (apps installed from the Store or as MSIX packages) are not upgraded with winget, because winget run as the Local System account only updates the machine's staged copy, never the copy each user runs. On a host running agent 2.2.0 or later the agent asks the Microsoft Store install service to update the app instead, waits for it to finish and checks the installed version. This works when automatic Store updates are turned off by policy. Select Store apps individually with **Patch selected**; **Patch all** leaves them out. In a run, Store apps are updated after the apps winget upgrades, and App Installer (the package that contains winget) goes last.

Agent 2.2.0 and later also read the host's Microsoft Store update queue, so a Store app with an update waiting there is listed with an update available even when winget does not know about it, including apps installed for a single user. Windows' own scheduled Store scan fills the queue; the agent only reads it and never starts a scan or a download. Apps listed only from the queue show no available version, because the Store does not say which version it will install.

- If a user is signed in, the update is installed for them and the item ends **Installed** with "Updated through the Microsoft Store".
- If nobody who has the app is signed in, the Store stages the new version for the whole machine and each user gets it the next time they sign in. The item ends **Installed** with "Updated through the Microsoft Store; each user gets the new version at their next sign-in".
- If the Store has no update for the app, the item ends **Not applicable** with "No Microsoft Store update available".
- If the Store reports an error, pauses the update (for example on a metered connection) or does not finish within 30 minutes, the item ends **Failed** with the Store's error code where there is one. A timed-out update may still finish later.

On a host running an older agent, Store apps keep showing their available update with a **Microsoft Store app** badge and cannot be selected: "Microsoft Store app: update the PatchMon agent on this host to v2.2.0 or later to patch it".

**Pinned apps.** An app you have pinned on the host with `winget pin add` also keeps showing its update, with a **Pinned in winget** badge, and cannot be selected: "Pinned with winget pin; remove the pin on the host to update it". Pinned apps are left out of Patch all. Remove the pin (`winget pin remove`) and wait for the next report to patch it.

If you select a pinned app, or a Store app on a host with an older agent, anyway, for example from an out-of-date page, the wizard refuses the run and lists the app with the same reason.

Windows Update rows also carry badges: **Security**, **Optional**, **Driver** and **Feature upgrade**.

##### Patch all

On a Windows host the wizard shows two scope boxes, both ticked by default. At least one must stay ticked:

- **Windows Updates**: installs every pending Windows update except drivers, optional updates and feature upgrades.
- **Applications (winget)**: upgrades each app that winget reports an upgrade for, one at a time. Microsoft Store apps are not included; select them with **Patch selected**.

Patch all checks the host again when the run starts, so it installs whatever is pending at that moment, not what was pending when the run was queued or validated. Approving a validated Patch all works the same way.

**Drivers, optional updates and feature upgrades are never part of Patch all.** Select them individually with **Patch selected**. The wizard shows how many updates are waiting for Patch all on the host and what it leaves out, and a Patch all run that has ended lists them under **Not part of Patch all, waiting on this host now**. That list shows the host as it is today, not as it was when the run ended; dry runs and runs that were stopped, declined or approved do not have it. The totals on the dashboard, in alerts and in the API count every pending update, these included. Selecting a feature upgrade (for example a move to a new Windows 11 version) shows a warning in the wizard: "Feature upgrades download several GB, can take over an hour and need one or more reboots to finish."

To keep something out of Patch all on one host, hide the update in Windows (hidden updates disappear from PatchMon too), or pin the app with `winget pin add`. Once the next report has seen the pin, the app is shown as pinned and Patch all leaves it out. If the pin was added after the last report, the agent still checks it before upgrading: the app is not upgraded and the item ends **Skipped** with "Pinned in winget: remove the pin to update it".

##### Validate first

Windows supports a dry run for both **Patch selected** and **Patch all**, so the wizard offers the **Validate** step for both. A dry run searches Windows Update and asks winget whether an upgrade is available. Nothing is downloaded or installed. A dry run does not contact the Microsoft Store, so a selected Store app ends **Would install** with "Microsoft Store update would be requested" (or **Skipped** if no Store package on the host matches it); the real run reports **Not applicable** if the Store turns out to have no update. Each item ends **Would install**, with its expected reboot behaviour, **Not applicable**, or **Skipped** when it could not be installed as things stand: an app pinned in winget, an update that needs user input, or an update that cannot install until the host has rebooted. You can validate up to 100 packages per Windows host in one run.

Approve the result as you would on Linux. When you approve a validated **Patch selected** run, only the items that would install are carried into the real run.

##### Per-item results

Run Detail shows an **Updates** card above the terminal, with one row per update or app: **Name**, **Source**, **KB**, **Status**, **Result** (a hint plus the Windows or winget error code) and **Reboot**. It refreshes while the run is active.

| Status | Meaning |
|---|---|
| **Installed** | Installed by this run. |
| **Installed with errors** | Windows reported the install as successful with errors. Counted as installed. |
| **Installed, reboot required** | Installed earlier and waiting for the host to reboot. PatchMon does not install it again. |
| **Already installed** | Installed before the run reached it, for example by Windows' own automatic updates. |
| **Would install** | Dry run only: this would be installed. |
| **Not applicable** | No longer offered by Windows Update (installed, superseded or withdrawn), no upgrade available, or an app installed for a single user (see below). |
| **Skipped** | The run was stopped, the run time limit was reached, a reboot is needed before more updates can install, the update needs interactive input, an earlier update in the run timed out while installing, the app was pinned with `winget pin` since the last report, the app is a Microsoft Store app that matches no Store package ("Microsoft Store app: no Store package matches this winget Id"), or the host has no Microsoft Store ("Microsoft Store is not available on this host"). |
| **Failed** / **Aborted** | The install did not succeed. The Result column has the code and a hint, for example "Application is in use: close the app and retry". |

One failed item does not stop the others. The run ends **Failed** if any item failed or was aborted, and its summary lists the first few ("2 of 7 failed: ..."). Skipped items do not fail a run, unless the run's time limit was reached. They are listed in the run's summary instead, for example "1 skipped: 7zip.7zip (pinned in winget)", and a run whose only non-successful items were skipped ends **Completed** with that summary shown as a note.

##### Reboots

**PatchMon reboots a Windows host only when you ask it to**: with **Reboot after patching** in the wizard, with a manual reboot, or through a host policy whose **Reboot after patching** is not **Never** (see [Rebooting hosts](#rebooting-hosts)). Otherwise, when an update needs a reboot:

- Run Detail shows a banner: "A reboot is required to finish installing updates." and the item's **Reboot** column is marked.
- The host is flagged as needing a reboot as soon as the run ends, without waiting for the next report, and a `patch_reboot_required` notification is sent.
- The host keeps showing **Reboot pending** until it has actually rebooted, even if Windows' own reboot signals clear earlier, with the reason "Reboot required to finish a patch run". PatchMon notices the reboot from the host's boot time on its next report or ping.
- An app whose installer reports that a reboot is needed to finish is marked as needing a reboot with "Upgraded; restart to finish". winget prints "Restart your PC to finish installation." for these and exits successfully, so the agent reads that line (in English, in the languages winget translates it into, and in the untranslated form Windows Server 2019 prints).
- An app upgrade that finished while the app was open may leave some files to be replaced at the next reboot. That item is marked as needing a reboot with "Installed; some files will be replaced at the next restart."
- An update that has installed and is waiting for the reboot shows as **pending restart** in the host's package list and is not offered again.

Reboot the host when it suits you. If a reboot is still pending from an earlier install, Windows may refuse further installs; those items end **Skipped** with "Restart pending from an earlier install; restart the host and run again."

##### Stopping a run, and long runs

**Stop Run** takes effect between items. The update or app being installed at that moment always finishes, because interrupting Windows servicing part-way is worse than waiting; the remaining items end **Skipped**. Cumulative updates and feature upgrades can run for a long time without output, so the agent writes a progress line every minute and the run is not timed out while it is still working. Each step has its own limit:

| Step | Limit |
|---|---|
| Whole run that installs Windows Updates (a Patch all with **Windows Updates** ticked, or a Patch selected that includes an update) | 8 hours |
| Whole run that only upgrades apps | 4 hours |
| Searching for Windows Updates | 15 minutes |
| Downloading the run's Windows Updates | 60 minutes, or 180 minutes when a feature upgrade is included |
| Installing one Windows Update | 180 minutes, or 240 minutes for a feature upgrade |
| Upgrading one app with winget | 30 minutes |
| Updating one Microsoft Store app | 30 minutes |

A step that runs out of time says so. Windows usually carries on installing an update in the background after its install step times out, so the agent then asks Windows about that update once a minute for up to 10 minutes:

- If Windows finishes it in that time, the item shows **Installed** with "Installed; Windows finished after the 180-minute limit", or **Installed, reboot required** with "Installed; Windows finished after the 180-minute limit; restart the host to complete it". The run carries on with the next update.
- If Windows still has not finished, the item ends **Failed** with "Install did not finish within 180 minutes. Windows may still be completing it; check after a restart." PatchMon does not start any more Windows Updates in that run: they end **Skipped** with "Not started: Windows Update was still installing a previous update". App upgrades still run, and the run ends **Failed**. Check the host after a reboot and run the remaining updates again.

Stopping the run during those 10 minutes ends the check straight away. The limits quoted above are for an ordinary update; for a feature upgrade the install limit is 240 minutes.

##### Apps installed for a single user

The agent runs as the Local System account, so winget acts on apps installed for all users. An app installed for one user only cannot be upgraded by the agent: it ends **Not applicable** with "Not found for the system account: the app is probably installed for a single user, which the agent cannot upgrade". Upgrade it from that user's session, or reinstall it for all users.

An app installed as 32-bit on 64-bit Windows stays 32-bit: when its programs are 32-bit and it is installed under `Program Files (x86)`, the agent asks winget for the 32-bit installer. If the new version has no 32-bit installer, the app is left as it is and ends **Not applicable** with "Installed as 32-bit, but the new version has no 32-bit installer: not upgraded, so a 64-bit copy is not installed alongside it". To move such an app to 64-bit, uninstall it and install the 64-bit build.

##### WSUS-managed hosts

If the host gets updates from WSUS, Windows Update only offers updates that WSUS has approved for it, so PatchMon only ever installs WSUS-approved updates. WSUS stays your approval gate and PatchMon decides when they install. If the host cannot reach its update server, items fail with "Cannot reach the update server or WSUS: check proxy, firewall, WSUS URL". WSUS does not affect winget, which uses its own sources.

##### Licence terms and app sources

Installing an item accepts its licence terms on your behalf: the Windows Update EULA where one applies, and winget's package and source agreements. winget installers come from the winget community repository and run as Local System on the host. You choose which apps to upgrade.

##### Agent updates during a patch run

Agent updates are held while a patch run is queued, validating or running on the host, on every operating system. **Update Now** is refused with "A patch run is in progress on this host. Try again when it finishes.", automatic updates wait, and an agent that is told to update mid-run applies the update after the run and its post-patch report have finished. The reverse also holds: a patch run that reaches the agent while it is downloading or installing its own update fails straight away with "Agent update in progress, retry shortly". Run it again once the agent is back.

The terminal pane on Run Detail shows Windows Update and winget progress instead of `apt-get` output.

#### macOS patching {#macos-patching}

macOS hosts are patched from the same places as other hosts: Host Detail, the Packages page and the Patch wizard. macOS support needs a PatchMon PRO licence with the macOS module; see [Licence](#licence).

##### What can be patched

| Item | Installed by | Notes |
|---|---|---|
| Homebrew formulae | `brew upgrade --formula`, run as the user who owns the Homebrew prefix | Pinned formulae are skipped |
| Homebrew casks | `brew upgrade --cask`, run as the prefix owner | Casks that install through a macOS installer package are report-only; pinned casks and casks that update themselves are skipped |
| Apple updates that need no reboot (for example Safari or Command Line Tools) | `softwareupdate --install <label> --agree-to-license` | Installing accepts Apple's licence terms on your behalf |
| macOS updates that need a reboot | Nothing | Report-only: install them from System Settings or your MDM |
| Mac App Store apps | `mas update <app ID>`, using the `mas` included in the PatchMon Agent package, for the user logged in at the Mac's screen | Only when the PatchMon Agent package is installed and the logged-in user is an administrator; otherwise report-only. That administrator must also be signed in to the App Store for the update to install. Optionally, the agent installs downloads macOS will not let `mas` install (see *App Store apps*) |

Report-only items still appear in the package list with their available version, and you can still select them. The run then skips them and says why.

When a cask has the same name as an installed formula, the cask is listed as `<token> (cask)`, and selecting that name patches the cask.

The package pages can also show these labels for a Mac's packages:

| Label | Meaning |
|---|---|
| **Updates itself** | The app updates itself. PatchMon does not count it as outdated and does not patch it |
| **Deprecated**, **Disabled** | Homebrew has marked the package so. The label's tooltip gives the reason when there is one |
| **Dependency** | Homebrew installed it for another package, not on request |
| **Possible update: *version*** | Apple's catalogue lists another version of an App Store app, but it may be the iPhone or iPad one. Check the App Store |

**Homepage** opens the package's website. For an App Store app the link is **View in App Store**.

##### App Store apps

App Store apps carry an **App Store** badge on the Packages page and on the package's own page. An app whose name clashes with a Homebrew package or Apple update is listed as `<name> (App Store)`. Whether an app is outdated comes from Apple's App Store lookup, which a Mac's administrator can turn off; with it off, App Store apps are listed but never shown as outdated. An app whose newer version needs a later macOS is listed with a note and is not counted as outdated.

When a patch includes App Store apps, the Patch wizard shows: "App Store updates are applied only when the PatchMon Agent package is installed and an administrator is logged in at the Mac and signed in to the App Store. Otherwise, update these apps through the App Store." When that is not the case, the run prints one line saying why, reports each App Store app as skipped with the same reason, and still counts the Homebrew and Apple updates it installed. The Operator Guide section *Mac App Store apps* covers the lookup and what it sends to Apple.

**Installing App Store updates that macOS refuses.** On current macOS, `mas` can download an App Store update but macOS may not let it install it; the run then reports the app as skipped with "macOS did not let mas install the update; ...". The agent can install those downloads itself when both lines below are in `/etc/patchmon/policy.yaml` on the Mac (the file must be owned by root and not writable by group or others):

```yaml
macos_mas_drop_root: true
macos_appstore_install: true
```

`macos_mas_drop_root` runs `mas` as the logged-in user instead of as root. `macos_appstore_install` has no effect without it, and the run output says so.

- **New Macs:** when the agent's service is installed on a Mac that has no `/etc/patchmon/policy.yaml` (by the PatchMon Agent package, the install script, or `sudo patchmon-agent service install`), a file containing exactly these two lines is written, so this is on. The same happens when the service is installed again on a Mac that still has no policy file.
- **Macs already running the agent:** an agent that only updates itself never writes the file, so these Macs keep today's behaviour (both off) until an administrator adds the two lines, with `sudo` (for example `sudo nano /etc/patchmon/policy.yaml`), keeping the file owned by root.
- **Turning it off:** set both to `false` in `/etc/patchmon/policy.yaml` (or remove the two lines). Do not delete the file to turn it off: installing the package again would write it back with both on. The agent reads the file at the start of every patch run.

With both on, the agent keeps a copy of the package `mas` downloads and checks, in a folder only root can use, that:

- Apple signed it for the Mac App Store and Gatekeeper accepts it as coming from the Mac App Store
- it is for the same app (bundle ID and name) as the one installed and strictly newer than the installed version, so it can never downgrade the app (it must also not be older than the version the patch run planned)
- it runs no installer scripts and contains nothing but the app, with no setuid or special files, and there is enough free disk space to unpack it
- the app inside carries Apple's Mac App Store code signature for that bundle ID and the package's version
- the App Store receipt is signed by Apple's Mac App Store receipt certificate, is a production receipt, and names exactly that app's App Store ID, bundle ID and version

It then removes write access for groups and others from the new app, puts it, with its App Store receipt, in place of the app in `/Applications` in one step, checks that the app now in place is the one it verified and reports the expected version, and restores the previous version if not. It never runs Apple's `installer`. Only apps installed directly in `/Applications` and owned by root, as the App Store installs them, are updated this way. A check that fails before the swap leaves the app unchanged and the run reports which check failed.

If the agent ever finds an app it should not delete in its working folder `/private/var/db/patchmon/appstore` (for example a previous version it could not put back), it keeps it in a `kept-` folder there, and every later run with this setting prints "An earlier App Store install kept an app it would not delete in <folder>; check it and remove that directory" until an administrator removes the folder.

If the app itself is open when its update starts (helpers such as login items do not count), the agent asks before anything is downloaded. The logged-in user sees a dialog titled "PatchMon", with the app's icon where the agent can find it, saying "An update for <App> is ready to install. <App> needs to quit first." with the buttons **Quit <App> and Update** and **Later**. **Quit <App> and Update** asks the app to quit, as if the user had chosen Quit (it may ask to save documents), waits up to 60 seconds and then downloads and installs the update. **Later**, no answer within 10 minutes, or an app that is still open skips the app for this run, and nothing is downloaded. The agent never force-quits an app. macOS may ask the user to allow the request to control the app the first time; if the user does not allow it, the app stays open and is skipped as still open after 60 seconds.

If the app was open when its update started and is no longer running when the agent has finished with it, the agent opens it again as the logged-in user, whatever the outcome: after the update is installed, and also when the update was skipped or failed after the app had quit, or the patch run was stopped. If opening it fails, the run says so and the update's result is unchanged. An app that was not open when its update started is never opened, and an app the user kept open (for example by choosing **Later**) is left as it is.

If the user opens the app again while it downloads, Apple's App Store may show its own prompt ("“<App>” cannot be open during installation...") with **Cancel** and **Continue**. **Continue** quits the app and the update is installed; **Cancel** skips the app (see the table below). If the app was open when the update started, the agent opens it again afterwards as described above. If the agent finds the app open again after the download, it shows its own prompt as above.

The agent never runs Homebrew as root. Casks that run an installer package ask for an administrator, which the prefix owner cannot provide, so the agent leaves them alone.

##### Patch all

The wizard's **Validate** step shows four boxes under **Include**, all ticked by default: **Homebrew formulae**, **Homebrew casks**, **App Store apps** and **macOS system updates**. Untick what this run should leave alone; at least one must stay ticked.

With all four ticked, Patch all upgrades every outdated Homebrew formula and cask except pinned casks and formulae, installer-package casks and casks that update themselves, installs every Apple update that needs no reboot, and updates every outdated App Store app (when App Store updates can run on that Mac). The **Patch all** button's tooltip on a Mac says so. The agent reads the host's inventory again when the run starts, so it acts on what is outdated at that moment.

##### Validate first

macOS supports a dry run for both **Patch selected** and **Patch all**, so the wizard offers the **Validate** step for both. A dry run runs `brew upgrade --dry-run` and lists the Apple updates that would be installed. Nothing is installed. Each item that would install appears in the output as `PATCHMON: would-install <name> <version>`.

##### Run output

When a run left items out, its page shows **Completed with skipped items** (**Validated with skipped items** for a dry run) with each item and the reason.

Each package ends with a line the server uses to fill in the run's affected packages:

- `PATCHMON: installed <name> <version>`
- `PATCHMON: skipped <name>: <reason>`

| Skip reason | Meaning |
|---|---|
| `not found in the current inventory` | The package is not installed, or the selection came from an out-of-date page |
| `already up to date` | Nothing to upgrade |
| `pinned in Homebrew` | Unpin it on the Mac (`brew unpin`) to patch it |
| `cask installs through a macOS installer package and needs an administrator` | Update it on the Mac or through your MDM |
| `requires a restart; install it from System Settings or your MDM` | A macOS update that reboots the Mac |
| `Homebrew is not usable: …` | No Homebrew at `/opt/homebrew` or `/usr/local`, or its prefix is owned by root |
| `upgrade did not complete` | Homebrew ran but the package is still outdated |
| `could not confirm upgrade` | The agent could not read the inventory after upgrading |
| `App Store updates need the latest PatchMon Agent package installed` | The agent was installed without the package (script-only install) or from a package older than this feature. Install the current `PatchMonAgent.pkg` |
| `App Store updates need a user logged in at the Mac` | Nobody is logged in at the screen |
| `App Store updates need an administrator to be logged in` | The user logged in at the screen is a standard user. App Store updates run only for administrators |
| `App Store updates need the agent to run as root` | The agent is not running as its LaunchDaemon |
| `App Store updates are off because the bundled mas failed its integrity check` | The agent's `mas`, or a directory above it, is not owned by root, is a symlink, can be written by a group or by others (including through an access control list), or `mas` is not signed by PatchMon. The agent log has the detail; reinstall the package |
| `update via the App Store (mas not installed or not signed in)` | Reported by older agents |
| `mas update failed: …` | `mas` ran but returned an error, for example because the user is not signed in to the App Store. This counts as a failed run |
| `the App Store would not download this app for the signed-in Apple Account, …` | Usually the app is installed but is not in the purchases of the Apple Account signed in at the Mac, for example apps that came with the Mac or were installed from another account. Open the app's page in the App Store once with that account to get it, or update it from the account that owns it. If the account does own it, check it is fully signed in to the App Store. Not counted as a failure |
| `the user chose Cancel when the App Store asked to quit <App>` | The app was open, and the user chose **Cancel** in Apple's prompt asking to quit it for the update. Update the app later. Not counted as a failure |
| `macOS did not let mas install the update; the App Store installs it when automatic updates are on …` | macOS refused to let `mas` install this update, so it is left to the App Store. When the agent can read the setting, the message says whether automatic updates are on; if they are off, turn them on in App Store settings or update the app there. Not counted as a failure |
| `the agent did not install the App Store package: …` | `macos_appstore_install` is on, but the agent could not prepare the install, for example because the app is not directly in `/Applications`, is not owned by root, or is installed more than once. Not counted as a failure |
| `the agent did not capture the App Store package mas downloaded` | macOS removed the download before the agent kept a copy, or `mas` did not download one. Run the patch again. Not counted as a failure |
| `the App Store package could not be handed to the agent: …` | The copy of the download did not reach the agent whole, was too large, or there was not enough free disk space. Not counted as a failure |
| `the App Store package needs more free disk space: …` | There is not enough free space to unpack the app. Free some space and run the patch again. Not counted as a failure |
| `the agent's App Store staging directory is not safe to use: …` | `/private/var/db/patchmon/appstore` or a directory above it is not owned by root, is a symlink, or can be written by a group or by others (including through an access control list). Not counted as a failure |
| `App Store package failed verification: …` | The downloaded package failed one of the checks listed under *App Store apps*; the message names the check. Nothing was changed. Not counted as a failure |
| `<App> was open; the user chose Later` | The user chose **Later** in the update prompt. Not counted as a failure |
| `<App> was open and nobody answered the update prompt within 10 minutes` | Nobody answered the prompt. Not counted as a failure |
| `<App> was open and the agent could not ask the user to quit it…` | The prompt could not be shown or gave no answer; the message may add the reason. Not counted as a failure |
| `<App> was open and the request to quit it failed: …` | The agent could not run the request to quit the app as the logged-in user. Not counted as a failure |
| `<App> was still open 60 seconds after the user chose to quit it` | The app did not quit, for example because it was waiting for the user to save a document, or because the user did not allow the request to control it. Not counted as a failure |
| `<App> was opened again before the update could be installed` | The app was started again after it quit. Not counted as a failure |
| `… changed after the update started; nothing was changed` or `… changed while it was being replaced; nothing was changed` | The app in `/Applications` was moved or replaced during the run. Not counted as a failure |
| `… changed while it was being replaced; the app that was there was moved back to …` or `… is kept in …` | The app in `/Applications` was replaced at the moment of the swap and the agent could not undo the swap; the message says where the app it found there is now. Counted as a failed run |
| `the new version did not pass its checks after it was put in place …` | The agent put back the previous version, or, when it could not, the message says which `kept-` folder holds the previous version. Counted as a failed run |
| `the agent could not install the App Store package: …` | An unexpected error before the app was replaced; nothing in `/Applications` changed. Not counted as a failure |
| `the run was stopped before the update was put in place` | The patch run was stopped while the agent was preparing the install; nothing in `/Applications` changed. Once the swap has started the agent finishes it and its checks, even if the run is stopped. Not counted as a failure |
| `the patch run's time limit was reached before this app was updated` or `… before the update was put in place` | The patch run hit its time limit (for example during a long download) before this app was updated; nothing in `/Applications` changed. Run the patch again. Not counted as a failure |
| `the App Store download collector had already stopped; …` | The part of the agent that keeps a copy of the download allows 40 minutes for the download after the update prompt; the download took longer, or it failed. Not counted as a failure |
| `no App Store ID; update via the App Store` | The agent could not read the app's App Store ID |
| `App Store update requires macOS …` | The newer version needs a later macOS than the Mac runs |
| `App Store version check is low confidence for this app` | Apple's answer may describe another platform's version, so the app is not treated as outdated |

A **Patch selected** run where none of the selected packages can be patched fails with "none of the requested packages can be patched by the agent". A **Patch all** run with nothing eligible completes with "Nothing to patch." The agent stops a run when nothing has been printed for 30 minutes, or when it has lasted 6 hours, and reports it failed.

PatchMon reboots a Mac only when you ask it to: with **Reboot after patching** in the wizard, with a manual reboot, or through a host policy whose **Reboot after patching** is not **Never** (see [Rebooting hosts](#rebooting-hosts)). After a real run the agent sends a fresh inventory report.

---

### Where Patching Lives in the UI

There are two ways into patching from the left-hand navigation:

1. **Patching** (top-level sidebar item): the fleet-wide view. This is the page described in [Running a Patch](#running-a-patch), [Patch Policies and Scheduling](#patch-policies-and-scheduling), and [Patch History and Live Logs](#patch-history-and-live-logs).
2. **Hosts → *select a host* → Patching tab**: the per-host view. Patch the host's security updates or all its updates, and open any previous patch run for this host.

You can also enter the Patching UI from:

- A package link in the Packages page. **Patch** in a host's row, or **Patch selected** for the hosts you tick, starts a `patch_package` wizard pre-loaded with the package and those hosts.
- The **Dashboard → Patching** tab: the fleet patching overview (run status, outcomes, recent runs, pending approval, runs by type, active runs). Its cards deep-link into Runs & History with the appropriate status filter applied.

---

### What Happens When You Click "Patch All"

The end-to-end flow for a single `patch_all` run is:

1. You click **Patch all** on a Host Detail page. A Linux or FreeBSD host opens a [single review screen](#single-host-patch-review); a Windows host or a Mac opens the **Patch Wizard**.
2. You check when the run starts (the host's policy may delay it) and click the button that starts it.
3. The browser calls `POST /patching/trigger` with `patch_type=patch_all`. Because `patch_all` cannot be dry-run on Linux and FreeBSD, the run starts in `pending_approval` if you ticked "Submit for approval", or goes straight to `queued` otherwise.
4. The server inserts a `patch_runs` row, snapshots the effective policy onto it, and enqueues a `run_patch` task on the `patching` asynq queue. If the policy introduces a delay, asynq schedules the task for the future and the run status shows `scheduled`.
5. When the task dequeues, the server sends a `run_patch` WebSocket message to the agent connected for that host.
6. The agent flips the run to `running`, calls `apt-get --with-new-pkgs upgrade -y` (or the equivalent for the OS), and streams stdout/stderr back over `POST /patching/runs/{id}/output` in short chunks. On Debian and Ubuntu, `--with-new-pkgs` lets the upgrade install packages it does not already have, which is what a kernel ABI bump needs. Without it apt holds those upgrades back and they would keep reappearing as outdated after every run. Proxmox hosts use `apt-get dist-upgrade -y` instead; see [Proxmox patching](#proxmox-patching). On apt hosts PatchMon keeps configuration files you have changed, and does not install the package's new version of them.
7. The server fans each chunk out to any browsers subscribed to `GET /patching/runs/{id}/stream`, and persists the combined output to the database.
8. On success the agent sends a final `completed` stage with the authoritative shell output. The server marks the run `completed`, emits a `patch_run_completed` notification, and flags the host as "awaiting post-patch report" so the next inventory report can update the package status.
9. The Run Detail page swaps the green **Live** pill for a subtle **Awaiting inventory report** pill, then for **New report received** once the agent's new inventory report has arrived. The agent sends one as soon as the run finishes.

See [Running a Patch](#running-a-patch) for the step-by-step operator walkthrough, and [Patch History and Live Logs](#patch-history-and-live-logs) for everything to do with the terminal pane and log stream.

---

### Related Documentation

- [Running a Patch](#running-a-patch): step-by-step, from trigger through live log to "patched".
- [Patch Policies and Scheduling](#patch-policies-and-scheduling): configure when patches actually run.
- [Patch History and Live Logs](#patch-history-and-live-logs): work with the Runs & History table and live terminal output.
- Release Notes: 2.0.0: the release that introduced the patching module.

---

## Chapter 9: Running a Patch {#running-a-patch}

This page walks you through starting a patch run from the PatchMon web UI, from the initial click through dry-run validation, approval and live log streaming, to the final "patched" state. Everything here happens in the browser against a logged-in session.

Assumes you have the `can_manage_patching` permission. If the action buttons are missing, see [Patching Overview](#patching-overview) for the permission matrix.

---

### Starting Points

These are the entry points into a patch run:

| Entry point | What gets pre-filled | Typical use |
|---|---|---|
| **Host Detail → Patching tab → Patch all updates** (or **Patch all** in the header) | Target host is locked; patch type is `patch_all` | "Update everything on this host, now." |
| **Host Detail → Patching tab → Patch security updates** | Target host is locked; patch type is `patch_package` with every pending security update selected | "Patch just the security updates on this host." A run can name at most 100 packages. With more, use **Patch all**. |
| **Packages → *filter by host* → *select packages* → Patch selected** | Target host is locked; patch type is `patch_package` with the packages you ticked | "Patch just these two packages on this host." |
| **Packages → *open a package* → Patch** in a host's row, or tick hosts and **Patch selected** | Package name is locked; host list is discovered from fleet inventory (only hosts that actually need the update) | "Roll out this specific package across the fleet." |
| **Hosts → *select hosts* → Patch selected** | The selected hosts are locked; patch type is `patch_all` | "Update everything on these 40 web servers, five at a time." |

When the target is one Linux or FreeBSD host, these open a [single review screen](#single-host-patch-review), except **Patch selected** on a package's page. That one, several hosts, Windows hosts and Macs open the **Patch Wizard**.

---

### The Patch Wizard

The wizard has a fixed six-step sequence, but it auto-skips steps that have no decision to make for your starting point. Unused steps are shown muted in the step indicator so you always see the full mental model.

| # | Step | Shown when |
|---|---|---|
| 1 | **Hosts** | You entered from Packages (fleet rollout) and need to pick which hosts to patch. Hidden when the host is pre-locked. |
| 2 | **Packages** | You entered with a multi-package list and want to trim it. Hidden for `patch_all` or single-package runs. |
| 3 | **Validate** | `patch_package`, plus `patch_all` on Windows and macOS hosts. Hidden for `patch_all` on Linux and FreeBSD (cannot dry-run) and for Approve flows (validation already exists). |
| 4 | **Timing** | Always shown. Shows each host's policy and when the run starts, and lets you choose **Override: Run immediately** in the **Host policy** list. Also where you choose **Reboot after patching** and, with more than one host, how many hosts patch at once and the gap between them. |
| 5 | **Approval** | Every new run. Choose **Approve now** or **Submit for approval**. Hidden in Approve mode. |
| 6 | **Submit** | Always shown. Final per-host summary and the fire button. |

**Next** and **Back** move through the steps that apply and skip the hidden ones.

---

### Flow A: Patch All on a Single Host

This is the simplest case: update every out-of-date package on one host.

#### The single-host review {#single-host-patch-review}

On a Linux or FreeBSD host, **Patch all updates**, **Patch security updates** and any other patch of one host open a single review screen instead of the stepped wizard. It opens with sentences that say exactly what will happen, for example:

> 49 updates will be installed on web-01. 15 are security updates. Starts Tue 8 Dec 02:00, a time set by host policy Nightly. The host reboots afterwards if the updates need it.

Below them are the choices that apply:

- **When**: shown only when the host's policy would delay the run. Choose **At the time set for this host** (with the date) or **Now**. If the policy sets a delay without a number of minutes, the review says so and only **Run immediately** can be chosen.
- **Reboot**: **Do not reboot**, **Reboot if the updates need it** or **Always reboot**. It starts on the host's effective policy setting (marked "this host's policy"). If your role lacks `can_reboot_hosts`, or the host's `policy.yaml` does not allow reboots, it is fixed to **Do not reboot** and says why.
- **Approval**: **Run without approval** or **Wait for approval before it runs**. When the host's policy needs a second person (four-eyes), this choice is replaced by "Someone else must approve this before it runs." When no one else could approve the run (see [Asking for approval when no one else can approve](#only-approver)), it is replaced by "No one else can approve this run, so it starts without waiting for approval."

The button says what it will do and how many updates, for example **Patch 49 updates** or **Request approval for 49 updates**. If the host cannot be patched, the button is replaced by the reason: your role lacks `can_manage_patching`, a run is already in progress (with a link to it), or the host is not covered by your licence. If the host is offline the review says the patch starts when its agent reconnects. After you submit, the same screen shows the result ("Patch run queued for web-01. It starts now.") with **View run** and **Done**.

The review reads everything it needs from one call, `GET /api/v1/patching/preflight?host_id=`. **Use the step-by-step wizard** at the bottom switches to the wizard below, for example to validate a package list first. Several hosts, Windows and macOS hosts, and approvals always use the wizard; if the page that opened the patch did not know the host's system, the review checks it and hands a Windows or macOS host to the wizard.

#### With the step-by-step wizard

1. Open **Hosts** → *select your host* → **Patching** tab.
2. Click **Patch all updates** (or **Patch all** in the header), then **Use the step-by-step wizard**. The wizard opens at the **Timing** step (Hosts, Packages and Validate are skipped for `patch_all`).
3. Review the Timing step. For each host it names the host policy that applies (for example **Use host policy (Weekly window)**) and shows **Scheduled at**, when the run will actually start. A run you start here does not wait for the host policy's own schedule: if the policy patches on its own (a recurring window or on-available trigger), the step says so, for example "Weekly window also patches on its own (Weekly on Sun at 02:00). A run you start here does not wait for that schedule; it starts at the time shown unless a coordination rule holds it." A coordination rule on the host can still hold the run when it is due. The time shown already includes the delay or fixed time the host's policy sets for runs people start, if it sets one, and the step says "Start time set by host policy <name>", or "Start time set on this host" when it comes from the host's override. If the policy sets a delay without a number of minutes, the step shows **No start time set** with the reason and a **Run immediately** button. The **Host Policies** link opens the Host Policies list in a new tab, so you can assign the host another policy there without losing the wizard. With **Override: Run immediately** chosen, the notes about the policy schedule and the start time are hidden.
4. If you need to bypass the delay, choose **Override: Run immediately** in the **Host policy** list. This sets `schedule_override=immediate` on the trigger call and fires the run as soon as the worker dequeues it.
5. Click **Next**, choose **Approve now** on **Approval**, then click **Next** to reach **Submit**. On a host whose policy needs a second person (four-eyes approval), the run then waits for that person instead of starting.
6. On **Submit**, read the per-host summary (host name, patch type, effective run time) and click **Queue & patch 1 host**.

If any selected host is offline, the **Timing** and **Submit** steps say so before you submit, for example "3 of 4 hosts are offline: db-1, db-2, db-3. Their runs are queued and start when each host reconnects." With one offline host it reads, for example, "1 of 2 hosts is offline: db-1. Its run is queued and starts when the host reconnects." With at least one host online, **Leave offline hosts out** removes the offline ones from this run. After you submit, the toast separates the hosts starting now, those scheduled by their policy, and those waiting for their host to reconnect, for example "Patch queued on 4 hosts: 1 starting now, 3 waiting for their hosts to reconnect." The connection state comes from `GET /patching/preview-run`, which returns `agent_connected` for the host.

What happens next on the server:

- A `patch_runs` row is inserted with `patch_type=patch_all`, `dry_run=false`, and the policy snapshot.
- A `run_patch` task is enqueued on the `patching` asynq queue.
- If the policy introduces a delay, the task is scheduled for the future and the run is shown as `scheduled` in Runs & History. Otherwise it goes straight to `queued`.
- The browser deep-links into the **Run Detail** page so you can watch the live terminal.

> **Note:** On Linux and FreeBSD, `patch_all` cannot be dry-run, so there is no plan to approve beforehand. The agent's bulk-upgrade commands are (`apt-get --with-new-pkgs upgrade`, `dnf upgrade`, `zypper patch --with-update` or `zypper dist-upgrade`, `pkg upgrade`, `pacman -Syu`, `apk upgrade`). On apt hosts a real `patch_all` simulates the upgrade first and names what it would remove, and [Proxmox hosts](#proxmox-patching) stop if a protected package is on the list. On Alpine a real `patch_all` still runs `apk upgrade --simulate` first and stops before changing anything if the plan would downgrade or replace a package, or remove one listed in `/etc/apk/world`. If you want a dry-run, patch specific packages instead. Windows and macOS hosts can validate a Patch all; see [Windows patching](#windows-patching) and [macOS patching](#macos-patching).

---

### Flow B: Patch a Specific Package with Dry-Run

This is the richer flow and the one to use for anything security-sensitive. The dry-run runs first, you review the transaction, then you approve.

1. Open **Packages** → *package name* → **Patch** in the host's row. For a Linux or FreeBSD host, click **Use the step-by-step wizard** at the bottom of the review screen that opens.
2. The wizard opens at the **Validate** step (Hosts and Packages steps may be visible for fleet rollouts).
3. Click **Run validation**. The browser calls `POST /patching/trigger` with `dry_run=true`. For each target host, the server:
    - Creates a `patch_runs` row in `pending_validation` status.
    - Sends the `run_patch` command to the agent with `DryRun=true`.
    - The agent runs the package-manager simulation step (for example `apt-get -s install <packages>`).
4. The wizard follows each run until it ends. While you wait you see:
    - The per-host status badge (**Pending**, **Validating**, then the result).
    - The live output of one host, as the package manager prints it. The first host is open from the start; click **Show live output** on another host to follow that one instead, or **Hide live output** to close it. When the dry-run ends, the same place shows its full output.

    The live output needs a WebSocket connection to the server. If a proxy blocks it, the wizard says so and refreshes the output every few seconds instead. While a dry-run is running only the newest part of a very long output (about 256 KB) is shown.

    If the server has not dispatched the dry-run to the agent within 30 seconds, the host is shown as **Offline**; it will patch without validation, by approving that pending validation, once the host is back. Once the server has dispatched it to the agent, the wizard waits for the result, which matters on Windows where a Windows Update search can take several minutes. If the agent drops its connection meanwhile, the host shows **Agent reconnecting** until it returns. After 25 minutes the host is shown as **Still running**.

    You can close the wizard or choose **Continue without waiting** at any point. Dry-runs already sent carry on and their results appear in Runs & History. Hosts still validating are left out when you submit; patch them from Runs & History once validation finishes. A host whose dry-run failed, was cancelled or declined, or had not started when you moved on is also left out: the **Submit** step names it with the reason, and **Patch <host> anyway** on its card patches it without a passed dry-run. It stays left out when you change what to include, until a new dry-run passes. If you change the package selection after validating, a validated host is patched with the new selection without validation, and an offline host is left out until you cancel or delete its old validation in Runs & History.
5. When the dry-run completes, the run transitions to `validated` and the wizard shows:
    - The final **Packages affected** list (what would be installed, always a superset of the original request because of dependency resolution).
    - An **Extra deps** badge if dependency resolution pulled in packages you didn't originally ask for.
    - The captured stdout/stderr for the simulation.
6. Review the output. If the transaction looks correct, click **Next** to the **Timing** step, choose **Override: Run immediately** or leave the policy delay, and then **Queue & patch 1 host** on the Submit step.
7. The browser calls `POST /patching/runs/{validationId}/approve`. The server:
    - Marks the validation run `approved` (terminal state; the row and output are preserved for audit).
    - Creates a **new** `patch_runs` row with `dry_run=false`, linked to the validation via `validation_run_id`.
    - Enqueues the real `run_patch` task with the effective policy delay.
    - Returns the new run ID; the UI deep-links you into its Run Detail page if it's going to start immediately.

#### Switching between the quick review and the wizard {#switch-patch-review}

For one Linux or FreeBSD host you can switch at any time: **Use the step-by-step wizard** at the bottom of the review screen, and **Use the quick review** at the bottom of the wizard. Your choices come along in both directions: the selected packages, the reboot setting, starting now or in the patch window, and waiting for approval.

A finished dry-run comes along too, as long as the package selection is still the one it checked. The review says that it passed and patching from there uses that dry-run. If you ask for approval with a different reboot setting than the one it was validated with, a new request is made and the dry-run is declined, so that only one of them can be approved.

If the last dry-run on the host failed, was declined, did not start or is still running, the review shows the reason and the patch button stays off until you tick **Patch <host> anyway**. That also holds after you change the packages, until a new dry-run passes. It lasts only while the dialog is open: once you close it and start again, the review no longer knows about the earlier dry-run, which you can still find in Runs & History.

**Use the quick review** is not available while a dry-run is running or when no package is selected. Windows and macOS hosts, several hosts at once and approvals always use the wizard.

#### Retrying a stuck validation

If the agent was offline when you triggered the dry-run, the run will sit in `pending_validation` until it comes back. You have two options:

- **Retry Validation**: re-queues the same dry-run task. Call this once the agent is back online. Works via `POST /patching/runs/{id}/retry-validation` and is only available for `patch_package` runs.
- **Skip & Patch**: bypasses the dry-run entirely and queues the real patch run directly. Use this when you're confident about the change and the host won't come back soon. The UI labels the button amber to make it clear you're skipping a safety step.

Both options are available from the Runs & History table, from the Run Detail page, and inline on a per-row basis.

#### Submitting a patch_all run for approval

`patch_all` can't be dry-run, but you can still route it through an approval gate. In the wizard's **Approval** step tick **Submit for approval**. The run is created in `pending_approval` status with no execution task enqueued. Anyone with `can_manage_patching`, including you, can then open Runs & History, click **Approve** on that row, and the server builds the real execution run the same way as a validated approval; on a four-eyes host that must be someone other than you. A run set to reboot the host also needs `can_reboot_hosts`: without it the Approve button is still shown, but approving fails. Until that happens the run sits in the DB and can also be deleted.

#### Asking for approval when no one else can approve {#only-approver}

Waiting for approval only helps when someone could give it. When you ask for approval on a host that does not need a second person (four-eyes off), and no other active user could approve the run, PatchMon does not hold it: the run is approved in your name when you submit it and is queued or scheduled as usual. A user could approve it when their role has `can_view_hosts` and `can_manage_patching`, and also `can_reboot_hosts` if the run may reboot the host. The single-host review checks this beforehand and says "No one else can approve this run, so it starts without waiting for approval." instead of offering the choice; the wizard's **Submit for approval** shows such runs as **Queued**, and the message says they were approved in your name. The decision is made on the server when you submit, so a user added or removed in the meantime is taken into account. The trigger response, and each row of a bulk trigger, carries `"self_approved": true`, and the audit log records `patch_run_approved` with you as the approver, `four_eyes: not_required`, `self_approved: true` and `reason: only_approver`, together with the run. The `patch_run_approved` notification event is sent too, with `self_approved: true` in its metadata. If the run then cannot be queued it is cancelled and a second `patch_run_approved` row with `success: false` says so, as for any approval. On a four-eyes host nothing changes: the run waits for another person even when there is no one else yet. `GET /api/v1/patching/preflight` returns `approval.others_can_approve` (a run that does not reboot) and `approval.others_can_approve_reboot` (a run that may reboot) to roles with `can_manage_patching`; they are `null` for other roles and when PatchMon could not check. Runs a policy or rollout starts with `approve_first` always wait for approval.

#### Reviewing, approving and declining {#approval-review}

A run waiting for approval (`pending_approval` or `validated`) opens with a **Review before approving** panel on its Run Detail page:

> alice asked to patch web-01 12 min ago. 12 packages will be installed. Checked first: it will also install 2 other packages. Starts as soon as it is approved. The host reboots afterwards if the updates need it.

A `patch_all` that was not checked first says so: "Not checked first. The list is what the host has pending now, so it can change before the patch starts."

When you cannot approve, the Approve button is not shown and the panel says why:

- **You asked for the run and the host's policy needs a second person** ([four-eyes](#host-policies)): ask another administrator to approve it.
- **Your role cannot approve patch runs** (no `can_manage_patching`).
- **The maintenance window for the run has closed.**

The same answer is on every run waiting for approval in the API, as `approval: { can_approve, reason, second_person_required }` with `reason` one of `approver_is_requester`, `no_permission`, `window_closed` or `unknown` (the host's policy could not be read just now, so PatchMon cannot say whether you may approve; try again). Approving still checks four-eyes on the server; this only tells you beforehand.

**Decline** refuses a run without deleting it. Give a reason (required, up to 500 characters; line breaks become spaces and control or invisible formatting characters are removed); the run moves to `declined`, nothing is installed, and the Run Detail page shows who declined it and why. The person who asked for the run can decline it too, which withdraws it. Every decline is recorded in the audit log (`patch_run_declined`, with the reason) and sends the `patch_run_cancelled` notification event with "Patch Run Declined" in its title and `declined: true` and the reason in its metadata, so anyone routed to cancellations hears about it. The API is `POST /api/v1/patching/runs/{id}/decline` with `{"reason": "..."}`; a run that is no longer waiting for approval answers 409 `not_awaiting_approval`.

---

### Flow C: Patch a Package Across the Fleet

Same as Flow B, but starting from the **Packages** page. The wizard discovers which hosts have the package out of date (only those show up in the Hosts step) and validates each in parallel.

1. Navigate to **Packages** → click the package name, tick the hosts and click **Patch selected**.
2. The wizard opens at **Hosts**. Tick the hosts you want to patch, or **Select all**.
3. Click **Next** to **Validate**. The wizard fans out dry-runs across the selected hosts with a bounded concurrency pool (5 at a time by default) to avoid hammering the queue.
4. When every host has reached a terminal validation state, you see a per-host results table. A host whose dry-run failed is left out when you submit, unless you tick **Patch <host> anyway** on the **Submit** step. **Re-run validation** repeats the dry-run on every selected host.
5. **Timing** lets you pick a per-host policy override, useful when your fleet mixes policies.
6. **Submit** names the hosts it leaves out and why. It fires `POST /patching/runs/{id}/approve` once per validated run and starts a new run on each host you ticked without one. The UI tracks failures in a bulk-approve result banner when you come back to Runs & History.

---

### Patch Several Hosts at Once {#patch-several-hosts}

Use this to patch everything on a set of hosts in one go.

1. Open **Hosts** from **Inventory** in the left navigation.
2. Tick the hosts you want to patch, at most 500 at a time. Filters and grouping help you pick a set, such as one host group or one OS.
3. Click **Patch selected** in the bar at the bottom of the screen. The wizard opens with those hosts locked and the patch type set to `patch_all`.
4. On **Timing**, set the run options:
   - **Reboot after patching**: **Never** (the default), **If the host requires it** or **Always**. Needs `can_reboot_hosts`. See [Rebooting after patching](#reboot-after-patching).
   - **Hosts patching at once**: how many of these hosts may be patching at the same time, from 1 to 50 (default 5). The rest wait their turn on the server.
   - **Seconds between host starts**: a gap between each host's start, from 0 to 3600 seconds (default 0). Use it to spread load on your mirrors or to roll through a cluster one host at a time.
5. Choose **Approve now** or **Submit for approval** on **Approval**, then click **Queue & patch N hosts** on **Submit**.

The wizard sends all the hosts to the server in a single request. Each host still gets its own patch run in **Runs & History**, so you can watch, stop or retry each one separately. A host that cannot be patched right now (for example, it already has a run queued or in progress) is listed on the **Submit** step with the reason, and the other hosts go ahead. Click **Retry N failed hosts** to try those again, or **Done** to leave them.

The same applies whenever the wizard has more than one host, including fleet rollouts from the Packages page: hosts that would be sent the same request are grouped into one bulk request, and hosts with a validation run on file are approved individually. On a host whose policy needs a second person, that validation run stays as it is and waits for that person.

---

### Rebooting After Patching {#reboot-after-patching}

The **Reboot after patching** choice on the wizard's **Timing** step is stored on each patch run. Choosing anything other than **Never** needs the `can_reboot_hosts` permission; without it the field is fixed to **Never**.

| Choice | What happens |
|---|---|
| **Never** | The host is not rebooted. This is the default. |
| **If the host requires it** | The host reboots only when it reports that a reboot is required once the run has finished, for example after a kernel update. |
| **Always** | The host reboots after every successful run. |

Rebooting a Proxmox VE host stops the virtual machines and containers running on it.

The choice is saved when the run is created, including runs submitted for approval and validation runs, and an approval keeps it. If you validate hosts, then change the choice and pick **Submit for approval**, the hosts already validated keep the choice they were validated with; the wizard warns you, and you can re-run validation to change it. Picking **Approve now** applies your current choice.

The reboot is requested one minute after the run completes successfully and shows up in the host's [Agent Activity](#agent-activity) as **After patching**. A failed or stopped run, and a dry run, never reboots the host. A host whose `policy.yaml` disallows reboots is not rebooted; the patch run itself is unaffected. See [Rebooting hosts](#rebooting-hosts) for what each reboot status means.

---

### Rebooting Hosts {#rebooting-hosts}

You can reboot a host on demand, without patching it. You need the `can_reboot_hosts` permission. When it was added, it was granted to the `superadmin`, `admin` and `host_manager` roles if they could already manage patching. Custom roles do not get it automatically: tick **Reboot Hosts** for them in **Settings → Roles**.

The reboot control is shown when your role has `can_reboot_hosts`: **Actions > Reboot** on the host page, the reboot button in each row of the **Hosts** table (next to **View**), and the **Reboot pending** pill or **Required** badge. When the host cannot be rebooted, the control is greyed out (in the **Actions** menu the reason is written under it), but you can still click it: the dialog then says why and how to fix it, and has no reboot button. The reasons are:

| Reason | Fix |
|---|---|
| Reboots are turned off on this server | `REBOOTS_ENABLED` is false in **Settings > Environment** or the server environment |
| This host's `policy.yaml` does not allow reboots | See [policy.yaml](#reboot-policy-yaml) below |
| The agent is too old to be rebooted from PatchMon | Update the agent on the host |
| The agent is not connected | Schedule the reboot for a later time instead |

**One host.** Click the reboot control, then choose **Now**, **After a delay** (1, 5, 15 or 30 minutes, or 1 hour) or **At a scheduled time** (your local time, at least a minute ahead and up to 30 days), optionally type a **Reason** (up to 500 characters), and confirm with **Reboot now**, **Reboot after delay** or **Schedule reboot**. Where your time zone differs from the organisation's, planned reboots and patch runs show both, for example "03/01/2027, 14:00 London time (09:00 your time)". The short times in a patch run's list of steps are in the organisation's time zone only. When the agent is offline only **At a scheduled time** can be chosen, and the dialog explains why. If the server refuses the reboot, for example because the host's `policy.yaml` changed since the page loaded, the dialog switches to the reason and its fix.

**Several hosts.** On **Hosts**, tick the hosts, at most 500 at a time, and click **Reboot selected**. Choose **When** (now, a delay, or **At a scheduled time**, at least a minute ahead and up to 30 days) and, optionally, **Seconds between hosts** to reboot them one after another rather than all together, and a **Reason**. Hosts that cannot be rebooted are counted by reason before you confirm and are not sent. Hosts whose agent is offline are included only with **At a scheduled time**; with now or a delay they are skipped. After you confirm, PatchMon lists every host it skipped and why, including any the server refused, for example a host that already has a reboot or a patch run in progress.

A host can have only one reboot in progress at a time, and a reboot is not started while a patch run is queued or running on that host. A run you stopped, or that ended as **Timed out** or **Agent disconnected**, counts as running until the agent has reported its end, because the package manager may still be at work. PatchMon stops waiting 6 hours after the run started, when the host has restarted, or when a later run on the host has completed. If the agent itself was stopped during the run, its report after the next start ends the wait as well; see `agent_disconnected` under [Run statuses](#run-statuses). Until then a new reboot is refused with that reason, and a scheduled or staggered one waits and shows the run it waits for. To reboot sooner, restart the host yourself, or complete another patch run on it. A dry run holds a reboot back only while it is active.

The agent guards this on the host as well. A reboot that reaches it during a patch run waits for the run to end, for at most 10 minutes, and is then reported as failed with the reason. While a reboot is waiting or counting down, the agent refuses new patch runs: they end as failed, with nothing changed. Agent updates wait until the reboot has happened or was cancelled.

A host whose agent is offline can still be given a reboot at a scheduled time (`reboot_schedulable` on the host is `true`): it is sent as soon as the agent is back online, up to about 55 minutes after the scheduled time. A scheduled time must be in the future (400 `scheduled_at_in_past`). Several hosts can be given a scheduled time too (`scheduled_at` on `POST /hosts/bulk/reboot`), and offline hosts are then included. With `stagger_seconds`, each host's reboot is scheduled that much later than the one before, and each host's reboot shows its own time. The last host's time must also fall within 30 days, or the request is refused with 400 `scheduled_at_too_far`. Each host the request skips is listed in `skipped` with its `reason` and, when the reboot is unavailable on that host, the same `code`, `reboot_unavailable_reason` and `reboot_unavailable_fix` a single-host request returns. A reboot of several hosts without a scheduled time fails for each host that is offline. Once a cancel of a sent reboot has reached the agent, its Agent Activity row shows `cancel_requested` until the agent confirms.

**Following a reboot.** The **Reboot requested** toast only confirms that PatchMon accepted the request. Next to the status pills in the Host Detail header, a badge then follows the host's latest reboot: **Reboot scheduled**, **Reboot queued**, **Reboot sent** or **Rebooting** while it is in progress, and **Reboot failed**, **Reboot refused** or **Reboot timed out** if it did not complete. Hover over it for the reason the agent gave, and click it to open the host's reboots in Agent Activity. A failure badge stays for seven days or until the next reboot; a completed or cancelled reboot shows no badge. A reboot that fails, is refused or times out also raises a **Reboot failed** alert on the Alerts page (see [Failures on the Alerts page](#failures-on-the-alerts-page)).

Each reboot records a reason, shown in Agent Activity. A reboot you request can carry a reason of up to 500 characters. A reboot after a patch run records why the host needed a reboot, as the agent reported it, `reboot_policy: always` when the run was set to reboot always and the host did not need it, or `policy <name>: <reboot policy>` when a host policy started the run.

#### Reboot statuses

| Status | Meaning |
|---|---|
| **Queued** | Waiting to be sent to the agent, for example for its turn in a staggered bulk reboot, or for a patch run on the host. When a patch run holds it back, the **Reboot** card and the badge say which run, how long PatchMon waits at most, and how to reboot sooner; the limit of 6 hours also applies to Windows, where a long run may take up to 8 hours. You can cancel it from its row in **Activity**. |
| **Sent** | Sent to the agent, which has not answered yet, or is waiting for a patch run to end. You can still cancel it from **Activity**. |
| **Rebooting** | The agent accepted the request and is counting down until the delay you chose ends, then reboots the host. Until the reboot you can cancel it from **Activity**: the toast says **Cancel requested**, and the row changes to **Cancelled** once the agent confirms. |
| **Completed** | The host came back with a new boot time. Its **Reboot pending** pill clears at the same time. |
| **Failed** | The reboot could not be sent or run, for example because the host was offline or a patch run did not end in time. The reason is shown in **Details**. |
| **Refused** | The agent refused, because the host's `policy.yaml` does not allow reboots. |
| **Timed out** | The host did not come back within 30 minutes of the end of the reboot delay. Check the host directly. |
| **Cancelled** | Cancelled before the host rebooted. |

#### When Reboot is greyed out: policy.yaml {#reboot-policy-yaml}

Whether a host may be rebooted is decided on the host, not in PatchMon. The agent reads the root-owned file `/etc/patchmon/policy.yaml` and reports what it allows. If it says reboots are not allowed, the reboot control is greyed out and its dialog shows:

> This host's policy.yaml does not allow reboots. How to fix: Set allow_reboot: true in /etc/patchmon/policy.yaml on the host, or reinstall the agent with PATCHMON_ALLOW_REBOOT=1.

Except on Windows, the **Allow reboot** toggle in the **Add Host** install command sets `PATCHMON_ALLOW_REBOOT=1` for you. On Windows, edit the file `%ProgramData%\PatchMon\policy.yaml`.

The rules for `allow_reboot` are:

- In `mode: full` (the default), reboots are allowed unless the file sets `allow_reboot: false`.
- In `mode: security-only`, reboots are allowed only when the file sets `allow_reboot: true` explicitly.
- In `mode: report-only`, reboots are never allowed.

Changing the file needs root on the host, so a PatchMon user cannot grant a host this permission from the web UI. The control stays greyed out until the agent's next check-in; run `sudo patchmon-agent report` on the host to send it now. An agent too old to report its policy cannot be rebooted from PatchMon. The reboot control is greyed out and its dialog says "This host's agent is too old to be rebooted from PatchMon." with the fix "Update the agent on the host.", and such hosts are skipped in a bulk reboot. The full list of `policy.yaml` keys is in the operator guide under agent privilege separation.

---

### Watching a Run: The Run Detail Page

Once a run is fired and not delayed, the UI redirects you into `/patching/runs/{id}`. The page has:

- A header with the host name, status badge, **Awaiting inventory report** pill (post-patch), and the primary action buttons for the current state (Approve & Patch, Retry Validation, Skip & Patch, Decline, Stop Run). Approve buttons are only shown when you can approve the run.
- A full-width **outcome** card under the header. It states the result as a sentence, such as "49 updates installed on web-01." or "web-01 went offline during the patch.", with one line of consequence underneath ("web-01 needs a reboot to finish."), and the next actions: **Retry** (failed, timed out, disconnected or stopped runs), **View host** and **Copy summary**. Below them are the run's numbered steps. See [Outcome and next actions](#run-outcome) and [Run progress steps](#run-progress-steps).
- A left-side **Run summary** card: host, type, initiated by, approved by, started / completed timestamps, link to the validation run if any, host policy in effect, and packages affected. A package name links to its Package Detail page while the package is in the inventory. Names that are no longer in it, such as a Windows update once it is installed, show as plain text.
- A right-side **Shell output** terminal for the live log stream.

#### Outcome and next actions {#run-outcome}

The outcome sentence is worked out from the run:

- A finished run counts what it installed: from the per-update results on Windows and macOS ("9 of 12 updates installed on web-01. 2 failed and 1 was skipped."), otherwise from the packages affected. When nothing is recorded as changed it says so ("Patch finished on web-01. Nothing is recorded as changed.") rather than calling it a success; the log has the package manager's own summary.
- A failed run says whether it failed on the host or never started, and names the likely cause (below).
- When only a dry run failed, it says so: "The preview for web-01 failed. Nothing was installed." A dry run that timed out, lost its agent or was stopped also says that nothing was installed. The runs list and **Copy summary** say the same, and so does the notification of a failed dry run.
- A timed-out run says whether it stopped reporting mid-run (some updates may be installed) or never started.
- A stopped run says whether anything was installed before it stopped; a declined run says who declined it and the reason.

**Retry** (needs `can_manage_patching`) starts a new run with the same host, packages, Windows or macOS scope and reboot setting, as if you had started it now: you become its requester, so on a four-eyes host it waits for someone else to approve it, the host policy's [timing for runs people start](#manual-run-timing) applies, and it is refused while another run is active on the host. The page then opens the new run. The API is `POST /api/v1/patching/runs/{id}/retry`; it answers 409 `not_retryable` for a run that did not fail, including one the host reports as finished while the retry is being made, and 400 `use_retry_validation` for a dry run (use **Retry Validation**). A run can be retried once: the run records its retry (`retried_as_run_id`), the page then shows **View retry** instead of **Retry**, and a second retry, including one sent at the same moment, answers 409 `already_retried` with the existing run's `patch_run_id`. If the retry is deleted before it starts, or the server could not queue it (the retry answers 500 and the new run is cancelled), the run can be retried again. A Windows retry installs only the updates the failed run did not already install, and answers 409 `nothing_to_install` when none are left. A run that a host policy or rollout started cannot be retried (409 `policy_run`): the policy or rollout starts its next run itself, so start a new run from the host if you need one now. Each retry is audited as `patch_run_retried` with the source run.

**Copy summary** puts a few plain lines on the clipboard for a ticket or a chat message: the outcome, its detail, then the host, status, what was patched, who asked and approved, start and finish times, the reboot setting, the likely cause and next step for a failure, and a link to the run.

#### Likely cause of a failure {#run-failure-cause}

When a run fails, times out, loses its agent or is stopped, a panel above the shell output names the likely cause in plain words, with a next step and the log line that gave it away. PatchMon recognises:

| Cause | Next step it suggests |
|---|---|
| An earlier package install was interrupted (`dpkg was interrupted`) | Run `sudo dpkg --configure -a` on the host, then retry |
| Another update was already running (package manager lock held) | Wait for it to finish, then retry |
| The host could not reach its package repositories (DNS, mirror or network errors) | Check the host's network, DNS and proxy settings |
| The host ran out of disk space | Free some space, for example by clearing the package cache |
| Some packages are held back or conflict | Review the held or conflicting packages |
| A package was not found in the host's repositories, or there is no update for it (names the package when the log does) | Click **Fetch report** on the host's page, and check that its repositories are enabled and offer the package |
| A package repository could not be verified (missing signing key, failed signature, refused credentials) | Check the repository's key or credentials |
| A package's install script failed (names the package when the log does) | Read that package's error in the log and fix it |
| The agent disconnected during the run | Check the host is up; the result is not known until it reports again |
| The agent or the host stopped during the run | Check the packages on the host, then retry |
| The host stopped reporting and the run timed out | Check the host is reachable, then retry |
| The maintenance window closed before the run started | Start a new run in the next window |
| The run was stopped | Retry when ready |

Anything else is shown as "The host gave no reason PatchMon recognises", and the log has the details. The raw log and the host's own error message are always kept and shown too. The cause is worked out on the server when the run fails and stored with the run (`failure: { cause, evidence }` in the API). Runs that failed before PatchMon stored causes get theirs from the patch run cleanup, which runs every 10 minutes and works through up to 500 of them each time; until then the run page works the cause out when you open the run, and the runs list shows it only when the run's error message names it.

#### When a run goes quiet {#run-quiet}

While a run is `running`, the outcome card says when PatchMon last heard from the host: "Output from the host is arriving now.", "No new output for 3 min. The agent checked in 40 s ago, so the run is still going." or, after five minutes with nothing at all, "Nothing from the host for 6 min. It may be busy, or the agent may have stopped." Agents from 2.2.0 check in every two minutes while the package manager prints nothing, so a working run never reaches the warning. The API exposes the time as `last_activity_at` on the run.

#### Run progress steps

The run's steps are numbered and marked with where the run has got to. On a desktop-width screen they run left to right across the outcome card, with the title under each marker and its time or detail under the title; on a phone they are a vertical list. A green tick is a finished step, a spinning icon is the step happening now, a number is a step still to come, a red cross is the step that failed, a grey dash is a step that was skipped and a grey stop sign is a step the run was cancelled at. Times on the right are when that step happened; while updates install, the time shown is how long they have been running. Screen readers hear one sentence per step, such as "Step 4 of 6: Installing updates, in progress, 5 min".

For a patch run the steps are:

1. **Asked for**, with who asked (shown as "you" when it was you).
2. **Waiting for approval** or **Approved by**, only when the run needed approval.
3. **Waiting to start** (with the scheduled time), **Waiting for the host to pick it up**, or **Started on the host**.
4. **Installing updates** while it runs, then **Updates installed**.
5. **Checking the result** while PatchMon waits for the host's next inventory report, then **Result checked**.
6. **Reboot**, following the run's reboot setting: skipped when no reboot was asked for, "Only if needed" for an if-required run until the host has said whether it needs one (on Linux and FreeBSD that comes with the host's next inventory report after the run), skipped as "Not needed" when it does not, and otherwise the state of the reboot PatchMon queued after the run (queued, sent, rebooting, rebooted, refused, failed, timed out or cancelled). A refused or failed reboot shows the reason under the step.

A dry run (validation) has four steps: **Asked for**, the preview on the host, **Waiting for approval** or **Approved**, and **Patch run created** once it is approved, because approving starts a separate patch run with its own page.

When a run fails, times out or loses its agent, the step it reached is marked failed and the later steps are skipped. A declined run shows **Declined by** (with the reason under it) as a stopped step and skips the rest. A run that did not start fails at the start step ("Did not start", "Did not start in time" or "Host disconnected before starting"). A run you stop is shown as stopped, not failed. The card updates as the run moves on, along with the rest of the page.

#### Live log streaming

While the run is `running`, the Run Detail page opens a WebSocket connection to `/api/v1/patching/runs/{id}/stream`. The server's in-process `patchstream` hub fans out agent-published events to every connected browser:

- **snapshot**: sent once when you connect. Contains the current stage and whatever `shell_output` is already persisted, so the terminal pane is primed even if you arrived mid-run.
- **chunk**: a short piece of stdout/stderr from the agent, appended to the terminal as it arrives.
- **done**: a terminal stage (`completed`, `failed`, `cancelled`, `validated`, or `dry_run_completed`). The socket closes and the UI refetches run metadata to show the final state.

The header shows a pulsing green **Live** pill while the WebSocket is open. If you scroll up in the terminal to read earlier output, the UI stops auto-scrolling; scroll back to the bottom and it resumes.

If you arrive on a run that's already in a terminal state, the server sends a single `snapshot` message containing the persisted `shell_output` plus a synthetic `done` message, then closes the connection. The database is the source of truth, so you see exactly the same terminal contents as everyone else.

#### Copying output

When the run is not `queued`, `scheduled` or `running`, a **Copy output** button appears above the terminal. It copies the full shell output to your clipboard. Use this for incident reports or to paste into a ticket.

If the PatchMon server is slow to accept output, the agent does not hold up the package manager. It keeps the newest output for the live view and, when it has to drop older lines, shows `[patchmon] N bytes of live output were skipped while the server was slow to accept them`. Nothing is lost: the full output is sent when the run ends and replaces the live copy.

The terminal normalises carriage returns. `apt-get` and `dpkg` use `\r` to overwrite progress bars on a single line, which would be invisible in a scrollback view. The UI converts `\r` to `\n` so every progress update becomes its own readable line.

---

### Stopping a Running Patch

You can stop a run while it is in the `running` state. Stop keeps the next step from starting. Once packages are being changed, the package manager runs to its end.

1. On the Run Detail page, click **Stop Run** in the header.
2. Confirm in the dialog.
3. The browser calls `POST /patching/runs/{id}/stop`. The server marks the run `cancelled` first, then sends the agent a `patch_run_stop` message if it is connected, and returns `200` with `cancelled_via` set to `agent_signal` or `db_only`.
4. On Linux, FreeBSD and macOS the agent (from 2.2.0) interrupts a step for as long as that is safe, and never kills a package manager. A step that changes nothing, such as refreshing the package lists or a simulation, ends at once. For an installation it depends on the package manager:

   | Package manager | What Stop does during the installation step |
   |---|---|
   | `apt`, `yum` 3, `dnf5` | Ends it while it waits for a lock or downloads. From the first change of a package on, it runs to its end |
   | `dnf` 4 | Interrupts it. It ends during the downloads, and otherwise finishes its transaction |
   | `zypper`, `pacman`, `apk`, `pkg`, `freebsd-update`, `univention-upgrade` | Nothing: the step runs to its end, downloads included, and can still install everything it was started with |
   | Homebrew, App Store apps, macOS updates | Interrupts it |

   Agents before 2.2.0 end the package manager after 30 seconds. Windows runs stop between items instead (see the Windows patching section).
5. Until the agent reports the end, the run shows as **Stopping** with its live output, **Retry** is not offered, and PatchMon does not reboot the host or send it new settings. A run that the agent stops itself, because the package manager was silent for too long or the run reached 6 hours, shows as **Stopping** in the same way.
6. The live stream closes and the run's final status is `cancelled`.

If a package script hangs, the run stays **Stopping**. Its output names the processes it waits for, with their process IDs. PatchMon stops waiting 6 hours after the run started, and the run then shows as **Cancelled**. The agent itself goes on refusing a reboot from PatchMon, and holds back its own updates and new settings, while the package manager is at work. To end it on the host:

1. Find the script in the run's output, or with `ps -ef --forest`.
2. End the script, not `apt`, `dpkg`, `dnf` or `rpm`: `sudo kill <process ID>`, and `sudo kill -9 <process ID>` if that does nothing. The package manager then goes on with the other packages or ends by itself.
3. On Debian and Ubuntu, run `sudo dpkg --configure -a` afterwards. The package whose script you ended is not configured yet, and its script runs again.

The limit of 30 minutes without output works in the same way: it does not end a package manager that is changing packages, nor `zypper`, `pacman`, `apk`, `pkg` or `freebsd-update` in their installation step. Such a run shows as **Stopping** until the step ends. On macOS the agent waits at most 10 minutes for what Homebrew has left at work after a stop, and the output of the run says so.

#### When Stop Run is not available

- The run is not in the `running` state (no subprocess to interrupt). For `queued`, `scheduled`, `pending_validation`, `pending_approval`, or `validated`, use **Delete** in Runs & History instead. That also removes any scheduled task from the asynq queue.

If the agent is not connected, the run is still marked `cancelled` and the message says "Run cancelled (agent was offline)". The host was not told to stop, so its package manager may still be running and the updates may still be installed. Check the host before you patch it again.

---

### Post-Patch: The Awaiting Inventory Report Pill

When a `patch_all` or non-dry-run `patch_package` completes, the server sets `awaiting_post_patch_report_run_id` on the host. The Run Detail page shows an **Awaiting inventory report** pill next to the status badge, and the polling interval keeps ticking every 3 seconds.

The agent sends a new inventory report as soon as the run finishes. If that report cannot be sent, its next scheduled report does the same job. A failed run does not send one, so click **Fetch report** to see what was installed. The report updates the host's package list. The server clears the awaiting flag, and:

- If the host's `last_update` timestamp is newer than the run's `completed_at`, the pill changes to **New report received**.
- Otherwise the pill disappears. Absence is the soft success signal.

This is how you know the packages the patch run installed are now reflected in the Package Inventory view, not just that the apt command returned exit 0.

---

### Troubleshooting Common Cases

#### The run sits in `queued` forever

The asynq worker picked up the task but cannot reach the agent, or the agent never received the WebSocket command.

- Check the agent's connection status on the Host Detail page (green **WSS** or **WS** pill).
- Check the server logs for `run_patch:` entries with this run's `patch_run_id`.
- If the agent was offline, PatchMon tries the run again every 5 minutes, so it can start up to 5 minutes after the agent reconnects.

#### "package manager ... not supported for patching"

The agent rejected the run because the host's detected package manager is not in the supported list (`apt`, `dnf`, `yum`, `zypper`, `pkg`, `pacman`, `apk`). Alpine hosts show this error until their agent is updated to 2.1.4 or later. The run immediately transitions to `failed` with the message in `error_message`.

#### Alpine: "/etc/apk/world requires ... but ... is installed"

A version constraint in `/etc/apk/world` no longer matches the installed package, so apk refuses every transaction. The message says what that attempt changed, if anything. Edit that line in `/etc/apk/world` as the message suggests (pin it to the installed version, or remove the version), then run the patch again. `apk fix` fails the same way, so it does not help here.

#### Alpine: "apk plans changes PatchMon does not apply automatically"

The simulated plan contained a step the agent does not apply on its own, so it stopped before changing anything. The message lists the steps and the likely cause of each:

- `Downgrading`: usually a repository, often a tagged one such as `@edge`, was removed or changed in `/etc/apk/repositories` while packages from it are still installed. Restore the repository or deal with those packages by hand.
- `Purging` a package listed in `/etc/apk/world`: usually a conflict (`!name`) or a changed constraint in `/etc/apk/world`, or the package was renamed or replaced by another. Packages that are not in world are removed as normal clean-up and do not stop the run.
- `Replacing`: a repository now serves a different build of a version that is already installed.
- Anything else: apk printed a step this agent does not recognise.

Run `apk upgrade --simulate` on the host to see the whole plan.

#### Alpine: "another apk process held the package database"

Another `apk` command held the database lock (`/lib/apk/db/lock`) for more than 30 seconds, for example an install someone was running by hand. Wait for it to finish and run the patch again.

#### The run completes but the package inventory hasn't updated

The agent sends this report as soon as the run finishes, so an **Awaiting inventory report** pill that stays for more than a few minutes means the report did not arrive. Send one from the host:

```bash
sudo patchmon-agent report
```

#### Approve returns 400 "Only validated... runs can be approved"

Another operator already approved or deleted the run while you were looking at it. Reload Runs & History; the row will now be in `approved` or gone.

#### "A patch run is already queued or in progress on this host"

PatchMon allows one queued, validating or running patch run per host at a time, because package managers lock while they work and a second run would fail on the lock. The blocking run is listed under the **Active** status filter in Runs & History. Wait for it to finish, or stop or delete it, then start the new one; in a multi-host wizard, busy hosts are reported as failed and the other hosts go ahead. Runs waiting for a policy window show as **Scheduled** and do not block the host. If the host is still busy when the window arrives, the scheduled run is cancelled with the reason "Skipped: another patch run was in progress on this host when the scheduled window arrived". Runs that are not dispatched to the agent within 24 hours of becoming due (72 hours for a run waiting its turn in a multi-host patch) (for example because the host stayed offline) are marked **Timed out** by the cleanup sweep, so they never block a host indefinitely.

---

### Related Documentation

- [Patching Overview](#patching-overview): the three core concepts, availability, and supported OS coverage.
- [Patch Policies and Scheduling](#patch-policies-and-scheduling): control when approved runs actually fire.
- [Patch History and Live Logs](#patch-history-and-live-logs): the Runs & History table, filtering, and deeper dive into the live log stream.
- Managing the PatchMon Agent: agent CLI, service management, and troubleshooting connection issues.

---

## Chapter 10: Patch Policies and Scheduling {#patch-policies-and-scheduling}

PatchMon has two kinds of policy with similar names:

- **Host Policies** decide when PatchMon patches a host on its own, when a run that you start begins, whether the host reboots afterwards, and which integrations are on. Use these. See [Host Policies](#host-policies).
- **Legacy patch policies** date from before Host Policies. The upgrade copied them into Host Policies, with their delays, and they no longer decide anything. You can still read them, but not create, edit, assign or delete them. A new installation has none.

---

### Legacy patch policies

PatchMon no longer shows them in the web interface; the old address `/patching?tab=policies` opens **Host Policies**. For one release the API still returns them: `GET /api/v1/patching/policies` lists them, and `GET /api/v1/patching/policies/{id}` adds the assignments and exclusions of one. Reading them needs `can_view_hosts`. Every write to `/api/v1/patching/policies` answers 410 with the code `legacy_patch_policies_read_only`.

They have no effect on runs. Their copies in Host Policies do, so to change when a run starts, change the host policy.

### When a run you start begins {#manual-run-timing}

A run that a person, an AI assistant or a script with an API credential starts, one host or many, follows the host policy that applies to the host. Set it in the **Schedule** section of the policy, or of a host's override, under **Manual patch runs start**:

| Choice | In the API (`patch_delay_type`) | When the run starts |
|---|---|---|
| **Immediately** | `immediate`, or not set | At once |
| **After a delay** | `delayed` | `delay_minutes` after it is started, or after it is approved if it waits for approval |
| **At a fixed time** | `fixed_time` | At the next `fixed_time_utc` (`HH:MM` or `HH:MM:SS`). Despite its name it is not UTC: it is the time in the policy's `timezone`, or in the organisation time zone if the policy sets none |

Dry runs are never delayed. A host whose policy sets no timing takes it from the Default policy, which starts runs at once unless you change it.

**One delay for both kinds of run.** A policy has one number of minutes. If its trigger is **After a delay** and manual runs also start after a delay, both use it, and the editor shows one field, **Delay, automatic and manual runs**. A fixed time uses the same time zone as the recurring window.

**A delay without a number starts nothing.** A policy or override that sets a delay needs its own number of minutes, and one that sets a fixed time needs its own time: saving without it is refused. The number or time always comes from the place that makes the choice: an override that says **After a delay** does not take the number of its policy, and a number that an override sets only for its own trigger does not change manual runs. If the number is still missing, for example after an upgrade, starting, approving or retrying a run is refused with 409 and the code `manual_start_unset`. Set the number, or choose **Run immediately**.

**Starting sooner.** Choose **Override: Run immediately** in the wizard's **Timing** step, or **Now** in the single-host review. In the API, send `"schedule_override": "immediate"` to `POST /patching/trigger`, `POST /patching/runs/{id}/approve` or `POST /patching/runs/{id}/retry`. Anyone with `can_manage_patching` can do this. It does not skip four-eyes approval or a coordination rule.

**The automatic schedule does not hold runs you start.** A host policy's trigger and maintenance window apply only to runs PatchMon starts itself. The one exception is an AI assistant, which can patch a host with a recurring schedule only while its window is open.

#### Effective Policy Resolution

Each setting comes from the first of these that sets it: the host's own override, the policy assigned to the host, the policy with the lowest priority number among its groups (the oldest wins a tie), then the Default policy. A host that the upgrade would have given another start time than before keeps its old timing in its own override.

#### Organisation time zone

The time zone comes from the first of these that is set:

1. The `TZ` environment variable on the server.
2. The `TIMEZONE` environment variable on the server.
3. The **TIMEZONE** row on **Settings > Environment**.
4. `UTC`.

A fixed time for runs people start that falls in a clock change can start an hour early or late on that day. Automatic schedules handle clock changes (see **Schedules** below).

#### The policy snapshot

Each run records the name and timing of the policy it was created under (`policy_snapshot`), shown on the Run Detail page. Later policy changes do not alter it. A run that waits for approval uses the host policy that applies when it is approved.

#### Deleting a run that has not started

You can delete a run in `queued`, `pending_validation`, `pending_approval`, `validated`, `approved` or `scheduled` status from **Runs & History**. Use **Stop Run** for a running one. If a host policy started the run, change the policy first (see **Stopping a policy** below).

---

### Related Documentation

- [Patching Overview](#patching-overview): the three core concepts and how patching fits together.
- [Running a Patch](#running-a-patch): the Patch Wizard flow, including the Timing step.
- [Patch History and Live Logs](#patch-history-and-live-logs): reading run history, including the policy snapshot shown on each run.
- [Host Groups](#managing-host-groups): the usual way to assign a policy to many hosts.

---

### Host Policies {#host-policies}

Host Policies are part of every edition, including Community, and are replacing the patch policies above. A host policy holds a patch schedule, reboot behaviour, package manager options, integration settings (Docker, compliance and CVE scanning) and host agent down alerts in one place. You manage them on the **Host Policies** page in the sidebar (`/policies`), which has three tabs: **Policies** (create, edit, order and assign policies, with their rings and Apply), **Coordination** (rules that limit how many hosts patch or reboot at once) and **Host overrides** (per-host settings). The API described below does the same for automation. The patch policies above stay readable for one release but can no longer be edited. When you upgrade, every patch policy is copied into a host policy with the same name, timing and assignments, and the **Manual** trigger, so it starts nothing by itself until you change it. Host policies have no exclusions. A host that was excluded from the policy its group gives it gets the **Manual** trigger in its own override, so that it stays unpatched when you change the policy's trigger, and an upgrade note names it. To let such a host follow its policy, set the trigger in its override to **Inherit**; to give it another policy, assign that policy to the host itself first. The upgrade changes nothing on a host that a rollout ring of the policy names, on a host whose override already has a schedule of its own, or on a host to which the policy does not apply at that moment, because another policy comes first or the host is not in its group; the note names these hosts too and says why. The last kind follows the policy as soon as it does apply. An exclusion of a host that was assigned to the policy itself never had an effect and is not carried over. The upgrade also gives every existing host an override that keeps its Docker, compliance mode, OpenSCAP and Docker Bench settings exactly as they were, so nothing changes on a host until someone changes it. Because an override comes first, a policy's integration settings do not reach those hosts while the override sets them: to let a host follow its policy, remove those settings from its override, or remove the override, in **Host Policies > Host overrides** (the host's **Policy** tab shows them with the **Host override** badge). Upgrade notes are listed in a banner on the **Policies** tab until someone with `can_manage_policies` acknowledges them: one note per host that was in several groups with different patch policies (kind `multi_group`), naming the policy it now follows, one per host that was excluded from a patch policy (kind `patch_exclusion`, with `outcome` `set_to_manual`, `ring`, `own_schedule` or `not_applied`), one per host whose upgrade copy still sets integration settings (kind `legacy_integrations`, for hosts whose override is still the unedited upgrade copy), one per host whose manual runs start at another time than before the upgrade (kind `start_changed`), and one per host whose manual runs are refused because its override or policy sets a delay without a number (kind `delay_missing`). The last two carry the old and the new start (`old_start`, `new_start`). See *Upgrading to 2.2.0: when manual patch runs start* in the operator guide. A `legacy_integrations` note is acknowledged automatically when the host's override is removed or saved without integration settings, so it does not come back if integration settings are added to the override later.

**The policy editor.** Opening a policy shows all of it on one page, with a section list on the left (a strip along the top on small screens): **Schedule**, **Snapshot** (see [Snapshot before Patching](#snapshot-before-patching)), **Reboots**, **Run options**, **Integrations**, **Approval**, **Reporting**, **Coordination**, **Assignments**, **Rollout rings** and **Rollouts**. A policy you have just created opens at the top, with its name and **Schedule**; assign it to groups or hosts in **Assignments** once its settings are right. Each choice is a row of buttons showing every option; **Inherit** takes the value from the Default policy (on the Default policy the button is **Not set**, which uses the built-in value), and the line under the buttons says what that value is. Change the name or description with the pencil next to them, then **Save** the policy. **Assignments** are not part of **Save**: adding or removing a group or host applies at once. Removing one asks first. Adding one to a policy that patches on its own (any trigger but **Manual**, including one inherited from the Default policy) also asks first, naming the policy, its schedule (with the time zone its window opens in: the policy's own, or "organisation time zone" and its name when the policy does not set one), what it installs and how many hosts the group holds; a policy with the **Manual** trigger is assigned straight away. The Default policy's name and description cannot be changed. A host override in **Host Policies > Host overrides** uses the same layout, where **Inherit** takes the value from the host's policy.

**Priority.** A policy's priority is set by its place in the **Policies** list: drag a row, or use its up and down arrows, and the list is renumbered 10, 20, 30 and so on. The editor has no priority field; its header shows the current number. The Default policy always comes last.

**How a host's policy is worked out.** Each setting comes from the first of these that sets it: the host's own override, a policy assigned directly to the host, the policy with the lowest priority number among the host's groups (the oldest wins a tie), then the **Default** policy. Settings are never mixed between two group policies. Whatever a policy says, a setting the host's `policy.yaml` forbids stays off.

**Permissions.** Reading needs `can_view_hosts`; every change needs `can_manage_policies`. These settings also need the permission that guards them elsewhere: setting a policy's or override's **reboot after patching** to anything but `never` (or changing it to another such value) needs `can_reboot_hosts`, and any change to the `integrations` or `reporting` section needs `can_manage_hosts`. Per-host Docker and compliance settings are set here, in the host's override, so changing them in the UI needs both `can_manage_policies` and `can_manage_hosts`; before Host Policies they needed only `can_manage_hosts`. The per-host integration API endpoints (`POST /hosts/{id}/integrations/...`) still accept `can_manage_hosts` alone. Setting an automatic trigger (anything but `manual`) in a policy or override needs `can_manage_patching`. Without them the change is refused with status 403 and a `code` of `reboot_permission_required`, `patching_permission_required`, `integrations_permission_required` or `reporting_permission_required`.

Every change that can alter what applies to a host is also checked against the hosts it affects, as they would be after the change: editing, deleting or reordering policies, adding or removing assignments, setting or clearing an override, creating a host with groups, changing a host's groups and deleting a group. The change is refused, and nothing is saved, when it would:

- leave a host with automatic runs in a form it did not have before, and you do not have `can_manage_patching` (`patching_permission_required`). That covers a move from manual to automatic runs, and a move between two groups, or a change of policy, that alters the schedule, the approval or the reboot setting of runs that start on their own. A change that ends in manual runs, or leaves these settings as they were, is allowed;
- leave a host with automatic runs that reboot it, with a schedule or reboot setting it did not have before, and you do not have `can_reboot_hosts` (`reboot_permission_required`). Renaming such a policy, or a change that stops the reboots, is allowed;
- change whether a host raises host agent down alerts, or after how long, and you do not have `can_manage_hosts` (`reporting_permission_required`). These rules, for patching, reboots, four-eyes, integrations and alerts alike, also cover assigning, unassigning, editing, reordering or deleting policies and changing their rings when the group has no hosts yet, and the Default policy when it covers no host yet, because hosts that join later would be affected. The refusal then names the group (`group_name`, and `group_deleted` when the group itself would go). Someone without `can_manage_approval_rules` can therefore put a four-eyes policy on a group, but not take it off again.

The same check applies when you create an auto-enrolment token, or change its default group: if that group's policy starts runs on its own you need `can_manage_patching`, and if those runs also reboot you need `can_reboot_hosts` as well. If the policy gives the group's hosts other integration or host agent down alert settings than the Default policy, you need `can_manage_hosts`. Moving a token from one group to another, or to none (new hosts then follow the Default policy), is checked against what new hosts got before: you need `can_manage_hosts` when they would get other integration or alert settings, `can_manage_patching` when their runs would start on their own in a way they did not before, `can_reboot_hosts` when such runs would reboot them in a way they did not before, and `can_manage_approval_rules` when they would lose four-eyes approval. This holds also while the token is switched off. Deleting a group is checked in the same way when an enrolment token points at it, because the token then has no group. Switching a token on, or giving an expired one more time, is checked like creating it. A host that later enrols with the token joins the group without a further check, since no user is involved at that point.

**Integrations come from policies.** A host's effective Docker, compliance mode, OpenSCAP and Docker Bench settings are what the host should have. Whenever a change alters them for a host (a policy created, edited, deleted or reordered, an assignment added or removed, an override set or cleared, rings changed, a host created, a host's groups changed, a group deleted, or the host's `policy.yaml` changing), PatchMon queues the new values as the host's pending configuration, only for hosts whose effective values changed and only for values the host does not already have. Any of those changes that alters a host's integrations needs `can_manage_hosts`, whichever route makes it; without it the change is refused with 403 and `integrations_permission_required`. A setting left unset by every policy leaves the host as it is. A value the host's `policy.yaml` forbids is always queued as off, never on, and is never sent on, whatever is pending.

You then push the changes with **Apply**, which needs `can_manage_hosts`: on the host (the header **Apply** button, which works while the agent is offline and then reads **Apply queued** until it checks in); for the hosts you select on **Hosts** (**Apply pending changes**, labelled **Apply changes** in the selection bar between 640 and 1536 pixels wide and shown as an icon on a phone, which shows how many were sent, queued, had nothing pending, are applying in the background or failed); for a list of up to 1000 hosts (`POST /hosts/apply-pending` with `{"host_ids": [...]}`), which answers with the number of hosts `sent`, `queued_for_next_check_in`, `nothing_pending`, `failed` and `deferred` and the first 50 host IDs of each (it works on 8 hosts at a time and stops starting new ones after about 15 seconds; the rest are `deferred`, applied in the background straight after, and recorded in the audit log under a `job_id`. A host already waiting to be applied in the background is not queued a second time: its changes are recorded for the agent's next check-in instead, and it is counted as `queued_for_next_check_in`. If only part of the background work can be queued, only the hosts that could not be queued count as `failed`); or for a policy (`POST /policies/{id}/apply-pending`), which covers the hosts whose winning policy it is (for the Default policy, the hosts with pending changes that no other policy covers), answers 202 with a `job_id` and applies them in the background, recording the same counts in the audit log under that job ID (207, with `tasks_enqueued` and `hosts_enqueued`, when only part of the work could be queued). Hosts already waiting to be applied in the background are not queued again: they are counted in `hosts_already_queued`, and their changes are also recorded for the agent's next check-in. PatchMon applies changes to at most 8 hosts at a time per PatchMon instance, across every Apply running at once, and fewer when its database connection pool is small, so that two connections are always left free for other work. At most two pieces of background work run at a time per PatchMon instance; the rest wait their turn for up to about 10 minutes, then leave their hosts for each agent's next check-in. Background work stops starting new sends after about a minute, or as soon as it has to wait more than a second for a free slot, and leaves the rest for each agent's next check-in. An agent that stays connected gets those changes at its next regular check-in (the report it sends every update interval, hourly by default), or straight away if it reconnects first; when PatchMon is busy applying to other hosts at that moment, they wait for the check-in after. If sending to a connected agent timed out in the last 10 minutes, bulk and background Applies do not send to it again; its changes wait for its next check-in (`queued_for_next_check_in`). Connected agents get the changes at once. The agent restarts to apply them, so on a host that is being patched they wait until the agent has reported the end of the run, and are sent straight after it. They also wait while a reboot is under way, and are sent when the host is back. A run whose end the agent has not reported counts as active, as it does for a reboot (see [Rebooting hosts](#rebooting-hosts)). For an agent that is offline or being patched, Apply records what the host should have at that moment and sends exactly that when the agent next connects or the run has ended, once. A change made after the Apply waits for a new Apply; what you applied is still delivered. If a send fails, the change is kept and sent on the agent's next connect; if even that cannot be recorded, the host is marked as needing a re-apply (`needs_reapply` on `GET /hosts/{id}/integrations`) and its settings are sent again when the agent next connects or on the next Apply. Every Apply, each delivery on reconnect and each bulk apply is recorded in the audit log; a policy's Apply is also recorded when it is requested (`pending_config_apply_requested`, with the number of tasks queued and, on a partial failure, which chunks were not). A change that a host's `policy.yaml` forbids, such as turning Docker on where `allow_docker_socket` is false, is dropped when the Apply is delivered rather than left pending. `GET /hosts/{id}/integrations` shows `queued_for_next_check_in` and `apply_requested_at` for a host waiting to get its changes.

The host page no longer has integration switches; its **Policy** tab shows the effective values and links to **Policies**. The per-host integration routes (`POST /hosts/{id}/integrations/{docker|compliance}/toggle`, `/integrations/compliance/mode` and `/integrations/compliance/scanners`) keep working through the API with the same permission (`can_manage_hosts`) and responses, but they write the host's own policy override, so the host page and **Policies** never disagree; clear the override to return the host to its policy. Turning on an integration the host's `policy.yaml` forbids still saves the override, and the response adds `blocked_by_policy: true` and a message naming the `policy.yaml` key. When CVE scanning is turned on for a host whose agent is offline, or whose last inventory was refused, or when the host's `policy.yaml` stops forbidding it, the agent is asked to scan when it next connects or reports, at most once an hour, until it has sent an inventory.

Policy changes in one organisation are applied one at a time, so two changes made together cannot add up to something neither was checked against. Changing the groups of several hosts at once is all or nothing: if the check refuses one host, none of them change.

**API.** All routes are under `/api/v1` and use a signed-in session.

| Route | What it does |
|---|---|
| `GET /policies` | Every policy, the Default last, the rest by priority |
| `POST /policies` | Create a policy: `name` (required), `description`, `priority` and `settings`. Without a priority it goes after all the others (the highest priority so far plus 10) |
| `GET /policies/{id}`, `PUT /policies/{id}`, `DELETE /policies/{id}` | Read, replace or delete one policy. `PUT` replaces the name, description, priority and settings together, so send all of them: `settings` is required, leaving out `description` clears it, and leaving out `priority` keeps the current one |
| `POST /policies/reorder` | Body `{"policy_ids": [...]}`: every policy except the Default, highest precedence first. Priorities become 10, 20, 30 and so on, all at once |
| `GET /policies/{id}/assignments`, `POST /policies/{id}/assignments`, `DELETE /policies/{id}/assignments/{assignmentId}` | List, add (`{"target_type": "group" or "host", "target_id": "..."}`) or remove an assignment |
| `GET /hosts/{id}/policy-override`, `PUT /hosts/{id}/policy-override`, `DELETE /hosts/{id}/policy-override` | Read, replace (`{"settings": {...}}`) or remove a host's override |
| `GET /hosts/{id}/effective-policy` | The host's resolved policy, with where each value came from, the policy that applies (`winning_policy`: its `id`, `name` and `via`, which is `host`, `group` or `default`, even when it sets nothing), and what its `policy.yaml` allows |
| `GET /policies/{id}/hosts?limit=50&offset=0` | The hosts the policy actually governs after priorities and host assignments are resolved (for the Default policy, every host no other policy wins), each with its `reason` (`host assignment`, `group <name>` or `default policy`), plus `total`, `pending_hosts` and `pending_requested`. `GET /policies/{id}` carries the same counts as `host_count`, `pending_hosts` (hosts with unapplied changes) and `pending_requested` (of those, the ones an Apply already covers) |
| `GET /policy-overrides?limit=50&offset=0` | The hosts that have an override, with when it changed and which sections it sets, plus `total` |
| `GET /policies/upgrade-notes`, `POST /policies/upgrade-notes/acknowledge` | Upgrade notes (`kind` `multi_group`, `patch_exclusion`, `legacy_integrations`, `delay_missing` or `start_changed`): at most the first 50 of each kind in `notes`, with the number open per kind in `counts`; and marking them as seen (`{"ids": [...]}`, up to 10 000, or every open note of one kind with `{"kind": "legacy_integrations"}`) |
| `GET /policies/upgrade-notes/groups?kind=`, `GET /policies/upgrade-notes/hosts?kind=&group=`, `GET /policies/upgrade-notes.csv?kind=` | All open notes of one kind: one row per change with its number of `hosts` and a `key`; the hosts of one `key`, with `search`; and every host as CSV. The first two take `limit` (at most 100) and `offset` |

`settings` is a JSON object such as `{"version": 1, "schedule": {"trigger": "recurring", "recurrence": "weekly", "weekdays": [0], "window_start": "02:00", "window_minutes": 120}, "integrations": {"docker_enabled": true}}`. The keys `patch_delay_type` and `fixed_time_utc` set [when a run you start begins](#manual-run-timing) and have no effect on automatic runs. A key you leave out is inherited. An unknown key or an invalid value is refused with status 400 and a `fields` list naming each problem. The Default policy cannot be deleted, assigned, reordered or made non-default; trying returns 409. Its name and description are fixed too: a `PUT` that changes either returns 400 with `default_policy_fixed_fields` (sending the stored values is fine), while its settings stay editable. Deleting a host or a host group removes its assignments automatically.

**Schedules.** A policy's `schedule.trigger` decides when PatchMon patches its hosts on its own:

| Trigger | What happens |
|---|---|
| `manual` (the default) | Nothing; you start runs yourself |
| `recurring` | A run for each host when its window opens: `recurrence` is `daily`, `weekly` (with `weekdays`, 0 for Sunday to 6 for Saturday), `monthly` (with `monthday`; a day the month does not have, such as 31 in February, means its last day), `monthly_nth_weekday` (with `nth`, 1 to 5 or `"last"`, and `weekday`, 0 for Sunday to 6 for Saturday: `{"nth": 3, "weekday": 0}` is the third Sunday of each month; a 5th that a month does not have is skipped that month, while `"last"` always fires) or `patch_tuesday` (Microsoft's release day, the second Tuesday of the month, plus `offset_days`, 0 to 27, so `7` is the Tuesday after and `12` the Sunday after; an offset can carry into the next month). `nth` and `weekday` must be set together with `monthly_nth_weekday`, and only with it; `offset_days` only with `patch_tuesday`. A host override is checked together with the policy it inherits, so an override that only sets `recurrence` to `monthly_nth_weekday` is fine when the policy supplies `nth` and `weekday`, and an `offset_days` that would end up without `patch_tuesday` is refused. A `patch_tuesday` schedule has one window per Patch Tuesday, so with a large offset a calendar month can get two windows or none. The window starts at `window_start` (HH:MM) in `timezone` (an IANA name such as `Europe/London`; your organisation's timezone if left out) and lasts `window_minutes` (60 if left out), so a window can run past midnight. Clock changes are handled: a start time that does not exist on the day the clocks go forward moves forward by the change, and a start time that happens twice on the day they go back fires once, at the second occurrence |
| `on_available` | A run as soon as the host reports updates and has no run open. PatchMon remembers which updates were pending when it last started a run for the host. It starts another when that list changes, but never sooner than an hour after the last attempt; if it has not changed (the run failed, or left updates behind), it waits an hour, then two, four and so on up to a day between attempts. When the host moves to a different policy, the waiting starts afresh |
| `on_available_delay` | The same, with the run scheduled `delay_minutes` later |

**A recurring window must be able to open.** A policy whose trigger is `recurring`, worked out together with the Default policy, needs a `recurrence`, a `window_start`, at least one day in `weekdays` for a weekly window and a `monthday` for a monthly one. Without a recurrence or its days the window never opens, so its hosts are never patched on a schedule, and without a start time it would open at midnight, which is rarely what was meant. A create or update that leaves any of them out is refused with status 400, the code `recurring_window_incomplete`, a message saying what is missing, and a `fields` entry for each missing setting. The same applies to a host override that sets the trigger or any part of the window. A change to the Default policy is also refused when another policy takes its window from the Default policy and would be left with one that cannot open; the message names that policy. In the same way, a change to any policy is refused when a host override takes part of its window from that policy and would be left with one that cannot open; the message names the host, or the first three hosts and how many more there are, and gives only the number of hosts to a role without `can_view_hosts`. Finish the window in the host override first, then change the policy. `window_minutes` and `timezone` may be left out (60 minutes and the organisation time zone). A policy saved by an earlier version without these settings still loads, and the **Policies** list marks it **Window incomplete, never runs**, or **No start time, opens at midnight** when only the start time is missing; it can be saved again once its window is finished, or its trigger changed. The editor checks the same before saving and shows what is missing next to each field.

Runs are whole-host patch runs (`patch_all`), or with `scope` set to `security` runs of the host's pending security updates only (see below), with the policy's **reboot after patching** setting (never, if the host's `policy.yaml` forbids reboots or `REBOOTS_ENABLED` is off). With `approval` set to `approve_first` they wait for approval, as a run submitted for approval does; once approved, a run from an `on_available_delay` policy waits its `delay_minutes` from the moment of approval. PatchMon checks every minute, and also right after each report for the on-available triggers. A policy with rings patches its hosts ring by ring instead (see **Rollout rings** below).

**Before you give a policy an automatic trigger:**

- **An open window starts at once.** If the window is already open when you save the policy or assign a host, patching starts within about a minute.
- **A reboot can fall outside the window.** A run must start inside the window. Its reboot follows when it finishes, even if the window has closed.
- **Always reboots every time.** A recurring policy with all updates also runs on hosts with nothing to install, so with **Reboot after patching** set to **Always** and no rings, every host reboots in every window.
- **Some hosts refuse patching.** A host whose `policy.yaml` sets `mode: report-only` refuses every patch run. With `mode: security-only`, only `dnf` and `yum` hosts accept one. Set the trigger to **Manual** for such hosts, or their runs fail.
- **CVE scanning needs a licence.** That integration needs a PatchMon PRO licence that includes it, and it is off in the Default policy of a new install; the other settings work in every edition.

**Stopping a policy.** Set the policy's trigger to **Manual**. This ends its rollout if it has one, and a run it queued that nobody approved is cancelled when it is due. If the policy has no rings, a host whose own override sets another trigger keeps being patched by that, so change the override as well. Runs that somebody approved still start: delete them in **Runs & History** if you don't want them. A run keeps the reboot setting it was created with. To stop only the reboots, set `REBOOTS_ENABLED` to `false` in **Settings > Environment**. A halted rollout also holds its policy: until you resume, override or cancel it, the policy patches none of its hosts.

**Security updates only.** With `scope` set to `security`, a run installs just the updates the host reports as security updates, as if you had selected them with **Patch selected**, and a host with none is left alone. On-available policies with this scope only react to changes in the host's security updates, so a new ordinary update never starts a run. A run takes at most 100 updates, the first 100 by package name; the run records that it was capped and how many are left, and the rest go in the next window, or, for on-available, in the next run, at least an hour later. Per platform:

| Platform | Security-only runs |
|---|---|
| Debian, Ubuntu (apt), RHEL and derivatives (dnf, yum), Alpine (apk), openSUSE Leap and SLES (zypper), FreeBSD, Windows | Supported |
| macOS | Supported for updates macOS flags as security updates; a host with updates but none flagged is refused |
| Arch Linux (pacman) | Refused: Arch does not support partial upgrades |
| openSUSE Tumbleweed and Slowroll | Refused: rolling releases are only updated with a full `zypper dist-upgrade` |
| openSUSE MicroOS, Leap Micro, SUSE Linux Micro | Refused for every policy run, not only security ones: these hosts are updated with `transactional-update`, which PatchMon does not run yet |

On Windows, updates PatchMon cannot install individually (for example pinned or Store apps) are left out of the run. As with **Patch selected**, the package manager may also update other packages a security update depends on, so a security run on Debian or Ubuntu can include non-security dependencies. On FreeBSD, base system updates always count as security updates. A refused host is not tried again in the same window, and an on-available host backs off as described above.

**When a run must start.** A run from a recurring window must start before the window closes; one that is still waiting (offline host, full batch, waiting for approval) is then marked **timed out** with "The maintenance window closed before the run could start", which sends the usual patch run failed notification, and the host is free for the next window. Approving such a run after the window closed is refused; the message says whether the policy starts a new run in its next window (runs the policy started) or the run is not retried (runs a person or an AI assistant started). Approving a run whose patch delay would start it after its window ends is also refused (`window_ends_first`); approve it from the Patching page with **Override: Run immediately** to start it at once. The deadline is checked again at the moment the run is handed to the agent, so a run is never sent after its window has ended. PatchMon does not queue a run whose staggered start would fall at or after the end of the window; those hosts wait for the next window. A run from an on-available policy must start within the policy's reboot `wait_minutes` of becoming due (at least 30 minutes, so a briefly offline host still gets its run), or within 2 hours when that is not set; one waiting for approval gets this deadline when it is approved. Runs you start yourself in the web UI have no deadline; runs an AI assistant starts on a host with a recurring schedule must start before the window they were submitted in ends (see [AI Assistant Access (MCP)](#ai-assistant-access-mcp)). A run that has started is never stopped by its deadline.

Each host gets at most one run per window. If you delete that run before it starts, the host is left alone for the rest of the window and gets a run in the next one. On an on-available policy, a deleted run is followed by another after the wait described above, so change the policy or the host's trigger if you do not want it patched.

**Setting a host to Manual.** From then on no policy starts a run on the host. A run that its policy queued earlier and nobody approved is cancelled when it is due, with the reason "this host's trigger is now Manual". The same happens when the trigger becomes Manual through the policy or through another assignment. A run that a person started or approved goes on, and so does one that has already started.

PatchMon only queues as many runs as the policy can use soon (see below), adding more on each check as runs finish. A host still waiting when the window closes gets its run in the next window. A host that is busy when the window opens (a run open or a reboot pending), or whose run could not be created, is picked up by a later check while the window is still open. A host whose run is refused, for example because of the licence or an agent too old for the run, is not tried again in that window; an on-available host in that state waits as above. Hosts that have never reported (status **pending**) are skipped. Hosts that are offline still get their run; it waits for the agent to connect, as any queued run does, until its deadline (see **When a run must start** above).

**How many at once.** `schedule.max_concurrent` (1 to 50, default 5) limits how many of a policy's hosts are patching or rebooting at the same time, and `schedule.stagger_seconds` (0 to 3600, default 0) spaces out their start times. All runs a window starts share one patch batch; on-available runs share one batch per policy. PatchMon keeps at most twice `max_concurrent` runs of a batch open at a time, counting runs waiting for approval, so an `approve_first` policy adds runs for approval as earlier ones are approved and finish. A queued run waiting for a free slot in a policy's batch checks again after 30 seconds, then less often, up to every five minutes. Every `policy_fired` audit entry for a window also records how many of its hosts are still waiting (`left_for_next_window`). Both settings belong to the policy: a host override cannot set them.

**Rollout rings.** A policy can patch its hosts in order: first a few test hosts, then the rest. Each ring lists groups or hosts, a `soak_minutes` to wait after the ring passes (0 to 43200), and a `wait_minutes` for how long the ring may take (1 to 10080; 2 hours if left out). The wait covers the whole ring, including runs queued behind the policy's `max_concurrent` limit, so raise it for a ring with many hosts. When the policy's schedule fires (its recurring window opens, or a host has new updates for an on-available policy), PatchMon starts a **rollout** instead of patching every host at once. Only one rollout of a policy runs at a time; a schedule that fires during one is recorded on it and starts nothing. If a rollout cannot be started, nothing of it is kept and the next check tries again while the window is open. Each ring's soak and wait are fixed when the rollout starts, so editing the rings changes the next rollout, not the one running.

- A host goes into the first ring that includes it, directly or through a group. A host of the policy that is in no ring is not patched by this policy at all.
- A rollout starts when the policy's own schedule fires, and a host's override never moves it. A policy whose own trigger is **Manual** starts no rollout, so none of its hosts is patched by it, not even one whose override has a schedule of its own.
- A host's override still counts inside its ring: its approval, scope, reboot and run option settings apply to its run. A host whose trigger is **Manual** is left out: the rollout shows it as **Skipped** with the reason, and the ring does not wait for it. This also holds for a host you set to **Manual** before its ring starts; a run that is already queued is cancelled as well (see **Setting a host to Manual** above). A host with a recurring window of its own is patched in that window once its ring has started, and the ring waits for it; the ring's `wait_minutes` counts from that window for it, while the ring's other hosts keep the normal limit. If every ring 1 host of a platform is left out, later rings have no verified versions for that platform and skip its hosts.
- Ring 1 patches exactly as the policy says (scope, reboots, run options, batch limits). Once it passes, PatchMon records the versions every ring 1 host has installed, including hosts that had nothing to update, grouped by platform: package manager, operating system and major release (for example Rocky Linux 9, Ubuntu 24.04, Debian 12, Alpine 3.20, SLES 15 SP5, FreeBSD 14). A point release that patching brings in, such as Rocky 9.3 to 9.8, keeps the host on the same platform; the platform is recorded before the host's run. If two ring 1 hosts of one platform have different versions of a package, that package is left out. A winget app is recorded by its winget ID, so it is matched in later rings even when its display name carries its version and so changes when it is upgraded. Windows Updates are recorded from what the run reported (see below), never from the inventory, so an update still waiting to install on a ring 1 host is not taken as verified.
- A ring passes once every host in it has finished its run successfully, is online, has sent an inventory report newer than the run, and has no reboot pending, and its soak has passed. Only reboots since the run started count, and the latest one decides, so a successful reboot after a failed one clears it. A host whose patch run said a reboot is needed to finish installing its updates holds the ring until it has rebooted, whatever the policy's `reboot_policy`, because its updates are not finished until then. With `reboot_policy` set to `never` nothing reboots it for you: reboot it with the host's reboot control, or use the rollout's skip or override. If the ring halts at the end of its wait for this reason, the halt reason says how many hosts are waiting for a reboot. Apart from that, a host reporting that it needs a reboot holds the ring only when `reboot_policy` is not `never`. While the rollout is running, each host of the current ring that is holding it shows why under its name in the rollout, for example offline, no inventory report since its patch run, a reboot is pending, waiting for a slot in the ring's batch, or waiting for the policy's next window. It is updated on each check, about once a minute.
- Later rings install only recorded versions, and only where the host is offered exactly that version. A policy with `scope` set to `security` installs only security updates in every ring. A package offered in a newer version than ring 1 has is held back (`versions_held`), and one ring 1 does not have at all is not installed (`not_verified`); each is recorded once per host per ring. A host left with nothing to install for that reason counts as passed with "nothing verified" and the number of updates it did not get. On apt, dnf and yum the agent installs the exact version (on dnf and yum always with the epoch, `0:` when the package has none, so the version cannot match a different package); an agent or privileged helper too old to do that refuses the run rather than install unpinned. A version that cannot be pinned, such as an RPM snapshot version containing `^`, is left out and recorded as `not_verified`. After the run, the host's reported versions are compared with the ones it was to install, and a host with any other version fails. zypper, apk, FreeBSD and Windows hosts in later rings install without a pinned version: they rely on the offered version matching, and if the repository has moved on between the check and the install, the comparison fails the host and the rollout halts. FreeBSD base system updates are always held in later rings. Windows Update and macOS system updates disappear from the inventory once installed, so rings verify them from what the run reported. A Windows Update counts as verified when a ring 1 host's run reported it installed (or installed and waiting for a reboot), identified by its UpdateID and revision, not its KB number. A later ring installs that UpdateID only where the host is offered the same revision; another revision is held, and a newer update that replaces it (a new cumulative update has a new UpdateID) is `not_verified`, never installed in its place. A macOS system update counts as verified when the agent found it in `/Library/Receipts/InstallHistory.plist` after installing it and reported it as a confirmed item of the run, by its `softwareupdate` label and version, and only when the run set out to install that label in that version; lines in the run output never count. A later ring installs that label only, and holds it when Apple offers another version. An agent older than this release does not report confirmations: in ring 1 its system updates stay unverified, and in a later ring they are recorded as `not_verified` ("the agent did not report it can confirm system updates (older agent)") rather than installed, so this alone does not halt a rollout. On apt, dnf and yum it is different: an agent too old to pin versions fails its run in a later ring, which halts the rollout. Update the agents before you use rings. A Mac in a later ring that is offline (asleep, for example) waits for its agent to reconnect instead, within the ring's wait. OS releases are matched by their install history name (`macOS <version>`), but the agent does not install updates that need a reboot, so in practice these are items such as Command Line Tools and Safari. After a later ring's run, the same results must show each update installed, or the host fails. Updates with no update identity, and browse-only Windows Updates, are recorded as `unverifiable`; a host whose only pending updates are of that kind is skipped. winget, Homebrew and App Store apps keep their installed versions and are verified normally. macOS major upgrades (to a new major macOS version) stay out of every ring, including ring 1, unless the policy, or a host's own override, sets `schedule.allow_major_os_upgrade` to `true`; they are recorded as `major_upgrade_excluded`. The agent does not install macOS updates that need a reboot in any case, so today this mainly matters for what ring 1 is allowed to try. At most 100 packages go into one run; the rest wait for the next rollout and the run records how many were left. A host on a platform that no ring 1 host covers is skipped, because nothing was verified for it: put at least one host of each platform in ring 1. A Proxmox host counts as the Debian release it is built on. A host that can never take a run of selected packages (Arch Linux and other pacman hosts, openSUSE Tumbleweed and Slowroll, and transactional-update systems) is skipped in later rings, with the reason recorded.
- With a recurring schedule, every ring runs inside the policy's windows (or a host's own window, see above) and its runs must start before the window closes. Ring 1 runs in the window that started the rollout. A later ring waits for a window that opens after the ring before has passed and soaked, so even with no soak it starts in the next window, not the same one. A ring's `wait_minutes` counts from the window it runs in. A ring run that times out because the window closed before it started sends its host back to wait for the next window, as for a policy without rings, and does not halt the rollout. With an on-available schedule, the next ring starts as soon as the ring before has passed and soaked; `delay_minutes` of an `on_available_delay` policy applies to every ring's runs, and each run must start within the same time as any on-available run (see **When a run must start**).
- With `approval` set to `approve_first`, each ring's runs wait for approval; once a run is approved, the ring follows the run the approval created.
- At least one host of ring 1 must succeed (having nothing to install counts), because the later rings install only the versions ring 1 verified. If ring 1 has no hosts, or every host in it was left out, skipped or never reported, the rollout **halts**, and the notification and the rollout's page name the hosts and say what to do. The policy patches nothing until you act. Take a host off **Manual**, or add a host to ring 1, then **resume**: it looks at the left out hosts again and takes in the hosts ring 1 has now. Or **cancel** the rollout, and the policy's next one starts afresh. **Override** does not help here: the later rings would have no verified versions, so their hosts are skipped. A later ring in which no host succeeds is passed, and the rollout shows why each of its hosts was left out.
- A host has to pass only once. If it goes offline after that, it no longer holds its ring.
- A rollout ends, in any ring and also when it is halted, once its policy is deleted, its trigger is set to **Manual**, or it has no rings or no hosts any more. It shows as **Cancelled**, hosts not yet started are skipped with the reason, and no halt notification is sent. When the policy patches again, it starts a new rollout.
- Deleting a ring host's run before it starts takes the host out of that rollout: it shows as **Skipped** with the reason, the ring does not wait for it, and it gets no new run until the policy's next rollout.
- A host whose agent disconnected during its run keeps the ring waiting until it is back online and has reported; if its run's result still has not arrived by then, the host counts as failed ("the agent disconnected during the run and its result never arrived"), so check the host, then resume or skip it. A host that never comes back halts the ring at the end of its wait, and if the run's result arrives late, PatchMon clears the failure by itself and, when that was the only reason for the halt, the rollout continues. Resuming retries the host with a new run and marks the lost run failed ("Superseded by a retry after the agent disconnected"), so a result the agent sends for it later is ignored.
- If a host's run fails, or a ring does not pass within its `wait_minutes`, the rollout **halts** and sends the **Policy rollout halted** notification (`rollout_halted`) to the destinations with an event rule for it. The notification is sent again, at most once a day, when the policy would have started its next rollout but the halted one is in the way. A rule sending it to Internal Alerts is set up by default, so a halt shows on the Alerts page; add rules in **Settings → Alert Channels** to send it to email, chat or other destinations. A ring whose hosts are only waiting for the policy's next window does not halt for time. You can then **resume** (failed hosts, and hosts whose run timed out or was cancelled while the rollout was halted, get a new run, and the ring's wait starts again; with a recurring schedule they run in the policy's open window, or the next one), **skip** a host (the rollout runs again with no resume needed, unless it was the last host that could succeed in ring 1, and the ring's wait starts afresh, once nothing in the ring blocks it: after a failure, no failed host is left; after a ring did not pass within its wait, no host in the ring is still waiting to pass either, so skipping one of several stuck hosts keeps it halted), **override** to start the next ring now, or **cancel** the rollout: hosts not yet started are skipped, runs already queued are left to finish, and the policy can start a new rollout. All four need `can_manage_policies` and `can_manage_patching`. Resume, skip and override also need `can_reboot_hosts` when a host of the rollout may be rebooted by its policy; cancel does not, since stopping is always safe. Once a rollout is cancelled, no further run is claimed or created for it. Each action names the ring it is for (`from_ring`); if the rollout has moved on to another ring, the action is refused with 409, so two people acting at once cannot both advance it. Every action, refused ones included, is recorded in the audit log, and accepted ones in the rollout's events; ring changes by PatchMon itself are audited as `rollout_advanced`.

**Don't remove the rings to stop a rollout.** A policy without rings patches all its hosts directly. If you remove every ring while its window is open, or from a policy that patches when updates appear, PatchMon starts patching them at its next check, about a minute later, including hosts that were in no ring. To stop a rollout, cancel it, or set the policy's trigger to **Manual** to stop the policy as well.

Changing a policy's rings is checked like any other policy change: putting a host into a ring of a policy that patches and reboots on its own needs `can_manage_patching` and `can_reboot_hosts`.

API: `GET` and `PUT /policies/{id}/rings` (the body `{"rings": [{"targets": [{"type": "group" or "host", "id": "..."}], "soak_minutes": 60, "wait_minutes": 120}]}` replaces every ring, first ring first), `GET /policies/{id}/rollouts`, `GET /rollouts/{id}?limit=100&offset=0` (status, rings as fixed at the start, hosts with their platform and planned versions (a list over 8 KB is left out, with `planned_left_out` on that host, unless you ask with `include=package_set`) and, while the rollout is running, `waiting_reason` on each host of the current ring that is holding it, the number of verified packages per platform in `package_set_counts`, the versions themselves only with `include=package_set`, and a page of events, oldest first: `limit` 1 to 500, default 100, with `events_total`; the rollout list never carries package sets), and `POST /rollouts/{id}/resume`, `/skip-host`, `/override` and `/cancel`, each with the body `{"from_ring": 1}` (`/skip-host` also takes `"host_id"`).

**Coordination rules.** A coordination rule limits how many of a set of hosts are disrupted at once, whichever policy, ring or person started the work. A rule lists groups or hosts as `member`s and has a `kind`:

- `max_concurrent`: at most `limit_count` members disrupted at once.
- `mutually_exclusive`: one member at a time.
- `after`: a member waits for its `predecessor` hosts. A member is held while any predecessor is disrupted, or has a patch run or reboot that became due at or before the member's own run or reboot (its scheduled time, else when it was created) and has not finished. A predecessor with nothing due is not waited for. A run waiting for approval is waited for only until its dispatch deadline; one with no deadline is not waited for, so an unapproved run never holds a member indefinitely. A host that is both a member and a predecessor of the same rule (for example through two overlapping groups) is treated as a member only, so it never waits on itself. A group or host cannot be listed as both a member and a predecessor of one rule.

PatchMon refuses an enabled `after` rule that would make hosts wait on each other in a loop, such as "A after B" alongside "B after A", or a longer chain through several rules, with a 400 that names the rules and hosts in the loop. It checks group memberships as they are when the rule is saved. Changing group memberships later is never refused, but adding a host to a group or taking one out can close a loop. PatchMon checks again in the background within about a minute of a rule change, of a membership change in a group an `after` rule uses, or of deleting a group or host an `after` rule uses: `GET /coordination-rules` then shows `cycle_warning: true` on each rule in the loop (`false` when it is in none, `null` before the first check, for other kinds of rule, and when the rules are too large to check), and a new loop is recorded in the audit log as `coordination_loop_detected` with the rules and hosts. When two hosts' rules name each other, the earlier job goes first, and for jobs due at the same moment the host with the lower ID goes first. In a longer loop the held jobs end when their wait runs out and fail with a reason naming the rule.

Limits: an organisation can have at most 500 coordination rules (`coordination_rule_limit`). The loop check expands groups to hosts and handles up to 200,000 member and predecessor links across all enabled `after` rules; above that, saving an enabled `after` rule is refused with `coordination_graph_too_large` (narrow the groups it uses), and `cycle_warning` is `null` because the rules cannot be checked. Other kinds of rule are never checked for loops. If several large checks are already running, saving an `after` rule can be refused with 503 `coordination_check_busy`; try again shortly.

A disruption is a patch run being installed, a reboot in progress, or a run that has just finished and is about to reboot. With `reboots_only`, only reboots count and only reboots are held; otherwise a patch run counts and is held too. Validation (dry) runs are never held. Every rule a host is a member of applies, and a job goes ahead only when all of them allow it. A held job is checked again with a growing delay, up to every 5 minutes, and waits up to the rule's `wait_minutes` (1 to 10080). Without it, a policy run waits until its dispatch deadline (the end of its window, or its on-available start deadline) and anything else waits 2 hours. When several rules hold a job, the shortest wait applies. A held reboot always waits the rule's `wait_minutes`, or 2 hours without it, even when it follows a policy run with a window: reboots do not carry a deadline of their own yet. A job held past its wait fails with a reason naming the rule and sends the **Patch run failed** or **Reboot failed** notification; a rollout ring host that fails this way halts its rollout. A held ring run counts against the ring's `wait_minutes`, and so does a Mac in a later ring that is asleep: if either is still waiting when the ring's wait runs out, the rollout halts. A rule follows its groups as they are when a job is checked, so moving a host out of a group in a rule takes it out of that rule at once, including for its jobs already held. A run that has just finished counts as disrupted until its reboot is queued, for up to 10 minutes, and its queued reboot then counts until it ends, even while the host is offline, so it holds the rule's other members until then. That is normally under an hour for an offline host (PatchMon retries the reboot for about an hour, then marks it failed), longer when another rule holds the reboot back, and 24 hours at most, when an undelivered reboot expires. Two such queued reboots do not hold each other: the one due first (the lower host ID on a tie) goes first. Rules can be turned off with `enabled: false`. Rule names may not contain control characters.

Reading rules needs `can_view_hosts`; creating, changing or deleting one needs `can_manage_policies` and `can_manage_patching`, and every change is recorded in the audit log. API: `GET` and `POST /coordination-rules`, and `GET`, `PUT` and `DELETE /coordination-rules/{id}`, with the body `{"name": "...", "kind": "max_concurrent", "limit_count": 2, "reboots_only": false, "wait_minutes": 60, "enabled": true, "targets": [{"type": "group" or "host", "id": "...", "role": "member" or "predecessor"}]}`.

**Four-eyes approval.** Set `approval.approver_must_differ` to `true` (it is inherited like any other setting, and off by default) and a run that someone requested can only be approved by a different user: the requester gets 403 `approver_is_requester`. A run started with an API credential is a request of the credential's owner, so the owner cannot approve it. Do not give the secret of such a credential to people who approve runs. A patch you start on such a host, alone or in bulk and with or without **Override: Run immediately**, waits for approval instead of running; the response says `"four_eyes": "approval_required"`, and the patch wizard and its message say **Waiting for approval by another user** instead of queued. Dry runs still run, and approving one is checked the same way. Runs PatchMon starts itself (a recurring window, an on-available trigger, a rollout ring) have no requester, so anyone allowed to approve can approve them; that includes whoever set up the on-available or recurring policy with `approve_first`. Runs that a rollout **resume** or **override** leads to name the person who resumed or overrode it as their requester: on a four-eyes host they wait for approval like a run you start, and that person cannot approve them. Four-eyes separates requesters from approvers for runs a person asked for: someone who can change policies can still set up a schedule whose runs have no requester, and turning four-eyes off is audited.

The requirement and the requester are recorded on the run when it is created, so turning four-eyes off later, on the policy, through a host override or by moving the host to another group, does not affect runs already waiting; deleting the requester's account does not either. A host override can turn four-eyes on but not off where its policy requires it (400 `override_cannot_loosen_approval`). Only holders of `can_manage_approval_rules` (by default `superadmin` and `admin`) can remove four-eyes from a host: any write that would turn it off for a host is refused with 403 `approval_rules_permission_required`, listing the hosts when you have `can_view_hosts`, and the refusal is audited with the hosts (`approval_rules_change_refused`). That covers editing, deleting or reordering policies (the Default policy included), adding or removing assignments (also when the group has no hosts yet), deleting a group an enrolment token points at, deleting or editing an override that turned it on, and moving hosts between groups, including creating a host in a group. A host enrolled with a token whose default group would drop four-eyes is refused, checked together with adding it to the group so a policy change in between cannot slip past, and no host is left behind, because enrolment has no user who could hold the permission; ask a holder to change the group's policy or the token. Turning four-eyes on, or any change that leaves it on, needs only the usual permissions. Every policy change is recorded in the audit log. Runs that were already waiting for approval before this release follow the host's current policy. Four-eyes compares user accounts, not people: one person with two accounts can approve their own run. If four-eyes is turned on or off for a host at the moment you start or approve a run there, PatchMon refuses with 409 `approval_rule_changed` and creates nothing; start or approve it again.

Every approval of a run waiting for approval is recorded in the audit log (`patch_run_approved`), with who approved it, the run, the host, the policy and the four-eyes outcome (`four_eyes`: `not_required`, `no_human_requester`, `passed`, or `refused` for a refused approval, recorded with `success: false`). When four-eyes applied, `four_eyes_policy_id` and `four_eyes_policy_name` name the policy that requires it at the time of the approval; `policy_id` stays the policy that started the run, and is empty for a run you started yourself. The approval is recorded together with the run it creates, so one is never saved without the other. The approve response carries the same `four_eyes` value. An approval whose run could not be queued is recorded with `success: false`, and the run it created is cancelled.

**Host agent down alerts.** The **Reporting** section (`reporting` in the API) decides which hosts raise the `host_down` alert:

| Key | What it does |
|---|---|
| `host_down_alerts` | `true` or `false`: raise the alert for these hosts, or do not |
| `host_down_threshold_seconds` | 1 to 86400 (**Regular check: down after** in the editor): how long the agent may be disconnected before the periodic check, and the **WS** pill, count the host as down |

Both are inherited like any other setting. Where no override and no policy sets one, not even the Default policy, the **Host agent down** row in **Reporting > Alert Lifecycle** decides (see [Per-alert-type configuration](#per-alert-type-configuration)). Severity, delay and delivery always come from there. If alerts are turned off for the whole server, or that row is not **Active**, no host raises the alert, whatever a policy says; the policy editor, the host override and the host's **Policy** tab then say so, with a link to the setting.

The threshold is for the periodic check only: a connection that ends raises the alert at once. To ignore short disconnects, set **Alert delay** on the same row.

When you upgrade, each host whose own setting was **Disabled** keeps it in its host override, so the same hosts raise alerts as before. A policy does not change these hosts while their override sets `host_down_alerts`; set it to **Inherit** in **Host Policies > Host overrides** to let the host follow its policy. A host that was set to **Enabled** gets no override, because **Enabled** did the same as the global setting (and was the default for every host in 1.4.x): it follows its policy. If you later give such a host a policy with the alerts off and still want its alerts, turn them on in its override. The API route `PATCH /hosts/{id}/host-down-alerts` still works with `can_manage_hosts` alone, writes the override, and is recorded in the audit log like any other override change. When a change of a host's groups changes its integrations or its host agent down alerts, that is recorded too (`host_settings_changed_by_groups`), with the values before and after for the first 50 hosts.

**Run options.** A policy's `run_options` tidy up after its runs. All of them are off unless the policy turns them on. `autoremove` removes packages that were installed only as dependencies and that nothing needs any more, `purge` also deletes those packages' configuration files, `clean_cache` empties the downloaded package cache, and `apt_lock_wait_seconds` (0 to 3600) makes apt wait that long for another package tool to finish instead of failing at once. They apply only to runs a policy starts, not to runs you start yourself. Cleanup runs only after a successful patch run, never after a failed one; if a cleanup step fails, the run output says so and the run still counts as successful.

`autoremove` removes anything the package manager has marked as automatically installed and no longer needed, which can include a package someone installed by hand as a dependency and then came to rely on. Try it first with a policy assigned to one test host, read the cleanup lines in that run's output, and only then turn it on for a fleet.

Per package manager:

| Package manager | `autoremove` | `purge` | `clean_cache` | `apt_lock_wait_seconds` |
|---|---|---|---|---|
| apt (Debian, Ubuntu) | `apt-get autoremove` | adds `--purge` to autoremove; does nothing without it | `apt-get clean` | waits for the lock (apt 1.9.11 or later; older apt notes it in the run output) |
| dnf, yum | `autoremove` | does nothing | `clean all` | does nothing |
| zypper | removes exactly the package versions `zypper packages --unneeded` lists | does nothing | `zypper clean` | does nothing |
| apk | does nothing | does nothing | `apk cache clean`, skipped when no package cache is configured | does nothing |
| pacman | removes orphans (`pacman -Qdtq`) with `pacman -Rs` | uses `pacman -Rns`, which also deletes configuration files | `pacman -Sc` | does nothing |
| FreeBSD pkg | `pkg autoremove` | does nothing | `pkg clean` | does nothing |
| Windows, macOS | not sent | not sent | not sent | not sent |

An option that does nothing on a host is noted in the run output. Windows and macOS runs never take run options, and the run records this as `run_options_ignored: not_supported_on_platform`. An agent too old to apply them gets the run without them, recorded as `run_options_ignored: agent_too_old`.

The host's `policy.yaml` decides whether cleanup may happen. `autoremove` and `clean_cache` need `allow_package_cleanup` (on by default in `full` mode, written explicitly as `allow_package_cleanup: true` in `security-only` mode, and never in `report-only`). `purge` deletes configuration files, so it also needs `allow_package_purge: true` written in the file by hand on each host; it is off by default in every mode. The agent reads the file again just before cleanup starts. On an agent running as root, `allow_package_cleanup` applies when `policy.yaml` exists, and `purge` always needs the key. A refused option is skipped with a line in the run output, and the run itself goes ahead. `apt_lock_wait_seconds` is not cleanup and is always allowed. A host whose `policy.yaml` refuses purge shows it as locked in its effective policy.

Every window that starts runs, and every check that starts on-available runs, is written to the audit log as `policy_fired` with the policy, the number of hosts and the batch.

**Turning reboots off.** `REBOOTS_ENABLED=false`, in the server environment or in **Settings > Environment**, stops PatchMon sending any reboot: manual and bulk reboots are refused (`reboots_disabled`), reboots after a patch run are recorded as refused with the reason, a reboot already queued is failed instead of sent, and scheduled runs are created with reboot after patching set to never. `false`, `0`, `no` and `off` all turn reboots off, and if PatchMon cannot read the setting it treats reboots as off. It can only block: `false` in either place wins over `true` in the other, and **Settings > Environment** shows which side is blocking. Every change made in **Settings > Environment** is written to the audit log as `environment_setting_changed`. On managed installs where **Settings > Environment** shows only a few settings, `REBOOTS_ENABLED` is one of them, so an administrator can still turn reboots off for their own organisation.

When a change turns CVE scanning on for a host, including adding the host to a group, taking it out of one or deleting a group, PatchMon asks that host's agent to scan straight away, so it does not wait for its next scheduled scan. A host that was asked to scan in the last hour, by a change like this or by **Scan now**, is not asked again. Each batch is written to the audit log (`policy_vuln_scans_started`). A newly added host needs nothing extra if its policy has CVE scanning on: its agent runs its first scan 10 to 30 minutes after it starts.

### Snapshot before Patching {#snapshot-before-patching}

A host policy can take a snapshot of a virtual machine or container on its Proxmox VE node just before PatchMon installs updates on it. It applies to every real run on the host: scheduled, in a rollout, started by hand and in bulk. Dry runs never take one.

**Turn it on**

1. As root on each Proxmox VE node, set this line in `/etc/patchmon/policy.yaml`. PatchMon cannot change it from the server.

   ```yaml
   allow_guest_snapshots: true
   ```

2. Verify the link of each host (needs `can_manage_hosts`): click **Runs on** on the host's **Overview** and then **Verify** (see [Linked hypervisor](#linked-hypervisor)), or **Verify all links** on the node's **Guests** tab. PatchMon writes a random value inside the guest and reads it back through the node. For a virtual machine this needs the QEMU guest agent, running in the guest and turned on for it in Proxmox VE; a container does not need it. The agents on the host and on the node must both be connected for that; if one is offline or too old, PatchMon says so at once. If that does not work, **Confirm by hand** lets you type the guest's ID instead. PatchMon accepts that only when the host and the guest share a hardware UUID or MAC address, and no other guest matches the host.
3. In the host policy, open **Snapshot** and turn on **Take a snapshot first**.

A link you confirmed by hand must be confirmed again after the guest moves to another node. For a link PatchMon verified itself, it repeats the check before every snapshot.

**What can be snapshotted**

Snapshots need Proxmox VE 9.1 or newer; Proxmox VE 8 has been [out of support since August 2026](https://pve.proxmox.com/pve-docs/pve-faq-plain.html). On an older node PatchMon takes none, but it still deletes snapshots it took earlier. Linking and verifying a host work on older nodes too.

| Guest | Snapshot |
|---|---|
| All disks on LVM-thin or local ZFS | Yes |
| Any disk on other storage, or passed through from the node | No |
| Container with a bind mount (`mp0: /srv/data,mp=/data`) | No. Proxmox VE refuses it, whatever its disks are on |
| Container with a folder added by a raw `lxc.mount.entry` line | Yes, but the folder is not part of the snapshot. The patch run says how many there are |
| Guest that uses high availability or replication | No |
| Virtual machine without a UUID in its settings (`smbios1`) | No |

**Clusters.** Snapshots work on Proxmox VE clusters. Install the PatchMon agent on every node. We tested this on a cluster of two virtual nodes, also with guests on local ZFS that we switched off and moved to the other node, before a run or together with their snapshot. PatchMon then deleted the snapshot on the new node. We have not tested moving a guest while it runs or while updates are being installed on it, shared storage, larger clusters or physical ones. A guest under high availability or replication gets no snapshot; in our test PatchMon refused both.

After a guest has moved to another node of the cluster, PatchMon knows its new node only when both nodes have sent their guest lists again. That takes up to about 15 minutes; in our test it took 12. You need not link it again: the link follows by itself, but a link that you confirmed by hand must then be confirmed again. To speed it up, run `systemctl restart patchmon-agent` on both nodes, while no patch run or snapshot is under way there.

What happens to a patch run in these minutes:

- **Until the old node has sent its next list,** PatchMon still expects the guest there. A run that starts then, or that had already started and has no snapshot yet, waits up to 20 minutes for the link, with either choice. It then takes the snapshot on the new node. If the link has not followed by then, your choice under "If a snapshot cannot be taken" applies.
- **Once PatchMon says that the guest is no longer on the old node,** your choice applies to new runs at once:
  - **Do not patch:** a run that you start by hand is refused. A scheduled run of a policy without rollout rings starts once the link has followed, if its maintenance window is still open. If not, the host waits for the next window.
  - **Patch anyway:** the updates are installed without a snapshot.

Two kinds of runs do not wait and get no snapshot: a run that was just checking the guest when you switched it off for the move, and a run of a guest whose link you confirmed by hand.

So do not move guests shortly before or during their maintenance window.

If the cluster has no quorum, PatchMon cannot take a snapshot, and your choice under "If a snapshot cannot be taken" applies. The run can then say that the node could not confirm which guest the host is, although the link is fine. Run `pvecm status` on the node. If it says `Quorate: No`, bring the cluster back first, then start the run again.

PatchMon takes no snapshot when the storage is 85% full or more. You can change that limit on the node, see `guest_snapshot_max_used_percent` in the Operator Guide. Memory is not included. With the QEMU guest agent, Proxmox VE pauses the file systems of a virtual machine for a moment, so the files are consistent. Without it, a machine starts after going back as it would after a power cut.

#### Hosts that are not ready for a snapshot

**If a snapshot cannot be taken** decides what happens to a host:

- **Do not patch** (the default): nothing is installed on that host until it is ready.
- **Patch anyway**: updates are installed with no snapshot to go back to. The run, its notification and the audit log say so.

With either choice, PatchMon never patches while a snapshot is still being taken or its state is not known.

While a node is being patched or restarted, PatchMon takes no snapshot there. A run waits up to 2 hours for its node. After that, the choice above applies.

If the agent on the node is not connected when a run starts, the run waits up to 2 minutes for it and shows that it does. PatchMon checks once a minute, so it can take a little longer. After that, your choice above applies. **Stop** ends the wait at once.

When you save a policy, an assignment or a host override, PatchMon lists the hosts that are not ready, why, and what to do. Nothing has changed at that point. You can fix them and check again, go on as they are, or tick hosts to patch without a snapshot. Ticked hosts get a host override that turns the snapshot off. The policy page and each host's **Policy** tab keep showing hosts that are not ready.

#### Keeping a snapshot and going back

PatchMon deletes a snapshot after 3 days, or after the number of days you set (1 to 14). If the run fails, or the host is not healthy within 30 minutes after it, PatchMon keeps the snapshot for at least 7 days from then, and never for less than the number of days you set. Healthy means that the host is online, has sent a new report and has no reboot outstanding under its policy.

To go back, open the patch run and follow **How to go back to this snapshot**. PatchMon does not roll back for you. Everything written to the guest since the snapshot is lost. The next scheduled run installs the updates again, so change the policy first if you do not want that.

**Delete snapshot** on the patch run or the host page deletes it sooner (needs `can_manage_patching`).

- **If you deleted the guest in Proxmox VE,** its snapshot went with it, but PatchMon keeps the record and an alert. Select **Delete snapshot** in PatchMon too. It then closes the record, unless a node of the cluster may still have the guest. PatchMon only knows the nodes that run its agent, so check the other nodes of the cluster first.
- **Before you set `allow_guest_snapshots` to `false`,** or delete a node from PatchMon, delete the snapshots of its guests in PatchMon. After that it can no longer remove them. When you delete a node, PatchMon lists the snapshots it still has there. Their names start with `patchmon-`, so you can also delete them in Proxmox VE. If the node is already gone from PatchMon, delete the snapshot in Proxmox VE by hand first, then select **Delete snapshot** in PatchMon to close its record.
- **If you want to move the guest to another node,** its snapshot can be in the way. Proxmox VE then refuses to move a guest with disks on LVM-thin (`non-migratable snapshot exists`), and a running virtual machine whose disks are on the node's local storage (`online storage migration not possible if non-replicated snapshot exists`). Select **Delete snapshot** in PatchMon first. A guest on local ZFS that is switched off can be moved together with its snapshot.
- **If you deleted the host from PatchMon,** its snapshot is still deleted when it is due. Until then you find it on the node's **Guests** tab.
- **If you go back to an older PatchMon version** that does not know snapshots, they stay in Proxmox VE. Delete them there by hand.

#### If a snapshot task was interrupted {#if-a-snapshot-task-was-interrupted}

If a snapshot task on the node ends halfway, for example because of a power cut or because someone stopped it, the guest can stay locked, and a virtual machine can stay paused. PatchMon then stops the run without patching, patches nothing on that host, and sends the critical alert **Guest stuck after a snapshot**, which names the guest and repeats every hour until the guest is back to normal. PatchMon never repairs the guest itself.

| The alert says | What it means | Where to start |
|---|---|---|
| The guest is locked, or paused | A snapshot task ended halfway | "Check this in Proxmox VE first", below |
| The file systems may still be frozen | The snapshot is taken, but nobody could confirm that the guest can write to its disks again. It may stand still | [File systems that may be frozen](#guest-frozen) |
| A snapshot task does not end | It has been running for more than 10 minutes. The guest may stand still, and the node takes no other snapshot, patch run or reboot from PatchMon | [A snapshot task that does not end](#snapshot-task-hanging) |

Check this in Proxmox VE first:

- The guest's **Task History** shows no snapshot task that is still running. If one is, wait for it.
- `qm status 104` shows the real state of a virtual machine. `save-vm` means that the snapshot paused it, although the web interface can show it as running.
- A virtual machine can also run while its file systems are frozen, so that everything that writes to a disk waits. `qm agent 104 fsfreeze-status` then says `frozen`.
- A container can be partly frozen in the same way. [File systems that may be frozen](#guest-frozen) says how to check it.

Then run these steps as root on the node, in this order, with your guest's ID and the snapshot's name. The patch run shows both.

> **Do not unlock the guest first.** Once it is neither locked nor paused, PatchMon can close the alert, even if the guest is still frozen.

**Virtual machine**

1. If `qm status 104` says `save-vm`, wake it while it is still locked:

   ```bash
   pvesh create /nodes/$(hostname)/qemu/104/monitor --command savevm-end
   ```

   The answer `VM snapshot not started` does no harm. Go on with the next step. Do not use `qm resume` instead: after it, the next snapshot of that machine failed in our tests.

2. If it runs the QEMU guest agent, let its file systems write again:

   ```bash
   qm agent 104 fsfreeze-thaw
   ```

3. Unlock it:

   ```bash
   qm unlock 104
   ```

4. Delete the unfinished snapshot:

   ```bash
   qm delsnapshot 104 <snapshot name>
   ```

**Container**

Check first that it is [not frozen](#guest-frozen), and thaw it if it is. Then:

```bash
pct unlock 112
pct delsnapshot 112 <snapshot name>
```

**Only if deleting fails because the snapshot's volume does not exist.** Proxmox VE then says `Failed to find logical volume` (LVM-thin) or `could not find any snapshots to destroy` (ZFS), and locks the guest again. The volume was never created, so only the entry in the guest's settings is left. Unlock the guest once more and remove that entry:

```bash
qm unlock 104
qm delsnapshot 104 <snapshot name> --force 1
```

For a container, use `pct` instead of `qm`. Do not use `--force 1` in any other case: it removes the entry even if deleting the volume failed, and the volume then stays on the storage.

Then patch the host again. PatchMon takes a new snapshot first.

##### File systems that may be frozen {#guest-frozen}

Programs in the guest wait as soon as they write to a disk. Do this as root on the node.

**Virtual machine:** `qm agent 104 fsfreeze-status` says `frozen` or `thawed`. If it is frozen:

```bash
qm agent 104 fsfreeze-thaw
```

A guest agent that was only silent for a while can thaw the machine by itself when it comes back, so ask for the status again before you do more. If it stays silent, the last resort is `qm reset 104`, which works like the reset button: everything that programs wanted to write since the freeze is lost. In our test the machine started again with a clean file system. Proxmox VE refuses the reset while the machine is locked. Only in this case, run `qm unlock 104` right before it.

**Container:** read these two files. A `1` in either of them means that the container still has to be thawed:

```bash
cat /sys/fs/cgroup/lxc/112/cgroup.freeze
cat /sys/fs/cgroup/lxc/112/ns/cgroup.freeze
```

Do not go by `cgroup.events` alone: it can say `frozen 0` for a container that is only partly frozen.

- **A snapshot or backup task of this container is still running:** do not thaw it here. For a snapshot, go on with [a snapshot task that does not end](#snapshot-task-hanging).
- **The first file says `1`:** `lxc-unfreeze -n 112` thaws the container.
- **The second file says `1`:** a snapshot has frozen it. `lxc-unfreeze` does not help here: it changes nothing, even if it ends without an error, or it hangs. Take the freeze off this way:

  ```bash
  echo 0 > /sys/fs/cgroup/lxc/112/ns/cgroup.freeze
  ```

  If `pct status 112` does not answer after that, write `1` into the same file, then `0` again. In our test it then answered.

If the node cannot tell whether the guest is running again, for example a virtual machine without a working guest agent, PatchMon keeps the alert open. Check that programs in the guest can write to its disks. Then select **The guest is running again** on the patch run or the host page (needs `can_manage_patching`). That closes the alert.

**If the guest's own thaw script fails.** The QEMU guest agent can run a script in the guest before the file systems are frozen and after they are thawed, for example for a database. If that script ends with an error after the thaw, Proxmox VE reports a problem, although programs can write again. PatchMon then patches nothing, also with **Patch anyway**, and sends the alert. The alert closes by itself when the node says that the file systems are thawed. A script that always fails stops every run in the same way, so the host is never patched while its policy takes snapshots.

You recognise it by three things together:

- The patch run says that the file systems may still be frozen.
- `qm agent 104 fsfreeze-status` says `thawed`.
- In Proxmox VE, the log of the snapshot task in the guest's **Task History** has a line with `guest-fsfreeze-thaw problems` and `failed to execute fsfreeze hook`. With `got timeout` in that line, the guest agent did not answer in time. The script can still be the cause, if it takes too long.

Then do one of these:

- **Repair the script in the guest.** It is one of these, unless the guest agent was set up with another one:

  | Guest | Script | Its log |
  |---|---|---|
  | Debian | `/etc/qemu/fsfreeze-hook` | `/var/log/qga-fsfreeze-hook.log` |
  | Rocky Linux | `/etc/qemu-ga/fsfreeze-hook` | `/var/log/qemu-ga/qga-fsfreeze-hook.log` |

  As it comes with the package, this script never ends with an error, even if a script in the folder `fsfreeze-hook.d` next to it fails. So look first for changes to `fsfreeze-hook` itself.
- **Turn the snapshot off for this host** with a host override. Updates are then installed with no snapshot to go back to.

##### A snapshot task that does not end {#snapshot-task-hanging}

PatchMon does not stop the task, because that can leave the guest locked, paused or frozen.

1. In Proxmox VE, open the guest's **Task History** and read the log of the snapshot task. Usual causes are a QEMU guest agent that does not answer, or a FUSE or network mount in a container that no longer responds.
2. Remove the cause. The task then ends by itself, and the snapshot is complete. We saw this with a virtual machine whose slow freeze script finished after 13 minutes, and with a container that has a FUSE mount, see below.
3. Only if the cause cannot be removed, stop the task in Proxmox VE. There is then no complete snapshot, and the guest stays locked and can stay frozen. Check first whether it is [frozen](#guest-frozen), and thaw it. After that, follow the steps for a locked or paused guest above. In our test, deleting the unfinished snapshot of a container on ZFS needed the step with `--force 1`.

**A container with a FUSE mount.** The snapshot freezes the container, and with it the process that has to answer for the mount. Do not use `lxc-unfreeze` while the task is running: in our tests it hung and did not thaw the container. Do this as root on the node:

1. If the process of the mount was stopped, let it go on. Then take the freeze off for a few seconds and put it back:

   ```bash
   echo 0 > /sys/fs/cgroup/lxc/112/ns/cgroup.freeze
   sleep 5
   echo 1 > /sys/fs/cgroup/lxc/112/ns/cgroup.freeze
   ```

   In our tests the task then ended within 2 seconds, the container was thawed, and the mount still worked.

2. If the task still does not end, end the mount. The container loses it until you mount it again. Find the number of its connection first. This example is for a mount of the program `bindfs`:

   ```bash
   for p in $(pgrep -x bindfs); do awk -v p=$p '{for (i=7; i<NF && $i != "-"; i++); t=$(i+1)} t ~ /^fuse/ && t != "fuse.lxcfs" && t != "fusectl" {split($3,a,":"); print p, a[2], $5}' /proc/$p/mountinfo; done
   ```

   Each line shows a process, the number of the connection and the folder, for example `7818 57 /mnt/f`. The list covers all containers on the node, and two containers can use the same folder. So take a line only if both are true:

   - The folder is the one of your mount. Never take a line under `/proc` or `/sys`.
   - The process belongs to your container: `cat /proc/7818/cgroup` names `lxc/112/`.

   Do not guess the number: Proxmox VE uses such a connection for all containers of the node together. Then end the one of your mount:

   ```bash
   echo 1 > /sys/fs/fuse/connections/57/abort
   ```

When the task has ended, read both `cgroup.freeze` files again. If one says `1`, thaw the container as described [above](#guest-frozen).

---

## Chapter 11: Patch History and Live Logs {#patch-history-and-live-logs}

**Runs & History** on the Patching page is where every past and pending patch run lives. This page covers how to read the history table, filter and search it, select runs for bulk actions, and work with the live log stream on the Run Detail page.

---

### Getting to Runs & History

From the left sidebar, click **Patching**. The URL becomes `/patching?tab=runs` and is shareable. **Refresh** at the top right reloads the figures, the runs and the list of hosts to filter on.

Deep-link filters are also supported via URL parameters:

- `/patching?tab=runs&status=active`: queued, pending validation and running (the runs that block a new run on the host)
- `/patching?tab=runs&status=failed`: only failed runs
- `/patching?tab=runs&status=completed`: only completed runs
- `/patching?tab=runs&status=pending_approval&type=patch_all`: combined filter
- `/patching?tab=runs&status=failed,timed_out,agent_disconnected`: several statuses at once (the server accepts a comma-separated `status` list)

These are the same URLs the Patching dashboard cards link to when you click the **Runs / Active / Completed / Failed** tiles at the top of the page.

---

### Grouped by what you need to do

Above the table, **Needs you** appears when something is waiting on you: "2 runs are waiting for your approval" (runs you are allowed to approve) and "1 run or dry run failed in the last 24 hours". The **Failed** figure at the top of the page leaves dry runs out, so it can be lower. Each line shows that group. The counts come from `GET /api/v1/patching/runs/needs-you` (needs `can_view_hosts`), which returns `{ "approve": 2, "failed": 1 }`: `approve` counts runs awaiting approval whose window has not closed and that you could approve (0 without `can_manage_patching`), and `failed` counts runs in the **Failed** group that ended in the last 24 hours.

The first row of the table card groups the runs: **All**, **Awaiting approval**, **Failed**, **In progress**, **Scheduled** and **Done**, each with its count. A group filters on several statuses at once:

| Group | Statuses |
|---|---|
| Awaiting approval | `pending_approval`, `validated`, `pending_validation` |
| Failed | `failed`, `timed_out`, `agent_disconnected` |
| In progress | `queued`, `running` |
| Scheduled | `scheduled` |
| Done | `completed`, `cancelled`, `declined`, `approved`, `dry_run_completed`, `skipped` |

Each count is the number of runs its group lists, validation (dry) runs included. The API takes the same groups as `status=group:approval`, `group:failed`, `group:running`, `group:scheduled` or `group:done` on `GET /api/v1/patching/runs`, and `GET /api/v1/patching/dashboard` returns their counts as `run_groups`.

Under the status badge each row says what it means for you: "Needs your approval.", "Waiting for another person to approve." (when you asked for it on a four-eyes host), "Likely cause: the host ran out of disk space.", "Installing updates, 4 min so far." or the reason a run was declined.

### The Runs & History Table

The table has nine columns on desktop:

| Column | What it shows |
|---|---|
| Delete checkbox | Selects the row for bulk delete. Only shown for deletable statuses (`queued`, `pending_validation`, `pending_approval`, `validated`, `approved`, `scheduled`). |
| Approve checkbox | Selects the row for bulk approval. Only shown for approvable statuses (`validated`, `pending_validation`, `pending_approval`) that you are allowed to approve. |
| Host | Friendly name if set, otherwise hostname, otherwise host UUID. Clickable from the Run Detail page sidebar. |
| Type | Summary of the run type: "Patch all", or a compact list of package names for `patch_package` (e.g. `curl, openssl`). Dry-runs render the same way but the status badge tells you it was a validation. |
| Status | The [run status badge](#patching-overview) plus an **Extra deps** pill when a validated run would install more packages than you requested. |
| Initiated by | The username of the operator who triggered the run. Empty for runs triggered by automation. |
| Started | When the run was created, for every run. The Run Detail page shows when it started on the host. |
| Completed | `completed_at` timestamp if the run has finished, otherwise blank. |
| Actions | Inline action buttons: **Retry**, **Skip & Patch**, **Approve**, **View**. See [Inline row actions](#inline-row-actions) below. |

On mobile (<768px) the table collapses into per-run cards with the same information stacked vertically. Actions sit at the bottom of each card as full-width buttons.

Long package names in the desktop **Type** column are shortened with an ellipsis to keep the other columns readable. Hover over the name to see the full package name.

#### Pagination and page size

The table is paginated server-side via `GET /patching/runs?limit=<N>&offset=<M>`. The default is 25 rows per page. You can change the page size to 50, 100, or 200 from the dropdown at the bottom; your choice is remembered in `localStorage` under `patching-runs-limit`.

The runs list is sorted by `created_at` descending by default, with newest runs at the top. The server also accepts `sort_by` (`created_at`, `started_at`, `completed_at`, `status`) and `sort_dir` (`asc`, `desc`) but the UI does not expose sort controls today; filter and paginate to narrow the window instead.

#### Filtering

Two filters are available above the table:

- **Status**: `All statuses`, `Active (queued, validating or running)`, `Queued`, `Pending validation`, `Pending approval`, `Validated (awaiting approval)`, `Approved`, `Scheduled`, `Running`, `Completed`, `Failed`, `Cancelled`, `Timed out`, `Agent disconnected`, `Declined`. While a group above is selected this also shows `All statuses`.
- **Type**: `All types`, `Patch all`, `Patch package`.

Filters reset the pagination to page 1. Click **Clear filters** to remove both. Choosing a filter does not change the URL. To bookmark a filtered view, write the URL yourself with the parameters under *Getting to Runs & History*.

#### Empty states

- If the filters match nothing, the table shows "No runs match your filters" with a prompt to adjust the filter.
- If there are no runs at all (fresh install), the table shows "No patch runs yet. Patch runs started from host detail pages or the Packages page will appear here."

---

### Inline Row Actions

The rightmost **Actions** column shows action buttons specific to the row's current status:

| Status | Buttons shown |
|---|---|
| `pending_validation` | **Retry** (re-queue the dry-run), **Skip & Patch** (bypass validation and go straight to executing), **View** |
| `pending_approval` | **Approve**, **View** |
| `validated` | **Approve**, **View** |
| All others | **View** only |

When you cannot approve a run, its Approve and Skip & Patch buttons are replaced by "Needs another approver" (you asked for it on a four-eyes host) or "Cannot approve", with the reason on hover and on the Run Detail page.

**View** always opens the Run Detail page at `/patching/runs/{id}`.

**Approve** and **Skip & Patch** both route through the **Patch Wizard** in approve mode, even for a single row. There you can still pick **Override: Run immediately** for each host. On the Run Detail page the same buttons approve the run at once, with the timing the host's policy sets for runs people start, and no further step.

**Retry** re-queues the dry-run task without opening the wizard. Use this after bringing an offline host back online. Only available for `patch_package` runs, and for `patch_all` runs on Windows and macOS hosts; on Linux and FreeBSD `patch_all` cannot be re-validated because it cannot be dry-run.

#### Bulk selection and bulk actions

At the top of each row are two optional checkboxes, one for delete and one for approve. Clicking them adds the row to a selection set; the header checkbox selects every eligible row on the current page.

Once at least one row is selected, a **bulk action bar** floats at the bottom of the screen, showing how many runs are selected:

- **Delete N**: deletes every selected run. This also removes any scheduled asynq task for each run.
- **Approve N**: opens the Patch Wizard pre-loaded with every selected validation. You get one Timing / Submit sequence for the batch, with per-host policy overrides. It only appears when at least one run is selected for approval.

After a bulk approval, the UI shows a summary banner (e.g. "Approved 5, 1 failed"). Failures for individual hosts are surfaced without blocking the other approvals.

You cannot mix a delete selection and an approve selection for the same row. The two checkboxes toggle independently and both sets are tracked. **Clear** in the bar (or **Esc**) clears both selections at once.

---

### The Run Detail Page

Click **View** on any row, or navigate directly to `/patching/runs/{id}`, to open the Run Detail page. The layout is:

- **Header**: at the top of the page, a back arrow (to **Patching → Runs**) and the run name ("Run on *host*"), with the run type, status badge and post-patch pill underneath. The primary action buttons for the current state (Approve & Patch, Retry Validation, Skip & Patch, Stop Run) are in the top header.
- **Run summary** sidebar (left, on desktop): host, type, initiated by, approved by, started / completed / scheduled-for, link to the linked validation run (when applicable), host policy in effect, and the full list of packages affected.
- **Primary content** (right): state banners for non-terminal statuses (`pending_validation`, `pending_approval`, `validated`), an error panel when `error_message` is set, and the **Shell output** terminal.

#### State banners

The Run Detail page shows a context-specific banner for every non-terminal state so you immediately know what the run is waiting for:

- **Pending validation**: "Validation pending. Host may be offline." Explains that you can retry when the host is back, or skip validation.
- **Pending approval** and **Validated**: the **Review before approving** panel (who asked, what will be installed, whether it was checked first, when it starts, the reboot) with **Approve and patch** and **Decline**, or the reason you cannot approve. See [Reviewing, approving and declining](#approval-review).

#### Polling cadence

While the page is open, the Run Detail query refetches on a status-dependent interval:

- `queued`, `pending_validation`: every 3 seconds.
- `running`: every 5 seconds if the live WebSocket is open, every 3 seconds otherwise (the faster poll is a safety net if the WebSocket drops).
- `completed` and the host is still flagged as "awaiting post-patch inventory report": every 3 seconds so the **Awaiting inventory report** pill flips to **New report received** as soon as the agent's next report arrives.
- `scheduled`: every 30 seconds.
- A stopped run whose end the agent has not reported yet: every 5 seconds.
- A finished run that still waits for the host to say whether it needs a reboot, for a health check, or for its snapshot to be made or deleted: every 5 seconds.
- Everything else: no automatic refetch.

---

### Live Log Streaming

When a run is `running`, the Run Detail page opens a WebSocket to `/api/v1/patching/runs/{id}/stream`. Authentication is the same JWT cookie you use for the rest of the UI; the outer Auth middleware handles the upgrade.

#### Message types

The stream speaks JSON. Four message types arrive from the server:

```json
// Sent exactly once when the browser connects
{ "type": "snapshot",
  "patch_run_id": "...",
  "stage": "running",
  "shell_output": "Reading package lists...\n...",
  "error_message": "" }

// Sent when the agent starts the run
{ "type": "started",
  "patch_run_id": "...",
  "stage": "started" }

// Sent for each line-buffered stdout/stderr chunk the agent pushes
{ "type": "chunk",
  "patch_run_id": "...",
  "stage": "progress",
  "chunk": "Setting up libssl3 (3.0.2-0ubuntu1.15)...\n" }

// Sent once when the run reaches a terminal stage on the agent
{ "type": "done",
  "patch_run_id": "...",
  "stage": "completed",        // or failed / cancelled / validated / dry_run_completed
  "error_message": "" }
```

The browser appends every `chunk.chunk` to its local terminal buffer. When `done` arrives, the browser closes the socket and invalidates the run query so the page refetches the final persisted state.

#### Keepalive

The server sends a WebSocket ping frame every 30 seconds to keep the connection alive through proxies and load balancers. Write operations use a 10-second deadline; a stuck client is dropped rather than pinning a goroutine. There is no agent or server-side retry logic for the browser socket. The page does not reopen a dropped socket. The status keeps updating, and the full log appears when the run ends or you reload the page: the `snapshot` message then replays everything stored so far.

#### Why you may see "(No output yet)"

There's a small window after clicking **Queue & patch** where the run is still `queued`:

- The asynq worker has not yet dequeued the task.
- The agent has not yet received the `run_patch` command.
- No output has been published.

The terminal shows "(No output yet)" during this window. The status badge tells you `Queued`; once the agent flips to `running`, the first `chunk` arrives within a second or two. A run that has ended without output shows "(There was no output)".

#### Terminal rendering

The Run Detail page renders output in a GitHub-dark-styled `<pre>` at ~420px tall (55vh max). It is scrollable and word-wrapping is preserved. Progress-bar `\r` characters from `apt-get` and `dpkg` are converted to `\n` so each progress update becomes its own line in the scrollback. You lose the animated overwrite but gain readability.

If you scroll up manually (more than ~32px from the bottom) the UI stops auto-scrolling so it doesn't fight you. Scroll back to within 32px of the bottom and auto-scroll resumes.

#### Copying output

When the run is not `queued`, `scheduled` or `running`, a **Copy output** button appears above the terminal. It copies the full `shell_output` to your clipboard via `navigator.clipboard.writeText`. Use this to paste into a ticket, email, or post-incident report.

---

### No Built-in Export or Download

There is no server-side export endpoint for runs. You cannot download a run's log as a file, and there is no CSV/JSON export of the Runs & History table. Options if you need one:

- For a single run: use **Copy output** on the Run Detail page and paste into a file yourself.
- For bulk analysis: hit the API directly (`GET /api/v1/patching/runs?limit=200&offset=0`) and write the JSON to disk. The API is paginated to 200 rows max per request, and authenticates with the same JWT bearer token as the web UI.

> **Note:** The listed `GET /patching/runs` response includes the run metadata (status, timestamps, host info, package list) but no shell output: since 2.2.0 it has no `shell_output` field. A run with a very long package list has only its first names in `packages_affected`; `packages_affected_count` is the full number. To get shell output in bulk, iterate over run IDs and fetch each with `GET /patching/runs/{id}`.

---

### Notifications for Runs

Run lifecycle events emit notifications via the normal notifications pipeline. Destinations like SMTP, webhooks, or ntfy, configured under **Reporting → Destinations** and routed by **Reporting → Event Rules**, see them. The events are:

| Event type | Emitted when | Default severity |
|---|---|---|
| `patch_run_started` | The agent reports that the run has started (once per run, dry runs included) | informational |
| `patch_run_approved` | Someone approves a run, or a run is approved in its requester's name | informational |
| `patch_run_completed` | Agent reports `completed` stage (non-dry-run) | informational |
| `patch_run_failed` | The agent reports `failed`, dry runs included; the maintenance window closed before the run started; or a coordination rule held the run past its wait. Routed to Internal Alerts by default, so it shows on the Alerts page | error |
| `patch_run_cancelled` | Someone deletes a run that has not started, or declines one | informational |

Stopping a running run sends no event. Neither does a run that ends as **Agent disconnected**, or as **Timed out** because the agent stopped reporting or never received it. Check the **Failed** group for those.

Completed and failed messages include the host name, the packages (the first five names when there are more), the policy name and, for failures, the error message cut to 300 characters. Severity is resolved via the per-event alert settings, so you can raise or lower the default by event type in the alerts configuration.

---

### Deleting Runs

Runs in `queued`, `pending_validation`, `pending_approval`, `validated`, `approved`, or `scheduled` state can be deleted. Deletion:

1. Removes the row from `patch_runs`.
2. Removes the asynq task (`patch-run-<id>` and `patch-run-<id>-retry` if it exists) from the queue.
3. Emits a `patch_run_cancelled` notification event.

Terminal runs (`completed`, `failed`, `cancelled`, `declined`) cannot be deleted, in the UI or through the API; they are historical audit records.

**Running runs** cannot be deleted. Use **Stop Run** (see [Running a Patch](#running-a-patch)) instead; that issues a graceful cancel through the agent.

---

### Related Documentation

- [Patching Overview](#patching-overview): the three core concepts: run, policy, dry-run.
- [Running a Patch](#running-a-patch): detailed walkthrough of triggering, approving, and stopping a run.
- [Patch Policies and Scheduling](#patch-policies-and-scheduling): Host Policies, legacy patch policies, and how the schedule is computed.
- Alerts and Notifications: configure where patch run events get delivered.

---

## Chapter 12: Enabling Docker Integration {#enabling-docker-integration}

### Overview

The PatchMon agent includes an optional **Docker integration** that discovers containers, images, volumes, and networks on the host and reports them to the PatchMon server. When enabled, the agent also watches the Docker event stream and sends a fresh inventory within seconds of a container being created, started, stopped or removed, and it checks each image's registry for a newer image behind the same tag.

This page covers what the integration does, how to enable it per host from the PatchMon UI, what the agent needs on the host, how `config.yml` reflects the toggle, and what to check when the integration doesn't report.

**Permission required:** in the web UI, both `can_manage_policies` and `can_manage_hosts` to turn the integration on or off (the per-host API routes accept `can_manage_hosts` alone); `can_view_hosts` to see the resulting inventory.

### What the Integration Does

When enabled on a host, the agent:

1. **Discovers inventory on each report**: lists all containers (running and stopped), images (including intermediate layers PatchMon elects to ignore), volumes (local / NFS / custom driver), and networks (bridge / host / overlay / macvlan / user-defined).
2. **Reacts to container changes**: subscribes to the Docker daemon's event bus. When a container is created, started, stopped, paused, unpaused, killed, or destroyed, the agent waits five seconds (so a burst of events such as `docker compose up` becomes one update), collects the inventory again and sends it. Container state in PatchMon is normally current within seconds.
3. **Resolves image provenance**: for each image, PatchMon attempts to attribute it to a registry (Docker Hub, GHCR, GitLab, Quay, ECR, ACR, GCR, local, private) and makes the registry entry clickable when possible.
4. **Checks images for updates**: asks each image's registry which image its tag points at now and compares that with the image on the host. It also notices containers still running an older image after a newer one has been pulled. See [Image Update Checks](#image-update-checks).
5. **Feeds the Compliance module**: if compliance scanning is also enabled for the host, Docker Bench for Security can run as an additional scanner (see the Compliance chapter).

The resulting data powers two places in the UI:

- The **Docker Inventory** page at `/docker`: fleet-wide view across all hosts. See [Docker Inventory Tour](#docker-inventory-tour).
- The **Docker tab** on the Host Detail page: the same data filtered to one host.

### Agent Prerequisites on the Host

The Docker integration talks directly to the Docker daemon through the Unix socket. What the agent needs on the host:

| Requirement | Detail |
|-------------|--------|
| **Docker Engine installed** | Any reasonably recent version; the agent uses the Go Docker client SDK. |
| **Docker socket present** | The agent looks for `/var/run/docker.sock`. If the socket is missing (Docker not installed, or not yet started), the integration reports as unavailable. |
| **Agent has read access to the socket** | On Linux with systemd or OpenRC the agent runs as `patchmon` and needs `allow_docker_socket: true` in `/etc/patchmon/policy.yaml`. On FreeBSD, macOS and hosts set to run it as root, no extra access is needed. |
| **Docker daemon responsive** | The agent pings the daemon when it first checks availability; a responsive ping confirms Docker is up. If Docker is installed but the service isn't running, the agent waits for it and retries rather than crashing. |

The Docker binary (`docker`) is **not** required on the PATH. The agent uses the Docker Engine API directly via the socket, so the CLI is optional. Docker Bench scans do need it. You can verify the socket path and daemon version from the host with a quick command:

```bash
ls -l /var/run/docker.sock
docker version   # if the CLI is installed
```

The Docker integration works on Linux, FreeBSD and macOS. It does not work on Windows. Windows hosts do not show the Docker tab regardless of whether Docker Desktop is installed.

### Enabling the Integration from the UI

There are two places to switch it on:

#### On a new host during enrolment

On **step 2** of the **Add Host** wizard (**Host details**), the **Integrations** section has a **Docker** toggle. Tick it before clicking **Next**. When the agent first connects, it will already have `docker: true` in its `config.yml` and start collecting data on the first report.

See [Adding a Host](#adding-a-host).

#### On an existing host

1. Open **Policies** and set **Docker** on in the policy that applies to the host, or in an override for this host. The host's **Policy** tab shows which policy that is.
2. The host gets *Pending configuration changes*, shown on its **Policy** tab and as **Apply** in the Host Detail header.
3. Click **Apply** (or select several hosts on **Hosts** and use **Apply pending changes**). A connected agent gets the change at once; an offline one gets it when it next checks in, and a host that is being patched when the run has finished.

On Linux the agent also needs `allow_docker_socket: true` in `/etc/patchmon/policy.yaml`: install with `PATCHMON_ALLOW_DOCKER=1`, or run the command under [Agent Privilege Separation (Linux)](https://patchmon.net/docs/patchmon-operator-guide#agent-privilege-separation) in the operator guide on a host that is already installed. Without it the **Policy** tab shows Docker as **blocked by policy.yaml on host**.

The agent then:

- Updates `config.yml` to set `integrations.docker: true`.
- Re-initialises its integration manager.
- Starts collecting Docker inventory on the next reporting cycle (typically within one report interval; the default is 60 minutes, but the initial report after enabling is sent immediately).
- Begins streaming container events.

#### What "Pending configuration changes" means

A policy change that alters a host's integrations writes the **desired** state to the PatchMon server as pending changes (see [Host Policies](#host-policies)). The change is only actually sent to the agent when you click **Apply**, which broadcasts the new config over the WebSocket. If the agent is offline, **Apply** still works: what is pending then is sent when the agent next connects, the message says so, and the button reads **Apply queued** until then. Through the API (`POST /hosts/{id}/integrations/apply-pending-config`, or the bulk routes in [Host Policies](#host-policies)) the response's `delivery` is `sent` or `queued_for_next_check_in`. For a single host, `queued_reason` then says why: `offline`, `patch_run` when the changes wait for a queued or active patch run, or `reboot` when they wait for a reboot. For a host that scans on a schedule, this route also sends the compliance scan interval when the agent was not yet told it. Add `?resend_scan_interval=true` to send it also when the agent was. Each send restarts the agent's scan timer, so do not use that in a script that runs often, or the host never gets to its next scan. `compliance_scan_interval` says what became of it: `sent`, `sending` when it was already on its way, `queued_for_next_check_in`, `failed`, or `nothing_pending` when there was nothing to send. With nothing else pending, `delivery` has the same value. A change made after the Apply, or without one, waits in pending state for the next Apply.

You'll see `integrations.docker` change in the agent's `config.yml` shortly after **Apply** is clicked, without needing to restart the service (the update interval and integration toggles are synced at runtime).

### Disabling the Integration

Set **Docker** off in the host's policy or override in **Policies**, then click **Apply** on the host.

After the change is applied:

- The agent stops discovering Docker inventory.
- Existing inventory records remain in PatchMon (so historical queries and event history are preserved), but the agent will no longer refresh them.
- Container event streaming is stopped.

Disabling does not remove Docker from the host or stop containers; it only instructs the agent to stop monitoring.

### How It Looks in `config.yml`

The agent config file is located at:

- **Linux / FreeBSD:** `/etc/patchmon/config.yml`
- **Windows:** `C:\ProgramData\PatchMon\config.yml`

The integrations block contains the Docker toggle:

```yaml
integrations:
  docker: true          # Set from the host's policy
  compliance:
    enabled: "on-demand"   # false, "on-demand" or true (scheduled)
    openscap_enabled: true
    docker_bench_enabled: false
    scan_interval: 1440    # minutes
```

See Agent Config YML Reference for the full schema and how each field behaves.

You can enable Docker integration by editing the config file directly, but setting it in **Policies** is strongly preferred: it keeps the server's view of the host in sync with the config and prevents a subsequent **Apply** from silently overwriting your edit.

### When Docker Integration Doesn't Report

Symptoms you might see:

- The **Docker** tab never appears on the Host Detail page, even after enabling the integration and clicking **Apply**.
- The host enabled Docker, but no containers or images appear at `/docker`.
- Real-time status (container start / stop) doesn't update.

Work through the checks below in order.

#### 1. Confirm the server saw the toggle

On the Host Detail page, open the **Policy** tab. **Docker** should read **On**. If it reads **Off**, check which policy it comes from and change it in **Policies**, then click **Apply**. If it says **Locked by host's policy.yaml**, the host forbids Docker access; follow the fix shown on the row.

#### 2. Confirm the agent received the config

On the host:

```bash
sudo grep -A 4 '^integrations:' /etc/patchmon/config.yml
```

Expect:

```yaml
integrations:
  docker: true
  ...
```

If the file still shows `docker: false`, the **Apply** button wasn't clicked or the agent's WebSocket wasn't connected at the time. Back in the UI, look at the page header. If the **Apply** button is still visible, click it again (the agent must be connected).

#### 3. Confirm the Docker socket is accessible

```bash
ls -l /var/run/docker.sock
sudo docker ps        # as root; on a converted Linux host the agent runs as patchmon
id patchmon           # on a converted host "docker" must be listed (allow_docker_socket: true)
```

If the socket is missing, Docker isn't installed or isn't running. Install / start Docker and watch the next report.

#### 4. Look at the agent's log for Docker errors

```bash
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log | grep -i docker
```

Typical messages:

- `Docker socket not found`: Docker isn't installed, or the socket has a non-standard path.
- `Failed to create Docker client`: the socket exists but the agent can't open a client; check permissions.
- `Docker container event`: confirms the event stream is active and receiving events.
- `Docker image update check finished`: an update check completed, with counts of images found up to date, with an update, or unknown. Set `log_level: debug` to see the reason for each unknown result.
- `Docker daemon not ready, will retry...`: Docker is installed but does not answer. The agent keeps retrying.
- `Docker integration cannot reach the Docker socket`: the rest of the line gives the reason, for example that the host's `policy.yaml` blocks it.

For the full logging reference, see Managing the PatchMon Agent.

#### 5. Force a report and recheck

Back in the UI, on the Host Detail page, click **Fetch report**. The agent collects a fresh inventory (including Docker) and reports immediately. Watch the **Docker** tab count badges update.

#### 6. Refresh integration status

On the **Policy** tab, the **Refresh status** button asks the agent to report its current integration readiness state. Useful after installing Docker, fixing socket permissions, or starting the Docker service.

### Related Pages

- [Docker Inventory Tour](#docker-inventory-tour): what the inventory looks like once the integration is working.
- [Host Detail Page](#host-detail-page): where the Policy tab lives and how **Apply** works.
- [Adding a Host](#adding-a-host): enable Docker at enrolment time.
- Agent Config YML Reference: every field in `config.yml`, including the integrations block.
- Managing the PatchMon Agent: agent logs, diagnostics, and service management.

---

## Chapter 13: Docker Inventory Tour {#docker-inventory-tour}

### Overview

Once the **Docker integration** is enabled on one or more hosts, PatchMon aggregates the discovered containers, images, volumes, and networks into a fleet-wide **Docker Inventory**. The inventory answers "what's running where" questions: which hosts have Docker, which containers are running, which images are out of date, and which volumes and networks exist across the estate.

This page is a guided tour of `/docker` (the fleet view), `/docker/hosts/:id` (per-host view), and the detail pages for containers, images, volumes, and networks.

Each Docker report from a host replaces that host's containers, volumes and networks, so anything removed on the host disappears from PatchMon on the next report. If the agent cannot read one of these lists from Docker, the previous entries are kept rather than cleared. Images are shared between hosts. Each report also records which images are present on that host, and the daily inventory cleanup removes an image once no container uses it and no host still has it.

Docker inventory is part of every edition, including Community.

**Permission required:** `can_view_hosts` to view the inventory; `can_manage_docker` to delete Docker resources and to run **Check for updates** across the fleet; `can_manage_hosts` to run **Check for updates** on a single host.

### Getting to the Docker Page

Click **Docker** under **Assets** in the left navigation. You land on `/docker` with **Stacks** selected by default. The URL accepts a `?tab=` parameter (`stacks`, `containers`, `images`, `volumes`, `networks`, `hosts`) so you can deep-link to a specific tab.

If no hosts have the Docker integration enabled, the list sections are empty. See [Enabling Docker Integration](#enabling-docker-integration) to turn it on for a host.

If hosts with Docker monitoring on stop sending data because their `policy.yaml` does not allow it, a notice at the top names them, with links to their **Policy** tab. This happens after the update to 2.2 until you allow it on each host. See [Docker Monitoring After the Upgrade](https://patchmon.net/docs/patchmon-operator-guide#docker-monitoring-after-2-2-0) in the Operator Guide.

### Top-of-Page Statistics

Four summary cards sit under the top header, on every tab:

| Card | Meaning | Click behaviour |
|------|---------|-----------------|
| **Hosts with Docker** | Hosts actively reporting Docker inventory | – |
| **Running Containers** | `running / total` counts across the fleet | – |
| **Total Images** | Distinct images reported across all hosts | – |
| **Updates Available** | Images whose registry now has a different image for the tag in use. The line underneath shows how many containers need recreating and when the last update check reported | Opens the **Images** tab filtered to *Update available* |

These figures come from the `/docker/dashboard` endpoint and are refreshed every **30 seconds** automatically while the page is open.

### Tab Strip

Six tabs:

- **Stacks**: containers grouped by their Compose project.
- **Containers**: every container on every host.
- **Images**: every image on every host.
- **Volumes**: every volume on every host.
- **Networks**: every network on every host.
- **Hosts**: a directory of hosts with Docker enabled.

Clicking a tab resets the page's search field and sets a sensible default sort for that view (status on containers, repository on images, name elsewhere).

#### Stacks tab

Groups containers by their Compose project, in one table: the stack's name, its services, how many of them run, and the host. Open a row to see its containers. Containers that belong to no project are listed below as standalone. Stacks with the same name on different hosts are shown as one.

Use this tab when you think in terms of "my `wordpress` stack" rather than "individual containers".

#### Containers tab

One row per container. Columns include:

- **Container Name**: click to open the container detail page (`/docker/containers/:id`).
- **Image**, **Tag** and **Source**: the source links to the image's registry where PatchMon recognises it.
- **Status**: colour-coded badge.
- **Host**: friendly name of the host the container lives on.

Filters:

- Search across name, image, and host.
- **Status** filter: All Statuses, Running, Exited, Paused, Restarting, Removed.
- Sort by name, image, status (with secondary sort by name within status), or host.

Actions:

- **Delete** (trash icon): removes the container from PatchMon's inventory. It does not stop or delete the container on the host. Requires `can_manage_docker`.

#### Images tab

One row per image. Rows show:

- Repository and tag.
- Source (for example Docker Hub, GitHub, GitLab, Quay.io, AWS ECR, private or local).
- Container count: how many containers on which hosts reference this image.
- Update status: a badge such as **Update available** or **Up to date**, plus a **Recreate needed** badge when containers on some host are still running an older copy. See [Image Update Checks](#image-update-checks) for what each status means.

Filters include source type and an update status filter: **Update available**, **Recreate needed**, **Up to date**, **Unknown**, and **Not checked**. The top **Updates Available** card opens the same view filtered to **Update available**.

Users with `can_manage_docker` see a **Check for updates** button at the top of the page. It asks every connected Docker host to run its image update check now, and a message tells you how many hosts were asked and how many were skipped because their agent is offline. Results appear as each agent reports back.

Clicking an image opens `/docker/images/:id`: the image detail page with a list of the hosts that have the image and the containers using it.

#### Volumes tab

One row per volume with:

- Name, driver and size (when Docker reports it).
- How many containers use it, or **Unused**.
- Host the volume lives on.

Filter by **Driver** and search. Click a volume name to open `/docker/volumes/:id`, which shows which containers currently mount it, along with the host.

#### Networks tab

One row per network with:

- Name, driver, scope and flags.
- Container count.
- Host the network exists on.

Filter by **Driver** and search. Click a network name to open `/docker/networks/:id` with container membership.

#### Hosts tab

A compact directory of hosts that have the Docker integration enabled, sorted alphabetically by friendly name. Each row summarises container / image counts for that host and links to the per-host Docker view at `/docker/hosts/:id`.

Use this tab as the starting point when you want to focus on a single host rather than pivot by resource type.

### Per-Host Docker View

The URL `/docker/hosts/:id` (and the row link on the **Hosts** tab) opens a view scoped to one host. It shows:

- The host's friendly name, hostname, and a link back to the main Host Detail page.
- The host's container list, with each container's update status.
- Every image on the host, including images no container uses, with the update status this host reported for each.
- A **Check for updates** button (requires `can_manage_hosts`) that runs the image update check on this host now. The agent must be connected.

This view is equivalent to the **Docker** tab on the host's main Host Detail page (see [Host Detail Page](#host-detail-page)). Either works. Pick whichever route you land on.

### Resource Detail Pages

Each Docker resource has its own detail page. They follow the same pattern: top section with identifying metadata, cards with stats, related resources, and any actions.

#### Container detail: `/docker/containers/:id`

Shows the container's image, tag, source, state, port mappings, container and image ID, when it was created, started and last checked, and its restart count. The **Update Status** field shows **Recreate needed** when a newer image for the container's tag is already on the host, otherwise the update status of the container's image on that host.

A **Similar containers** strip at the bottom lists other containers using the same image across the fleet, useful for "is this `redis:7` running anywhere else?" questions.

#### Image detail: `/docker/images/:id`

Shows repository, tag, source, digest, image ID, when it was created and when its update was last checked.

Below, two lists:

- **Hosts with this image**: every host that has the image, whether or not a container uses it.
- **Containers using this image**: every container across the fleet referencing this image, with its update status.

An update check table lists, for each host, the status, the digest of the image on the host, the digest the registry returned, the reason when the result is **Unknown**, and when the check ran. Digests are shortened; hover to see the full value.

#### Volume detail: `/docker/volumes/:id`

Shows driver, scope, mount point, size (when Docker reports it), labels, options and the host. The **Containers using this volume** list shows where it is mounted.

#### Network detail: `/docker/networks/:id`

Shows driver, scope, flags, IPAM configuration, labels and the host. The **Containers attached** list shows what's connected to the network.

### Image Update Checks {#image-update-checks}

PatchMon tells you when the tag a container runs, such as `nginx:1.27` or `postgres:16`, now points at a different image in its registry. That is how you find out that an image was rebuilt with security fixes under the same tag. It does not suggest newer version tags: it will not tell you that `nginx:1.28` exists when you run `nginx:1.27`.

#### How a check works

The agent on each host does the checking, not the PatchMon server:

- For every tagged image on the host, the agent asks the image's registry which image the tag points at now (its digest) and compares it with the digest of the copy on the host.
- It only asks for the digest. It does not pull or download the image, and the requests do not count towards Docker Hub's pull rate limits.
- When the digests differ and the tag is a multi-platform image, the agent reads the tag's list of platform images, old and new, and only reports an update when the image for the host's own platform (for example `linux/amd64`) has changed. A tag republished with only other platforms rebuilt stays **Up to date**, although its two digests differ. Reading those lists counts as a pull on Docker Hub; the agent keeps them in memory while it runs, so each list is normally read only once.
- It uses the host's own network connection and the registry logins already on the host (from `docker login`), so private registries work wherever Docker itself can pull. Credentials are never sent to PatchMon.
- Each image is checked once per run even when several containers use it.

Checks run automatically on each agent about **2 minutes after the agent starts**, then **every 6 hours** by default. The interval, or switching the check off, is set per host in the agent's `config.yml` (see the Agent config.yml Reference in the Operator Guide). A check you request with **Check for updates** runs straight away, unless that host has the check switched off, a check is already running, or one finished less than 10 minutes ago.

The **Check for updates** button appears in two places:

| Where | What it checks | Permission |
|-------|----------------|------------|
| Top of the `/docker` page | Every connected host with Docker data | `can_manage_docker` |
| Per-host Docker view and the **Docker** tab on Host Detail | That host only | `can_manage_hosts` |

Hosts whose agent is offline are skipped, so check them again once they reconnect.

#### What the statuses mean

| Status | Meaning |
|--------|---------|
| **Update available** | The registry has a different image for this tag than the one on the host, for the host's platform. Pull the image and recreate the container to pick it up. |
| **Recreate needed** | A newer image for the container's tag is already pulled on this host, but the container still runs the old one. Recreate the container (for example `docker compose up -d`). Shown for containers, and as a count on images. |
| **Up to date** | The registry's image for this tag matches the one on the host. Hover to see when it was checked. |
| **Unknown** | The check ran but could not reach a conclusion. Hover to see the reason (below). PatchMon never shows an inconclusive check as up to date. |
| **Local build** | The image was built on the host rather than pulled, so there is no registry image to compare with. |
| **Pinned digest** | A container refers to this image by its digest (`image@sha256:...`), so the image behind that reference cannot change. |
| **Untagged** | The image has no tag to check, for example an old copy left behind after a newer pull took over its tag. |
| **Not checked** | No check has reported for this image yet: the agent has not run one, the check is switched off, or the agent is older than this feature. |

When different hosts report different results for the same image, the fleet-wide views show the most important one: **Update available** first, then **Unknown**, then **Up to date**. The image detail page shows each host's own result.

Reasons for an **Unknown** result:

| Reason shown | What to check |
|--------------|---------------|
| The registry rate limited the check | The registry refused more requests for now. The next run tries again. |
| The registry rejected the credentials | The `docker login` on the host is wrong or has expired for this registry. |
| The tag no longer exists in the registry | The tag was deleted or renamed upstream, or the image came from a registry you can no longer reach under that name. |
| The registry could not be reached | The host has no outbound HTTPS access to the registry, DNS fails, or a proxy or firewall is in the way. |
| An authentication method the agent does not support | The registry asked for a login scheme other than the standard token or basic login. |
| Served over plain HTTP and not marked insecure | The registry has no HTTPS. Add it to `insecure-registries` in the Docker daemon configuration on the host, as you would to pull from it. |
| The registry did not return a digest | The registry answered without identifying the image, or the local image has no digest for this repository. |

When an image moves to **Update available** on a host, PatchMon raises a `container_image_update_available` event once for that host and image. It does not repeat on later checks while the update is still outstanding.

### How the Data Stays Current

Docker data flows into PatchMon on two channels:

#### Periodic inventory reports

On every check-in the agent collects containers, images, volumes, and networks and compares a fingerprint of them with what the server last received. When anything has changed, it sends the full snapshot. The inventory in `/docker` reflects the **last snapshot** from each host.

To force an immediate refresh for a single host, open its **Host Detail** page and click **Fetch report**.

#### Container changes

When the Docker integration is enabled, the agent also watches the Docker event stream. When a container is created, started, stopped, dies, is paused, unpaused, killed, or destroyed, the agent waits five seconds for any related events to finish, then collects and sends the whole inventory again. A container crash, or a stack brought up with `docker compose up`, is therefore visible in the UI within seconds, and the snapshot it sends also carries any image, volume, and network changes made at the same time.

#### UI refresh cadence

On top of those agent-driven pushes, the `/docker` page itself refreshes the dashboard summary every 30 seconds via polling, and per-tab queries refetch when you switch tabs. The manual **Refresh** button (top right, circular arrow) forces an immediate refetch of whichever tab is active.

> **Tip:** Container changes appear within a few seconds. Changes that do not touch a container, such as pulling an image or creating a volume on its own, appear at the next check-in. Use **Fetch report** on the Host Detail page if you can't wait.

### Deleting Docker Resources

Containers, images, volumes and networks can be removed from PatchMon's inventory with the trash icon in their table row. This needs `can_manage_docker` and asks for confirmation (**Delete from Inventory**). Nothing changes on the host, and an item that still exists there comes back with the host's next Docker report.

### Search and Sort Persistence

Search and filter state are per-tab and reset when you switch tabs (so switching from Containers to Images doesn't carry a container-specific filter into the Images view). Sort field and direction reset to the tab's default when you switch, too.

The main **Refresh** button also clears any per-tab "updates available" filter that was set via the dashboard card click.

### Related Pages

- [Enabling Docker Integration](#enabling-docker-integration): how to switch the integration on for a host.
- [Host Detail Page](#host-detail-page): the per-host Docker tab, equivalent to `/docker/hosts/:id`.
- Managing the PatchMon Agent: the agent that collects the Docker data.
- Agent Config YML Reference: the `integrations.docker` setting in `config.yml`.

---

## Chapter 14: Compliance Overview {#compliance-overview}

### What Compliance Scanning Is

Compliance scanning evaluates your hosts against published security benchmarks: **CIS Benchmarks** for the operating system, **NIST mSCP** baselines for Macs, **Microsoft's Azure security baseline** for Windows Server, and **Docker Bench for Security** for container hosts. Results are reported per rule (pass, fail, warning) back to the web UI, giving you a fleet-wide compliance score, per-host rule detail, and optional auto-remediation for failed rules.

Scanning is performed by the PatchMon agent on each host, not by the server. The agent runs the scanner locally, parses the output, and submits structured results back to the server via `POST /api/v1/compliance/scans`. The server aggregates the data into dashboards and rule views.

This page covers the overall model: what the scanners are, how SSG content is delivered in 2.0, and the permission matrix. For walkthroughs of actually running scans and reading results, see [Running Compliance Scans](#running-compliance-scans) and [Results and Remediation](#results-and-remediation).

---

### Availability

Compliance scanning is part of every edition, including Community.

---

### Permission Matrix

Compliance uses three RBAC permissions. Each API route applies a specific combination:

| Action | Required permission | Example route |
|---|---|---|
| View the dashboard, scan history, host compliance detail, rule detail, trends, and active scan list | `can_view_reports` | `GET /compliance/dashboard`, `GET /compliance/scans/{hostId}` |
| Trigger scans (single or bulk), cancel a running scan, install the scanner, upgrade SSG content, trigger per-rule remediation | `can_manage_compliance` | `POST /compliance/trigger/{hostId}`, `POST /compliance/cancel/{hostId}`, `POST /compliance/remediate/{hostId}` |
| Change per-host compliance mode, per-host scanner toggles (OpenSCAP / Docker Bench), default profile for a host | `can_manage_policies` and `can_manage_hosts` in the web UI; the per-host API routes accept `can_manage_hosts` alone | `POST /hosts/{hostId}/integrations/compliance/mode`, `POST /hosts/{hostId}/integrations/compliance/scanners` |

In practice a "compliance operator" role typically has `can_view_reports` + `can_manage_compliance`; a "host owner" role typically has `can_manage_policies` and `can_manage_hosts` so they can enable or disable compliance on their own hosts. A pure auditor role with `can_view_reports` alone can see everything but cannot change anything.

> **Note:** Starting a scan needs `can_manage_compliance`, not `can_manage_hosts`.

---

### The Scanners

The compliance integration on the agent runs two independent scanners on Linux: OpenSCAP and Docker Bench. On a Mac, NIST mSCP takes OpenSCAP's place (see *3. NIST mSCP: macOS benchmarks* below). On Windows Server, Microsoft's Azure security baseline does (see *4. Windows Server baseline: Windows Server 2016 to 2025*). A "scan" as submitted to the server is actually an array of sub-scans, one per scanner that ran successfully.

#### 1. OpenSCAP: CIS Benchmarks

**What it is.** OpenSCAP is the OS-level security compliance scanner. On supported Linux distributions it evaluates the host against the CIS Benchmark datastreams published by SCAP Security Guide (SSG). The agent picks the relevant `ssg-*-ds.xml` datastream for the host's OS and runs `oscap xccdf eval` against it.

**Profile levels.** Each datastream ships with two CIS-derived profiles:

- **CIS Level 1 Server** (`level1_server`): the baseline profile, intended for general-purpose systems with minimal operational impact. This is the default profile used for ad-hoc scans.
- **CIS Level 2 Server** (`level2_server`): the extended profile, for environments that require defence-in-depth (classified/regulated workloads). Some L2 rules impose real operational restrictions (e.g. disabling `wireless` where it's present).

Scheduled scans and **All Profiles** scans always run CIS Level 1 Server (CIS Level 1 on a Mac). To scan against another profile, choose it under **Profile** on the host's **Compliance** tab and click **Run scan now**. If the content for a release has no CIS profile, the agent runs another profile. Check the agent log for "Requested profile not in content".

**Supported operating systems** (as listed when you click **OpenSCAP content** on the **Hosts** tab of the Compliance page):

| OS | Profiles shipped in SSG |
|---|---|
| Ubuntu | CIS Level 1 Server, CIS Level 2 Server |
| Debian | CIS Level 1 Server, CIS Level 2 Server |
| RHEL | CIS Level 1 Server, CIS Level 2 Server |
| CentOS | CIS Level 1 Server, CIS Level 2 Server |
| Rocky Linux | CIS Level 1 Server, CIS Level 2 Server |
| AlmaLinux | CIS Level 1 Server, CIS Level 2 Server |
| Fedora | CIS Level 1 Server, CIS Level 2 Server |
| SLES | CIS Level 1 Server, CIS Level 2 Server |
| openSUSE | No CIS profile. Default and scheduled scans fail; choose one of the profiles listed under **Profile** on the host |

**Ubuntu 26.04 is not supported for compliance scanning yet.** The scanner installs, but the upstream ComplianceAsCode content for Ubuntu 26.04 (SSG 0.1.82) publishes no CIS or STIG profile, so a scan has no rules to run. PatchMon records that scan as failed with the message "No rules available for this OS", and the host's Compliance tab shows it as **Last scan did not complete**. Support follows once upstream publishes the profiles.

Any host OS not listed has no SSG datastream available and OpenSCAP scans will be skipped on it. The scanner is still "available" in the integrations metadata if `oscap` is installed; it just has nothing to evaluate.

> **SLES and OpenSUSE:** SUSE hosts need agent 2.1.4 or later to complete enrolment and run scans. Older agents fail every report with `unsupported package manager: unknown`.

**Default per-host state:** OpenSCAP is **enabled by default** on every host that has compliance turned on. This is controlled by the `compliance_openscap_enabled` host flag, defaulted to `true` in 1.4.2 and preserved on upgrade.

#### 2. Docker Bench for Security {#docker-bench}

**What it is.** Docker Bench for Security is an open source script based on the CIS Docker Benchmark. It evaluates the Docker daemon, its configuration files, running containers, images, and Swarm configuration against the [CIS Docker Benchmark](https://www.cisecurity.org/benchmark/docker). Rules are categorised into sections:

- Host Configuration
- Docker Daemon Configuration
- Docker Daemon Configuration Files
- Container Images and Build File
- Container Runtime
- Docker Security Operations
- Docker Swarm Configuration

Results use a different status model from OpenSCAP: instead of pass/fail, most Docker Bench rules either **pass** or emit a **warning**. There are very few hard fails.

**When it runs.** Docker Bench runs only when **both** of the following are true:

1. The Docker integration is enabled on the host (the scanner reads the same Docker socket).
2. Docker Bench is enabled on the per-host scanner toggle.

If either is off, Docker Bench is skipped.

**What it runs with.** The scanner is a third-party image, `jauderho/docker-bench-security` on Docker Hub. It is not part of the agent: the agent downloads it before the first scan and after an agent update that uses a newer image. Each agent release names one exact image by its digest, so a host never runs an image that release did not choose. The host needs access to Docker Hub for the download only.

The container runs with the host's network and process list, reads `/etc` and `/var/lib`, and has the Docker socket, which is equivalent to root on the host. It gets the socket even when the host's `policy.yaml` has `allow_docker_socket: false`, because that key only covers the agent itself. To keep Docker Bench off a host whatever PatchMon asks for, set `allow_compliance: false` in its `policy.yaml`; this also turns OpenSCAP off there.

**Default per-host state:** Docker Bench is disabled by default on every host (per 1.4.2). You must explicitly turn it on, in the host's policy or an override in **Policies**. Most hosts do not run Docker, and running Docker Bench on a host without Docker produces a long list of misleading "Docker daemon not running" failures.

Docker Bench is not available on macOS. The toggle is hidden for Macs and a Docker Bench scan request for a Mac is refused with "docker-bench scanner is not supported on macOS".

#### 3. NIST mSCP: macOS benchmarks

**What it is.** On macOS the agent evaluates the host against the NIST macOS Security Compliance Project (mSCP) baselines instead of OpenSCAP. The mSCP rules are built into the macOS agent, one bundle per macOS version (13 Ventura to 27), so there is no scanner to install and no SSG content: **Install Scanner** and **Upgrade SSG** are refused for Macs, and new content arrives with agent updates. the **OpenSCAP content** window of the Compliance page says so, and each Mac shows its **mSCP content** release on Host Detail.

**Profiles.** `cis_lvl1` (**CIS Level 1 (via NIST mSCP mapping)**, the default), `cis_lvl2` (**CIS Level 2 (via NIST mSCP mapping)**), `800-53r5_low`, `800-53r5_moderate`, `800-53r5_high`, `800-171`, `cmmc_lvl1`, `cmmc_lvl2` and `disa_stig`. The CIS profiles come from mSCP's mapping of its rules to the CIS Benchmarks; they are not a CIS-certified assessment. Each rule's description lists its CIS, NIST 800-53r5 and DISA STIG references.

**Statuses.** Besides pass and fail, mSCP results use **warn** for a setting that is on but not enforced by a configuration profile. The rule's finding reads "On, but not enforced by a configuration profile". The Mac is compliant today, but a user could switch the setting off; enforce it with a profile from your MDM to turn it into a pass. Per-user rules are **not applicable** when nobody is logged in at the Mac's screen during the scan, and rules for the other CPU architecture are not applicable too. Warn counts against the score.

**Report-only.** There is no remediation for mSCP rules in this release. The **Remediate** action is refused with "Remediation is not supported for macOS in this release", and in-scan remediation is ignored for Macs. Rule Detail and the bulk scan modal say "macOS (mSCP) results are report-only. Apply fixes with a configuration profile or on the Mac itself." Each failed rule still shows mSCP's fix text.

**Default per-host state:** mSCP uses the same `compliance_openscap_enabled` flag as OpenSCAP, so it is on whenever compliance is on for the Mac. The Operator Guide section *Compliance on macOS* covers supported macOS versions, how checks run and Full Disk Access.

**Scanner information.** A Mac's integration status reports a `mscp` component (`ready` or `failed`) instead of `openscap`, and its scanner information carries `mscp_available`, `mscp_version` (the mSCP release, for example `tahoe_rev3`) and `mscp_os` (for example `macOS 26.6`), alongside `available_profiles` with the baselines above. Scans submitted by a Mac have `profile_type` `mscp`, and `mscp` is accepted wherever the compliance API takes a `profile_type` (for example `POST /api/v1/compliance/trigger/{hostId}` and the rule and dashboard filters). The dashboard's `profile_type_stats` and scan-age breakdowns include an `mscp` entry, and dashboard host rows carry `os_type` and `is_macos`.

#### 4. Windows Server baseline: Windows Server 2016 to 2025

**What it is.** On Windows Server the agent checks the server against Microsoft's Azure security baseline: registry settings, audit policy, user rights, and password and lockout policy. The rules are built into the Windows agent, so there is nothing to install and nothing is downloaded. It covers Windows Server 2016, 2019, 2022 and 2025. Windows 10 and 11 and older servers are not covered, and their Compliance tab says so.

We tested the scanner on Windows Server 2016, 2019, 2022 and 2025 with Desktop Experience, and on a French Windows Server 2022. We have not tested it on Server Core, on multi-session editions, on Windows Server 2019 as a domain controller, on Windows Server 2022 as a domain member, on servers that run Bitdefender, or with Defender attack surface reduction rules set by Group Policy.

**One profile, three roles.** There is one profile, **Windows Server baseline (adapted from Microsoft Azure)**. The agent works out whether the server is a domain controller, a domain member or not in a domain, and uses the rules for that role. The Compliance tab shows the result under **Checked as**. Depending on the version and role, that is between 200 and 370 rules.

**What is compared.** User rights, audit policy, and password and lockout policy are read from the server's own security export. Everything else is a registry value, and many of those are Group Policy values: they only exist when a policy sets them. A server that has the safe setting by default, or set locally in another place, such as a firewall that is simply on, can therefore still fail the rule. Each result shows what was found and what the baseline expects. For the built-in administrator and guest accounts it only shows whether they were renamed, not the new name.

**Statuses.** A rule passes or fails. A setting that is not configured at all counts as a failure unless the baseline allows it. A setting the agent could not read is an **error**, never a pass; errors lower the score, as on the other platforms. A few Server 2025 rules about the lowest TLS version are skipped, because the agent cannot read those settings yet. On a Windows installed in another language than English, the rule about renaming the guest account is skipped too.

**This is not a CIS assessment.** The rules and expected values are adapted from Microsoft's, so the score cannot be compared with a CIS score or with Microsoft's own result. Microsoft does not endorse PatchMon or this adaptation.

**Report-only.** The agent never changes a setting: the server refuses to remediate a single rule, and a scan started with `enable_remediation` runs as a normal scan. Change the setting in Group Policy, or on the server itself if it is not in a domain, then scan again.

**Default per-host state:** Windows uses the same `compliance_openscap_enabled` flag as OpenSCAP, so scanning is on whenever compliance is on for the server.

**Docker Bench.** With the Docker integration and Docker Bench both switched on, Docker Bench runs beside the baseline, with its own result. If it is switched on for a host without Docker, a scan of all profiles is refused; switch it off for that host.

**Older agents.** An agent that does not know this scanner has to be updated first. Until then the Compliance tab says so and scans are refused.

---

### Per-Host Scanner Configuration

Every host that has compliance enabled exposes four compliance-related fields, manageable from **Host Policies** (mode and scanners), and shown on the host's **Policy** tab:

| Field | Values | Meaning |
|---|---|---|
| `compliance_mode` | `disabled`, `on-demand`, `enabled` | Overall compliance switch for this host. `disabled` means the agent does not run any scanner. `on-demand` means scans run only when manually triggered. `enabled` means scans run on the fleet-wide `compliance_scan_interval`. |
| `compliance_openscap_enabled` | `true` / `false` | Whether OpenSCAP runs on this host (NIST mSCP on a Mac, Microsoft's Azure security baseline on Windows Server). Default `true`. |
| `compliance_docker_bench_enabled` | `true` / `false` | Whether Docker Bench runs on this host. Default `false`. |
| `compliance_default_profile_id` | profile ID or null | The profile preselected under **Profile** on the host's Compliance tab. It does not change scheduled scans. Set through the API only. |

Mode and scanner changes wait as pending configuration until someone clicks **Apply**. A connected agent then gets them at once, an offline one when it next connects.

#### Mode: disabled vs on-demand vs enabled

- **Disabled**: nothing runs on this host. The scanner integration is marked off and the Compliance UI shows "Disabled" in the Mode column.
- **On-demand**: the scheduled-scan path is disabled but manual **Run Scan** buttons still work. Use this when you only want to scan on investigation.
- **Enabled**: the agent runs scheduled scans at the interval set in its [host policy](#host-policies), **Compliance scan interval** under **Integrations** (default 24 hours, from 1 hour to 7 days).

A host that enrols itself with an auto-enrolment token starts with the mode of the policy that applies to it: the policy of the token's host group, or the Default policy. A host added with **Add Host** does the same with the groups you pick: the wizard's **Compliance** switch shows what their policy gives. If you touch the switch, your choice counts instead of the Default policy and is kept in the host's override: on means Scheduled, off means Off. When the policy of a group you picked sets the mode, that policy decides and the switch is locked.

---

### SSG Content Is Bundled in the Server Binary

This is one of the most important architectural changes in 2.0 for compliance.

Agents get their SCAP Security Guide (SSG) content from your PatchMon server, never from the internet.

In 2.0, SSG and CIS benchmarking content is **bundled into the server image at build time** and served from a single `SSG_CONTENT_DIR` on the server. Agents now fetch content from the server itself, via two new endpoints:

- `GET /api/v1/compliance/ssg-version`, returns the SSG version string and the list of `ssg-*-ds.xml` files available.
- `GET /api/v1/compliance/ssg-content/{filename}`, streams a specific datastream file to the agent.

Both endpoints accept agent API-key authentication.

#### What this means operationally

- **No external network calls for OpenSCAP at scan time.** The server is the only place an agent gets SSG content from. Agents never contact `github.com` for it under any circumstance, so air-gapped fleets need nothing beyond the server access they already had for heartbeats. Docker Bench is different: it pulls its image from Docker Hub.
- **One SSG version across the fleet.** Every agent gets the same content bundle. The **Hosts** tab of the Compliance page shows the active version as **OpenSCAP content**; click it for the list of content files.
- **Version-pinned scanning.** Because the image ships with the content, upgrading the server is the way to get new SSG rules. Hosts pick the new version up automatically on the daily content check, and you can push it to a single host sooner with the API call described under "Upgrading SSG content on a host".
- **A server with no content fails loudly.** If the content directory is empty, for example because a volume was mounted over it, the server logs a warning at startup, the Compliance page shows **OpenSCAP content: none on the server**, and agents are told so explicitly rather than quietly falling back to some other source.

#### Where to see the active version

Click **OpenSCAP content** on the **Hosts** tab of the Compliance page to see:

- The SSG version string (e.g. `0.1.77`).
- The number of content files bundled.
- A collapsible list of every `ssg-*-ds.xml` filename.
- The table of supported OSes and their profiles.

---

### Where Compliance Lives in the UI

There are three ways in:

1. **Compliance** (top-level sidebar): the fleet-wide view. Three tabs: Hosts (per-host table with scan controls, the tab it opens on), Scan Results (drill into rules) and History (chronological scan list). The mode and the scan interval are set in [host policies](#host-policies). **Refresh** at the top right reloads the figures, the running scans and the open tab. The compliance overview charts are on the **Dashboard → Compliance** tab.
2. **Hosts → select a host → Compliance tab**: per-host drill-down with the same scan controls, latest scan summary, and rule breakdown by status, severity and section.
3. **Dashboard → Compliance cards**: the main PatchMon dashboard includes a compliance summary card that deep-links into the Compliance page with the relevant filter applied.

The top of every compliance view has five status cards: Total hosts, Compliant, Warning, Critical, Never scanned. Clicking "Never scanned" filters the Hosts tab to just the never-scanned subset so you can fix coverage gaps.

The Hosts tab lists the hosts that have compliance scanning turned on. Hosts with it off are left out, and the tab says how many: "2 hosts are not listed because compliance scanning is off for them", with **Show never-scanned hosts**. When no host has compliance scanning on, the tab says **Compliance scanning is off** instead of showing an empty table. Compliance scanning is turned on in a host policy's **Integrations** section (**Compliance scanning**) or in a host override, under **Host Policies**, and reaches the hosts when the change is applied. Users with both `can_manage_policies` and `can_manage_hosts` also get an **Open Host Policies** link there (**Turn it on in Host Policies** beside the count). On a phone the hosts are shown as cards with the status, last activity, passed, failed and skipped counts, mode, scanners and the Run button.

---

### What a Scan Looks Like End-to-End

A typical ad-hoc scan flows like this:

1. An operator clicks **Run Scan** on a host (either from the Compliance Hosts tab or from the Host Detail page).
2. The browser calls `POST /compliance/trigger/{hostId}`. If a scan is already queued or running on the host, whoever started it, the server returns `409` with "A scan is already queued or running on this host. Cancel it to start another one at once." and changes nothing. You can cancel it on the **Hosts** tab of the Compliance page. A scan that never answers stops counting 45 minutes after it started; the next request then ends it as **Failed** with "The agent sent no result within 45 minutes". Otherwise the server clears any stale "cancel" flag for this host in Redis, enqueues a `run_scan` task on the `compliance` asynq queue, records in the database that the host has a scan queued (this record is what keeps the queued scan listed after a reload; it is removed when the scan starts, is cancelled or gives up), and returns the job ID.
3. The task dequeues and sends a `run_scan` WebSocket command to the agent. The server updates the `compliance_scans` record to `running` status as soon as the agent confirms receipt.
4. The agent runs one or both scanners in sequence. OpenSCAP calls `oscap xccdf eval` against the SSG datastream; Docker Bench runs the `jauderho/docker-bench-security` image in a container (see [Docker Bench for Security](#docker-bench)).
5. Each sub-scan produces structured rule results. The agent batches them into a `CompliancePayload` and submits via `POST /api/v1/compliance/scans`.
6. The server's `ReceiveScans` handler validates API credentials, applies a 10-requests-per-minute rate limit, and writes the scan + results into the database in a single transaction. It honours the per-host `openscap_enabled` and `docker_bench_enabled` flags on the server side too, so accidental submissions from a scanner the host has disabled are rejected.
7. On success, the server emits a `compliance_scan_completed` notification event (with per-profile summaries) and, if any scan errored, a separate `compliance_scan_failed` event. When every scan in the submission errored, only `compliance_scan_failed` is emitted. A scan that evaluated no rules at all is stored as failed with the message "No rules available for this OS", and each new submission replaces the host's previous completed or failed scan for that profile.
8. The UI's active-scan poll sees the row disappear from the `active_scans` endpoint, shows a toast "Compliance scan completed", and the dashboard refetches.

Scheduled scans are started by the agent itself, at the scan interval. They do not appear in **Scans in Progress**; the result appears when the agent uploads it.

---

### Stuck Scans and Auto-Cleanup

The agent gives each scan run 25 minutes. A run that takes longer is stopped and recorded as **Failed**.

If an agent stops during a scan, for example because its host restarted or ran out of memory, the scan is lost. When the agent connects again, the server marks the scan as **Failed** with "The agent stopped during the scan", and you can start another one at once. A scan that goes on while only the connection is lost is not affected. This needs an agent and a server of version 2.2.0 or later.

Otherwise, if an agent never reports back, the scan stays **Running** on the server. An hourly job marks scans running for more than 3 hours as **Failed** with "Scan terminated automatically after running for more than 3 hours". `GET /api/v1/compliance/scans/stalled` lists them; the web UI has no view for it.

---

### Related Documentation

- [Running Compliance Scans](#running-compliance-scans): triggering scans, bulk scan modal, cancelling, handling stuck scans.
- [Results and Remediation](#results-and-remediation): reading the dashboard, drilling into host detail and rule detail, auto-remediation.
- Docker Monitoring: Docker integration prerequisite for Docker Bench.
- Managing the PatchMon Agent: Apply Pending Config flow used to push compliance toggles to agents.
- Release Notes - 1.4.0: the release that introduced compliance scanning.
- Release Notes - 1.4.2: per-host scanner toggles, scan cancel, 3h auto-cleanup.
- Release Notes - 2.0.0: bundled SSG content and the rewrite.

---

## Chapter 15: Running Compliance Scans {#running-compliance-scans}

This page covers how to trigger a compliance scan, watch it progress, cancel it if needed, and set up scheduled scans across the fleet. All actions are from the web UI; everything runs against a logged-in session.

You need `can_manage_compliance` to trigger, cancel, or install scanners; `can_view_reports` to watch progress without changing anything; and `can_manage_hosts` to change per-host compliance mode or scanner toggles.

---

### Three Ways to Start a Scan

| Entry point | Best for | Scope |
|---|---|---|
| **Host Detail → Compliance → Run scan now** | Investigating a single host | 1 host, "all profiles" (whatever scanners are enabled for that host) |
| **Compliance → Hosts tab → green Play button** | Re-scanning a specific host from the fleet view | 1 host, "all profiles" |
| **Scheduled, via the fleet interval** | Ongoing coverage across hosts where compliance mode is `enabled` | Every host with mode=`enabled`, runs periodically |

Scans of many hosts at once can be started through the API. See [Bulk Scans](#bulk-scans-across-the-fleet) below.

---

### Triggering a Scan on One Host

#### From the Host Detail page

1. Open **Hosts → *select the host* → Compliance** tab.
2. Under **Profile**, keep the suggested profile or choose another, for example `level2_server`, or **All Profiles** to run every scanner enabled for this host. The browser remembers the profile you pick for each host.
3. Click **Run scan now**. If the agent is offline the button reads **Queue scan for when agent is online**. The queued scan is dropped if the agent stays offline for about 30 minutes.
4. The UI calls `POST /api/v1/compliance/trigger/{hostId}`. The response includes a `jobId` you can match with the server logs if needed.

**Run Scan** on the Compliance host page (**Compliance** → host name) starts a scan with every enabled scanner. There the host must be connected.

### From the Compliance Hosts tab

1. Open **Compliance** → **Hosts** tab. You see a table of every compliance-enabled host.
2. Click the green Play button in the **Run** column for the host you want to scan. This has exactly the same effect as **Run Scan** on Host Detail, with `profile_type=all`.
3. Watch the row turn blue: the **Last activity** column shows an animated "OpenSCAP" / "Docker Bench" / "Scanning…" label while the scan is in progress.

If the host's agent is offline, the scan is queued rather than started. The toast reads "Scan queued. *host* is offline; it will start when the agent reconnects.", and the row shows **Queued, host offline**. The server tries once a minute for about 30 minutes. If the agent reconnects in that time, the scan begins; if not, the queued scan is dropped and you have to click **Run** again. The queued scan is kept on the server, so the row still shows it after you reload the page or open Compliance in another browser, with the cancel button in place of **Run**. Clicking **Run** again for a host that already has a scan queued or running queues nothing; a notice says a scan is already queued or running, and the row shows it. On the dashboard's **Scans in Progress** card the scan reads "Queued *time ago*, waiting for the host". The trigger response (`POST /api/v1/compliance/trigger/{hostId}`) carries `agentConnected`, `false` when the scan was only queued.

The Play button turns into a red **StopCircle** button when the scan is active. Click it to cancel. See [Cancelling a Scan](#cancelling-a-scan) below.

---

### Watching Scan Progress

There is no live log stream for compliance scans (unlike patch runs). Instead, the UI relies on **active-scan polling**.

#### The active-scans widget

On the **Dashboard → Compliance** tab, when any scan is running, a blue **Scans in Progress** card appears with a spinner. Each running scan is shown as a pill with:

- Host name (link to Compliance Host Detail).
- Profile type badge (OpenSCAP or Docker Bench) and started-at timestamp.
- Connection indicator (green Wi-Fi icon if the agent is connected, red if not).

The list also appears inline above the hosts table and refetches via `GET /api/v1/compliance/scans/active` every **30 seconds** while scans are active, and every **2 minutes** when idle. The dashboard uses the same cadence.

#### The pending-scans window

Between the moment you click Run Scan and the moment the agent updates the DB row to `running`, there's a few-second gap where the scan exists as an asynq task but not yet as a database row. The UI bridges this with **pendingScans** state: the just-triggered host shows up in the active-scans widget with a "Triggering…" status immediately, and is replaced by the server's entry once it lands (or removed after 60 seconds if no corresponding scan shows up). The server lists a scan that is still waiting in the queue, including one waiting for an offline agent, as `queued` with `connected: false`, so the queued state does not depend on this page state.

#### Completion notifications

When an active scan disappears from the `/compliance/scans/active` response and the host has no other scan listed, the UI compares against the previous poll's active-scan set and shows a success toast:

- "Compliance scan completed" for a generic completion.
- "Scan completed for *host name*" for a tracked pending scan.

The dashboard and the history tab refetch automatically at this point.

#### Per-rule progress during scanner install

If the host doesn't have OpenSCAP or the CIS benchmark content installed yet, the first action is usually to install the scanner, which has its own progress model. See [Installing the Scanner](#installing-the-scanner) below.

---

### Cancelling a Scan

A scan can be cancelled while it is running. Unlike patch runs, there is no "Stop Run" confirmation modal. Cancel is a one-click action. A scan without remediation only reads, so interrupting it is safe.

#### From the Hosts tab

1. On the **Hosts** tab, find the row with the blue "Scanning…" indicator.
2. Click the red **StopCircle** button in the **Run** column. The UI calls `POST /api/v1/compliance/cancel/{hostId}`.
3. A toast confirms "Scan cancelled for *host*", and the scan leaves **Scans in Progress** straight away.

#### What cancel actually does

The `CancelScan` handler on the server does four things:

1. **Removes any queued `run_scan` task from asynq**, so a scan that hasn't yet reached the agent won't start.
2. **Sets a `compliance_scan_cancel` flag in Redis** for this host, so if the worker picks up the task between DeleteTask and the agent message, the worker sees the cancel flag and skips execution.
3. **Marks the host's running scan records as cancelled**, so the dashboard stops showing them as running without waiting for the agent. They appear in the **History** tab with the status **Cancelled**.
4. **Sends a `compliance_scan_cancel` WebSocket message to the agent**, so an already-running scan is interrupted at the process level.

If the agent is connected and busy scanning, it receives the cancel, terminates the OpenSCAP / Docker Bench subprocess and uploads nothing, so a cancelled scan does not also appear as a failed scan or raise a scan-failed alert. A cancel that arrives while the scan is still waiting to start on the agent stops it before it begins. If the scan had already finished and its results reach the server after the cancel, they are kept as a normal completed scan.

If the agent is offline, or the server cannot deliver the message, the scan records are still marked cancelled and the toast warns that the agent could not be reached and may still finish the scan. A queued scan won't run when the agent reconnects, because the task has already been removed from the queue.

Cancel is idempotent. Calling it on a host with no active scan still returns success.

---

### Scheduled Scans

Scheduled scans are the "set and forget" path. Every host with `compliance_mode=enabled` gets a scan on the fleet-wide interval, no operator intervention required.

#### Fleet-wide defaults

Set in **Host Policies**, in the **Integrations** section of the Default policy, of any other policy, or of one host's override:

- **Compliance scanning**: **Off**, **On demand** (scans only when you start one) or **Scheduled**.
- **Compliance scan interval**: how often a host in **Scheduled** mode scans, in minutes, from 60 to 10080 (7 days). Where no policy sets it, hosts scan every 1440 minutes (a day).

Changing either needs `can_manage_policies` and `can_manage_hosts`. A new mode waits for **Apply**. A new interval needs no **Apply**. Agents that scan on a schedule get it by themselves in the background: up to ten within a minute or so, more than that spread over up to an hour so that they do not all scan together, and agents that are offline after they connect again. An agent starts counting again when it receives an interval, so its next scan comes one full interval later. That is why a change that leaves a host's interval as it was sends nothing, and an agent is told again by itself only when it may have lost the interval: once if its connection ended shortly after the message, and when it was reinstalled or its compliance scanning was just set to **Scheduled**.

The host's **Policy** tab says when its agent does not have the policy's interval yet, and which one it was last told. **Send now** there sends it at once (`can_manage_hosts`). When the agent has it and the host scans on a schedule, **Send again** beside **Compliance scan interval** is there instead and sends it once more, for example after someone changed the agent's `config.yml`. Either one also applies the host's other pending changes, and the host's next scan then comes one full interval later. **Apply** on the host sends the interval only when the agent was not yet told it. Through the API, **Send again** is `POST /hosts/{id}/integrations/apply-pending-config?resend_scan_interval=true`.

**After an upgrade.** These settings used to be on the **Settings** tab of the Compliance page. The Default policy takes them over: Disabled becomes **Off**, On-Demand becomes **On demand**, Enabled becomes **Scheduled**, and the interval stays the same. A value the Default policy already had is kept. The upgrade sends nothing to agents, so an interval set by hand in an agent's `config.yml` (`scan_interval` under `integrations.compliance`) stays until the policy's interval changes or you use **Send again** on the host's **Policy** tab. No host scans differently: a host that no policy gave a mode, and whose mode differs from the Default policy's, keeps its own in its host override. Set it to **Inherit** there to let the host follow its policy.

The old fields `default_compliance_mode` and `compliance_scan_interval` of `PATCH /settings` still work and now change the Default policy, so a new mode also applies, after **Apply**, to existing hosts that follow it. Changing them needs `can_manage_hosts` as well as `can_manage_settings`.

#### Per-host mode overrides

The default is advisory; every host has its own `compliance_mode`. To change it:

1. Open **Policies** and set the compliance mode in the host's policy, or in an override for this host.
2. Pick **Off**, **On demand** or **Scheduled**.
3. The change is queued as **pending config**; click **Apply** on the host to send it. An offline agent gets it on its next check-in.

The Compliance page's Hosts tab shows the current mode in the **Mode** column (`Disabled`, `On-demand`, `Scheduled`).

#### Per-host scanner toggles

On the same Integrations → Compliance panel you'll find two checkboxes:

- **OpenSCAP**: default `on`. Tick to have the agent run OpenSCAP CIS scans during each scheduled and on-demand scan.
- **Docker Bench**: default `off`. Tick only for hosts that actually run Docker and where the Docker integration is enabled.

The **Scanners** column of the Hosts tab shows which integrations are on for the host, not these two switches.

#### Default profile

The default profile is only the one preselected under **Profile** on the host's **Compliance** tab, and it is set through the API. Scheduled scans and **All Profiles** scans always run CIS Level 1 Server (CIS Level 1 on a Mac, the Windows Server baseline on Windows Server). To scan against another profile, choose it under **Profile** and click **Run scan now**.

On a Mac the list holds the NIST mSCP baselines instead, and a scan with no profile runs `cis_lvl1` (**CIS Level 1 (via NIST mSCP mapping)**). Until the Mac has reported its profiles, the picker offers CIS Level 1, CIS Level 2 and NIST 800-53r5 Moderate. On Windows Server the list holds one profile, Microsoft's Azure security baseline.

---

### Bulk Scans Across the Fleet

There is no bulk scan button in the web UI in this release. `POST /api/v1/compliance/trigger/bulk` with `{"hostIds": ["..."]}` queues a scan with every enabled scanner on each host. A profile or remediation option in the request is ignored. The reply gives `enqueued`, `skipped` and, for hosts it refused, `errors`.

Hosts that are offline are still queued. The server retries each offline host's scan once a minute for up to 30 minutes, and runs it straight away when the agent reconnects. If the agent stays offline past that, the job is recorded as failed and the host can be scanned again at any time.

---

### Installing the Scanner

Compliance scanning on a host needs OpenSCAP (`oscap` binary) installed and the SSG content available locally. The first time you enable compliance on a host, the scanner usually isn't there yet. PatchMon handles this with an install job.

Hosts in `Enabled` mode with OpenSCAP ticked, on Debian, Ubuntu, RHEL-family or SUSE, also get one automatic install attempt when the agent starts and reports that OpenSCAP is missing, provided no install has ever been run or cancelled for that host. This covers hosts added with compliance already enabled. `On-Demand` hosts, which includes auto-enrolled hosts by default, are never installed automatically; use the steps below.

1. Enable **compliance mode** on the host (set to `On-Demand` or `Enabled`) with OpenSCAP ticked, and click **Apply**.
2. The agent saves the new settings and restarts. The server also queues an install job whenever the applied settings leave compliance on with OpenSCAP ticked and the host has not reported a working OpenSCAP scanner: compliance or OpenSCAP has just been switched on, the host was switched from `On-Demand` to `Enabled` without a scanner, or an earlier install failed. No job is queued if an install is already running or the host last reported OpenSCAP as working. Ticking only Docker Bench does not queue an install; use **Install Scanner** for that. The job starts as soon as the agent has restarted and reconnected (or after 30 seconds at the latest), and the Compliance tab shows it as waiting until then. Hosts whose package manager can't install OpenSCAP (Windows, FreeBSD, Alpine and Arch) are skipped.
3. If the agent is not connected yet, the install job waits and retries every 30 seconds, up to twice, and runs straight away when the agent reconnects. While it waits, the host's queue shows it as delayed. If the agent still hasn't connected, it reports a failure. If it fails, click **Install Scanner** (or **Retry install**) on the Host Detail Compliance tab. The UI calls `POST /api/v1/compliance/install-scanner/{hostId}`, which returns `409` while an install is already running on the host; cancel that install first to start another. Clicking **Apply** on the host's integration settings also queues the install again while the scanner is not ready.
4. Either way the server enqueues an install task, and the worker sends an install message to the agent.
5. The agent installs the OpenSCAP scanner with the host's own package manager, then downloads SSG content from the server via `GET /api/v1/compliance/ssg-content/{filename}`. Progress events are reported back to Redis and surfaced in the UI via `GET /compliance/install-job/{hostId}`, which returns the current state plus a per-step message and progress percent. The states are `none` (no install has been requested), `waiting`, `active`, `completed`, `failed`, and `unknown` when the job can no longer be found. The state stays `active` until the agent reports its final step; if it hasn't reported within 20 minutes, the state becomes `failed`. The install job itself ends as soon as the command is sent. Its history entry stays active until the agent reports its final step, and an hourly clean-up marks it failed when the agent has not reported within 20 minutes. A `failed` state also carries an `error` field with the reason. While the install job is waiting or running, the host's compliance status reads **Installing**, even if the restarted agent briefly reports the scanner as missing; the agent's own report is returned in `reported_status`.
6. When the install completes, the Run Scan button becomes active.

The scanner package name is not the same on every release, so the agent asks the archive which one it has rather than assuming. Debian 12 and newer, and Ubuntu 24.04 and newer, provide `openscap-scanner` plus `openscap-common`; Debian 10 and Ubuntu 22.04 provide `libopenscap8` instead. RHEL-family hosts use `openscap-scanner` and SUSE hosts use `openscap-utils`.

Content is handled separately from the scanner, and a host that gets one without the other is not a failure. Ubuntu's own `ssg-debderived` package only carries datastreams for earlier Ubuntu releases (on Ubuntu 26.04 it ships the 22.04 and 24.04 files), so the datastream for the running Ubuntu release comes from the PatchMon server. The install only fails outright when the host ends up with no working `oscap` binary.

Install can be cancelled mid-flight from the same UI via `POST /api/v1/compliance/install-scanner/{hostId}/cancel`. Its history entry then reads "Cancelled by user", and a new install can be started straight away. An agent that has already begun finishes the packages it is installing.

#### Platforms where the scanner cannot be installed

Some supported PatchMon hosts cannot run compliance scanning at all, because the platform publishes no OpenSCAP package, no SCAP content, or neither. On most of these the install reports the reason in plain terms. The exception is Amazon Linux 2, where the failure surfaces as raw `yum` output:

| Platform | Reason |
|----------|--------|
| Debian 11 (bullseye) | OpenSCAP was removed from the archive before bullseye released, so no package provides `oscap` |
| Amazon Linux 2 | The amzn2 repositories carry neither `openscap-scanner` nor `scap-security-guide` |
| Alpine Linux | No SCAP datastream is published for Alpine, so a scanner would have nothing to scan against |
| Arch Linux | OpenSCAP is available only from the AUR, and no datastream is published |
| FreeBSD | No OpenSCAP port and no datastream |

macOS is not in this table because it needs no install: its NIST mSCP scanner is built into the agent, and **Install Scanner** is refused for Macs with "macOS hosts need no scanner install: mSCP checks are built into the agent".

Windows is not in this table either: its scanner is built into the agent, and **Install Scanner** is refused with "Windows hosts need no scanner install: the checks are built into the agent".

Everything else in the supported matrix can install the scanner: Debian 10, 12, 13 and 14, Ubuntu 22.04 and 24.04, the RHEL family (Rocky, AlmaLinux, CentOS Stream, Oracle Linux, Fedora, Amazon Linux 2023), and openSUSE.

Ubuntu 26.04 also installs, but has no scannable profile until upstream publishes one (see the supported operating systems table above).

On Debian 10 the install succeeds but the results are not useful. PatchMon ships no Debian 10 datastream, so the host falls back to the very old content in buster's own `ssg-debian` package, and every rule comes back as "not applicable" because the content targets an earlier Debian release. Treat compliance scanning on Debian 10 as unavailable in practice.

If the status panel shows **Partial Installation**, some scanners are present and others are not. A common case is a host running Docker, where Docker Bench is ready but OpenSCAP is missing, so scans return Docker Bench results only and the scanner panel reports "No SCAP content found". The same button appears in that state, labelled **Retry install**, and installs whatever is missing.

#### Upgrading SSG content on a host

When the server is upgraded to a newer PatchMon version with newer bundled SSG content, existing hosts may still have older content cached locally.

You do not normally need to do anything. The server compares each compliance-enabled host's reported SSG version with the version bundled on the server and pushes an upgrade to any host that is behind. It does this when the host's agent connects (30 to 90 seconds after), at server startup, and once a day, so after a server upgrade the fleet normally converges within minutes. A host must have the OpenSCAP scanner installed to be included.

On the host's **Compliance** tab, **SSG content on this host** is the version the agent last reported; "(synced from PatchMon)" means it came from this server rather than the OS package. When it is older than the server's copy, the tab also shows **SSG bundled on server** and a warning.

To push it to one host sooner:

1. Call `POST /api/v1/compliance/upgrade-ssg/{hostId}` (requires the `can_manage_compliance` permission). The server enqueues an `ssg_upgrade` task and the agent downloads the current `ssg-*-ds.xml` for its OS from the server. If an upgrade for that host is already waiting or running, the reply says "SSG upgrade already queued" and gives that job's `jobId`; an earlier upgrade that failed does not block a new one.
2. Poll `GET /api/v1/compliance/ssg-upgrade-job/{hostId}` for `waiting`, `active`, or `completed` with a message.

Re-running **Install Scanner** from Host Detail also re-syncs content from the server as part of the install.

The **Hosts** tab of the Compliance page always shows the server's own SSG version: **OpenSCAP content: SSG *x.y.z***. That is what the server offers to hosts, not what any one host has installed.

---

### Handling Stuck Scans

If an agent stops during a scan, for example because its host restarted or ran out of memory, the scan is lost. When the agent connects again, the server marks the scan as **Failed** with "The agent stopped during the scan", and you can start another one at once. A scan that goes on while only the connection is lost is not affected. This needs an agent and a server of version 2.2.0 or later.

Otherwise, if an agent never reports back, the scan stays **Running** on the server. An hourly job marks scans running for more than 3 hours as **Failed** with "Scan terminated automatically after running for more than 3 hours". `GET /api/v1/compliance/scans/stalled` lists them; the web UI has no view for it.

#### Why a scan might legitimately stall

- The agent crashed mid-scan and has not connected again, or it is older than 2.2.0.
- The agent lost network connectivity mid-scan. Results were generated but not submitted before the 3 hours had passed.

#### What the operator should do

If a scan was cleaned up automatically and you need results:

1. Check agent health (`sudo patchmon-agent diagnostics` on the host, or review the host's recent logs from the Host Detail page).
2. If the agent is healthy, start the scan again from the host's Compliance tab or the Compliance Hosts tab.


---

### Rate Limits

Agent-side submission of scan results is rate-limited to **10 submissions per minute per host** at `POST /api/v1/compliance/scans`. Legitimate use never hits this: a host only submits once per scan. The limit exists to contain a misbehaving agent that tries to re-submit results in a loop.

Server-side scan triggers are not individually rate-limited beyond the general-auth rate limits you configure for the API, but asynq's worker pool naturally paces execution: a fleet-wide "scan everything now" will queue 100+ tasks and work through them at a sensible rate.

---

### Related Documentation

- [Compliance Overview](#compliance-overview): availability, permissions, scanner architecture, bundled SSG content.
- [Results and Remediation](#results-and-remediation): what to do with scan results once they land.
- Docker Monitoring: the Docker integration you need for Docker Bench scans.
- Managing the PatchMon Agent: diagnostics and the Apply Pending Config flow used to push compliance settings.

---

## Chapter 16: Compliance Results and Remediation {#results-and-remediation}

Once a compliance scan completes, results appear in three layers of the web UI: the fleet-wide **dashboard**, the per-host **Compliance tab**, and the per-rule **Rule Detail** page. This page walks through each layer in operator terms, then covers the optional auto-remediation paths.

You need `can_view_reports` to see any of this; `can_manage_compliance` to trigger remediation.

---

### Fleet-Wide Dashboard

The fleet-wide compliance dashboard is the **Compliance** tab on the main **Dashboard** (`/?tab=compliance`). The **Compliance** page itself opens on its **Hosts** tab. The dashboard tab is designed to answer "how is my overall compliance posture, and where do I look first?" in a single glance.

#### The five summary cards

Across the top of the Dashboard's Compliance tab and of every Compliance page view sit five identical cards:

| Card | What it counts | Derived from |
|---|---|---|
| Total hosts | `total_hosts + unscanned`: every host with compliance visibility, scanned or not | `summary.total_hosts` + `summary.unscanned` |
| Compliant | Hosts whose latest scans all score **≥ 80%** | `summary.hosts_compliant` |
| Warning | Hosts whose worst latest scan scores between **60% and 79%**, or scores lower but has **no failed rules** | `summary.hosts_warning` |
| Critical | Hosts with a latest scan scoring **< 60%** that has **at least one failed rule** | `summary.hosts_critical` |
| Never scanned | Hosts without a completed scan | `summary.unscanned` |

A host is placed by its worst scan, so a host with a compliant OpenSCAP scan and a low Docker Bench scan counts as Warning or Critical. Warnings lower the score but never make a host Critical on their own: a Docker Bench scan that reports only warnings is counted as Warning, however low its score. The **Hosts** tab uses the same rule: each row's status icon and its Passed, Failed and Skipped counts come from that worst scan, and hovering the icon names it. Clicking a count opens **Scan Results** for that host; on a host that runs both OpenSCAP and Docker Bench it also sets the tab's **Scan Type** filter to the worst scan's type, which you can change back to **All Scan Types**. The Passed, Failed and Skipped cards on a host's **Compliance** tab do the same for the scan they show. **Last activity** still shows the host's most recent scan of any type.

The Never scanned card is clickable, it toggles a filter on the **Hosts** tab (from the Dashboard it opens the Hosts tab with that filter on) to show only never-scanned hosts, which is the fastest way to find coverage gaps.

Under the cards, one line states what the results cover, for example "Results cover 6 scanned hosts. 7 hosts have never been scanned, so their compliance is unknown. Most recent completed scan 10 min ago." Only hosts with a completed scan count as scanned; a host whose scans have all failed or are still running is in neither figure, so the line never claims the whole fleet.

#### Charts

The Dashboard's Compliance tab has five charts:

- **Failures by Severity**: stacked doughnut of critical / high / medium / low failed rules across the fleet. Clicking a slice deep-links into the Scan Results tab filtered to that severity.
- **Benchmark Distribution**: passed, failed and warning rules per scan type.
- **Compliance Profiles in Use**: hosts per profile.
- **Last Scan Age**: distribution of when hosts were last scanned (today / this week / this month / older).
- **Host Compliance Status**: bar chart of hosts by Compliant / Warning / Critical / Never Scanned.

All charts refetch every 2 minutes (or every 30 seconds when there's at least one active scan) so the dashboard stays useful for an operator who leaves the page open during a rollout.

---

### Hosts Tab: Per-Host Fleet View

The **Hosts** tab shows a row per compliance-enabled host. This is your work list, sort and scan from here.

| Column | What it shows |
|---|---|
| Run | Green Play button (trigger scan) or red Stop button (cancel scan). |
| Host name | Friendly name (clickable, opens Compliance Host Detail). |
| Status | Shield icon colour-coded: green ≥80%, yellow 60-79%, red <60%, grey never-scanned. |
| Last activity | Friendly date of last scan and activity label ("Scan", or "Scanning…" while active). |
| Passed / Failed / Skipped | Click the count to deep-link into the Scan Results tab, filtered by this host and that status. |
| Scanner status | `Scanned`, `Enabled`, or `-`; whether the agent has actually produced a scan, has the scanner enabled without results, or has no scanner integration active. |
| Mode | `Scheduled`, `On-demand`, or `Disabled`: this host's `compliance_mode`. |
| Scanners | Which integrations are on for the host: `OpenSCAP`, `Docker`, `OpenSCAP, Docker`, or `-`. Macs show `mSCP` in place of `OpenSCAP`, and Windows hosts show `Windows baseline`. The column does not show whether a single scanner is switched off. |

Clicking any Passed / Failed / Skipped number pivots you straight into the Scan Results tab with the host and status filters applied, so "click the 12 Failed for hostA" gets you a filtered rule list for that host's latest scan.

The page also respects the **tableFilter** override driven by the `Never scanned` summary card, click that card and the table filters to hosts with no scan records.

---

### Scan Results Tab: Rule Drill-Down

The **Scan Results** tab (also reachable via the per-host clicks described above) is where you investigate specific rules across the fleet. It shows every rule that has been evaluated by any scanned host, with:

- **Rule title**, **rule reference** (e.g. `xccdf_org.ssgproject.content_rule_...`), **section** (CIS section number for OpenSCAP, bench section for Docker Bench).
- **Severity** badge (critical / high / medium / low / unknown).
- **Profile type** badge (OpenSCAP / Docker Bench / mSCP (macOS) / Windows baseline).
- **Hosts passed / failed / warned / total** across the fleet.

Filters above the table: status (pass / fail / warn / error / skipped), severity, profile type, specific host, and full-text search. These all push down to `GET /api/v1/compliance/rules` so the filtering is server-side and consistent with the dashboard drill-down links.

Click any rule to open **Rule Detail**.

---

### Rule Detail: Single Rule Across the Fleet

The Rule Detail page (`/compliance/rules/{ruleId}`) is what you open when you want to understand "what is this rule, why is it failing, how do I fix it, and which hosts does it affect?".

It has four sections:

#### 1. Summary cards

Four cards at the top: **Affected Hosts**, **Passing**, **Failing**, **Warnings**, counts across the fleet for the rule's latest scan per host.

#### 2. Description

The human-readable explanation from the benchmark, expanded in full. For OpenSCAP rules this is the SCAP `<Description>` element; for Docker Bench it's the rule prose from the benchmark.

#### 3. Why this failed (Rationale)

This panel reads "No rationale provided." in this release. For OpenSCAP rules the benchmark's rationale is at the end of the **Description**.

#### 4. What the fix does + Remediation

The right column contains two panels that help operators act on a failure:

- **What the fix does**: a short plain-English explanation of the remediation, derived heuristically from the remediation text (for example, "This fix will update file permissions or ownership…" when the script uses `chmod` / `chown`; "This fix will update SSH daemon configuration…" when the script touches `/etc/ssh`). This is UI scaffolding, not audit-grade. Always read the actual remediation script below.
- **Remediation**: the exact script the scanner would run. For OpenSCAP rules this is the shell fix pulled from SSG, with the benchmark's variables (password age, `umask`, history length and so on) filled in with the values of the profile the host was scanned against. Results stored by an older agent show these scripts on one line with blank values; update the agent and run a new scan to refresh them. For Docker Bench it's the benchmark-prescribed command. A **Copy** button copies the script to your clipboard so you can paste into a change ticket or runbook.

If the benchmark doesn't ship a remediation script (common for high-level "document this" rules), the panel reads "No remediation steps available."

#### 5. Affected Hosts table

Every host that has evaluated this rule shows up here with:

- Host name (click to open Compliance Host Detail).
- Status for this rule on this host (Pass / Fail / Warning / N/A / Skipped / Error).
- **Why (this host)**: either the scanner's `finding` text, or a `Current: X → Required: Y` string built from `actual` + `expected`. This is the concrete reason why *this* host failed, which is usually enough to diagnose without opening a shell.

Use this view to scope impact: "this rule fails on 14 hosts; is it the same root cause on all of them?" Sort by the status column, look for clusters of identical finding text, and fix them as a batch.

---

### Compliance Host Detail

The per-host compliance view (`/compliance/hosts/{hostId}`) is reached by clicking any host name across Compliance. Its layout:

- **Header**: at the top of the page, a back arrow (to **Compliance**), the host name, its IP address and a **Connected** / **Disconnected** pill. **Run Scan** and **View host** (which opens the full Host Detail page) are in the top header; on a phone **View host** is a link next to the pill.
- **Five cards**: Passed rules, Failed, Warning, N/A and Last scan.
- **Rule results**: the latest scan, 25 rules per page, with status and severity filters.
- **Inline rule actions**: each failed rule row has an expand button that shows the Why / Rationale / Remediation inline.

Filters on the five summary cards: click the **Passed rules** card to filter results to pass-only, click **Failed** for fail-only, etc. The card selected gets a coloured ring so you know the active filter.

---

### Auto-Remediation

There is no remediation button in the web UI in this release. These two API routes start it. They use a signed-in user's session and need `can_manage_compliance`. Both change the host.

- One rule: `POST /api/v1/compliance/remediate/{hostId}` with `{"rule_id": "<rule reference>"}`. The agent must be connected. Run a scan afterwards to check the result.
- Every failing rule: `POST /api/v1/compliance/trigger/{hostId}` with `{"profile_type": "openscap", "enable_remediation": true}`.

`allow_remediation: false` in the host's `/etc/patchmon/policy.yaml` refuses both. Docker Bench, macOS (mSCP) and Windows Server baseline rules cannot be remediated.

> **Warning:** Some OpenSCAP remediation scripts are destructive. They can change SSH configuration, disable protocols, modify PAM settings, or set kernel parameters that break unrelated tooling. Always test in-scan remediation on a non-production host before rolling it across the fleet. Remediating one rule at a time is safer, because you can read its script first.

---

### Trends Over Time

There is no trend chart in the web UI. `GET /api/v1/compliance/trends/{hostId}?days=30` (1 to 365 days) returns the date, score and profile of the scans PatchMon still holds, so expect one entry per profile, not a series.

---

### History Tab: Chronological Scans

The **History** tab lists scans newest first, 25 per page, with filters. It is not an archive. PatchMon keeps one finished scan per host and profile: when a new result arrives, the previous completed or failed scan and its rule results are deleted. Cancelled scans stay listed.

Each row shows:

- Host name.
- Profile (e.g. `level1_server` OpenSCAP, or `Docker Bench for Security`).
- Started at and duration.
- Totals: total rules, passed, failed, warnings, skipped, not applicable.
- Score and any error message.

Scans that were ended after 3 hours appear here with the error message "Scan terminated automatically after running for more than 3 hours" and the status **Failed**, useful for spotting hosts that often do not report back.

There is no export in the web UI. If you need evidence over time, save each result before the host's next scan, with `GET /api/v1/compliance/scans/history` for totals and `GET /api/v1/compliance/results/{scanId}` for rule results.

---

### Notifications for Scans

Every completed scan emits a `compliance_scan_completed` notification event. The notification body includes:

- Fleet-friendly title: `Compliance Scan - <hostname>` (`- N Failed Rules` suffix when failures are present).
- Per-profile summary lines: profile name, score as a percentage, passed count, failed count.
- Structured metadata for downstream processing: host ID, host name, failed count, passed count, total rules, profile summaries.

The severity is the one set for this event, `informational` on a new install, whether or not rules failed. An event rule with a minimum severity of warning does not catch scans with failed rules. The per-event alert settings let you override severity or suppress these if you already have a dashboard.

A separate `compliance_scan_failed` event is emitted for each sub-scan that errored during a multi-scanner run (e.g. OpenSCAP succeeded but Docker Bench failed). If every sub-scan errored, `compliance_scan_completed` is not emitted. Default severity is `error`. Metadata includes the profile name, profile type, and the captured error.

---

### Practical Workflow

A typical compliance cycle in PatchMon looks like:

1. **Baseline**, turn compliance on across the fleet (`Default Compliance Mode = On-Demand`, then enable per host) and scan each host once to build the baseline. Expect a lot of failures; that's the starting point.
2. **Triage**, open the **Dashboard → Compliance** tab. Use **Failures by Severity** to find critical failures; click through to the Scan Results tab filtered to critical.
3. **Investigate**, on each rule, open Rule Detail. Read the rationale, read the remediation, pick a handful of identical-finding hosts and fix them manually or via per-rule remediation.
4. **Rescan**, on each fixed host, click Run Scan. Confirm the rule flipped to Pass.
5. **Enable scheduling**, once the baseline is clean, switch `compliance_mode=enabled` on the hosts that care, set the scan interval to 24h (or whatever suits your SLO), and leave it running. The dashboard becomes your ongoing signal for drift.
6. **Revisit**: the **Last Scan Age** chart on the Dashboard's Compliance tab tells you which hosts haven't scanned recently; bring those back into the loop.

---

### Related Documentation

- [Compliance Overview](#compliance-overview): scanner architecture, permissions, availability.
- [Running Compliance Scans](#running-compliance-scans): triggering, cancelling, scheduling, stuck-scan handling.
- Docker Monitoring: the Docker integration prerequisite for Docker Bench scans.
- Alerts and Notifications: routing `compliance_scan_completed` and `compliance_scan_failed` events to your destinations.
- Release Notes - 1.4.0: introduction of auto-remediation.

---

## Chapter 17: Alerts Overview {#alerts-overview}

### What alerts are in PatchMon

An **alert** is a record of a noteworthy condition detected by the server: a host that has stopped reporting, a security-updates threshold being crossed, a new PatchMon server version becoming available, and so on. Alerts appear in **Reporting** and can be routed to chat, email, or ntfy through the notifications pipeline. The same event that creates an alert can also be sent to external destinations. Alerts are the in-app representation of operational signals.

Alerts are grouped into categories in Settings and the UI: **host**, **patching**, **compliance**, **docker**, **security**, **remote_access**, and **system**.

The global master switch lives under **Reporting → Alert Lifecycle → Alerts system**. When this is off, no alerts are created at all, regardless of per-type configuration. **Reporting** also disappears from the menu. To switch alerts back on, open `/reporting?tab=alert-settings`. Events such as patch runs and sign-ins are still sent to email, chat and webhook destinations; disable those event rules or destinations to stop them.

The numbers on the Alerts tab of the dashboard count every alert. A script that reads `GET /api/v1/alerts` without `page` or `limit` gets the newest 1,000 and the total; see [Most Rows in One Answer](https://patchmon.net/docs/patchmon-operator-guide#most-rows-in-one-answer) in the Operator Guide.

### Alert types implemented today

The server raises the following alert types. Each can be individually enabled, tuned, and routed.

| Type | Category | Fired when |
|------|----------|-----------|
| `host_down` | host | Raised as soon as the agent's connection to the server ends. A periodic check (every 5 minutes by default) also raises it for a host disconnected for longer than the threshold (default 30 seconds). To ignore short disconnects, set **Alert delay**. Displayed as **Host agent down**. |
| `host_recovered` | host | A previously-down host's agent reconnects or its agent starts reporting again. Displayed as **Host agent recovered**. |
| `host_enrolled` | host | A host is added with **Add Host**. Auto-enrolled hosts do not raise it |
| `host_reenrolled` | host | An enrolled Mac is re-enrolled (`enroll --force` or **Re-enrol…** in the menu bar app) and its agent notifies this server first. Displayed as **Host re-enrolled**, with the new server's address and the macOS user who did it. **Warning** when the Mac moved to another server, **Informational** when it re-enrolled with the same server. On by default and routed to Internal Alerts; add a rule in **Reporting → Event Rules** (event type **Host re-enrolled**) to send it to email, chat or other destinations. The notice is best effort: a Mac that cannot reach this server when it re-enrols raises nothing, so watch for **Host agent down** too |
| `host_deleted` | host | One host is deleted in the web UI. Bulk and API deletions do not raise it |
| `host_report_rejected` | host | The server refuses a host's package report because it is too large, so the host's package data is going stale. Fires once when the host enters that state, not on every refusal. Displayed as **Host report rejected**, severity **Warning**. Enabled, but not routed anywhere by default: add a rule in **Reporting → Event Rules** to receive it. An alert raised from it in Internal Alerts is not resolved automatically when reports are accepted again; resolve it by hand. |
| `host_security_updates_exceeded` | host | A host has more security updates than the configured threshold (default 1). Off by default, and not routed anywhere. Turn it on in **Alert Lifecycle** and add an event rule |
| `host_pending_updates_exceeded` | host | A host has more pending updates than the configured threshold (default 10). Off by default, and not routed anywhere. Turn it on in **Alert Lifecycle** and add an event rule |
| `host_security_updates_resolved` | host | The count of security updates is back at or below the threshold. Sent only when the matching alert is open on the Alerts page. Only rules set to **All events** receive it |
| `host_pending_updates_resolved` | host | The count of pending updates is back at or below the threshold. Sent only when the matching alert is open on the Alerts page. Only rules set to **All events** receive it |
| `server_update` | system | A newer PatchMon server version is detected via the DNS version check |
| `agent_update` | system | A newer agent version is released |
| `patch_run_started` | patching | A patch run begins |
| `patch_run_completed` | patching | A patch run finishes |
| `patch_run_failed` | patching | A patch run exits with errors. On by default and routed to Internal Alerts, so a failed run shows on the Alerts page. See [Failures on the Alerts page](#failures-on-the-alerts-page) |
| `patch_run_approved` | patching | A patch run is approved for execution |
| `patch_run_cancelled` | patching | A patch run is cancelled by an operator |
| `patch_reboot_required` | patching | Packages requiring a reboot were installed |
| `host_reboot_completed` | patching | A reboot finished and the host reported a new boot time. Displayed as **Reboot completed** |
| `host_reboot_failed` | patching | A reboot failed, was refused by the agent, or the host did not come back within 30 minutes. Displayed as **Reboot failed**, with the agent's reason. On by default and routed to Internal Alerts. See [Failures on the Alerts page](#failures-on-the-alerts-page) |
| `rollout_halted` | patching | A policy rollout halts because a ring host failed or a ring did not pass within its wait. Displayed as **Policy rollout halted**. On by default and routed to Internal Alerts; add a rule in **Reporting → Event Rules** (event type **Policy rollout halted**) to send it to email, chat or other destinations. An upgrade adds the Internal Alerts rule unless one of your Internal Alerts rules already covers this event |
| `guest_snapshot_overdue` | patching | PatchMon could not delete a snapshot it took within 24 hours after it was due. Repeated at most once a day. Displayed as **Snapshot could not be deleted**. On by default and routed to Internal Alerts |
| `guest_snapshot_stuck` | patching | A snapshot task left a guest locked, paused or possibly frozen, or does not end, so its host is not patched. Repeated every hour until the guest is normal. Displayed as **Guest stuck after a snapshot**. On by default and routed to Internal Alerts. See [If a snapshot task was interrupted](#if-a-snapshot-task-was-interrupted). |
| `guest_storage_high` | patching | A storage that holds a PatchMon snapshot is 90% full or more. Cleared below 88%. Displayed as **Hypervisor storage nearly full**. On by default and routed to Internal Alerts |
| `vuln_cve_escalated` | security | Coming soon, not raised until our CVE service offers live updates. CVE live updates report that a CVE open on at least one host got worse: added to the CISA Known Exploited Vulnerabilities catalogue or known ransomware use (critical), a public exploit or a new exploit source (error), or severity raised to high (warning) or critical (error). Displayed as **CVE risk raised**, naming the CVE and the hosts it is open on. Needs CVE scanning with live updates on the licence. On by default and routed to Internal Alerts |
| `vuln_fix_available` | security | Coming soon, not raised until our CVE service offers live updates. CVE live updates report a first fix for a CVE open on at least one host. Displayed as **CVE fix available**; the affected hosts are rescanned. Informational. On by default and routed to Internal Alerts |
| `compliance_scan_completed` | compliance | An OpenSCAP compliance scan finishes |
| `compliance_scan_failed` | compliance | A compliance scan errors out. On by default and routed to Internal Alerts. See [Failures on the Alerts page](#failures-on-the-alerts-page) |
| `container_stopped` | docker | A tracked Docker container stops unexpectedly |
| `container_started` | docker | A previously-stopped container starts again |
| `container_image_update_available` | docker | An image update check finds that the registry has a different image for a tag on the host. Raised once per host and image |
| `ssh_session_started` | remote_access | A user opens a web SSH session to a host |
| `user_login` | security | A user signs in. Off by default |
| `user_login_failed` | security | A wrong password is entered for an existing account |
| `account_locked` | security | An account is locked after repeated failures |
| `user_created` | security | An administrator creates a user, or the first superadmin is created. Accounts created by SSO or Discord sign-in do not raise it |
| `user_role_changed` | security | An administrator changes a user's role. SSO role sync does not raise it |
| `user_tfa_disabled` | security | A user's two-factor authentication is removed, by the user or by an administrator's reset |
| `api_credential_created` | security | A credential is created under **Settings → API integrations**: a scoped credential, a GetHomepage credential or an auto-enrolment token. Displayed as **API credential created**, severity **Warning**, with its name and kind, who created it, what it gives access to, when it expires (in the organisation's time zone, which the alert names) and its allowed IP addresses, the widest ranges first. For a scoped credential it also says whether it reaches all hosts or is limited to host groups. A scoped credential that can start patching (**Run** under **Patching**) or reboot hosts (**Reboot** under **Reboots**) has its own title, and the first line of the alert says what it can do. It never contains the token key or secret. Changing or deleting a credential does not raise it. On by default and routed to Internal Alerts |
| `mcp_client_added` | security | An AI assistant (MCP) client is added: a user registers it, or a user opens its sign-in page for the first time and it is added from its metadata document. That happens before the user approves or refuses access, so the alert does not mean that access was approved. Displayed as **MCP client added**, severity **Warning**, with the client's name and ID, how it was added, and the user who registered it or opened the sign-in page. Later connections, metadata updates and enabling or disabling the client do not raise it, and neither do clients the operator sets in `MCP_CLIENTS`. On by default and routed to Internal Alerts |
| `sso_fallback_login` | system | A superadmin signs in with a password because the SSO provider is unreachable (see **Superadmin password login if SSO is down**) |
| `sso_fallback_refused` | system | A superadmin without two-factor authentication gives the correct password while the SSO provider is unreachable, and is refused |
| `oidc_role_sync_refused` | system | An SSO sign-in with role sync on would have demoted the last active superadmin, or the last active administrator, so the user kept their role |

#### Failures on the Alerts page {#failures-on-the-alerts-page}

Failed patch runs (`patch_run_failed`), failed reboots (`host_reboot_failed`) and failed compliance scans (`compliance_scan_failed`) each have an Internal Alerts event rule out of the box (all hosts, any severity), so they appear on the Alerts page without any setup. Host down, server update, agent update, policy rollout halted, host re-enrolled, API credential created and MCP client added are routed the same way. An upgrade adds a rule only for a failure that none of your Internal Alerts rules covers yet, counting rules for all events and disabled rules, so a rule you already set up is never doubled or changed. You can edit, disable or delete these rules like any other.

If one of these failures is not covered by an Internal Alerts rule, for example because you deleted its rule, **Reporting → Event Rules** says which failures do not reach the Alerts page and offers **Send to Internal Alerts**, which adds the missing rules in one click. To be told elsewhere as well, add rules for the same events to an email, chat or webhook destination.

PatchMon does not raise an event when an agent's self-update fails; the **Agent update** alert covers a newer agent being available.

A type that has no settings of its own counts as switched on.

### The Reporting page

Alerts are managed from **Reporting** in the main navigation. The tabs are in the top header. Under it are four severity cards (Informational, Warning, Error, Critical) and a **Total Active** card, on every tab. **Refresh** at the top right reloads the alerts, the alert settings, the destinations, rules and reports, and the delivery log. The page opens on the **Alerts** tab. The alert charts (severity, volume trend, alerts by type, recent alerts, responder workload, deliveries by destination) are on the **Dashboard → Alerts** tab.

#### Tabs

| Tab | Purpose |
|-----|---------|
| **Alerts** | The filterable table of open and historical alerts |
| **Alert Lifecycle** | Per-type configuration |
| **Destinations** | Notification destinations (SMTP, webhook, ntfy, internal) |
| **Event Rules** | Routing rules that fan events out to destinations |
| **Scheduled Reports** | Cron-scheduled fleet reports delivered to destinations |
| **Delivery Log** | Every outbound notification attempt, with status and errors |

Clicking any severity card jumps straight to the **Alerts** tab filtered to that severity and status = `open`.

#### Views: alerts grouped by handling

By default the **Alerts** tab groups alerts by how far they have been handled, most pressing first:

| Group | Which alerts |
|-------|--------------|
| **Urgent: critical or error, not acknowledged** | Open critical and error alerts that no user has acknowledged yet |
| **Not acknowledged: warning or informational** | Other open alerts that no user has acknowledged yet |
| **In hand** | Open alerts a user has acknowledged, is investigating or has escalated |
| **Silenced** | Open alerts whose latest action is **Silenced** |
| **Resolved** | Alerts closed with **Done** or **Resolved**, by a user or by PatchMon |

An alert counts as acknowledged once a user records **Acknowledged**, **Investigating**, **Escalated**, **Silenced**, **Done** or **Resolved** on it. Being assigned to someone, including by **Auto-assign**, does not acknowledge it, and neither does a custom action added to the actions table. Deleting a user also deletes the history entries they recorded, so alerts only they acknowledged count as not acknowledged again. Within each group the most severe alerts come first, then the newest.

The buttons above the filters show one group at a time: **All**, **Urgent**, **Needs acknowledging** (urgent and not acknowledged together), **In hand**, **Silenced** and **Resolved**. The chosen view is kept in the URL (`?tab=alerts&view=urgent`). Sorting by a column header replaces the grouping with that sort; **Group by handling** brings it back.

The **Age** column says how long each alert has been open ("Open for 3 h"), or for a resolved alert how long it took ("Resolved after 40 min"). Hover over it for the date and time it was raised. Sorting by **Age** orders alerts by when they were raised.

#### Filters

The **Alerts** tab supports four filters in addition to the views and a free-text search box:

| Filter | Values |
|--------|--------|
| **Severity** | `All Severities`, `Informational`, `Warning`, `Error`, `Critical` |
| **Type** | `All Types` or any alert type that exists in your alert history, named as in the **Event Rules** list (for example **Patch run failed**) |
| **Status** | `All Status`, `Open`, `Not acknowledged`, `Acknowledged`, `Investigating`, `Escalated`, `Silenced`, `Done`, `Resolved`. **Not acknowledged** shows active alerts that no one has acknowledged, investigated, escalated, silenced, marked done or resolved; an alert assigned automatically still counts as not acknowledged. |
| **Assignment** | `All Assignments`, `Assigned to me`, `Assigned`, `Unassigned`, or a specific responder |

Filters persist in the URL (`?tab=alerts&severity=critical&status=open`), so you can deep-link directly to a filtered view. The severity cards also highlight when a filter is active. A link from a host page also filters by that host (`&host=<host id>`): the host is shown above the search box, the severity cards on this tab count only its alerts, and a click on the host shows the alerts of all hosts again.

Filtering and searching are applied by the server across every alert, not just the alerts on the page you are looking at, so a search always returns matches from the whole history. The search box waits briefly after you stop typing before it runs, so results settle rather than flickering on every keystroke.

#### Sorting

The alerts table shows each alert's **Severity**, **Type**, the alert itself (its title, with the start of the message underneath; the full message is in the alert details panel), **Assigned to**, **Status** and **Age**. On a phone each alert is a card instead, with the same badges, the assignee control and the row menu; **Select all alerts** above the cards selects every alert on the page.

Three columns in the alerts table are sortable by clicking the header: **Severity**, **Type**, and **Age**. The arrow icon next to the column header indicates the current sort direction. Sorting is applied across the whole filtered set, so the first page always shows the true top of the sort.

#### Pagination

The alerts table is paginated. Below the table you will find:

- **Rows per page**: 25, 50, 100, or 200. Your choice is remembered in the browser.
- A count of the rows shown and the total number of alerts matching the current filters.
- Previous and next page controls, with the current page number.

Changing a filter, the search text, the sort, or the page size returns you to page one. Any row selection is cleared when you change page or filter, so a bulk action can only ever apply to alerts you can see.

### Alert lifecycle

PatchMon tracks alerts with two concepts:

- **`is_active`**: a boolean on the alert row. An alert is **active** when it is open or still being worked on, and **inactive** once it has been resolved.
- **Current state**: a label derived from the most recent action recorded against the alert (e.g. `acknowledged`, `resolved`).

#### Actions

The available actions are driven by a database table rather than being hardcoded, so the list may vary slightly between deployments. Actions split into two groups:

**Workflow actions** keep the alert active and just record progress. Typical names:

- `acknowledged`
- `investigating`
- `escalated`
- `silenced`

**Resolution actions** close the alert: they set `is_active=false`, record `resolved_at` and `resolved_by`, and move the alert out of the active stats. Typical names:

- `resolved`
- `done`

Running a resolution action on an already-resolved alert is safe. Running a workflow action on a resolved alert re-activates it (this is how "reopen" works in practice: pick a workflow action like `acknowledged`).

Workflow actions appear under **Workflow** and resolution actions under **Resolve** in the row menu, and as buttons in the alert details panel.

An action shows on the alert straight away, without waiting for the server. If the server refuses it, for example because your role cannot manage alerts, the alert goes back to how it was and a message says what could not be done.

#### Alert details

Click an alert to open its details in a panel on the right. The panel has its own link: the URL gains `&alert=<id>`, so you can send a colleague straight to one alert, and opening that link shows the same panel. It shows:

- When the alert was raised, how long it has been open, who last acted on it ("Acknowledged by you", or "Nobody has acknowledged it yet") and who it is assigned to.
- The full message.
- **Affected host**, for alerts about a host: the host's name, its current status pills, whether the agent is connected now and when it last reported, with **View host**. This is the host as it is now, so you can see whether a host that went down has come back. Users whose role cannot view hosts see a note instead.
- **Assignment** and **Actions**.
- **Details**: the alert's extra fields as labelled rows (yes/no values read as **Yes** and **No**).
- **History**: each entry as a sentence, such as "Assigned to Sam by the system" or "Acknowledged by you", with the time. Entries recorded by PatchMon itself are marked **System**. The panel shows the newest 200.

#### Assignment

Alerts can be assigned to a user from four places:

1. The **Assigned to** dropdown on the alerts table: changes the assignment inline.
2. **Assign to me** in the row menu, which takes the alert in one click.
3. The **Assignment** section of the alert details panel, with a dropdown and **Assign to me**.
4. The **Auto-assign** column in **Alert Lifecycle**: sets a default assignee for all new alerts of a given type.

Choose **Unassigned** to clear. Every assignment change is written to the alert history, and like actions it shows at once and is undone if the server refuses it.

Listing other users needs the **View users** permission. A role that can manage alerts but cannot view users sees no assignee dropdown: each alert shows its assignee with **Assign to me**, and the details panel says that you can assign alerts only to yourself.

#### History

Every action (created, assigned, unassigned, acknowledged, resolved, and any custom action) is recorded in `alert_history`. Open the alert details panel and scroll to **History** to see who did what and when. System-driven actions (e.g. `host_recovered` auto-resolving a `host_down` alert) read "by the system" and carry a **System** label, with the reason underneath when one was recorded.

### Bulk actions

Select one or more alerts using the checkboxes in the **Alerts** tab to reveal a bulk-actions bar above the table. You can:

- Apply any workflow or resolution action to every selected alert in one call.
- **Delete** the selected alerts permanently.

Bulk updates stream through the same history recording as individual actions. Deleting an alert does not leave a history trail; use a resolution action if you want to keep the audit record.

The number of selected alerts is shown on the left. Use the checkbox in the table header to select or deselect every row on the current page. Selection does not carry across pages: to act on more alerts at once, raise the rows-per-page setting first.

### Per-alert-type configuration

Each alert type has its own row in **Reporting → Alert Lifecycle**.

Each row exposes:

| Column | Meaning |
|--------|---------|
| **Active** | Master switch for this alert type. When off, no alerts of this type are created and no notifications are emitted. |
| **Severity** | Severity for new alerts of this type. It applies to host agent down and recovered, the update thresholds, server and agent updates, patch runs, compliance scans, halted rollouts, rejected host reports, **Snapshot could not be deleted**, **Guest stuck after a snapshot** and **Hypervisor storage nearly full**. Other types have a fixed severity, whatever is chosen here. **Container stopped** is always Informational. |
| **Alert delay** | Seconds to wait before delivering the outbound notification. If a cancelling counterpart event (e.g. `host_recovered` for `host_down`) fires within the delay window, the notification is suppressed. Useful for flappy hosts. |
| **Frequency** | For periodic checks only (`host_down`, `host_security_updates_exceeded`, `host_pending_updates_exceeded`). Minutes between checks. For the two update-threshold types any whole number of minutes is used, and a change applies from the next check without a restart. For `host_down`, minutes that divide into 60 are used as given. Others are rounded down, for example 7 to 5 and 45 to 30, and 60 or more to whole hours; a change applies after a server restart. |
| **Reminder** | For `host_security_updates_exceeded` and `host_pending_updates_exceeded` only. Hours between reminder notifications while a host stays above the threshold. `0` or empty means no reminders. A reminder is sent at the first check after the interval has passed, so it can arrive up to one **Frequency** later. |
| **Threshold** | For threshold alerts. Numeric threshold above which an alert fires. Units depend on the alert type: `host_security_updates_exceeded` and `host_pending_updates_exceeded` use a *count* (number of pending updates); `host_down` uses *seconds* (used by the periodic check only; a dropped connection raises the alert at once). The `host_down` row shows a `sec` suffix to make this explicit; default is 30 seconds. A [host policy](#host-policies) can set another threshold for its hosts. |
| **Auto-assign** | Toggle plus user picker: any new alert of this type is assigned to the chosen user automatically. |
| **Retention** | Days to keep alerts of this type before clean-up, counted from when they were raised. Empty = never. |
| **Auto-resolve** | Days after an alert is raised at which PatchMon resolves it, even if someone is working on it. Empty = never. |

Changes are staged locally. Use the **Apply** button in the bar above the table to save them, or **Discard** to revert. The browser warns you only if you close or reload the page with unsaved changes, not when you go to another page inside PatchMon.

The update-threshold alerts (`host_security_updates_exceeded`, `host_pending_updates_exceeded`) notify once per host each time the threshold is crossed, whichever destinations the event is routed to. While the host stays above the threshold, later checks send nothing more unless **Reminder** is set, in which case each destination receives a reminder (title starting "Reminder:") at that interval until the host drops back. Once its count drops to the threshold or below, the next time it goes above the threshold sends a new notification. Switching the alert type off, or switching alerts off globally, clears every host, so switching it back on notifies again for hosts still above the threshold. To stop reminders for an alert, silence it. Reminders are held only while Silenced is the alert's current status, so unsilencing it, or recording another action such as assigning or acknowledging it, lets them resume at their usual interval. Resolving an alert, by hand or through **Auto-resolve**, while the host is still above the threshold does not stop reminders: the next reminder raises it again. Silencing needs the alert to exist in **Reporting**, so if these alert types are not routed to Internal Alerts there is nothing to silence and reminders continue until the host drops back. When you first set **Reminder**, hosts that have already been above the threshold for longer than the interval get a reminder at the next check.

#### Cleanup

Below the table, the **Alert cleanup** card runs the retention policy:

- **Preview cleanup** shows the list of alerts that would be deleted under the current retention rules.
- **Delete N alerts** commits the preview. The action is irreversible.

Clean-up deletes only resolved alerts older than **Retention**, counted from when they were raised. It also runs every night, together with auto-resolve.

### Permissions

| Permission | What it grants |
|-----------|----------------|
| `can_view_reports` | Open the **Reporting** page and read alerts. Needed for every tab, together with that tab's own permission |
| `can_manage_alerts` | Act on, assign and delete alerts |
| `can_manage_settings` | Change **Alert Lifecycle**, run clean-up, and switch alerts on or off |
| `can_manage_notifications` | Create, edit, test, and delete destinations, routes, and scheduled reports |
| `can_view_notification_logs` | Read the **Delivery Log** tab |
| `can_view_hosts` | List host groups and hosts when building routes and reports |

Admins and superadmins bypass these checks. Regular users without `can_manage_alerts` can still view the **Alerts** tab but cannot perform actions.

### Related pages

- [Notification Destinations](#notification-destinations)
- [Notification Routes and Delivery Log](#notification-routes-and-delivery-log)
- [Scheduled Reports](#scheduled-reports)
- Host agent down and Host agent recovered alerts

---

## Chapter 18: Notification Destinations {#notification-destinations}

### What a destination is

A **destination** is an endpoint that outgoing notifications are sent to: an SMTP mailbox, an HTTP webhook URL, an ntfy topic, or the built-in **Internal Alerts** destination that records alerts inside PatchMon itself.

Destinations are the "where" half of the notifications pipeline. The "what goes there" half is handled by **event rules**, covered in [Notification Routes and Delivery Log](#notification-routes-and-delivery-log).

Destinations live under **Reporting → Destinations** in the web UI.

### Channel types

PatchMon has four types of destination:

| Channel | Value | What it does |
|---------|-------|--------------|
| **Webhook** | `webhook` | HTTP POST of a JSON payload to any URL. Generic by default; Discord, Slack, Mattermost and Rocket.Chat webhook URLs are auto-detected and formatted with the appropriate rich payload. |
| **Email** | `email` | SMTP delivery to one recipient address, with an HTML body. |
| **ntfy** | `ntfy` | Push notification via [ntfy.sh](https://ntfy.sh) or a self-hosted ntfy server. |
| **Internal Alerts** | `internal` | Built-in destination that drops events into the **Alerts** tab. You cannot create or delete this one; it is created automatically and can only be enabled or disabled. |

> **Discord is a webhook, not a channel type.** To post alerts to a Discord channel, create a **Webhook** destination with the Discord webhook URL. The separate **Settings → Discord Auth** area is only for Discord OAuth2 sign-in; it is unrelated to notifications.

### Permissions

Creating, editing, testing, and deleting destinations requires the `can_manage_notifications` permission. Admins and superadmins bypass the check. Users without the permission see the **Destinations** tab, but it is empty.

### Creating a destination

1. Open **Reporting → Destinations**.
2. Click **Add destination**.
3. Pick a channel type (Webhook, Email, or ntfy) and click **Next**.
4. Give the destination a **Display name**: this is what appears in the event rules picker, the delivery log, and scheduled report selectors.
5. Fill in the channel-specific configuration (see below).
6. Leave **Enabled** on (default) or turn it off to save the configuration without sending anything yet.
7. Click **Create**.

A successfully-created destination shows up in the destinations table with its channel icon, display name, and enabled switch.

#### Webhook

Pick this for **generic JSON webhooks, Discord, Slack, Mattermost or Rocket.Chat**. Discord, Slack, Mattermost and Rocket.Chat URLs are auto-detected and sent rich payloads; other URLs receive a generic JSON body.

| Field | Required | Notes |
|-------|:--------:|-------|
| **Webhook URL** | Yes | Full HTTPS URL. Discord: `https://discord.com/api/webhooks/...`. Slack: `https://hooks.slack.com/services/...`. Mattermost: `https://your-mattermost/hooks/...`. Generic: any endpoint that accepts `POST` with `Content-Type: application/json`. |
| **Signing secret** | No | Optional HMAC secret. When set, each webhook is signed with SHA-256 over the payload; the signature is sent in the header `X-PatchMon-Signature`, with the value `sha256=<hex HMAC-SHA256 of the raw request body>`, so the receiver can verify it. |

> **Mattermost and Rocket.Chat.** Both are self-hosted on your own domain, so PatchMon cannot detect them by hostname. It detects them by the `/hooks/<token>` path that both use for incoming webhooks, and sends the Slack-compatible payload they expect. A URL such as `https://chat.example.com/hooks/xxxgeneratedkeyxxx` is matched, and so is one behind a subpath proxy, for example `https://example.com/mattermost/hooks/xxxgeneratedkeyxxx`. The match requires one or two long opaque tokens after `/hooks/`, so an automation platform that happens to use a `/hooks/` path for routing (a Zapier catch hook, for example) is not mistaken for a chat server and keeps the generic body. Jira and Confluence automation URLs on `automation.atlassian.com` are excluded by name, because they are shaped like a chat webhook but are consumed as structured data.

The generic JSON body also carries a top-level `text` key, alongside the structured `event_type`, `severity`, `title`, `message`, `reference` and `metadata` fields. Receivers that read the structured fields are unaffected, and any receiver that requires a `text` key works without extra configuration. Note that `text` is formatted in Slack-style markdown, so it contains `*bold*` markers and Slack link syntax such as `<https://…|View in PatchMon>`; a receiver that renders it as literal text will show that markup. On scheduled reports the `text` key is a short preview only, because the full report is already present in the `html` and `csv` fields.

Text that comes from people or hosts (titles, messages, host names, reasons, error output) is shown literally in chat. In Slack-compatible payloads `&`, `<` and `>` are escaped, so a mention such as `<!channel>` or a link such as `<https://…|label>` inside that text is displayed as typed instead of notifying anyone or becoming a link. Discord payloads set `allowed_mentions` to none, so `@everyone`, `@here`, user and role mentions in a notification never ping.

> **Blocked destination addresses.** For security, PatchMon rejects webhook and ntfy server URLs that point at the server's own loopback interface (`127.0.0.1`, `::1`) or at cloud-metadata and link-local addresses (`169.254.169.254`, the rest of `169.254.0.0/16`, `fe80::/10`, and the name `metadata.google.internal`). The URL is checked when you save the destination and again at delivery, against the address the hostname actually resolves to. Private LAN addresses (for example `10.x`, `172.16.x`, `192.168.x`) stay allowed, so you can still send notifications to an internal ntfy, Gotify or webhook receiver, unless the server is started with `OUTBOUND_BLOCK_PRIVATE_ADDRESSES=true` (see the operator guide). Email destinations follow the same rules, except that a mail relay on the PatchMon server itself is allowed on ports 25, 465, 587 and 2525.

#### Email (SMTP)

| Field | Required | Notes |
|-------|:--------:|-------|
| **SMTP host** | Yes | e.g. `smtp.example.com`, `smtp.sendgrid.net`. A relay on the PatchMon server itself (`localhost`, `127.0.0.1`, `::1`) works on ports 25, 465, 587 and 2525. For any other port, use the server's LAN address and let the relay listen on it. In Docker, `localhost` is the PatchMon container, not the machine it runs on. |
| **SMTP port** | No | Defaults to `587`. Use `465` for implicit TLS, `25` for unencrypted relay (avoid). |
| **Username** | No | SMTP auth user. Leave blank if your relay does not require it. |
| **Password** | No | SMTP auth password. Stored encrypted. |
| **From** | Yes | Envelope + header `From` address, e.g. `patchmon@example.com`. Must be accepted by the relay. |
| **To** | Yes | One recipient address. To reach several people, use a mailing list address or create one destination per person. |
| **TLS mode** | Yes | Choose how the SMTP transport secures the connection. See **TLS modes** below. Defaults to **STARTTLS** for new destinations. |

##### Authentication mechanisms

When a username or password is set, PatchMon reads the `AUTH` mechanisms the relay advertises and picks one:

- **PLAIN** whenever the relay offers it.
- **LOGIN** when the relay offers LOGIN but not PLAIN. Microsoft 365 SMTP AUTH, for example, advertises LOGIN and XOAUTH2 but not PLAIN.

Both mechanisms follow the same TLS rules: credentials are only sent once the connection is encrypted, or in **None (insecure)** mode with the cleartext opt-in described below. If the relay offers neither PLAIN nor LOGIN (for example only `CRAM-MD5` or `XOAUTH2`), PatchMon does not attempt to authenticate and the send fails at the `auth` stage with a message listing what the relay offered.

If the relay does not advertise `AUTH` at all, PatchMon skips authentication and sends the message unauthenticated, even when a username and password are set. The relay then decides whether to accept it.

##### TLS modes

PatchMon offers four TLS modes on every email destination. Pick the one your relay supports rather than leaving it on **Auto**.

- **STARTTLS (recommended).** PatchMon connects in plaintext on the SMTP port (typically 587) and then requires the server to advertise `STARTTLS`. The connection is upgraded to TLS before any credentials or message body are sent. If the server does not advertise `STARTTLS`, PatchMon refuses to send and reports the failure. This is the right choice for the vast majority of modern relays (Microsoft 365, Google Workspace, SendGrid, Postmark, Mailgun, Amazon SES on port 587, and most on-prem mail servers).
- **Implicit TLS / SSL.** PatchMon opens a TLS connection from the very first byte, with no plaintext handshake. The default port for this mode is 465. Use it when your relay only accepts TLS on a dedicated port and does not support `STARTTLS`. Some legacy or appliance-based servers only offer this mode.
- **None (insecure).** Cleartext SMTP, no TLS at any stage. If a username or password is set on the destination, PatchMon refuses to send unless you also tick **Send credentials over an unencrypted connection**, because authenticating in cleartext puts the credentials on the wire. See **Authenticated relays without TLS** below. Use this mode only for trusted internal relays on a private network where TLS is genuinely unavailable.
- **Auto.** Legacy opportunistic mode kept for backward compatibility. PatchMon tries `STARTTLS` first and falls back to implicit TLS on the same host and port if `STARTTLS` is not advertised. Existing destinations that were saved before the explicit modes were added load as **Auto** so they keep working unchanged. Open the destination, pick **STARTTLS** or **Implicit TLS / SSL** explicitly once you have confirmed which one your relay supports, and save. New destinations should not be configured as **Auto**.

##### Authenticated relays without TLS

Some internal relays require SMTP AUTH but do not offer TLS at all. By default PatchMon refuses that combination, because PLAIN or LOGIN authentication over cleartext puts the username and password on the wire in a form anyone on the network path can read.

If the relay is on a network you trust and you accept that trade-off, set **TLS mode** to **None (insecure)** and tick **Send credentials over an unencrypted connection** on the destination. PatchMon then authenticates in cleartext for that destination only.

Points worth knowing before you enable it:

- The setting is per destination, not global. Other email destinations are unaffected.
- It applies only in **None (insecure)** mode. In **STARTTLS**, **Implicit TLS / SSL**, and **Auto** it is ignored, so it can never weaken a mode that does use TLS.
- It is off by default, including on every destination that already exists.
- Anyone able to observe traffic between PatchMon and the relay can read the credentials. Use a dedicated relay account with no privileges beyond sending mail, and never reuse a password from elsewhere.
- The preferred fix is STARTTLS on the relay. PatchMon checks the relay's certificate and host name and cannot skip that check, so for a self-signed or internal CA certificate, make the server trust the CA first.

> Port and mode are independent. The port field is just the TCP port to connect to; the TLS mode controls how the connection is secured. The defaults (587 for STARTTLS, 465 for implicit TLS) match the conventional ports, but you can override the port if your relay listens elsewhere.

##### Send test email

Saved email destinations have a **Send test email** button in the destination's edit window. Unlike **Test**, which enqueues a synthetic notification through the worker, **Send test email** performs a synchronous live SMTP probe directly from the API request and reports the result inline:

- On success the toast confirms delivery and the recipients should receive a short test message.
- On failure PatchMon reports which stage of the SMTP exchange failed: `validate` (the configuration is rejected before any network activity, for example a missing host, or a username set with TLS mode **None** without the cleartext credentials opt-in), `dial` (the TCP connection or implicit TLS handshake could not be established), `starttls` (the server did not advertise `STARTTLS` in the chosen mode, or its certificate was not accepted), `auth` (the relay rejected the credentials, or offers neither PLAIN nor LOGIN), or `send` (the relay accepted the session but rejected the recipients or message). The toast includes the relay's own reply, or says why its certificate was not accepted. For a network failure it gives a general reason, and the server log has the details.

This is the fastest way to diagnose a TLS or auth misconfiguration without trawling through server logs. The probe respects the same `can_manage_notifications` permission as editing the destination.

> The probe always uses the **last saved** configuration, not what is currently on screen. Save the destination before testing, otherwise you are testing the previous settings. This matters most when you have just ticked **Send credentials over an unencrypted connection**: until you save, the probe still fails at the `validate` stage.

#### ntfy

| Field | Required | Notes |
|-------|:--------:|-------|
| **Server URL** | No | Leave empty for `https://ntfy.sh`. Fill in your own URL for self-hosted ntfy. |
| **Topic** | Yes | ntfy topic name. Subscribe to the same topic on your phone/desktop to receive push notifications. |
| **Access token** | No | ntfy bearer token for protected topics. Alternative to basic auth. |
| **Username** / **Password** | No | Basic auth. Use instead of access token when your ntfy server is configured for HTTP basic auth. |

#### Internal Alerts

You cannot create this destination; it is seeded automatically with the ID `internal-alerts` and appears with the **Built-in** tag. Its sole job is to write events into the in-app **Alerts** tab. You can:

- **Enable / disable** it from the destinations table (disable if you do not want internal alert records at all, for example when you only use external chat or email).
- Reference it from event rules, same as any other destination.

You cannot delete it. Attempting to delete returns `400 Bad Request: The Internal Alerts destination cannot be deleted. You can disable it instead.`

### Editing a destination

Click **Edit** in the destinations table. The modal re-loads the current configuration (secrets included, so you do not have to re-type passwords or tokens) and lets you change any field. Click **Save** to apply.

The **enabled** switch is inline in the table; click it to toggle without opening the modal.

Secrets are always encrypted at rest using the server's encryption key, taken from `AI_ENCRYPTION_KEY`, else `SESSION_SECRET`, else derived from `DATABASE_URL`. When you re-enter a secret and save, the value is re-encrypted. The decrypted value is returned only to operators with `can_manage_notifications`.

### Testing a destination

Use **Test** in the destinations row to verify the configuration without waiting for a real event:

1. Click **Test** next to any enabled non-built-in destination.
2. PatchMon enqueues a synthetic event with type `test`, severity `informational`, and the message *"This is a test message from PatchMon notification settings."*
3. A toast confirms the test is **enqueued**. Actual delivery happens through the notifications worker and takes a second or two.
4. The **Delivery Log** updates automatically after about three seconds; look there for the outcome.

> Tests do **not** bypass global rate-limiting. If your destination is already at its per-minute rate cap (60 messages/minute), the test returns `429 Too many notifications; try again shortly`.

Failure cases returned by the test endpoint:

| HTTP | Message | Meaning |
|------|---------|---------|
| `400 Bad Request` | `Destination is disabled` | Enable it first. |
| `404 Not Found` | `Destination not found` | The destination was likely deleted in a parallel tab. |
| `429 Too Many Requests` | `Too many notifications; try again shortly` | Rate limit hit. |
| `503 Service Unavailable` | `Notifications not configured` | The background worker is not running. |
| `500 Internal Server Error` | `Failed to enqueue test` | Redis cannot be reached. |

### Deleting a destination

Click the trash icon in the destinations table. The confirmation dialog warns that the action is permanent. Deleting a destination also deletes every event rule that points at it and its entries in the **Delivery Log**. Scheduled reports that used it skip it. To keep the rules and history, disable the destination instead.

You cannot delete the `internal-alerts` destination (see above).

### What gets stored

Every destination is a database row with:

- A stable UUID (`id`) used by event rules and the delivery log.
- `channel_type` from the list above.
- `display_name`.
- `enabled` boolean.
- `config_encrypted`: the JSON configuration, encrypted with the server's encryption key (`AI_ENCRYPTION_KEY`, else `SESSION_SECRET`, else derived from `DATABASE_URL`) so a database dump does not expose SMTP passwords, ntfy tokens, or HMAC secrets.
- `created_at` / `updated_at` timestamps.

The list endpoint never returns the raw config, only a `has_secret` flag. The decrypted config is fetched on demand from a separate endpoint when the edit modal opens.

### Discord sign-in vs Discord webhooks

The two "Discord" areas in PatchMon are independent:

| Area | Purpose | Where |
|------|---------|-------|
| **Discord Auth** | OAuth2 sign-in, users log in to PatchMon with their Discord account. | Settings → Discord Auth |
| **Discord webhook destination** | Post alerts into a Discord channel via a channel webhook URL. | Reporting → Destinations → Add destination → Webhook |

Configure them separately. The OAuth2 settings are not required to send alerts to Discord.

### Related pages

- [Alerts Overview](#alerts-overview)
- [Notification Routes and Delivery Log](#notification-routes-and-delivery-log)
- [Scheduled Reports](#scheduled-reports)

---

## Chapter 19: Notification Routes and Delivery Log {#notification-routes-and-delivery-log}

### Overview

In PatchMon, a **route** (labelled **Event Rule** in the UI) connects one or more event types, and optionally a severity floor, a host scope, or a match rule, to a **destination**. When an event fires, the notifications engine evaluates every enabled route; each matching route produces a delivery to its destination.

Routes handle fan-out: one `host_down` event can notify your on-call ntfy topic, post to a Discord #alerts channel, and write an internal alert record, all from a single emit.

Both routes and the **Delivery Log** live under **Reporting** in the main navigation:

- **Reporting → Event Rules**: create, edit, and disable routes.
- **Reporting → Delivery Log**: every outbound delivery attempt, sent or failed.

### Permissions

| Action | Permission |
|--------|-----------|
| Create / edit / disable / delete routes | `can_manage_notifications` |
| Read the delivery log | `can_view_notification_logs` |

Admins and superadmins bypass these checks.

### Creating a route

1. Go to **Reporting → Event Rules**.
2. Click **Add event rule**. (Disabled until at least one destination exists. Create one first under [Notification Destinations](#notification-destinations).)
3. Fill in the modal:

| Field | Notes |
|-------|-------|
| **Destination** | Required. Pick from the list of configured destinations. You can only route to enabled destinations; disabled destinations are skipped at delivery time. |
| **Events** | Tick **All events** to match every event type, or tick individual events. Selecting every individual event collapses back to "All events". |
| **Minimum severity** | Floor for the route. Events below this severity are ignored. Order is `informational < warning < error < critical`. |
| **Host groups** | Optional. If any are selected, only events whose host is a member of at least one of the groups match. Leave empty for "any host". |
| **Individual hosts** | Optional. If any are selected, only events for those specific hosts match. Leave empty for "any host". |
| **Enabled** | On by default. Turn off to keep the rule for later without it firing. |

4. Click **Add**.

#### Event type reference

Pick from the same set documented in [Alerts Overview](#alerts-overview). `host_down`, `host_recovered`, `patch_run_completed`, `ssh_session_started`, and so on. You can also select high-volume or low-volume events like `user_login` and `account_locked` to route sign-in telemetry.

#### Host group and host filters combined

If both **host groups** and **individual hosts** are set, the event must satisfy **both** filters. In practice you usually pick one or the other, not both.

Events without a host context (e.g. `server_update`, `user_created`, `api_credential_created`) are filtered out by **any** host scope you add. Leave both scope fields empty to match those as well.

#### Severity, delay, and lifecycle

Per-type **Alert delay** in **Alert Lifecycle** applies *before* the route fan-out: if the event has a configured `alert_delay_seconds`, PatchMon enqueues the delivery with that delay. If a counterpart event fires within the window (for example, `host_recovered` while a delayed `host_down` is queued), the delayed notification is cancelled. Counterpart mapping:

| Delayed event | Cancelled by |
|---------------|--------------|
| `host_down` | `host_recovered` |
| `container_stopped` | `container_started` |
| `host_security_updates_exceeded` | `host_security_updates_resolved` |
| `host_pending_updates_exceeded` | `host_pending_updates_resolved` |

A delayed `host_down` is sent once per outage: later checks that find the host still down do not queue another notification (an alert resolved by hand while the host is still down is not raised again), and a new outage after the host recovers notifies again.

The two messages of a pair in this table reach a destination in order. The second waits until the first has been sent or given up, for at most 30 minutes.

### Editing and deleting routes

Each row in **Event Rules** lists its events by name, the same names the **Alerts** page uses (for example **Reboot failed**), and has **Edit** and **Delete** buttons.

- **Edit** reopens the modal with the saved values. Save to update; the new criteria take effect for the next matching event.
- **Delete** removes the rule entirely. Deliveries already enqueued finish, but no new deliveries are produced.

Disabled routes are displayed with a muted **Disabled** badge and do not receive deliveries. Disable is the safer option if you want to pause a rule temporarily.

### How matching works

For each outgoing event, the server:

1. Looks up all routes whose `event_types` include the event type (or the wildcard `*`).
2. Drops routes whose **destination is disabled**.
3. Drops routes whose `min_severity` is above the event's severity.
4. For each remaining route, applies the host-group and host-ID filters.
5. Deduplicates: events that repeat within a 2-minute window for the same destination are collapsed into one delivery. The fingerprint key is `event_type + reference_id + destination_id + 2-minute bucket`.
6. Rate-limits: each destination is capped at **60 deliveries per minute**. Alerts over the cap are held back and counted, and the destination gets one summary of them (see [Alerts held back by the limit](#alerts-held-back)). The cap does not apply to **API credential created** and **MCP client added** on Internal Alerts, so the limit never keeps them off the Alerts page; on other destinations it does.
7. Enqueues an asynq task to the `notifications` queue with `MaxRetry=5`.

The queue worker then dispatches the delivery according to the destination's channel type (SMTP send, HTTP POST, ntfy publish, or internal alert write).

#### Alerts held back by the limit {#alerts-held-back}

An alert over the cap of 60 a minute is not sent to that destination one by one. Shortly after the next minute starts, the destination gets one message about all of them, for example:

> **198 alerts were held back, including 198 new API credentials, 1 of which can start patching or reboot hosts**
>
> PatchMon sends at most 60 messages a minute to one destination, so it held back 198 alerts for this one.
> Held back: API credential created (198).
> Includes 198 new API credentials, 1 of which can start patching or reboot hosts: check that you expected each of them.

- The summary names the kinds of alert with a count for each, new API credentials and MCP clients first, and says how many of the new API credentials can start patching or reboot hosts. Its link opens the **Delivery Log**.
- It comes on top of the 60 messages. A destination gets at most one summary a minute, so in a longer burst each summary covers what was held back since the last one.
- Its severity is the highest among the alerts it counts, and at least **warning**. Generic webhooks receive it with the event type `alerts_held_back`, and with `held_back_count`, `held_back_at_least`, `held_back_types`, `held_back_can_start_patching` and `held_back_can_reboot_hosts` in `metadata`.
- It goes to the destination itself, whatever its event rules say. You cannot choose it in an event rule.
- Alerts of the same kind about the same host, user or other item count once in a summary, and one that gets through before the summary is taken out of the count. PatchMon keeps track of up to 5,000 alerts for each destination this way and only counts those above it. The summary says **at least** when there were repeats or more than that.
- An alert that PatchMon raises again is sent or counted again. Alerts about a new API credential or MCP client are not raised again, so check those in PatchMon.
- Alerts with a delay that a recovery can cancel, such as **Host agent down**, are counted apart if the limit held them back. They may have resolved since.
- **Internal Alerts** gets no summary, only the entry in the delivery log. A destination that was disabled in the meantime also gets only the entry.
- A summary that cannot be delivered is retried like any other message. After the last try, its alerts go into the next summary, which PatchMon sends about an hour later, or sooner if more alerts are held back. They are kept for 24 hours after the last alert was held back.

### The Delivery Log

The **Delivery Log** tab shows every outbound notification attempt with its result. Use it when a destination is not receiving messages, a webhook recipient reports errors, or you want an audit trail of what went where.

#### Columns

| Column | Meaning |
|--------|---------|
| **Time** | When the delivery was processed, shown as a relative time ("5m ago"). Hover for the exact timestamp. |
| **Status** | `sent` for success (green), `held back` for alerts that the limit of 60 messages a minute kept from the destination (yellow), anything else for failure (red). |
| **Event** | The event type that produced the delivery, by name (e.g. **Host agent down**, **Patch run failed**). |
| **Destination** | The destination's current display name. |
| **Reference** | `reference_type:reference_id`, clickable for `host`, `patch_run`, and `alert` references so you can jump to the source. |
| **Error** | Error message returned by the delivery attempt. Empty for successful deliveries. For `held back`, how many alerts and which kinds. |

#### Pagination

The log is paginated at 50 rows per page. Use the left and right arrows at the bottom to move through history. The most recent deliveries are on page 1.

Reload the page to see the latest entries.

#### Retries

A failed delivery is retried up to 5 times with increasing waits, so up to 6 attempts. Each attempt is its own row in the log.

If every retry fails, there is no further attempt or escalation; diagnose the failure from the **Error** column.

#### Common failure reasons

| Error (excerpt) | Likely cause |
|-----------------|--------------|
| `connect: connection refused` / `i/o timeout` | Destination host is unreachable from the PatchMon server. Check firewall / network. |
| `authentication failed` / `535 5.7.8` | Wrong SMTP credentials or token. Re-edit the destination and re-enter. |
| `400 Bad Request` from Discord/Slack webhook | Webhook URL is wrong, revoked, or the rich payload is malformed for a customised Slack app. |
| `webhook status 400` from Mattermost or Rocket.Chat | The webhook was deleted or the token is wrong, or the target channel no longer exists. Re-copy the URL from the integration page. |
| `403 Forbidden` from ntfy | Topic requires auth you have not provided, or token is expired. |

If an expected entry is missing, check that the route is enabled, the destination is enabled, the event passed the severity and scope filters, and the alert type itself is enabled in **Alert Lifecycle**.

#### Deduplication and rate-limiting in the log

Duplicates suppressed by the 2-minute dedup window do **not** appear in the delivery log; they are silently skipped before a delivery task is created. Alerts held back by the per-minute limit appear as one **Alerts held back** entry with the status `held back`, their number and kinds, not as an entry for each alert. Each try to send the summary has an entry of its own, `sent` or `failed`. Alerts that go into a later summary are not counted in a second `held back` entry. If a destination suddenly stops receiving events, check:

1. The destination is enabled.
2. No route has been deleted.
3. There is no **Alerts held back** entry for it. The limit of 60 messages a minute is per destination.

#### Diagnosing a webhook with `LOG_LEVEL=debug`

The delivery log keeps the first 1,024 characters of what a mail server or webhook answered. It records the outcome of a delivery, not how it was built. To see which payload format a webhook destination actually received, set `LOG_LEVEL` to `debug` (**Settings > Environment**, or the `LOG_LEVEL` env var). Every webhook delivery then writes one line:

```
level=DEBUG msg="webhook dispatch" destination_id=... event_type=host_down
  format=slack_compatible host=chat.example.com body_bytes=229 signed=true
```

| Field | Meaning |
|-------|---------|
| `format` | `discord`, `slack_compatible` or `generic`. This is the payload shape that was sent, so it tells you whether auto-detection recognised your receiver. |
| `host` | Host of the destination URL. The path is deliberately omitted because it carries the webhook's secret token. |
| `body_bytes` | Size of the JSON body, useful when a receiver enforces a size limit. |
| `signed` | Whether an HMAC signature header was attached. |

If `format` is `generic` for a chat server you expected to be recognised, the URL is not on a `/hooks/<token>` path. The delivery still works, because the generic body carries a `text` key, but the message will be less richly formatted. The destination form shows the same detection result before you save.

Debug level is verbose across the whole server, so turn it back to `info` once you have the answer.

### App links in notifications

Event notifications include an `app_link` in their metadata pointing back to the most relevant page in PatchMon:

| Reference type | Link |
|---------------|------|
| `patch_run` | `/patching/runs/<id>` |
| `host` | `/hosts/<id>` |
| `alert` | `/hosts/<host_id>` if known, otherwise `/` |
| `user` | `/settings/users` |

Formatters for each channel render this as a clickable button (Discord/Slack rich embeds), an `<a>` tag (email), or a `Click` action (ntfy).

### Related pages

- [Alerts Overview](#alerts-overview)
- [Notification Destinations](#notification-destinations)
- [Scheduled Reports](#scheduled-reports)

---

## Chapter 20: Scheduled Reports {#scheduled-reports}

### Overview

A **scheduled report** is a periodic fleet summary that PatchMon renders to HTML and CSV and delivers through one or more notification destinations on a cron schedule. Use them to keep leadership and on-call teams informed about compliance posture, patching throughput, pending updates, and open alerts, without anyone needing to log into the UI.

Scheduled reports are managed under **Reporting → Scheduled Reports**. They share the same destinations as event-driven notifications, so any email, webhook, or ntfy destination you have already set up can receive reports too.

All scheduled reports together can have 8 MB of settings, and so can all event rules and all enrolment and API tokens. That is room for thousands of each; only rules with long lists of single hosts get near it, so choose host groups there. A new one beyond the limit is refused with a message. What is stored already stays. Between 8 and 16 MB an existing event rule, report or token can still be edited, but one edit can make it 64 KB longer at most; above 16 MB it can only stay as long or get shorter. A list with more than the server can show, which can only be left from an older version, is refused with a message and the five largest entries. For API clients, `GET /notifications/routes`, `/notifications/scheduled-reports` and `/auto-enrollment/tokens` with `?fields=id,name` always answer with the ID, name and size of up to 1,000 entries, the largest first; delete one with `DELETE` and its ID.

### Permissions

Creating, editing, running, and deleting scheduled reports requires `can_manage_notifications`. Admins and superadmins bypass the check. Users without the permission see the tab, but it is empty.

To include host-group scoping, the user must also have `can_view_hosts` (so the group picker can populate).

### Creating a report

1. Open **Reporting → Scheduled Reports**.
2. Click **New report**. (Disabled until at least one destination exists. Create one under [Notification Destinations](#notification-destinations).)
3. Fill in the modal:

| Field | Notes |
|-------|-------|
| **Report name** | Required. Shown in the table and used in the email subject. |
| **Schedule** | Frequency + time of day. See [Schedule options](#schedule-options). |
| **Sections** | Which blocks to include in the rendered report. See [Report sections](#report-sections). |
| **Deliver to** | Tick every destination that should receive this report, up to 20. Saving more is refused with a message that says how many the report has. |
| **Scope to host groups** | Optional. Limit the report's per-host sections to the selected host groups. Leave empty for fleet-wide. |
| **Top rows per section** | Numeric cap on per-host lists, defaults to **20**, at most **500**. |
| **Enabled** | On by default. Disable to keep the report saved but paused. |

4. Click **Create**.

After creation, the report appears in the table with its next run time, status badge, and action buttons.

### Schedule options

The modal composes a standard five-field cron expression for you, so you rarely see cron syntax directly. Frequencies and the resulting cron:

| Frequency | Cron produced | What it means |
|-----------|---------------|---------------|
| **Daily** | `M H * * *` | Every day at the chosen time. |
| **Weekdays (Mon to Fri)** | `M H * * 1-5` | Mondays to Fridays at the chosen time. |
| **Weekly** | `M H * * D,D,…` | The chosen days of the week. Pick one or more via the Mon/Tue/… toggle buttons. |
| **Monthly** | `M H D * *` | The chosen day of the month (`1st`, `15th`, or a custom day from 1 to 31). A month without that day is skipped. |

All schedules evaluate in the **server timezone** configured in PatchMon settings; the modal labels this next to the time picker. A report keeps the server time zone it was created with, even if you edit it. To use a new time zone, delete the report and create it again.

The schedule is displayed on the table in plain English ("Daily at 08:00", "Weekdays at 09:30", "15th of month at 06:00"), computed from the underlying cron.

### Report sections

Each report is a composition of **sections**, ticked independently:

| Section | Content |
|---------|---------|
| **Executive summary** | Total hosts, average compliance score, critical hosts, compliant hosts, plus a patching overview (runs, completed, failed, running). |
| **Compliance summary** | Passed rules, failed rules, critical hosts, hosts with no recent scan. |
| **Recent patch runs** | The latest patch runs, at most 10. |
| **Hosts / status** | Hosts with their status, whatever it is. |
| **Open alerts** | Currently active alerts grouped by severity. |
| **Hosts by outstanding updates** | Top hosts sorted by pending updates (respects the **Top rows per section** cap). |
| **Top outdated security packages** | Packages with the most hosts needing a security update. |

New reports default to **Executive summary + Compliance summary + Recent patch runs** unless you customise the selection.

### Delivering a report

Every tick in **Deliver to** adds a destination to the report's fan-out. At run-time, PatchMon:

1. Renders the HTML body and CSV attachment once.
2. Resolves the destinations (skips disabled and deleted ones).
3. Sends the same payload to each destination once, one after another.
4. Plans the next run. This happens at every end, also when the report could not be built or has no destination that is switched on.

A report that was already being sent when the server stopped is not sent again. Its next run happens as scheduled.

A report that comes to more than 10 MB is not sent. The server log says so on the line `scheduled_report: not sent`. Choose fewer sections, fewer rows per section or a smaller host group.

A report whose host groups cannot be read is not sent either, and the log has the same line. Edit the report and save it again. When a report is saved through the API, a `definition` with an unknown field or a value of the wrong type is refused.

For each channel type the payload adapts:

| Destination | What the recipient sees |
|-------------|------------------------|
| **Email** | HTML email. The subject is `PatchMon Report: <report name>`. The CSV is not attached; only generic webhooks receive it in full. |
| **Webhook** | Generic webhooks receive JSON with `kind` (`scheduled_report`), `subject`, `html`, `csv` and `text`. Discord and Slack-compatible chats receive a shortened text version. |
| **ntfy** | Push notification with the report as plain text, shortened. No link. |
| **Internal Alerts** | Not supported for reports. Ticking it sends nothing. |

Report deliveries do not appear in the **Delivery Log**. A failed send is written to the server log as `scheduled_report: send failed`.

### Running a report manually

Click the green **Play** button in the report's row to run it immediately. The report is queued for instant execution and delivered to the configured destinations.

Manual runs skip disabled destinations.

Disabled reports show the play button greyed out. Enable the report (or edit and tick **Enabled**) before running. The button tooltip tells you why it is unavailable.

### Editing and deleting

- **Edit** reopens the same modal pre-filled with the current schedule, sections, and destinations. Saving re-computes the next run time.
- **Delete** removes the report permanently.
- **Enabled switch**: edit the report and toggle **Enabled** in the modal. Disabled reports keep their schedule but do not fire until re-enabled; their next-run time is still displayed.

### How scheduling works internally

Scheduled reports are stored in the `scheduled_reports` table. On create or update, PatchMon computes the next run via the cron expression in the server's timezone and writes it to `next_run_at`. The scheduler queues the report for that time, and an hourly check catches a report that was missed.

When the task executes, the worker:

1. Re-reads the report row.
2. Aborts if it has been disabled since enqueue.
3. Renders the HTML and the CSV once.
4. Sends it to each destination once, one after another.
5. Updates `last_run_at` and queues the next occurrence.

Because the schedule is stored as a cron string plus a timezone, the time follows daylight saving. A report planned for the hour that is skipped in spring is not sent that day, and one planned for the hour that is repeated in autumn is sent twice.

### Known limits

- One report goes to at most 20 destinations. A report saved with more by an earlier version keeps running and goes to the first 20 that are enabled; saving it again with more than 20 is refused until you remove some.
- One run has five minutes for rendering and sending. When slow destinations use up that time, the ones not reached yet are left out of that run and the server log says how many. The next run is planned as usual.
- A delivery that fails is not tried again until the next run. Use the **Play** button to send the report again to every destination.
- There is no "skip next run" option. To skip a single run, disable the report before its scheduled time, then re-enable it afterwards.
- Report templates cannot be changed. The layout is fixed; choose sections and the host-group scope instead.

### Related pages

- [Alerts Overview](#alerts-overview)
- [Notification Destinations](#notification-destinations)
- [Notification Routes and Delivery Log](#notification-routes-and-delivery-log)

---

## Chapter 21: Web SSH Terminal {#web-ssh-terminal}

### Overview

PatchMon ships an in-browser SSH terminal that lets operators connect to any monitored Linux, FreeBSD or Windows host without leaving the web UI. Windows hosts need the OpenSSH Server feature enabled first; see [Windows hosts](#web-ssh-terminal-windows). The terminal is a full xterm with line editing, colours, scrollback, resize, and keyboard shortcuts, powered by a WebSocket between the browser and the PatchMon server.

Two connection modes are supported:

- **Direct**: the PatchMon server dials the host's SSH port (22 by default) and bridges the session. Use this when your server has network reach to the hosts.
- **Proxy**: the PatchMon server asks the host's own agent to open a local SSH connection (to `localhost:22` on the host) and tunnels it back through the agent's existing outbound WebSocket. **No inbound SSH port exposure required on the target host.**

Authentication to the host uses an SSH password or an SSH private key (with an optional passphrase). Authentication to PatchMon itself is handled by your existing session cookies plus a one-time **ticket** described below.

The web SSH terminal is part of every edition, including Community.

### Permissions

| Role | Web SSH access |
|------|----------------|
| **admin** / **superadmin** | Always granted. |
| Any other role | Requires `can_use_remote_access` on the role permissions. |

Users without `can_use_remote_access` attempting to open the terminal are rejected with HTTP `403 Access denied` during the WebSocket handshake.

Removing `can_use_remote_access` from a role closes every web SSH terminal that users of that role have open. A user whose role changes when they sign in through SSO with role sync on has their open terminals closed too.

Up to 50 web SSH terminals can be open at once. The next one says so and closes: close a terminal and connect again.

The **Terminal** tab on the host detail page is only shown to users whose role has `can_use_remote_access`.

### Opening a terminal

1. Go to **Hosts** and click the host you want to connect to.
2. On the **Host Detail** page, open the **Terminal** tab.
3. Pick the **Connection mode** (**Direct** or **Proxy via Agent**).
4. Enter the SSH **username** (defaults to `root`, or `Administrator` on Windows hosts; on a Mac it starts empty with the hint "Your macOS username". The last-used username per host is cached in your browser's local storage and takes precedence).
5. Choose an **Authentication method**:
   - **Password**: type the host password.
   - **SSH Key**: paste the private key (OpenSSH or PEM format) and the passphrase if encrypted.
6. Adjust the **SSH port** if needed (default `22`).
7. If you picked **Proxy via Agent**, set the **Proxy Target Host** (default `localhost`) and the port (default `22`). These are the destination the agent will dial, typically `localhost:22` when you want the agent to SSH into its own host.
8. Click **Connect**.

Once the green *"SSH connection established"* line appears, the terminal is live and interactive.

#### Connecting to a Mac

On a Mac the connection form shows a **Connecting to a Mac** panel with three steps:

1. Turn on **Remote Login** in **System Settings → General → Sharing** on the Mac.
2. For Proxy mode, set `ssh-proxy-enabled: true` in `/etc/patchmon/config.yml` on the Mac, then restart the agent with `sudo launchctl kickstart -k system/net.patchmon.agent`.
3. Sign in with your macOS user name. The root account is disabled on macOS.

The Operator Guide section *Remote terminal on macOS* has the details.

Your SSH credentials are **never stored** by the server or browser. They are sent over the authenticated WebSocket once at connect time and held in browser state only for the life of the session. Disconnecting clears them from memory.

### Direct mode

In Direct mode, the PatchMon server dials the host directly:

1. Browser → `POST /api/v1/auth/ssh-ticket` with `{ "hostId": "<id>" }`. Requires your PatchMon session cookie. Returns a 30-second, single-use ticket tied to the login session that requested it.
2. Browser opens `wss://<patchmon-host>/api/v1/ssh-terminal/<hostId>?ticket=<ticket>`.
3. Server consumes the ticket (deleted from Redis on use), checks that the login session is still signed in, validates the user is active and has permission, and upgrades to WebSocket. A ticket from a session that has since signed out, or been ended by an admin disabling the user, changing their role, resetting their password or unlinking their SSO identity, is refused.
4. Browser sends the `connect` message with auth credentials, terminal size, and connection mode.
5. Server dials `host.ip` (falling back to `host.hostname`) on the chosen port, authenticates with password or private key, and starts an interactive shell.

**Host key verification (trust on first use)**: host keys are always verified against a PatchMon-managed `known_hosts` file. The first time a host is contacted its key is recorded and the connection is accepted; on later connections a key that no longer matches is rejected as a possible man-in-the-middle and the session fails. The key is recorded against the host's ID and the SSH port, not its address, so it still applies after the host's IP or hostname changes. Keys recorded by earlier releases are carried over once, after the upgrade. In the stock Docker image this file is not on a persistent volume, so recorded keys reset when the container is recreated and the next connection re-records them. To keep keys across upgrades, set `PATCHMON_SSH_KNOWN_HOSTS` to a path on a mounted volume.

**Use Direct mode when:**
- The PatchMon server has network reach to the host on the SSH port.
- You accept bridging SSH via the server host rather than via the host's agent.

### Proxy mode

Proxy mode routes the SSH session through the host's existing agent WebSocket, avoiding the need to expose an SSH port inbound to PatchMon.

> **Note:** Proxy mode sends your password, or your private key and passphrase, to the PatchMon agent on the host to sign in. Use it only with hosts you trust, and prefer a key that you do not use anywhere else. The connection form shows the same notice when you choose **Proxy via Agent**. In Direct mode the PatchMon server signs in itself and does not send them to the agent.

Flow:

1. Browser → ticket + WebSocket as in Direct mode.
2. Server receives the `connect` message with `connection_mode: "proxy"`.
3. Server generates a 16-byte session ID, stores a proxy session record, and sends `{ "type": "ssh_proxy", "session_id": …, "host": "localhost", "port": 22, "username": … }` over the agent's existing WebSocket.
4. The agent dials `<proxy_host>:<proxy_port>` (defaults `localhost:22`) **on its own host** and pipes the stream back to the server over the WebSocket as `ssh_proxy_data` frames. For security, the agent resolves `proxy_host` and connects only if the result is a loopback address or an address on one of the host's own network interfaces; it cannot be used to reach other machines through the agent. A public address that NAT forwards to the host is not on its interfaces, so use `localhost`. With agents older than 2.2.0, the server accepts only `localhost` and the interface addresses the agent reported.
5. The server forwards those frames to the browser as terminal `data` events.

**Agent config requirement.** Proxy mode requires `integrations.ssh-proxy-enabled: true` in the agent's `/etc/patchmon/config.yml`. This setting is not pushed from the server. It has to be set manually and the agent service restarted. If the agent rejects the request, the terminal shows *"Agent not connected"* or an agent-supplied error.

**Use Proxy mode when:**
- The host has no inbound SSH exposure (behind NAT, in a restricted VPC, behind a corporate firewall).
- You already trust the agent's outbound connection to PatchMon and want to reuse it.
- You want to SSH to `localhost` through the agent without punching holes through the edge firewall.

### Windows hosts {#web-ssh-terminal-windows}

The Terminal tab works on Windows hosts through the OpenSSH Server that ships with Windows. PatchMon does not install or enable it for you. On Windows hosts the tab shows a short reminder of this above the connection form.

**Enable OpenSSH Server.** Run in an elevated PowerShell on the host:

```powershell
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
Start-Service sshd
Set-Service -Name sshd -StartupType Automatic
```

If the feature is already installed, the first command changes nothing; you still need to start the service and set it to start automatically.

**Allow port 22.** Installing the feature normally creates the `OpenSSH-Server-In-TCP` firewall rule. Check, and create it if it is missing:

```powershell
if (-not (Get-NetFirewallRule -Name "OpenSSH-Server-In-TCP" -ErrorAction SilentlyContinue)) {
    New-NetFirewallRule -Name "OpenSSH-Server-In-TCP" -DisplayName "OpenSSH Server (sshd)" `
        -Enabled True -Direction Inbound -Protocol TCP -Action Allow -LocalPort 22
}
```

The firewall rule matters for **Direct** mode, where the PatchMon server dials the host. **Proxy** mode connects to `localhost:22` from the agent on the host itself, so it needs only the service running and `ssh-proxy-enabled: true` in `C:\ProgramData\PatchMon\config.yml`.

**Username.** On Windows hosts the username defaults to `Administrator`. Any local administrator or domain account allowed to log on works; for a domain account use `DOMAIN\user` or `user@domain`. On Windows client editions (Windows 10 and 11) the built-in Administrator account is disabled by default, and on non-English installs it has a localised name (for example `Administrateur`), so sign in with your own administrator account instead. A username you have used before on that host is remembered and takes precedence.

**Key authentication.** For an account in the local Administrators group, Windows OpenSSH ignores the user's own `~\.ssh\authorized_keys` and reads `C:\ProgramData\ssh\administrators_authorized_keys` instead. The file must be writable only by Administrators and SYSTEM, or sshd silently refuses the key:

```powershell
Add-Content -Path C:\ProgramData\ssh\administrators_authorized_keys -Value "ssh-ed25519 AAAA... you@example"
icacls.exe C:\ProgramData\ssh\administrators_authorized_keys /inheritance:r /grant "Administrators:F" /grant "SYSTEM:F"
```

Accounts that are not administrators use `C:\Users\<user>\.ssh\authorized_keys` as usual. Paste the matching private key into the **SSH Key** field in the Terminal tab.

**Shell.** The session opens in `cmd.exe`, the Windows OpenSSH default. Type `powershell` to switch for the rest of the session. To change the default for every SSH login on the host, set the `DefaultShell` value under `HKLM:\SOFTWARE\OpenSSH` on the host; PatchMon uses whatever shell sshd starts.

### One-time tickets for WebSocket auth

WebSocket upgrades cannot include the normal authentication cookies reliably across all browsers, and passing long-lived tokens via query parameters would expose them in server logs and browser history. PatchMon avoids both problems with **one-time tickets**:

- Tickets are 64 hex characters, generated from `crypto/rand` on the server.
- Tickets live in Redis with a **30-second TTL**.
- A ticket carries the user ID and the host ID it was minted for.
- The WebSocket handler **consumes** the ticket on first use (atomic `DEL`). A second attempt to open a WebSocket with the same ticket fails with `Invalid or expired ticket`.
- Ticket validation also verifies the `hostId` in the URL matches the one encoded in the ticket. Stolen tickets cannot be reused against a different host.

You get the ticket implicitly by clicking **Connect** in the UI; there is no operator-visible ticket string.

### Keyboard and terminal interactions

The embedded xterm supports the usual shortcuts:

| Action | Shortcut |
|--------|----------|
| Copy selection | Browser-standard (Ctrl+Shift+C / Cmd+C) |
| Paste | Ctrl+Shift+V / Cmd+V |
| Send Ctrl+C to the remote | Ctrl+C (when no selection) |
| Scrollback | Mouse wheel or trackpad |
| Clear screen | Remote `clear` command |

The terminal automatically resizes when the PatchMon browser window resizes. After opening the AI Assistant panel, resize the window to refit it. The server is notified over the WebSocket so the remote TTY keeps `cols` and `rows` in sync. Resize events are honoured in Direct mode (when supported by the remote SSH server) and in Proxy mode via `ssh_proxy_resize` messages to the agent.

Terminal output is also captured in a rolling 5 000-character buffer for the [AI Terminal Assistant](#ai-terminal-assistant), if enabled.

### Session lifetime and idle timeout

- **Ticket TTL**: 30 seconds. A session that takes longer than that to start must re-request a ticket.
- **Idle disconnect**: after **15 minutes** with no terminal activity the session is closed automatically. A visible warning appears 1 minute before the disconnect. Only what you type resets the timer. Output from the host does not, so run long jobs inside `tmux` or `screen`.
- **Manual disconnect**: click **Disconnect** before you leave the host page. Switching tabs on the host page keeps the terminal open, and leaving the page does not end the session. Disconnect also clears the credentials from the form.
- **Ending the sign-in session**: each terminal belongs to the sign-in session that opened it. Signing out, revoking that session from your profile, revoking all your other sessions, or changing your own password (which signs out your other sessions) closes the terminals those sessions opened. Terminals opened from the session you are still using stay open. Signing out works the same way after a long idle spell, when the browser's short-lived access token has already expired.

### What happens when the WebSocket drops

- If the server-side SSH process exits (e.g. you type `exit` on the remote shell), the terminal shows *"SSH connection closed"* and the WebSocket stays open for a potential new `connect`.
- If the WebSocket drops, the terminal does not reconnect. The connection form comes back and you click **Connect** again. An abnormal close (`1006`) shows *"Connection failed: Session may have expired. Please refresh the page or log in again."*, even when the cause was the network.

### Auditing

Every successful ticket mint (i.e. the user has requested a terminal session) fires an `ssh_session_started` event:

- Severity: `informational`.
- Metadata: `host_id`, `host_name`, `user_id`.
- Reference: the host record.

Route this event type to a destination (for example, a `#security` Discord channel) if you want a live audit trail of all web SSH sessions. Configure routing in [Notification Routes and Delivery Log](#notification-routes-and-delivery-log).

Server logs also record each upgrade and ticket consumption under `ssh-terminal connected` and `ssh-terminal ticket invalid` log lines.

### Troubleshooting

| Symptom | Likely cause and fix |
|---------|---------------------|
| *"Authentication required. Please log in again."* when clicking **Connect** | Your PatchMon session cookie is missing or expired. Refresh the page and sign in. |
| *"Invalid or expired ticket"* on upgrade | More than 30 seconds elapsed between ticket mint and WebSocket open, or the ticket was already consumed. Retry; PatchMon mints a new ticket on the retry. |
| *"Agent not connected."* in Proxy mode | Host's agent WebSocket is down. Verify from **Host Detail → Status**; restart the agent service on the host. |
| *"SSH proxy is not enabled."* | Set `integrations.ssh-proxy-enabled: true` in the agent's `config.yml` and restart the agent service. |
| *"Failed to parse private key"* | Key is encrypted: add the passphrase. Or the key format is unsupported; use OpenSSH or PEM PKCS#8. |
| Windows host: *"connection refused"* or a timeout | OpenSSH Server is not installed or `sshd` is stopped, or (Direct mode) port 22 is blocked by the Windows firewall. See [Windows hosts](#web-ssh-terminal-windows). |
| Windows host: key is rejected but the password works | The account is a local administrator, so sshd reads `C:\ProgramData\ssh\administrators_authorized_keys`, not the user's own file. Check that file and its permissions. |
| *"host key verification failed: this host's SSH key has changed …"* | The host presented a different SSH key than the one recorded on first use. The message shows both fingerprints and the name of the saved key. Compare the new fingerprint with the host's own (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the host). If the host was rebuilt or its key replaced, a server administrator removes the saved key with `ssh-keygen -R '<name from the message>' -f <known_hosts path>`; then reconnect to record the new key. If nobody changed the key, do not connect. |
| *"Failed to initialise host key verification"* or *"PatchMon could not use its file of saved SSH host keys …"* | The server cannot read or write its `known_hosts` file, or could not carry over the keys saved by an earlier release. See [Repairing the host key file](#repairing-the-host-key-file). |
| *"This server does not open SSH connections to this host's address"* | The host's address is link-local or a cloud metadata address, or the server runs with private outbound addresses blocked. Use Proxy mode. |
| *"No SSH server answered at the host's address"* | The port is closed, filtered or not an SSH server, or the server cannot reach the host. The server log gives the reason. |
| *"Proxy host must be localhost or an address on one of the host's own network interfaces"*, or *"the target is not this machine"* | In Proxy mode the agent only connects to its own machine. Set **Proxy Target Host** to `localhost`. |

#### Repairing the host key file {#repairing-the-host-key-file}

When Direct mode shows *"Failed to initialise host key verification"* or *"PatchMon could not use its file of saved SSH host keys …"*, the server log has a line starting `ssh-terminal host key init failed`, `saved SSH host keys not carried over` or `ssh-terminal direct connection failed`, with the file's path and the `error`.

1. **`permission denied` or `read-only file system`:** make the file and its folder writable for the user the server runs as. The folder matters: the server writes a new copy beside the file and swaps it in. If only the file is mounted into the container, mount its folder instead.
2. **An error naming a line number:** that line is damaged. Copy the file somewhere safe, then delete that line. The host it belonged to is recorded again at its next connection, so compare the fingerprint first.
3. **Nothing in the file is worth keeping:** stop using Direct mode, move the file away and connect again. Every host is then treated as new, so compare each fingerprint at its first connection.

Connect again after each change; the server does not need a restart.

### Related pages

- [AI Terminal Assistant](#ai-terminal-assistant)
- Managing the PatchMon Agent
- Agent Configuration Reference

---

## Chapter 22: AI Terminal Assistant {#ai-terminal-assistant}

### Overview

The **AI Terminal Assistant** is an optional chat panel inside PatchMon's [Web SSH Terminal](#web-ssh-terminal). Operators open it alongside the terminal to ask questions about what they are seeing ("why did `apt` fail?", "how do I restart this service?", "explain this stack trace") and get answers from an LLM of their choice. The assistant can also turn code snippets in its replies into paste-to-terminal actions, so you stay inside a single window.

The assistant uses PatchMon as a proxy to a supported third-party AI provider (OpenRouter, Anthropic, OpenAI, or Google Gemini). The provider, model, and API key are configured once at the system level; individual operators don't have to set anything up.

Web SSH shipped in 1.4.0, and the AI assistant in the same release.

### Supported providers

Four providers are supported in 2.0, each with a curated list of models:

| Provider | Default model | Additional models |
|----------|---------------|-------------------|
| **OpenRouter** | `anthropic/claude-sonnet-5.5` | Claude Haiku 5.5, GPT-4o, GPT-4o Mini, Gemini 3.8 Flash, Llama 3.1 70B |
| **Anthropic** | `claude-sonnet-5-5` | Claude Opus 5.5, Claude Haiku 5.5 |
| **OpenAI** | `gpt-4o-mini` | GPT-4o, GPT-5.6 Sol |
| **Google Gemini** | `gemini-3.5-flash-lite` | Gemini 3.6 Flash, Gemini 3.8 Flash |

If a saved model has since been retired by its provider, PatchMon uses that provider's default model instead, so the assistant keeps working without you re-saving the settings. A saved model that is no longer in the list but still served by its provider (for example Gemini 2.5, which Google now offers only to accounts that used it before) stays selected until you pick another.

Pick one provider per PatchMon deployment. To change providers, edit the AI settings. A stored key belongs to its provider: when you switch, PatchMon asks first, then removes the key and turns the assistant off. Save a key for the new provider, then turn **Enable AI Assistant** back on.

### Availability

The AI assistant is part of every edition, including Community. You supply your own provider API key.

### Permissions

| Area | Permission |
|------|-----------|
| Configure AI settings (provider, model, API key) | `can_manage_settings` |
| Use the AI assistant in a terminal | Any user who can open the SSH terminal (admin/superadmin, or `can_use_remote_access`) |

There is no separate per-user toggle. If AI is enabled at the system level and you have terminal access, the assistant is available to you.

### Configuring a provider

Go to **Settings → AI Terminal**.

#### 1. Pick your provider

Use the **Provider** dropdown. The **Model** dropdown below it repopulates with that provider's models and auto-selects the provider's default. Changing the provider removes the stored API key (a key belongs to one provider) and turns the assistant off; PatchMon asks before it does so.

#### 2. Enter your API key

Each provider issues its own key:

| Provider | Get your key from |
|----------|-------------------|
| OpenRouter | [openrouter.ai/keys](https://openrouter.ai/keys) |
| Anthropic | [console.anthropic.com/settings/keys](https://console.anthropic.com/settings/keys) |
| OpenAI | [platform.openai.com/api-keys](https://platform.openai.com/api-keys) |
| Gemini | [aistudio.google.com/apikey](https://aistudio.google.com/apikey) |

Paste the key into the **API Key** field and click **Save**. PatchMon encrypts the key with `AI_ENCRYPTION_KEY` if set, otherwise with `SESSION_SECRET`, before writing it to the database. The key is never returned to the browser after saving; only a boolean "is set" flag is exposed via the API.

> **API Key Needs to be Re-entered.** If PatchMon later fails to decrypt the stored key (for example, because `AI_ENCRYPTION_KEY` or `SESSION_SECRET` was changed), the settings page shows a yellow banner. Re-enter the key to clear it.

The key is saved for the provider the page shows. Over the API (`PUT /ai/settings` and `PUT /settings`), send `ai_provider` with `ai_api_key`: a key without a provider, or an unknown provider, is refused with 400.

To take a key out without entering another, click **Remove key**. That also turns the assistant off.

#### 3. Test the connection

Click **Test Connection**. The server sends a one-sentence round-trip to the configured provider and checks the response. A green check plus *"AI connection test successful"* confirms everything works; a red error means the key is wrong, the model is unavailable, or the provider is unreachable from the PatchMon server.

#### 4. Enable the assistant

Flip the **Enable AI Assistant** toggle at the top of the page. It can be turned on once a key is saved. Until this is on, the chat panel inside the SSH terminal is hidden for everyone.

### Using the assistant in a terminal

1. Open a web SSH terminal to any host (see [Web SSH Terminal](#web-ssh-terminal)).
2. Click **AI Assistant** in the terminal toolbar to open the assistant panel on the right.
3. Type a question and press **Enter**. Example questions:
   - *"The `systemctl status nginx` output says `(code=exited, status=1/FAILURE)`. What's wrong?"*
   - *"How do I check disk usage on this Ubuntu host?"*
   - *"Explain this error message."*
4. The assistant replies inline. Code snippets (fenced with triple backticks or tagged as commands) get a **Send to terminal** button that puts the command into the terminal without typing.

The panel is a normal chat. You can keep asking follow-ups and the assistant keeps context.

### What data is sent to the provider

Each request to `/api/v1/ai/assist` includes:

- The **system prompt**: hardcoded in PatchMon, positions the model as a terminal helper for Linux/Unix administration.
- The **terminal context**: the last ~3 000 characters of terminal output captured from the browser buffer, wrapped in Markdown fences, so the model can read what you're seeing. The server caps the uploaded context at 10 000 characters as a safety net.
- The **conversation history**: up to the last 10 messages (user + assistant) from the current chat session, each trimmed to 2 000 characters.
- The **question**: your current message, 1–2 000 characters.

The question is then proxied to the provider you configured (OpenRouter, Anthropic, OpenAI, or Gemini). PatchMon does not retain the request beyond the normal server access log.

The terminal does not send what you type for completion. The `/api/v1/ai/complete` endpoint exists for API clients and takes up to 5,000 characters of context and a command of 2 to 500 characters.

#### Privacy considerations

- Terminal output you capture in the buffer **is** sent to the third-party provider as context. If you've just run a command that shows sensitive data (API keys, secrets, customer data), clear the terminal or don't ask the assistant about it.
- Your provider's terms of service govern what they may do with the request. Review the provider's data-processing policy before enabling on production hosts. OpenRouter, Anthropic, OpenAI, and Gemini all publish policies.
- API key secrecy: keys are encrypted at rest and never echoed back over the API. Admins with database access could still read the encrypted value; change `AI_ENCRYPTION_KEY` and `SESSION_SECRET` only when you mean to, because stored keys must then be entered again.
- All provider traffic leaves the PatchMon server over HTTPS directly to the provider's endpoint. PatchMon does not route it through any intermediate service.

If these trade-offs are not acceptable for a particular environment, leave the assistant disabled. The normal SSH terminal works fine without it.

### Rate limiting

Each user is limited to **30 AI requests per minute** across `assist` and `complete` combined. The limit is enforced in Redis with a 60-second window. Exceeding the limit returns `429 Rate limit exceeded. Please wait a moment.` The panel shows the error inline and you can retry after the window resets.

Rate limiting is per PatchMon user, not per IP. It exists to protect your provider spend, not to throttle normal interactive use. 30/min is plenty of headroom for a single operator, while catching runaway scripts.

### Input and response limits

- Questions: 1–2 000 characters. Longer input is rejected with `400`.
- Context: 10 000 characters max (server trims longer input).
- Conversation history: last 10 messages sent to the provider.
- Per-message trim: 2 000 characters.
- Completion input: 2–500 characters.
- Completion context: 5 000 characters.
- `max_tokens` per assistant reply: **1024**, or more for models that reason before they answer.
- Assistant `temperature`: **0.7** (creative but focused).
- Completion `temperature`: **0.2** (conservative).

These values match the product defaults in `internal/ai/service.go` and are not currently configurable via the UI.

### Enabling and disabling

- **Per-deployment**: the admin toggle in **Settings → AI Terminal**. Off = panel is hidden for everyone.
- **Per-user** (soft): any user can simply keep the panel closed. There is no per-user opt-out flag.
- **Emergency off**: turn off **Enable AI Assistant** in **Settings → AI Terminal**, or click **Remove key**, which does the same and deletes the stored key. The server-side AI endpoints then return `400 AI assistant is not enabled`. If the key may have leaked, revoke it at the provider as well.

### Troubleshooting

| Symptom | Likely cause |
|---------|-------------|
| AI panel does not appear in the terminal | AI is not enabled in settings, or no API key is set. |
| *"AI assistant is not enabled"* in the panel | Toggle is off in settings. |
| *"AI API key not configured"* | Key field is empty or decryption failed. Re-enter the key. |
| *"Rate limit exceeded. Please wait a moment."* | 30 requests/minute cap hit for your user. Back off and retry. |
| Test connection fails with `401` from provider | API key is wrong or revoked. Re-issue and re-enter. |
| Test connection fails with `404 model not found` | The model listed in PatchMon is not available on your account. Switch to a different model in the dropdown. |
| *"… could not be reached"* | The PatchMon server could not connect to the provider. Check its internet access, DNS and outbound proxy. The server log has the reason, on the line `AI provider call failed`. |
| *"… took too long to answer"* | The provider did not answer within 55 seconds: try again, ask a narrower question or choose a faster model. If it happens every time, the connection itself may be timing out, for example because a firewall drops it. Check that the PatchMon server can reach the provider. |
| *"… sent an answer that PatchMon could not read"* | Something other than the provider probably answered, such as an outbound proxy's sign-in page. The server log has the reason. |
| Replies are truncated mid-sentence | The response hit the length limit. Ask a narrower follow-up or paste a smaller context. |

### Related pages

- [Web SSH Terminal](#web-ssh-terminal)

---

## Chapter 23: Users, Roles, and RBAC {#users-and-roles-rbac}

PatchMon uses role-based access control (RBAC) to decide who can see and do what inside the application. Every user has exactly one role, and every role is a collection of permissions. This page covers the built-in roles, the full permission list, and how to manage users and roles from the Settings UI.

> **Related pages:**
> - Setting Up OIDC / Single Sign-On: authenticate users against an external IdP
> - Setting Up Microsoft Azure Entra ID (SSO) with PatchMon: Entra-specific walkthrough
> - [Two-Factor Authentication](#two-factor-authentication): per-user TOTP and trusted devices

---

### The Built-In Roles

PatchMon ships with five roles. You see these in **Settings → Users** (in the **Role** dropdown) and in **Settings → Roles** (as the matrix columns).

| Role | Default Permissions | Typical Use |
|------|--------------------|-------------|
| **Super Admin** (`superadmin`) | Everything, including managing other superadmins | The very first user, or dedicated platform owners |
| **Admin** (`admin`) | Everything except managing other superadmins | Day-to-day platform administrators |
| **Host Manager** (`host_manager`) | Everything in Host & Infrastructure; Monitoring except **View Notification Logs**; Operations except **Manage Approval Rules**; plus **Manage Notifications** and **Export Data** | NOC / Ops engineers |
| **User** (`user`) | Monitoring except **View Notification Logs**, plus **Subscribe to Calendar** and **Export Data** | Engineers who need to look but not break |
| **Readonly** (`readonly`) | Monitoring except **View Notification Logs**, plus **Subscribe to Calendar** | Auditors, read-only dashboards, management |

Two important rules about built-ins:

- **Cannot be deleted.** `superadmin`, `admin`, `host_manager`, `user` and `readonly` are always present. The server refuses to delete them.
- **The core three cannot have their permissions edited.** `superadmin`, `admin` and `user` are *locked*: their editor opens, but the tick boxes are disabled. `host_manager` and `readonly` can still be edited if you want to tune them.

> **First user is always Super Admin.** When PatchMon is first installed and has no users, the setup wizard creates the initial account as `superadmin`, regardless of what role you type. If OIDC is configured for auto-create before first boot, the very first OIDC login is also promoted to `superadmin` automatically so you cannot lock yourself out. On PatchMon Cloud the first superadmin is the person who signed up for the instance, through **Continue with your PatchMon account**; see [Signing in with your PatchMon account](#signing-in-with-your-patchmon-account).

---

### The Full Permission List

Permissions are grouped into four risk tiers. The colour you see in the **Roles** matrix corresponds to this risk level.

#### Monitoring & Visibility (Low risk)

Read-only access to dashboards, hosts, packages, reports, and logs, and the Support page.

| Permission key | Label | What it lets the user do |
|----------------|-------|--------------------------|
| `can_view_dashboard` | View Dashboard | View the main dashboard and its stat panels |
| `can_view_hosts` | View Hosts | See the host list, host detail pages, and connection status |
| `can_view_packages` | View Packages | See the package inventory across all hosts |
| `can_view_reports` | View Reports | See compliance scan results and alert reports |
| `can_view_calendar` | View Calendar | Open the calendar. Each type of event on it still needs its own view permission. On upgrade, granted to every role that had `can_view_hosts`, `can_view_reports` or `can_view_dashboard`. See [Calendar and Subscriptions](#calendar) |
| `can_view_notification_logs` | View Notification Logs | See notification delivery history and status |
| `can_use_support` | Use Support | Open **Settings > Support** and raise support requests. On for every role by default, including existing roles on upgrade and new roles. See [Support](#support-page) |

Turning **Use Support** off for a role does not change which existing users that role can manage. A role without it cannot give it to anyone, so it cannot assign users, or add new ones, to a role that has it. `superadmin`, `admin` and `user` always have it and cannot be edited.

#### Host & Infrastructure (Medium risk)

Create, modify and delete hosts, packages, and containers.

| Permission key | Label | What it lets the user do |
|----------------|-------|--------------------------|
| `can_manage_hosts` | Manage Hosts | Create / edit / delete hosts, host groups, repositories and integrations |
| `can_manage_packages` | Manage Packages | Reserved. It does not currently unlock any action |
| `can_manage_docker` | Manage Docker | Delete Docker containers, images, volumes and networks, and check all hosts for image updates |
| `can_subscribe_calendar` | Subscribe to Calendar | Create, rename and regenerate calendar subscription feeds, which copy events to an outside calendar app. Needs `can_view_calendar` as well. Granted on upgrade to the same roles as `can_view_calendar`; new roles made from the Read-only preset do not get it |

#### Operations (Medium-High risk)

Day-to-day NOC tasks.

| Permission key | Label | What it lets the user do |
|----------------|-------|--------------------------|
| `can_manage_patching` | Manage Patching | Trigger patches and approve patch runs. Changing host policies needs `can_manage_policies` |
| `can_reboot_hosts` | Reboot Hosts | Reboot hosts on demand, one at a time or in bulk, and cancel queued reboots. Granted to `superadmin`, `admin` and `host_manager` by default. See [Rebooting hosts](#rebooting-hosts) |
| `can_manage_policies` | Manage Policies | Create, edit, reorder, delete and assign host policies, set per-host overrides and acknowledge upgrade notes. Granted on upgrade to every role that could manage patching. See [Host Policies](#host-policies) |
| `can_manage_approval_rules` | Manage Approval Rules | Remove four-eyes approval (`approval.approver_must_differ`) from hosts in any way. Granted to `superadmin` and `admin`, including on upgrade; not given to any other built-in role or with any other permission. See [Four-eyes approval](#host-policies) |
| `can_manage_compliance` | Manage Compliance | Trigger compliance scans, remediate findings, install scanners |
| `can_manage_alerts` | Manage Alerts | Assign, delete and bulk-action alerts |
| `can_manage_automation` | Manage Automation | Trigger and manage automation jobs |
| `can_use_remote_access` | Remote Access | Open SSH terminals against managed hosts |

#### Administration (High risk)

Organisation-wide control.

| Permission key | Label | What it lets the user do |
|----------------|-------|--------------------------|
| `can_view_users` | View Users | See the user list and account details |
| `can_manage_users` | Manage Users | Create, edit and delete user accounts |
| `can_manage_superusers` | Manage Superusers | Manage `superadmin` accounts and elevated privileges, and turn OIDC / SSO on or off or change its provider, client credentials, redirect URI, scopes, local login, the password fallback during an SSO outage, user auto-creation, email trust, role sync and role mapping. Also turn Discord sign-in on or off or change its client ID, client secret or redirect URI |
| `can_manage_settings` | Manage Settings | System configuration, OIDC / SSO and Discord sign-in (the provider, scopes, role mapping and Discord application also need `can_manage_superusers`), AI, alert config, enrolment tokens |
| `can_manage_notifications` | Manage Notifications | Configure notification destinations and routing rules |
| `can_manage_license` | Manage licence | Activate, upload, refresh and remove the licence. Granted to `superadmin` and `admin` by default. See [Licence](#licence) |
| `can_manage_billing` | Manage billing | Open **Settings > Billing**. On PatchMon Cloud, also see the billing summary and payment details. Granted to `superadmin` and `admin` by default. You can give it to another role only if you hold it yourself. See [Billing](#billing) |
| `can_view_fleet` | View Fleet | For IT providers with MSP Mode: see the clients with their own server on the **Fleet** page. |
| `can_manage_fleet` | Manage Fleet | For IT providers with MSP Mode: add, confirm and remove those clients on the **Fleet** page. |
| `can_export_data` | Export Data | Reserved. It does not currently restrict exports: anyone who can view a list can export it |

> **Billing:** `can_manage_billing` opens **Settings > Billing**, on PatchMon Cloud and on self-hosted installs. On PatchMon Cloud it also opens **Settings > Licence**, where a role without `can_manage_license` sees the plan but not the licence details. A role with `can_manage_license` alone sees the licence without the Billing page. See [Billing](#billing).

---

### Viewing the Role Matrix

1. Sign in as a user with both `can_manage_settings` and `can_manage_users`.
2. Go to **Settings → Roles**.
3. You'll see a matrix: rows are permissions (grouped by tier), columns are roles. A green tick means the role has that permission. Hover over, focus or tap the **(i)** next to a permission or tier to see what it covers.

Each column header also shows an `n/N` counter showing the number of permissions that role currently holds out of the total 29.

---

### Creating a Custom Role

Custom roles let you tailor the permission set beyond the built-in five.

To create one:

1. Go to **Settings → Roles**.
2. Click **Add Role** in the top-right.
3. Fill in the modal:
   - **Role Name:** lowercase, underscores instead of spaces. Examples: `host_manager`, `compliance_auditor`, `noc_operator`. This is the internal key; it cannot be renamed later.
   - **Preset** (optional): four quick-start presets are available:
     - **Read Only:** just the Monitoring & Visibility group
     - **Operator:** everything except the Administration group and **Manage Approval Rules**
     - **Admin:** every permission. Only a `superadmin` can use this preset; for anyone else the role is refused because it includes `can_manage_superusers`.
     - **Clear All:** start from zero
   - **Permissions:** tick / untick individual permissions, or use the **Select all / Deselect all** shortcut on each group header.
4. Watch the counter at the bottom (`n/29 permissions selected`) as a sanity check.
5. Click **Create Role**.

> **You can only grant permissions you hold.** Unless you are a `superadmin`, a role you create or edit may only contain permissions your own role has. Saving a role with any other permission is refused with a message naming the permissions you lack. For example, an `admin` cannot create a role with `can_manage_superusers`, so the **Admin** preset only works for a `superadmin`.

The new role appears as a new column in the matrix and is selectable when creating or editing users.

#### Editing a Custom Role

1. In the matrix, click the pencil icon in the column header of the role you want to edit.
2. An editor panel opens below the matrix with all permissions listed.
3. Tick / untick as needed, then click **Save**.

Changes take effect immediately. Any session held by a user with that role has its in-memory permissions refreshed on their next request.

You cannot edit or delete a role that holds a permission your own role lacks.

#### Deleting a Custom Role

You can only delete a role that is **not assigned to any user**. If any user holds that role, the delete endpoint rejects the request with "Cannot delete role: users are assigned to it". Reassign those users to a different role first (see [Editing a Role for an Existing User](#editing-a-role-for-an-existing-user)).

To delete:

1. Click the pencil in the role's column header to open the editor panel.
2. Click **Delete**. It is not shown for `superadmin`, `admin` and `user`. It can show for the built-in roles `host_manager` and `readonly`, but the server refuses to delete them with "Cannot delete built-in role".
3. Confirm.

---

### Creating Users

Go to **Settings → Users** and click **Add User** in the top header. The **Add user** dialog opens; fields marked with an asterisk are required.

| Field | Notes |
|-------|-------|
| **Username** | Minimum 3 characters, and no `@`: a username cannot look like an email address, because sign-in accepts either. Existing usernames that contain `@` keep working; only a new or changed username is refused. Lowercase recommended |
| **Email** | Must contain exactly one `@`, with text on both sides and no spaces. The same rule applies to sign-up, the setup wizard, editing a user and editing your own profile. An existing address that does not meet it keeps working for sign-in, and an administrator can still edit the account without changing it; the user's own profile page asks for a valid address before it saves. Accounts created by SSO or Discord sign-in take the address the provider sends. Used for OIDC account linking and email alerts |
| **First Name / Last Name** | Optional |
| **Password** | Must satisfy the active password policy (the `PASSWORD_*` variables under **Settings → Environment**). The dialog lists each requirement under the field and ticks it off as you type; the eye icon shows or hides the password |
| **Role** | Choose from built-in or custom roles |

Click **Create user**. If a field is missing or invalid, the dialog says which one under the field. The account is created immediately and can sign in straight away.

> **Role escalation protection:** Only a `superadmin` can make someone an `admin`. Other than that, you can only give a user a role whose permissions are all held by your own role. A non-superadmin can create and manage `superadmin` accounts only if their role holds every permission, including `can_manage_superusers`.

#### Self-Service Sign-Up

On a self-hosted server, PatchMon can also let users register themselves rather than having an admin invite them. This is not available on PatchMon Cloud, where **User Registration Settings** is not shown.

1. Go to **Settings → Users**.
2. Scroll to **User Registration Settings**.
3. Turn on the **Enable user self-registration** switch. You can do this only if your own role may give new accounts the default role they would get, by the rule in step 4. Otherwise a message names that role and the switch goes back to off: ask a `superadmin` to turn it on.
4. Pick a **Default role for new users**: the role that self-registered accounts are assigned. The same rule as assigning a role applies: only a `superadmin` can choose `admin` or `superadmin`, and anyone else can only choose a role whose permissions are all held by their own role. A change that breaks this rule is refused.

Both changes save as soon as you make them; a confirmation message appears each time.

A sign-up link now appears on the login page. Anyone who can reach the login page can create an account.

> **Security warning:** Only enable self-registration on internal or private-network deployments. If your PatchMon is internet-facing, leave it off and invite users manually, or front it with OIDC SSO (which lets your IdP decide who can log in).

---

### Editing a Role for an Existing User

1. Go to **Settings → Users**.
2. Find the user in the table and click the **Edit** (pencil) icon in the **Actions** column.
3. Change **Role** in the dropdown and click **Save changes**.

Important side effects:

- **Sessions are revoked.** When a user's role changes, all of their existing JWT sessions are invalidated on the server. They must sign in again. This ensures the old role's privileges cannot be replayed from an existing browser tab. Any web SSH terminal they have open is closed too.
- **You cannot change your own role.** The API rejects a self-role change with "Cannot change your own role".
- **You can only change the role of a user whose current role is strictly below yours.** An admin cannot change another admin's role, so one admin cannot demote another and then take over the account. Only a superadmin, or someone whose role holds every permission of the admin role and at least one more, can change an admin's role. A superadmin can change anyone's role except their own.
- **You cannot promote a user above yourself.** You can only assign a role whose permissions are all held by your own role, so an `admin` cannot promote a user to `superadmin`. Only a `superadmin` can assign the `admin` role.

#### Resetting a User's Password {#resetting-a-users-password}

1. In the users table, click the key icon (**Reset password**) in that user's **Actions** column. On a phone, tap **Password** on the user's card.
2. Enter a new password.
3. Click **Reset password**. The dialog lists the password requirements under the field and ticks them off as you type.

After a reset, all of that user's sessions and trusted-device records are revoked, and any web SSH terminal they have open is closed. This is the standard post-compromise response. The user must sign in with the new password on every device.

A reset does not remove a linked Discord account, which stays a way to sign in while Discord sign-in is on. After a suspected compromise, work in this order:

1. Reset the password.
2. Use **Unlink Discord**, as described in [Unlinking a User's Discord Account](#unlinking-a-users-discord-account).
3. Open the user with the **Edit** (pencil) icon and check that the email address is theirs. Correct it if not.
4. If the user has two-factor authentication on and did not set it up themselves, use **Reset 2FA** (see [An administrator resets the user's 2FA](#admin-resets-2fa)). Leave **Also set a new temporary password** unticked, because step 1 already set a new password. Whoever was signed in as the user could have turned it on, so it may belong to somebody else.
5. Check the API tokens the user created, because they keep working after a password reset. Go through the tokens in **Settings > API integrations** and disable or delete any you do not recognise. The page does not show who created a token, so ask the user which ones are theirs.
6. Give the user the new password. If you reset their 2FA, they sign in with that password and set up two-factor authentication again before they can do anything else. They can then link their own Discord account from **My Profile**.

Steps 1, 2 and 4 sign the user out everywhere.

> You cannot reset the password of an inactive user. Reactivate them first.

> Your own row has no **Reset password**. Set or change your own password in **My Profile**, which asks who you are. An `admin` or `superadmin` who signs in only with SSO or Discord can set a first password there within 15 minutes of signing in. Removing that person at the identity provider does not end this password: deactivate them in **Settings → Users** as well. Anybody else who has no password and uses SSO or Discord needs an administrator to set one.

**Reactivating a user whose only sign-in is Discord.** Until you reset the password, the linked Discord account can sign in. If you suspect a compromise, turn off Discord sign-in in **Settings > Discord Auth** first (**Enable Discord OAuth**, which needs `can_manage_superusers`), and turn it back on when you have finished. This affects everybody who signs in with Discord: nobody can use it until you turn it back on, so make sure you have another way to sign in yourself.

#### Deactivating a User

Open the user with the **Edit** (pencil) icon, turn off **Account active**, and click **Save changes**. Inactive users cannot sign in. If the user created API tokens that are still active (integrations, gethomepage, auto-enrolment), PatchMon lists them and asks you to confirm first: those tokens keep working after the account is disabled, until they expire or you disable them in **Settings > API integrations**. In the users table the **Status** column shows a green tick for active accounts and a grey crossed circle for inactive ones; hover the icon to see which.

#### First SSO Sign-in to an Existing Account {#first-sso-sign-in-to-an-existing-account}

When someone signs in with SSO for the first time and PatchMon already has an account with the same verified email, what happens depends on that account:

- **No PatchMon password and no two-factor authentication:** the SSO sign-in is linked to it straight away.
- **A PatchMon password or two-factor authentication:** PatchMon shows a **Connect your SSO sign-in** page naming the account and its email. The user enters the account's PatchMon password once, and the code from their authenticator app if the account uses two-factor authentication. After that, SSO signs them straight in. This stops anyone who sets an account's email address to someone else's from receiving that person's SSO sign-in.
- **Discord sign-in and no PatchMon password or two-factor authentication**, or **a client portal sign-in** (see [Signing In with Your PatchMon Account](#signing-in-with-your-patchmon-account)): the SSO sign-in is refused with "Unable to sign in with this account", because such an account belongs to that sign-in. To move a Discord-only user to SSO, reset their password first (**Reset password** on their row); they then confirm it once on the **Connect your SSO sign-in** page.
- **A client portal sign-in you unlinked less than 24 hours ago**, on an account with no PatchMon password and no two-factor authentication: the SSO sign-in is refused until those 24 hours have passed, because that window is kept for the user's next client portal sign-in.

The page works even when **Disable local auth** is on, expires after 10 minutes, and wrong passwords count towards the normal sign-in lockout and raise the usual failed-login notifications. If a user reports that the page names an account that is not theirs, someone has set that account's email to theirs: do not reset that account's password for them; correct the other account's email instead. If a user has forgotten their password, reset it for them (**Reset password** on their row) and ask them to sign in with SSO again.

#### Unlinking a User's SSO Identity

When a user signs in with OIDC / SSO, PatchMon binds their account to that identity at that provider. If the identity changes, for example because the user was deleted and re-created at the provider, or you moved to a different provider (including a different realm or application on the same server), their SSO login is refused with "Unable to sign in with this account". After a provider migration, unlink each existing SSO user so they can sign in through the new provider.

1. Click the **Edit** (pencil) icon on the user's row.
2. Under **SSO identity**, click **Unlink SSO identity** and confirm.

Unlinking also opens a 24-hour window: the user's next SSO sign-in in that time, with a verified email address that matches the account, links the account to the new identity straight away, keeping their role and settings, without asking for the account's PatchMon password. The window is used up by that sign-in, applies only while the account's email address is the one it had at the unlink and only if PatchMon has recorded that the identity provider verified that address, is closed if the account is deactivated, and needs an email address the identity provider has verified (even if **Trust unverified email** is on). PatchMon records that from 2.2.0 onwards, at each SSO sign-in with a verified email that matches the account. An address typed in since by the user or an administrator does not count, and neither does an account that has not signed in with SSO since the upgrade: if such an account has a PatchMon password or two-factor authentication, its user confirms once. Once the window has expired, the account behaves like any other: if it has a PatchMon password or two-factor authentication, the next SSO sign-in shows the **Connect your SSO sign-in** page and the user confirms once with the password (and authenticator code, if set); see [First SSO sign-in to an existing account](#first-sso-sign-in-to-an-existing-account). The section only appears for accounts that are linked.

- You can only unlink users whose role is strictly below yours (your role holds every permission theirs grants, and at least one more), and never your own account. A superadmin can unlink anyone except themselves. This is stricter than editing, because unlinking and then changing the email address would hand an SSO-only account to someone else.
- Unlinking signs the user out everywhere: their sessions and remembered devices end, their AI assistant (MCP) connections are revoked and any open SSH terminals close.
- Every unlink, and every refused attempt, is written to the `audit_logs` table (event `user_oidc_unlink`, with the end of the 24-hour window as `relink_allowed_until`). The sign-in that uses the window is recorded as `oidc_relink_allowance_used`.
- **If the user cannot confirm:** reset their password (**Reset password** on their row) and ask them to sign in with SSO again and enter the new one. For an account with two-factor authentication and no password, [reset their two-factor authentication](#admin-resets-2fa) instead; the next SSO sign-in then links it by email. An account with neither needs no confirmation.
- During the window, whoever signs in with SSO using the account's email address gets the account, so unlink only when you are ready for the user to sign in, and ask them to do it straight away.
- Unlinking does not lock out the SSO identity that was linked: within the window it can sign in again and relink. To keep a suspected compromised identity out, deactivate the account instead (deactivation also removes the window).
- If **Trust unverified email** is on in **Settings > OIDC / SSO**, the verified-email check is skipped for accounts with no PatchMon password and no two-factor authentication, so whoever next signs in with that address claims such an account. Ask the user to sign in straight after you unlink. While the setting is on, superadmins cannot be unlinked.

#### Unlinking a User's Discord Account {#unlinking-a-users-discord-account}

An administrator can remove the Discord account linked to another user, for example when that Discord account is not theirs or may be compromised.

1. Click the **Edit** (pencil) icon on the user's row.
2. Under **Discord sign-in**, click **Unlink Discord** and confirm.

The section only appears for users who have a linked Discord account and whom you are allowed to unlink.

- The rule is the same as for unlinking an SSO identity: you need `can_manage_users`, the user's role must be strictly below yours, and you cannot use it on your own account. A superadmin can unlink anyone except themselves. To unlink your own Discord account, use **My Profile**, then **Connected Accounts**.
- Unlinking signs the user out everywhere: their sessions and remembered devices end, their AI assistant (MCP) connections and calendar feeds are revoked and any open SSH terminals close. A Discord link the user had started but not finished does not complete.
- If the user has no PatchMon password, SSO identity or client portal sign-in, PatchMon refuses, whether or not they have two-factor authentication on, with "Reset this user's password first, then unlink Discord." and shows a **Reset password** button. An inactive user has to be reactivated before their password can be reset.
- Every unlink, and every refused attempt, is written to the `audit_logs` table as `user_discord_unlink`; an unlink records the old Discord account as `previous_discord_id`. A link made from a profile is recorded as `user_discord_linked`.

#### Signing In with Your PatchMon Account {#signing-in-with-your-patchmon-account}

On PatchMon Cloud the sign-in page can show **Continue with your PatchMon account**. It signs people in with the account they use for the PatchMon client portal, so they do not need a separate PatchMon password. On a self-hosted server the button does not appear and none of this applies.

1. On the PatchMon sign-in page, click **Continue with your PatchMon account**.
2. PatchMon sends you to the client portal. Sign in there if you are not signed in already.
3. The client portal sends you back and PatchMon signs you in. If your PatchMon user has two-factor authentication, PatchMon asks for your code first, exactly as it does after a password, unless the device is remembered.

Which PatchMon user you are signed in as:

- **The first time**, PatchMon looks for an active user with the same email address as your client portal account. If that user has no PatchMon password and no two-factor authentication, the two are connected straight away. If it has either, PatchMon shows **Connect your client portal sign-in** and asks once for that password, and the authenticator code if two-factor authentication is on, in the same way as [First SSO Sign-in to an Existing Account](#first-sso-sign-in-to-an-existing-account). So teammates you invite with a PatchMon password confirm it once, on their first sign-in through the client portal. That page expires after 10 minutes, and wrong passwords count towards the normal sign-in lockout.
- **After that**, your client portal account signs in as that user while the email addresses still match (letter case is ignored for plain ASCII addresses; any other address must match exactly). If an administrator changes the PatchMon user's email address, PatchMon asks for that user's PatchMon password, and code if two-factor authentication is on, on every sign-in until the two match again; a user with no PatchMon password is refused instead. If the email address changes in the client portal, PatchMon treats it as a different client portal account, so the user is refused until a superadmin unlinks the old one (see below) and the PatchMon user's email address matches the new one.
- **No other users are created.** If no active user has your email address, sign-in is refused with "Unable to sign in with this account. Ask an administrator of this PatchMon instance to add you." An administrator can add you in **Settings → Users** with the email address of your client portal account. The same message appears if the user is already connected to a different client portal account, or if the user signs in with your own identity provider (OIDC) or Discord: such accounts belong to that provider and are never connected by email. It also appears for 24 hours after an administrator unlinks the user's SSO identity, because that window is kept for the user's next SSO sign-in. A deactivated user sees "Account is disabled".

**The first superadmin.** A new Cloud instance has no users and no setup wizard. The person who signed up for it opens the instance, clicks **Continue with your PatchMon account** and becomes its first superadmin, with no PatchMon password. This works once: after that the button only signs in existing users. Straight after setup, set a PatchMon password under **Set a Password** on your **My Profile** page (an account that signs in only through the client portal can set its first password there without a current one) and add a second superadmin, so you can still get in if your client portal account changes or this sign-in is turned off.

Each sign-in from the client portal works once, only in the browser that started it, and for 20 minutes. If the client portal emails you a sign-in link, open it in that browser. If it has expired, has already been used or is refused, PatchMon shows **Sign-in did not complete** with the reason. Click **Back to sign in** and start again.

**Unlinking a user's client portal sign-in.** A superadmin can disconnect a user from their client portal account, for example after the user's client portal account was replaced: click the **Edit** (pencil) icon on the user's row and, in the **Client portal sign-in** section below **SSO identity**, click **Unlink client portal sign-in**. The confirmation dialog explains that this signs the user out everywhere and removes their remembered devices, AI assistant connections and calendar feeds, and that their next sign-in through the client portal connects again by email address; confirm with **Unlink client portal sign-in**. The **Client portal sign-in** section appears only to a superadmin and never on your own account: for a connected user it has the unlink button; for a user you unlinked it shows until when their next sign-in can connect again, with no button while that window is open. Unlinking signs the user out everywhere: their sessions and remembered devices end, their AI assistant (MCP) connections and calendar feeds are revoked, and any open SSH terminals close. For the next 24 hours, the user's next **Continue with your PatchMon account** is matched by email address again, exactly as on first use, provided the account still has the email address it had when you unlinked it: if the account has no PatchMon password and no two-factor authentication, whoever next signs in through the client portal with that email address gets it, so ask the user to sign in straight after you unlink. After 24 hours the sign-in is refused: the user's **Client portal sign-in** section then says the 24 hours to connect again have passed and offers **Reopen client portal sign-in**, which gives another 24 hours without signing the user out. A reopen is recorded in the `audit_logs` table as `user_portal_relink_reopened`. Every unlink, and every refused attempt, is written to the `audit_logs` table as `user_portal_unlink`, with the old connection as `previous_sub`.

**Turning it off.** The switch is **Continue with your PatchMon account** in the **PatchMon account sign-in** panel of **Settings → OIDC / SSO**. It is on by default. Only a superadmin can change it; anyone else who can open the page sees it read-only. While it is off the button is hidden and sign-ins already started from the client portal are refused, so users who only ever sign in this way cannot get in: give them another way in first. On PatchMon Cloud, PatchMon always keeps at least one active superadmin who can still sign in: with a PatchMon password (not while **Disable local auth** is on), through the client portal (while this switch is on, local auth is not disabled and that superadmin is connected), or with SSO (while SSO is set up and switched on, for a superadmin connected to that identity provider). It refuses any change that would leave none: turning this switch off, changing the SSO settings, demoting, deactivating or deleting a superadmin, unlinking their SSO identity or client portal sign-in, SSO role sync demoting them, and changing the email address of a superadmin who signs in through the client portal (in **My Profile** or in **Settings → Users**), because that sign-in only works while the email addresses match. The button is also hidden, and such sign-ins refused, while **Disable local auth** is on.

- **Signing out** of PatchMon does not sign you out of the client portal, and signing out of the client portal does not sign you out of PatchMon.
- **Audit.** Sign-ins, connections, refusals and changes to the switch are written to the `audit_logs` table, with event names starting `portal_`. The first superadmin created this way is recorded as `first_user_created`.

##### Set a Backup Password {#backup-password}

If the client portal is your only way in, you cannot sign in while it is unavailable. A PatchMon password fixes that, because signing in with it does not use the client portal.

While your account has no other way in, the dashboard shows **Set a backup password, so you can always sign in.** Click **Set a password** to go straight to **Set a Password** in **My Profile**. Do it while the client portal is working: if you signed in more than 15 minutes ago, PatchMon asks you to sign in through it again first.

To use the password, enter your email address (or your username, shown in **My Profile**) and the password on the PatchMon sign-in page, then your authenticator code if two-factor authentication is on. **Continue with your PatchMon account** keeps working as before.

Only you see the reminder, and only about your own account. It goes away for good, on every device, when you set a password or dismiss it with the **X**. It is not shown if you also sign in with SSO or Discord, while **Disable local auth** is on, or on a self-hosted server. While **Continue with your PatchMon account** is turned off, only a superadmin sees it.

---

### Disabling (Deactivating) a User

Disabling is the safer alternative to deletion. The user record, their history, and their audit trail are preserved, but they cannot log in.

1. Go to **Settings → Users**.
2. Click the **Edit** icon on the user you want to disable.
3. Turn the **Account active** switch off.
4. Click **Save changes**.

Effects:

- All their sessions are revoked immediately.
- Any web SSH terminal they have open is closed straight away.
- All their trusted devices are revoked (so re-activating them later cannot reuse a "remember this device" cookie that predates the deactivation window).
- API tokens they created are **not** disabled: they belong to PatchMon, not to the user. Before saving, PatchMon lists the user's active tokens and asks you to confirm; review them in **Settings > API integrations**.
- The **Status** column of the users table shows a grey crossed circle for the user.
- A sign-in attempt with a wrong password gets the usual `Invalid credentials` message. Only someone who enters the account's correct password is told `Account is disabled`, so the message cannot be used to find out which accounts exist.

Restrictions:

- You cannot deactivate your own account.
- You cannot deactivate or demote the last active `superadmin`, and if there are no active superadmins you cannot deactivate or demote the last active `admin` (`Cannot deactivate or demote the last active superadmin` / `... admin`).
- These checks cover changes made here, through the user-management API and by SSO role sync. When SSO role sync is on, a user's role follows their identity provider groups at each SSO sign-in, except that a sign-in which would demote the last active administrator keeps that user's current role and records an `oidc_role_sync_refused` audit entry; see the operator guide's *Group-to-Role Mapping* section.

To re-enable: edit the user and turn **Account active** on again.

#### Deleting a User

Deletion is permanent and removes the user record and their associated dashboard preferences, sessions, trusted devices and notification preferences. Any web SSH terminal they have open is closed straight away.

1. Click the **Delete** (trash) icon on the user's row.
2. Confirm.

Restrictions:

- You cannot delete your own account.
- You cannot delete the last `superadmin` (the API refuses).
- You cannot delete the last `admin` if there are no `superadmin` users (ensures at least one admin always exists). The Users page disables **Delete** for the last admin even when superadmins exist.
- You cannot delete a user whose role holds a permission yours lacks.

---

### How Permissions Are Evaluated

- **Every role, including Admin and Super Admin,** has its permissions read from the `role_permissions` table on each request; there is no built-in bypass. By default `superadmin` holds every permission and `admin` holds every permission except `can_manage_superusers`. Their rows cannot be edited from the UI, so a change to them can only come from direct database access.
- Changes made in **Settings → Roles** take effect on the user's next API call; no restart required.
- **Role hierarchy for user management** is based on permissions, not on role names. One role is at or below yours when every permission it grants is also granted to your role. A `superadmin` is above every other role.

You can only assign, modify, delete, or reset the password of users whose role is at or below yours, and you can only create, edit or delete roles that are at or below yours. Changing a user's role and unlinking an SSO identity need a role strictly above the target's current role (see Unlinking a User's SSO Identity). Custom roles are compared by their permissions, not their names, so a custom role that holds all of an admin's permissions plus at least one more outranks `admin` and can change an admin's role, reset their 2FA or unlink their SSO identity. This is enforced separately from the permission checks. A custom role granted `can_manage_users` therefore cannot touch an account whose role has, for example, `can_manage_settings` unless it holds `can_manage_settings` too.

---

### When OIDC Role Sync Is Enabled

If **Settings → OIDC / SSO → Sync roles from IdP** is on, each SSO sign-in sets the user's role from their groups at your identity provider:

- The **Add User** and **Add Role** buttons and the **User Registration Settings** disappear.
- You can still edit users in the Users tab. A role you change there applies at once, but the user's next SSO sign-in sets it again from their groups, or to the default role if no group matches. A `superadmin` keeps that role while no superadmin group is set. To change a role for good, change the user's groups at your identity provider.
- The Roles tab shows a banner reminding you that group membership in your IdP drives role assignment via environment variables: `OIDC_SUPERADMIN_GROUP`, `OIDC_ADMIN_GROUP`, `OIDC_HOST_MANAGER_GROUP`, `OIDC_USER_GROUP`, `OIDC_READONLY_GROUP`.
- Users' roles are re-evaluated on every login based on their current IdP group membership. A login that would demote the last active `superadmin`, or the last active `admin` when there is no active `superadmin`, keeps that user's current role. Before removing the last `superadmin` from the IdP superadmin group, add another user to that group and have them sign in; do the same with the admin group for the last `admin`.

If you want to use OIDC for authentication but still manage roles locally in PatchMon, leave **Sync roles from IdP** off. See Setting Up OIDC / Single Sign-On for the full toggle reference.

---

### Troubleshooting

#### "You do not have permission to assign the role: admin"

Only a `superadmin` can create or promote users to `admin` or `superadmin`. If you're an `admin` and try to promote someone to `admin`, the API refuses. Ask a superadmin to do it.

#### "Cannot modify built-in role permissions"

The `superadmin`, `admin` and `user` rows are locked against permission edits. If you need a role with tweaked permissions, create a custom role based on a preset and assign users to that instead.

#### "Cannot delete role: users are assigned to it"

Before a role can be deleted, reassign every user who holds it. Use **Settings → Users → Edit** to change each user's role, then try the delete again.

#### "Cannot delete the last superadmin user" / "Cannot delete the last admin user"

At least one `superadmin` must always exist. If there are no superadmins at all, at least one `admin` must exist. Create a replacement first (and sign in as them to confirm the login works) before deleting the final one. The same rule applies to deactivating or demoting the last one. If administrator access has been lost entirely, see the operator guide's *Recovering administrator access* section.

#### "User was changed by someone else; reload and try again"

Another administrator changed this user's role or active status while you were editing. Reload the user and make your change again. Changes to other fields made by different administrators are all kept.

#### User's old role is still in effect after I changed it

Changing a role revokes all existing sessions, but the user's browser may still hold an old JWT cookie that hasn't been rejected yet. Ask them to refresh the page or sign out and back in; the server will reject the stale token and redirect them to login.

#### "Add User" / "Add Role" button is missing

Two possible causes:

1. **Your role doesn't have `can_manage_settings` or `can_view_users`.** Check `/settings/users`: if the page is empty or you get a Forbidden, your role lacks the view permission.
2. **OIDC role sync is on.** See [When OIDC Role Sync Is Enabled](#when-oidc-role-sync-is-enabled).

---

## Chapter 24: Two-Factor Authentication {#two-factor-authentication}

PatchMon supports time-based one-time password (TOTP) two-factor authentication (2FA, sometimes called MFA) on top of the username / password login, Discord sign-in and the client portal sign-in. Once enabled on a user's account, each of these sign-ins asks for a 6-digit code from an authenticator app, or a one-time backup code.

This page covers enabling 2FA per user, using backup codes, the "Remember Me" trusted-device feature, and how admins recover an account if the user loses their authenticator.

> **Related pages:**
> - [Users, Roles and RBAC](#users-and-roles-rbac): manage user accounts
> - Setting Up OIDC / Single Sign-On: delegate authentication to an external IdP
> - PatchMon Environment Variables Reference: the full env-var list

---

### Scope and limitations

- 2FA is **opt-in per user**. Each user decides whether to turn it on from their own profile.
- 2FA is **not available for accounts linked to SSO.** Their identity provider is responsible for MFA. The PatchMon TFA tab is hidden on the profile page for these accounts, and the setup endpoint refuses with *"MFA is managed by your OIDC provider"*.
- Signing in with **Continue with your PatchMon account** on PatchMon Cloud does not skip 2FA: a user who has it turned on is asked for their code after coming back from the client portal, unless they chose to remember the device. See [Signing In with Your PatchMon Account](#signing-in-with-your-patchmon-account).
- Signing in with **Discord** does not skip 2FA either: a user who has it turned on is asked for their code after coming back from Discord, unless they chose to remember the device. The code has to be entered within 5 minutes, and a wrong code means starting again from the sign-in page.
- There is **no global "require 2FA for all users"** flag in the current release. Administrators cannot enforce 2FA for every account from the UI or an environment variable. If you need enforced 2FA, drive authentication through an OIDC provider that enforces MFA (e.g. Authentik, Entra ID) and set `OIDC_DISABLE_LOCAL_AUTH=true`.
- The first-time setup wizard offers new admins the option to set up 2FA during initial account creation (Step 2 of the wizard). This is voluntary and can be skipped.

---

### Enabling 2FA on Your Account

Each user enables 2FA themselves from their profile. Admins cannot enable it on behalf of another user.

1. Sign in to PatchMon with your username and password.
2. Click your name at the bottom of the left sidebar to open **My Profile**.
3. Open the **Multi-factor** tab.
4. Click **Enable TFA**.
5. A QR code appears. Scan it with your authenticator app of choice. Known-good options:
   - **Authy**
   - **Google Authenticator**
   - **1Password**
   - **Bitwarden**
   - **Microsoft Authenticator**
   - **Duo Mobile**
6. If you can't scan the QR code (shared device, desktop-only app), copy the **Manual Entry Key** instead and paste it into your authenticator.
7. Click **Continue to Verification**.
8. Enter the current 6-digit code from your authenticator app.
9. Click **Verify & Enable**.

You are now shown a one-time list of **backup codes** (see next section). Save them before clicking **Done**.

From now on, every password login will prompt for a 6-digit verification code after the password step, and every Discord or client portal sign-in will prompt for it after you come back to PatchMon.

#### Backup codes: save these

After enabling 2FA, PatchMon generates a batch of single-use backup codes. These let you sign in if you lose access to your authenticator app (lost phone, wiped device, etc.).

- **Each code can be used exactly once.** Once used, it is consumed and cannot be reused.
- **They are shown only once**, in plaintext, immediately after setup or regeneration. PatchMon stores them as bcrypt hashes in the database; neither you nor an admin can recover the plaintext later.
- **Treat them like a second password.** Store them in a password manager, or print them and lock them away.
- Click **Download Codes** to save a plain-text file for offline storage.

#### Regenerating backup codes

If you think your backup codes have leaked, or you've used most of them:

1. Go to **Profile → Multi-factor**.
2. Scroll to the **Backup Codes** panel.
3. Click **Regenerate Codes**.
4. Enter your current password. If your account has no password, enter a code from your authenticator app or one of your backup codes instead.
5. Click **Regenerate Codes** again. A new set of codes is generated and shown. The old set is immediately invalidated.

#### Using a backup code

On the 2FA prompt at login, you enter backup codes in the **same field** as TOTP codes. There is no separate "use a backup code" button. PatchMon tries the code as a TOTP first; if that fails, it checks whether it matches one of the stored backup-code hashes. If it matches, that backup code is consumed (removed from the stored list) and you are logged in.

Typical workflow if you've lost your phone:

1. At the login page, enter your username and password as usual.
2. On the "Two-Factor Authentication" screen, type one of your backup codes in the **Verification Code** field.
3. Click **Verify Code**.

The code is spent. Your next login cannot use the same backup code again.

---

### "Remember Me": Trusted Devices

When you enter your 2FA code, there's a **Remember me on this computer** checkbox. If ticked, PatchMon plants a long-lived, HttpOnly `patchmon_device_trust` cookie on that browser and records a hashed trust token in the database.

On subsequent logins from the same browser:

- You still enter your password, or sign in with Discord or the client portal.
- PatchMon sees the trust cookie, matches it to the database record, confirms the record belongs to you and hasn't expired, and skips the 2FA prompt.
- A `last_used_at` timestamp on the trust record is bumped each time it's used, so you can see when each remembered device last signed in.

#### How the trust is keyed

The trust cookie is keyed only on **(user ID, cookie hash)**. It is deliberately **not** bound to IP address or user agent, so:

- Roaming between Wi-Fi, mobile hotspot, and office network does not invalidate the trust.
- Updating your browser does not invalidate the trust.
- Copying the cookie to a different browser on a different machine **would** bypass 2FA for that user (standard web cookie security model). Protect your browser profile accordingly.

#### Trust lifetime

The default lifetime is **30 days**. On a self-hosted server you can change `TFA_REMEMBER_ME_EXPIRES_IN` in **Settings → Environment** or in `.env`. Accepts duration strings such as `7d`, `30d`, `90d`. See PatchMon Environment Variables Reference for the full list.

#### Reviewing your trusted devices

1. Go to **Profile → Trusted devices**.
2. You'll see a list with, for each device:
   - **Label** (best-effort device name derived from the user agent)
   - **IP at trust**: the IP address when you chose to trust the device
   - **Last used**, **Trusted since** and **Expires**
   - A **This device** badge next to the one you're currently logged in from

#### Revoking a trusted device

To stop a specific device skipping 2FA (for example, an old laptop you're decommissioning):

1. **Profile → Trusted devices**.
2. Find the device in the list and click **Forget this device**.
3. Confirm.

If the device you're revoking is the **current** browser, its trust cookie is also cleared, so your next login from this browser will require 2FA again.

#### Revoking every trusted device

Click **Forget All Devices** at the top of the panel. This:

- Removes every trust record for your account.
- Clears the trust cookie on the current browser.
- Forces a full 2FA prompt on every device next time you sign in.

Use this after a suspected account compromise or after losing a device.

---

### Disabling 2FA

To turn 2FA back off on your own account:

1. **Profile → Multi-factor**.
2. Click **Disable TFA**.
3. Enter your password to confirm.
4. Click **Disable TFA**.

Side effects:

- The TOTP secret is wiped from the database.
- All existing backup codes are invalidated.
- **All of your trusted devices are revoked.** This is intentional. The only purpose of a trust record is to skip 2FA, so with 2FA off they serve no purpose. If you later re-enable 2FA, old trust cookies will not be resurrected and every device must confirm 2FA again.

> You cannot disable 2FA on an account without a password, such as one that signs in only with SSO. The API rejects the request with *"Cannot disable TFA for accounts without a password"*. This is because disabling 2FA requires password confirmation, and these accounts have no password set.

---

### Failed Attempts and Lockout

To prevent brute-forcing the 6-digit code space, the verify-2FA endpoint is rate-limited per user.

| Env var | Default | What it does |
|---------|---------|--------------|
| `MAX_TFA_ATTEMPTS` | `5` | Consecutive wrong codes allowed before a lockout |
| `TFA_LOCKOUT_DURATION_MINUTES` | `30` | How long the lockout lasts |

After the cap is hit, the endpoint returns HTTP `429 Too Many Requests` with the message *"Too many failed TFA attempts. Please try again later."* Wait out the lockout, or ask an admin (see below).

After any wrong code you go back to the sign-in page with *"Your sign-in attempt expired. Please sign in again."* and start again with your password. The API response includes `remainingAttempts`; the sign-in page does not show it.

---

### First-Time Wizard: Optional 2FA Setup

When you bring up a brand-new PatchMon instance and complete the setup wizard, **Step 2 (Multi-Factor Authentication)** offers two choices:

- **Setup MFA now:** scan a QR code and register an authenticator for the brand-new admin account before finishing the wizard. You'll also capture your backup codes.
- **Skip (I'll do it later):** the admin account is created without 2FA. You can turn it on later from **Profile → Multi-factor**.

There is no "enforce for everyone" option in the wizard. This decision is always per-user.

---

### Admin Recovery: User Has Lost Their Authenticator

If the user still has a backup code, they can recover on their own. Otherwise an administrator resets their 2FA from the Users page.

#### Option A: User has a backup code

Ask them to sign in with a backup code (see [Using a backup code](#using-a-backup-code)). Once they're in, they can:

1. **Profile → Multi-factor → Disable TFA** to remove the old authenticator secret entirely, and then re-enable with the new phone.
2. Or **Regenerate Codes** to get a fresh set of backup codes without touching the authenticator.

#### Option B: An administrator resets the user's 2FA {#admin-resets-2fa}

1. Sign in as a user with `can_manage_users` (admin, superadmin, or any custom role with that permission).
2. Go to **Settings → Users**.
3. Find the affected user and click the **Reset 2FA** icon (a crossed-out shield). It only appears for users who have 2FA turned on.
4. Enter **your own** password, and your own 2FA code if your account uses 2FA.
5. Optionally tick **Also set a new temporary password** and enter one twice. **If you suspect the account is compromised, tick this.** Give the temporary password to the user over a separate, secure channel.
6. Click **Reset 2FA**.

The reset:

- removes the user's authenticator secret and backup codes;
- revokes every trusted ("Remember me") device for that user;
- signs the user out of every session, so they have to sign in again;
- closes any web SSH terminal they have open.

On their next sign-in the user enters their password and is taken straight to a **Set up two-factor authentication** screen. They cannot reach any other page, and the server refuses every other API call from that session, until they scan the new QR code, enter a code and save their new backup codes. They can also sign out from that screen.

If you set a temporary password, the user's old password stops working straight away. When they sign in with the temporary password they first see a **Choose a new password** screen, and must replace it before the 2FA setup screen appears. Neither the temporary password nor the password they had before the reset is accepted as the new one. Until then the server refuses every API call from that session except changing the password, reading their own profile and signing out. Only this checkbox forces a password change; the separate **Reset Password** action works as before.

Forced re-enrolment only guarantees 2FA at that point: PatchMon has no setting that makes 2FA mandatory, so the user can still turn it off from their profile afterwards. Without the temporary password option, anyone who knows the user's current password can sign in and enrol their own authenticator, so tick it if that password may be known to someone else.

Accounts linked to an OIDC / SSO provider, and accounts without a local password, are not forced to re-enrol, because their MFA is managed by the identity provider. The reset still clears any local 2FA they had. If an account is linked to an identity provider after a reset, the requirement lapses for the same reason.

Rules the server enforces:

| Rule | Detail |
|------|--------|
| Permission | `can_manage_users` is required. |
| Role | You can only reset users whose role is strictly below yours: your role must hold every permission theirs grants, and at least one more. An admin cannot reset another admin or a superadmin. A superadmin can reset anyone except themselves. Two roles with the same permissions, or with different ones, cannot reset each other. |
| Your own account | Not allowed here. Use your profile instead. |
| Confirmation | Your password is always required, and your 2FA code (or a backup code) if you have 2FA. Wrong 2FA codes count towards your own `MAX_TFA_ATTEMPTS` lockout. |
| SSO-only administrators | An administrator who signs in only through OIDC has no local password to confirm with, so cannot use this action. Ask an administrator with a local password. |
| Deactivated users | Can be reset, so you can clear 2FA before reactivating an account. |
| Reset Password afterwards | Until the user has finished setting up their account again, only a superadmin or someone with a higher role than theirs can use **Reset Password** on them. This stops a peer setting a password and enrolling their own authenticator on the account. |
| Rate limit | 10 attempts per administrator per 15 minutes, counted per signed-in administrator rather than per IP. |

Every reset is written to the server log and to the `audit_logs` table (event `user_tfa_reset`), and so is every refused attempt from the password check onwards: a wrong password or 2FA code, a role you cannot reset, an unknown user, or a user without 2FA. A successful reset also raises the `user_tfa_disabled` notification event, so any alert route you have for "2FA disabled" fires for it.

#### Direct database workaround (self-hosted only)

You should only need this when no administrator with a local password can perform the reset above. On a self-hosted install a DBA can clear the user's `tfa_enabled`, `tfa_secret` and `tfa_backup_codes` columns directly in the `users` table and make PatchMon forget the devices it remembered, then force a password reset from the UI. This is a last resort. Make a backup first, and never do this on PatchMon Cloud (where direct database access is not available).

```sql
-- Replace 'alice' with the affected username, in both places. Make a backup first.
BEGIN;
UPDATE users
SET tfa_enabled = false, tfa_secret = NULL, tfa_backup_codes = NULL
WHERE username = 'alice';   -- must report UPDATE 1
UPDATE user_trusted_devices SET is_revoked = true
WHERE user_id = (SELECT id FROM users WHERE username = 'alice');
COMMIT;
```

After running this the user can sign in with just a password; they should immediately re-enrol in 2FA from their profile.

---

### Environment Variables Reference

On a self-hosted server you can change these in **Settings → Environment**, and they apply straight away. A value in `.env` wins and needs `docker compose up -d server`. The full table lives in PatchMon Environment Variables Reference; reproduced here for convenience:

| Variable | Default | Description |
|----------|---------|-------------|
| `MAX_TFA_ATTEMPTS` | `5` | Consecutive wrong 2FA codes before the account is temporarily locked |
| `TFA_LOCKOUT_DURATION_MINUTES` | `30` | How long a 2FA lockout lasts |
| `TFA_REMEMBER_ME_EXPIRES_IN` | `30d` | How long a "Remember me" trusted-device record is valid. Accepts `7d`, `30d`, `90d`, etc. |

---

### Troubleshooting

#### "Your sign-in attempt expired" when I know the code is correct

1. **Clock skew.** TOTP codes are time-based. If your phone's clock differs from the server's by more than about a minute, codes are rejected. Enable automatic date and time on your phone. A code that has already been used is refused; wait for the next one.
2. **Using a used code.** TOTP codes roll every 30 seconds. If you paste a stale code from 60+ seconds ago it will fail. Wait for a fresh code.
3. **Used backup code.** Backup codes are single-use. If you've already used one, try a different one.

#### "Too many failed TFA attempts"

You've hit `MAX_TFA_ATTEMPTS`. Wait `TFA_LOCKOUT_DURATION_MINUTES` (default 30) and try again. An administrator's **Reset 2FA** clears the lockout, but also removes the user's authenticator. Otherwise wait for it to expire. Restarting Redis may not clear it, because the stock install keeps Redis data on a volume.

#### I ticked "Remember me" but I'm still being asked for 2FA

Three likely causes:

- The trust record has expired. The default lifetime is 30 days; check `TFA_REMEMBER_ME_EXPIRES_IN` on your server.
- You're signing in on a different browser, or in a private / incognito window, which doesn't have the cookie.
- A password reset was performed on your account. Password resets (whether self-service or admin-initiated) revoke every trusted device as part of the security response. You'll need to tick **Remember me** again on the next 2FA prompt.

#### My MFA tab is missing on the profile page

You signed in via OIDC. PatchMon defers MFA to your IdP in that case. Enable MFA in your IdP (Entra ID, Authentik, Keycloak, etc.) if you want it.

#### I regenerated backup codes but the old ones still work

The old codes are invalidated at the same moment the new batch is displayed. If a stale code still seems to work, make sure you're looking at the right account. Backup codes are not user-transferable.

---

## Chapter 25: Metrics and Telemetry {#metrics-and-telemetry}

### What we collect and why

We collect three pieces of information about PatchMon instances in the field:

1. Quantity of installations / live setups
2. Quantity of hosts being monitored
3. Version number of the instance

This lets us produce a live statistic on [patchmon.net](https://patchmon.net) showing adoption across the community, and (more importantly) lets us know how many instances are running an older version if a security issue is found.

This was discussed with the community on Discord; the original conversation is pinned in the **Security** channel.

---

### What we do **not** collect

- **Host, user, or package data.** Only the three fields above, plus a random instance UUID that identifies your install across reports.

Like any web server, ours sees the public IP address your instance connects from. We do not store it with your telemetry data, but it does appear in our server logs, which we use only for security and fault-finding.

---

### How to opt out

Go to **Settings → Metrics** in the web UI and toggle the schedule off. From that moment, your instance stops sending telemetry.

---

### FAQ

#### How do I delete the information you have about my instance?

Email <support@patchmon.net> with your UUID and we will remove your entry from the database. This is the only time we can associate your UUID with your instance, so once it is deleted we have no further link back to you.

#### What happens if I regenerate my instance ID?

A new instance ID appears in our reports and is counted as a new instance. We have no way to know which instance it replaced. Our website metric counts only instances active in the last 7 days, so an old UUID drops out of that number after a week. Its record stays in our database until you ask us to delete it.

#### Can I see the code for this?

Yes. This part of PatchMon is open source. You can inspect the metrics collector in the [PatchMon repository](https://github.com/PatchMon/PatchMon).


---

## Chapter 26: AI Assistant Access (MCP) {#ai-assistant-access-mcp}

### Overview

PatchMon can let AI assistants that speak the Model Context Protocol (MCP), such as Claude and Claude Code, work with your PatchMon data on behalf of a user. An assistant can read hosts, packages, pending updates, host groups and repositories, and, if you allow it, install selected updates on a host. No AI model runs inside PatchMon: the assistant runs elsewhere and calls PatchMon's MCP endpoint.

Every connection belongs to one PatchMon user. The first time an assistant connects, the user signs in to PatchMon in a browser and approves it. From then on the assistant acts with that user's permissions, checked again on every request, so it can never do more than the user could do in the web UI.

AI assistant access is included in every edition of PatchMon, with no licence needed. It is off by default: each instance turns it on in **Settings → AI assistants (MCP)**. Before that page is available, the server operator must set `MCP_ENABLED=true` and the related variables; see the Operator Guide, *Environment Variables Reference*, *AI Assistant Access (MCP)*. Connecting a particular client is covered in the API & Integrations Guide, *Connecting AI Assistants (MCP)*.

### The AI Assistants Settings Page

**Path:** **Settings → AI assistants (MCP)** (`/settings/mcp`), in the Integrations section of the Settings menu.
**Requires:** `can_manage_settings`

If the menu entry is missing, the server does not have MCP enabled. The page has three tabs.

#### Overview

The **Access** section has two switches. Both are off until you turn them on.

| Switch | What it does |
|---|---|
| **Allow AI assistants** | Lets users connect assistants. While it is off, assistants cannot connect or use existing connections. Connections are kept, and work again when you switch it back on. |
| **Allow patching from AI assistants** | Lets connected assistants install selected updates, but only for users whose role already has `can_manage_patching`. Runs they start follow the host's policy like runs started in the web UI, including [four-eyes approval](#host-policies): on such a host the run waits for another user to approve it. Unlike the web UI, an assistant can only patch a host whose policy has a recurring schedule while one of its windows is open: outside the window no run is created, and the assistant is told when the next window is and that a user with `can_manage_policies` can change it in Host Policies. A run it starts in a window must start before the window closes, or it is marked timed out; a submit whose policy delay would start it after the window, or whose window cannot be worked out, is refused. Hosts whose policy is manual or on-available have no window for this purpose. While the switch is off, assistants can only read, the install tool is not offered to them, and new approvals do not include the permission to install. |

The badge beside **Access** shows **On** or **Off**.

**Connect an assistant** shows the MCP URL for this server (for example `https://patchmon.example.com/mcp`) with a **Copy** button, and the matching Claude Code command. Give the URL to your users; each of them approves the assistant for their own account. If the server cannot reach `claude.ai`, that command fails: register Claude Code in the **Clients** tab and give users the command shown there.

A warning appears here when, in the last 24 hours, PatchMon could not fetch the metadata document of an application that tried to connect, and since then nobody has approved that application or registered a client by hand. It names the document's address and the kind of failure. Register the application in the **Clients** tab, or let the server reach that address over HTTPS (if you do not run the server, ask whoever does).

#### Clients

A client is an application that may ask users for access, such as Claude or Claude Code. The table lists every client with its redirect URIs, when it was added, and its **Source**:

| Source | Where the client comes from | Can you change it here? |
|---|---|---|
| **Environment** | `MCP_CLIENTS` in the server environment | No. The operator changes it in the server configuration. |
| **Registered** | Registered on this page with **Register client** | Enable or disable |
| **Metadata document** | Added automatically the first time a user opened the client's sign-in page, before approving or refusing access, from a client metadata document at a URL the operator trusts (by default Claude's two client documents) | Enable or disable |

Most clients that publish a metadata document at an address the server trusts need nothing from you, as long as the server can reach that address. Use **Register client** when it cannot, for example on a server without internet access, or for a client that needs a fixed client ID:

1. Click **Register client**.
2. Choose the **Application**: Claude Code, Claude (claude.ai and desktop), Codex, Goose, OpenCode or Other. This fills in the fields below, and you can change them. For **Other**, take the values from the application's documentation.
3. Check the **Client ID** (1 to 100 letters, digits, dots, dashes or underscores, starting with a letter or digit; it must not already exist), the **Name** shown to users when they approve it, and the one to ten **Redirect URIs**, one per line. Each redirect URI must be `https://`, or `http://` on `localhost`, `127.0.0.1` or `[::1]`, with no query string or fragment.
4. Click **Register client**. PatchMon then shows what users have to do next, with this server's MCP URL and the client ID filled in: a command for Claude Code, settings for Codex, Goose and OpenCode, and steps for Claude. Use the **Copy** buttons and pass these on to your users.

To see this again later, click **Set-up steps** on the client's row. PatchMon picks the application only when both the client ID and the redirect URI are the usual ones for it. Otherwise it opens on **Other**, and you choose the application under **Show steps for**. Clients added from a metadata document have no set-up steps: they need only the MCP URL.

For `http://` redirect URIs on `localhost`, `127.0.0.1` or `[::1]`, the port may differ at sign-in, because many desktop clients pick a free port each time; the address and path must still match. A redirect URI cannot be edited later: to change one, disable the client and register a new client ID.

A client added from its metadata document, or registered on this page, raises the **MCP client added** alert (`mcp_client_added`) once, which appears on the Alerts page by default. A client is added from its metadata document when a user first opens its sign-in page, so the alert does not mean that access was approved. Clients set in `MCP_CLIENTS` do not raise it. See [Alert types](#alerts-overview).

**Disabling a client** revokes every connection to it straight away. Users cannot connect it again until you enable it, and enabling it does not bring old connections back: each user approves it again.

#### Activity

Three tables, each showing the latest 200 entries. Use the refresh button in the page header to reload them.

- **Tool calls:** every permission check for a tool an assistant tried to use, from the last 30 days, with the user, client, tool and whether it was **allowed**. Allowed means the check passed, not that the tool succeeded. Arguments and results are not recorded.
- **Patch requests:** update previews and submissions made by assistants, with the user, client, host, selected packages, submission state and the patch run's status. Follow the run link to the normal run details for output.
- **Audit log:** changes to connections, clients and settings: approvals, refreshes, revocations (including a connection revoked because a token was reused), clients registered, enabled or disabled, **Client metadata became invalid**, **Client metadata rejected**, **Client metadata could not be fetched**, and settings changes. **Tool failed** means that an internal error interrupted a tool call; the detail is the tool's name. It is recorded at most once a day per client and 20 times a day in total. Every failure is in the server log, with the tool, user and client but without the arguments.

PatchMon deletes tool calls older than 30 days, and finished or expired patch requests older than 30 days. Audit entries are not deleted automatically; include them in your data retention policy.

### Connected Applications (Your Own Connections)

**Path:** **My Profile → Connected applications** (`/settings/profile?tab=applications`)
**Requires:** any signed-in user. The tab appears only when the server has MCP enabled.

The table lists the assistants you have approved, with the permissions you granted, when you connected it, when it was last used, and when it expires. Click **Revoke** to disconnect one; it stops working straight away. To use it again, connect it from the assistant and approve it again.

The expiry is the connection's own end date: one hour after approval, or up to 30 days if you allowed the assistant to stay connected. After that the assistant must ask you to approve it again.

### Managing Another User's Connections

**Path:** **Settings → Users**, then the **AI apps** action (link icon) on a user's row.
**Requires:** `can_manage_users`. The action appears only when the server has MCP enabled.

The dialog lists that user's connections. You can revoke one, or click **Revoke all**. Viewing and revoking follow the same rule: you can only open the connections of a user whose role has no permission that yours lacks, and only a `superadmin`, or a role with `can_manage_superusers`, can open a superadmin's connections. For any other user the dialog shows **Unable to load connections**.

### What Each Permission Allows

When an assistant asks for access, the approval page lists what it will be able to do. The assistant only gets permissions your role allows; anything else is listed under "Not included" and left out.

| Permission on the approval page | Permission name | Needs these role permissions |
|---|---|---|
| Read host details and reporting status | `hosts:read` | `can_view_hosts` |
| Read installed packages and pending updates | `packages:read` | `can_view_hosts` and `can_view_packages` |
| Read repository names and configuration status | `repositories:read` | `can_view_hosts` and `can_view_packages` |
| Preview selected updates, and read all patch runs, who requested and approved them, and the rules for patching each host | `patching:read` | `can_view_hosts` |
| Install selected updates on hosts using your patching permissions (changes hosts) | `patching:write` | `can_view_hosts`, `can_view_packages` and `can_manage_patching`, and **Allow patching from AI assistants** switched on |
| Stay connected for up to 30 days without signing in again | `offline_access` | Any user |

The overview of what needs attention also needs `can_view_dashboard`. Assistants cannot read alerts. An assistant never sees more than the user does in PatchMon.

Role permissions are checked again on every request, so removing a permission from a role takes effect for connected assistants immediately. If an assistant later needs a permission it was not given, for example to install updates after only reading, PatchMon tells it which permission is missing, and an assistant that supports this asks the user to approve again in the browser.

Users who are inactive, or who still have to change their password or set up two-factor authentication, cannot approve assistants, and their existing connections stop working.

For a client added from a metadata document, the approval page shows the document's URL, so you can see who published the client's identity. It also shows the address the assistant will receive the access on. If that address is on your own computer (`localhost`, `127.0.0.1` or `[::1]`), the page warns that any program on that computer could receive the access: only approve it if you started the connection yourself.

### When Connections Are Revoked Automatically

PatchMon revokes all of a user's AI assistant connections when one of these happens (unlinking the user's SSO identity or Discord account also counts):

| Event | Where it happens |
|---|---|
| The user is deactivated | **Settings → Users**, edit the user, **Account active** off |
| The user's role changes | **Settings → Users**, or the user's next SSO sign-in when SSO role sync changes it |
| The user's password is changed or reset | **My Profile**, or **Reset password** in **Settings → Users** |
| Two-factor authentication is turned on or off, or backup codes are regenerated | **My Profile → Multi-factor** |
| An administrator resets the user's two-factor authentication | **Settings → Users**, **Reset 2FA** |
| The user signs out of all other sessions | **My Profile**, **Revoke All Other Sessions** |
| The user sets a first password (accounts that sign in only through the client portal, and administrators who use SSO or Discord) | **My Profile**, **Set a Password** |
| A superadmin unlinks the user's client portal sign-in | **Settings → Users**, edit the user, **Unlink client portal sign-in** |

The change and the revocation are saved together: if the connections cannot be revoked, the change itself (for example the new password, or the two-factor setting) is not saved either, and the user sees an error. Deactivation and a role change made in **Settings → Users** also sign the user out of every session in the same step. A role change from SSO role sync signs the user out of their other sessions; the sign-in that changed the role stays signed in.

Deleting a user deletes their connections. Each automatic revocation is recorded in the **Audit log** on the AI assistants page. Approving the assistant again creates a new connection.

PatchMon also revokes a connection if the assistant presents the same refresh token twice, which is what a stolen token being reused looks like. The audit log shows **Connection revoked after token reuse**, and the user must approve the assistant again.

For a client added from a metadata document, PatchMon fetches the document again when its cached copy expires:

- If the document now describes a confidential client (it lists a non-empty client secret, or a secret-based token authentication method: `client_secret_basic`, `client_secret_post` or `client_secret_jwt`), PatchMon revokes every connection to that client, and the audit log shows **Client metadata became invalid**.
- If the document breaks another rule, for example a redirect URI PatchMon refuses, a bad name, no `authorization_code` grant, another token authentication method such as `private_key_jwt` or an empty one, or an empty client secret field, new connections to that client are refused and existing ones are kept. The audit log shows **Client metadata rejected** with the reason.
- If the document's address answers 404 or 410, new connections to that client are refused until it is back, and existing connections are kept.
- Any other problem, such as an error page, a redirect, an outage, or a response that is not this client's document, leaves everything working on the cached copy for up to 7 days past its expiry. After that, new connections are refused until the document can be fetched again; existing connections are kept.

Whenever the document cannot be fetched, also on a client's first connection, the audit log shows **Client metadata could not be fetched** with the kind of failure. The server log has the full error.

**Client metadata could not be fetched**, **Client metadata rejected** and, when there was no connection to revoke, **Client metadata became invalid** are each recorded at most once a day per client and 20 times a day in total. Every failure is in the server log.

---

## Chapter 27: Calendar and Subscriptions {#calendar}

### Opening the calendar

Click the calendar icon at the end of the **Dashboard** tabs in the top bar, or go to `/calendar`. You need `can_view_calendar`. On the calendar page the same tabs stay in the top bar, so you can go straight back to any Dashboard tab.

The calendar shows what is planned and what has happened:

| Type | What it shows |
|---|---|
| Policy windows | The next maintenance windows of each host policy, with the number of hosts it covers |
| Patch runs | Scheduled, running, finished and failed patch runs |
| Approval deadlines | When a run waiting for approval has to be approved |
| Reboots | Scheduled and completed reboots |
| Rollout rings | When each ring of a rollout starts and finishes |
| Scheduled reports | When each scheduled report next runs |
| Server jobs | Background jobs the server runs on a timer. Off by default, because they run several times a day |
| Alerts | Alerts raised and resolved. Off by default, because it is busy |

You only see the types your role allows, using the same permission as each type's own page: patching, reboots and policies need `can_view_hosts`, alerts need `can_view_reports`, scheduled reports need `can_manage_notifications`, and server jobs need `can_view_dashboard`. Host names appear only if you also have `can_view_hosts`. Each type has its own colour, shown on its filter button.

### Views and navigation

- **Month**, **Week**, **Day** and **List** switch the view. List shows the month as an agenda.
- **Today**, and the arrows either side of the title, move between periods.
- Times are shown in your browser's time zone, which is named under the calendar. Dates use the UK format (3 November 2026) and weeks start on Monday.
- A short event that runs past midnight, such as a policy window from 23:00 to 01:00, is shown on the day it starts in the month and list views. The week and day views show it running across midnight.
- The view and date are kept in the address, so a bookmark or a shared link opens the same place.
- If a period has more events than the calendar can show at once, a note says so. Narrow the filters or pick a shorter view to see the rest.
- Policy windows and scheduled report runs are worked out ahead of time, so the calendar opens quickly on large fleets. Changes to policies, overrides, host groups and scheduled reports show straight away. If the server is busy, the calendar says so and tries again by itself after a few seconds.

Click an event to see its type, status, time, policy, host count and, where PatchMon has them, the host names. **Open in PatchMon** goes to the patch run, policy or report it belongs to. Press **Esc** or click elsewhere to close it.

### Filters

- **Event types**: click a type to turn it on or off.
- **Host group**, **Policy** and **Status** narrow the calendar further. Host group and policy need `can_view_hosts`.
- **Clear filters** goes back to the default (every type except server jobs and alerts).

Filters are kept in the address, so you can share a filtered view. PatchMon also remembers your last choice and uses it the next time you open the calendar without filters in the address.

### Hiding things

On an event, choose **Hide this policy**, **Hide this kind** (every event of that type) or **Hide this event**. Hidden items are listed above the calendar. Click the cross on one to show it again, or turn on **Show hidden** to see hidden events faded without removing them from the list. Hidden items are saved to your account and only affect your own calendar.

### Subscribing from Google, Outlook or Apple

Click **Subscribe** in the top bar. You need `can_subscribe_calendar` as well as `can_view_calendar`; without it the button is not shown. A feed is a saved filter that your calendar app fetches by URL; you can create several (for example "Production patch windows" and "My approvals").

1. Click **New feed** and give it a name.
2. Choose the event types, host groups and policies. They start from what the calendar page is showing (so server jobs and alerts are left out unless you have turned them on), including your hidden items, which are left out of the feed. Leaving host groups or policies empty includes all of them.
3. Choose a detail level: **Minimal** (type, policy or group name, time, host count, status and link; no host names) or **Full** (adds host names and run notes). **Full** is greyed out when your administrator only allows Minimal.
4. Click **Create feed** and copy the URL. **It is shown only once.** Anyone with the URL can read the feed, so treat it like a password.

Then add it to your calendar app:

- **Google Calendar**: next to **Other calendars**, click **+** (Add other calendars), then **From URL**, and paste the URL.
- **Outlook or Microsoft 365**: **Add calendar**, then **Subscribe from web**, and paste the URL.
- **Apple Calendar**: **File**, then **New Calendar Subscription**, and paste the URL.

A feed holds events from the past 30 days and the next 90 days, at most 2,000 of them. Your calendar app decides how often it fetches the feed, not PatchMon, and it can lag behind by several hours. When nothing in a feed has changed since the app last fetched it, PatchMon tells the app so instead of sending the whole feed again. A feed follows your account. If your account is disabled, your role loses `can_view_calendar` or `can_subscribe_calendar`, you are moved to a role without them, or your role is deleted, PatchMon deletes your feeds straight away. Giving the access back does not bring the old links back: create new feeds and add them to your calendar app again. Before saving a change that would do this, the **Roles** editor and the user edit window say how many feeds it deletes and ask you to confirm. PatchMon also deletes all your feeds when your password is changed or reset, when you sign out all other sessions, when two-factor authentication is turned on or off for your account or reset by an administrator, or you regenerate your backup codes, when an administrator unlinks your SSO identity or your client portal sign-in, and when you set a first password. Each deleted feed is recorded in the audit log as `calendar_feed_deleted`. If your role only loses access to a type of event, the feed stays and stops showing that type.

### Managing feeds

The **Subscribe** window lists your feeds with when they were created, when a calendar app last fetched them, how many times, and which app it was.

- Click a feed's name to rename it.
- **Regenerate URL** creates a new URL and asks you to confirm first. The old URL stops working straight away, so update every calendar that uses it. Use this if a URL may have leaked.
- **Delete** removes the feed. Calendars subscribed to it stop updating.

Renaming and regenerating a feed need both calendar permissions.

Users with `can_manage_users` also get an **All feeds** list with each feed's owner: in the **Subscribe** window, and in **Settings → Calendar feeds**, which they can open without the calendar permissions. It shows, and lets them delete, the feeds of every user whose role holds no permission they lack themselves, apart from the two calendar permissions. Feeds of users above them are left out.

If your administrator has turned subscriptions off, the window says so instead of offering **New feed**. Existing feeds stop updating until subscriptions are turned back on. Administrators control this in **Settings → Calendar feeds** (see [Settings in the Web UI](#settings-in-the-web-ui)).

---

## MSP Mode for IT Providers {#for-it-providers}

MSP Mode is for IT providers who look after the servers of several clients. MSP Mode is not available on PatchMon Cloud.
