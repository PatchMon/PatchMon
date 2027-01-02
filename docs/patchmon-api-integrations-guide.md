---
title: "PatchMon API & Integrations Guide"
description: "Discord, gethomepage, Ansible, Proxmox auto-enrolment, Microsoft Intune, plus the Auto-Enrolment and Integration REST APIs with an embedded OpenAPI browser."
---

# PatchMon API & Integrations Guide

This guide covers PatchMon's third-party integrations (Discord, gethomepage, Ansible, Proxmox LXC auto-enrolment, Microsoft Intune) and the REST APIs exposed by the server (Auto-Enrolment API, Integration API). A live, interactive API browser rendered from the server's OpenAPI spec is embedded in the published version of this book on patchmon.net/docs.

## Table of Contents

- [Chapter 1: Discord Notifications](#discord-notifications)
- [Chapter 2: gethomepage Dashboard Card](#gethomepage-dashboard-card)
- [Chapter 3: Ansible Dynamic Inventory](#ansible-dynamic-inventory)
- [Chapter 4: Proxmox LXC Auto-Enrolment Guide](#proxmox-lxc-auto-enrollment-guide)
- [Chapter 5: Deploying the Windows Agent with Microsoft Intune](#deploying-the-windows-agent-with-microsoft-intune)
- [Chapter 6: Auto-Enrolment API Documentation](#auto-enrolment-api-docs)
- [Chapter 7: Integration API Documentation](#integration-api-documentation)
- [Chapter 8: Connecting AI Assistants (MCP)](#connecting-ai-assistants-mcp)

---

## Chapter 1: Discord Notifications {#discord-notifications}

PatchMon integrates with Discord in two separate, independent ways:

1. **Discord OAuth2 login**: let users sign in to PatchMon with their Discord account, or link an existing PatchMon account to a Discord identity. Configured under **Settings → Discord Auth**.
2. **Discord as a notification / alert destination**: fire PatchMon alerts and scheduled reports into a Discord channel via an incoming webhook. Configured under **Reporting → Destinations** as a **Webhook** destination.

You can enable either, both, or neither. They don't depend on each other.

> **Related pages:**
> - Users, Roles and RBAC: manage roles and account linking
> - Setting Up OIDC / Single Sign-On: an alternative way to delegate login to an external IdP

---

### Part 1: Discord OAuth2 Login

Let users authenticate to PatchMon with their Discord account. PatchMon supports three related flows:

- **Sign in with Discord** (for users who don't yet exist): auto-creates a PatchMon account if self-registration is enabled. Not available on PatchMon Cloud.
- **Sign in with Discord** (for users who have linked Discord): signs them in to the account they linked it to.
- **Link Discord to an existing logged-in account**: from the Profile page, attach a Discord identity to your PatchMon account without changing your password.

Everything is configured through the Settings UI. No environment variables are required; secrets are stored encrypted in the PatchMon database.

### What you'll end up with

- An additional **Login with Discord** button on the PatchMon login page.
- Optional automatic account creation on first Discord login (driven by the PatchMon signup setting). Not available on PatchMon Cloud.
- A Discord avatar and username visible on each user's profile.

### Before you begin

You need:

| Item | Notes |
|------|-------|
| A running PatchMon instance | Reachable at a fixed URL, e.g. `https://patchmon.example.com` |
| HTTPS on the PatchMon URL | Discord requires `https://` redirect URIs in production |
| A PatchMon account with `can_manage_settings` and `can_manage_superusers`, for example a superadmin | The first opens the Discord Auth settings page; the second is needed to turn Discord sign-in on or off and to set the client ID, client secret and redirect URI |
| A Discord account | To access the Discord Developer Portal |

### Step 1: Find your callback URL

The callback URL is your PatchMon address followed by `/api/v1/auth/discord/callback`:

```
https://patchmon.example.com/api/v1/auth/discord/callback
```

PatchMon builds it from `CORS_ORIGIN`. If `CORS_ORIGIN` lists more than one address, or is not the address your users open, enter the full callback URL in **Redirect URI** in Step 3.

### Step 2: Create a Discord application

1. Go to the [Discord Developer Portal](https://discord.com/developers/applications).
2. Click **New Application** and give it a name (e.g. `PatchMon`).
3. In the left menu, open **OAuth2**.
4. Under **Redirects**, click **Add Redirect** and paste your callback URL:

   ```
   https://patchmon.example.com/api/v1/auth/discord/callback
   ```

5. Click **Save Changes** at the bottom.
6. Copy the **Client ID** (shown at the top). You'll paste it into PatchMon in the next step.
7. Click **Reset Secret** (or **Copy** if the secret is already visible), and save the value. Discord will only show this once. If you lose it, you'll have to reset it again.

> You do **not** need to set up an OAuth2 URL / redirect URL generator in Discord. PatchMon builds the authorisation URL itself. The only field that matters in the Discord UI is the **Redirects** list.

### Step 3: Configure PatchMon

1. Sign in to PatchMon as an admin.
2. Go to **Settings → Discord Auth**.
3. Fill in the OAuth2 Configuration panel:
   - **Client ID**: the Application ID from Discord's app overview.
   - **Client Secret**: paste the secret from Step 2 into the field and click **Save**. The **Not set** badge should flip to **Set** (green tick). PatchMon encrypts the secret at rest using the server's encryption key (`AI_ENCRYPTION_KEY`; see the Operator Guide, *PatchMon Environment Variables Reference*, *14. Encryption Keys*).
   - **Redirect URI**: leave blank if `CORS_ORIGIN` is one address and it is your public PatchMon address. Otherwise enter the full callback URL.
   - **Button Text**: customise the login button label, e.g. `Sign in with Discord`. Defaults to `Login with Discord`.
4. Click **Apply** to save the text fields.
5. At the top of the panel, flip **Enable Discord OAuth** to on.

### Step 4: Test

1. Open PatchMon in a private / incognito browser window.
2. On the login page you should now see a **Login with Discord** (or your custom label) button.
3. Click it. Discord will ask you to authorise the `PatchMon` application.
4. Accept. You'll be redirected back to PatchMon.
5. If your PatchMon account has two-factor authentication on, enter the code from your authenticator app or a backup code within 5 minutes. PatchMon skips this on a device you chose to remember.

#### First-login behaviour

- **If a PatchMon user with the same email already exists** and the Discord email is **verified**, PatchMon does not link it or sign you in. It says "An account with this email already exists. Sign in and link Discord from Settings." Sign in as usual, then link Discord from your profile. An account with no other way in needs a password first: ask an administrator to reset it.
- **If no PatchMon user exists and self-registration is on** (**Settings → Users → User Registration Settings → Enable user self-registration**, not available on PatchMon Cloud), PatchMon creates a new account with:
  - Username: derived from the Discord username, stripped of unsafe characters, with a numeric suffix if the base name collides.
  - Email: the Discord email. Discord must report it as verified, or PatchMon refuses the sign-in.
  - Role: the **Default role for new users** setting.
- **If no PatchMon user exists and self-registration is off**, as it always is on PatchMon Cloud, PatchMon returns to the sign-in page with "Unable to sign in with this account". An admin must create the account first. The user then signs in with its password and links Discord from their profile.

### Linking Discord to an existing PatchMon account

This is how users who already have a PatchMon account start using Discord. It lets them keep their username / email / password workflow and just adds a Discord badge.

1. User signs in to PatchMon as normal.
2. Clicks their avatar → **Profile**.
3. Opens **Connected accounts** and clicks **Link** next to Discord.
4. Confirms it is them: with their current password if the account has one, and with a code from their authenticator app if two-factor authentication is on. An account with both needs both. An account with neither goes straight to Discord.
5. PatchMon redirects them to Discord to authorise, then back to the profile page.
6. On success, the profile shows the Discord username and "Discord account linked successfully!". Otherwise it says why Discord was not linked.

The sign-in must be less than 15 minutes old. If it is older, PatchMon shows **Sign in again**, which signs the user out and brings them back to **Connected accounts** after they sign in. Signing out before Discord sends the browser back also stops the link.

A linked Discord account is never replaced. To use another one, unlink the current one first.

On Cloud with your own domain, linking works on the address in the **Redirect URI** setting. PatchMon shows that address when a link is started elsewhere.

#### Unlinking

Same panel → **Unlink**. PatchMon refuses to unlink if Discord is the user's only login method (no password set, no OIDC linked), as this would lock the user out. The account needs a password first. An administrator whose only sign-in is Discord sets one on the profile page under **Set a Password**. Anyone else asks an administrator to use **Reset password** on their row in **Settings → Users**. Then retry the unlink.

### Troubleshooting: OAuth login

#### The "Login with Discord" button doesn't appear on the login page

- **Toggle is off.** Check **Settings → Discord Auth → Enable Discord OAuth**.
- **Password sign-in is turned off for SSO.** With **Disable local auth** on, Discord sign-in is off too.
- **Client secret is missing.** The badge next to the field should say **Set**. If it says **Not set**, paste the secret and click **Save**.
- **Client ID is blank.** Check the same panel; the Client ID field must be populated.

#### Redirect error: "The redirect URI isn't registered"

The URL Discord is being asked to redirect to doesn't match anything in the Discord app's **Redirects** list.

- In Discord's Developer Portal, open your app → **OAuth2** → **Redirects** and make sure `https://patchmon.example.com/api/v1/auth/discord/callback` is listed **exactly**. The protocol (`https://`), host, port, and path must all match.
- Don't include a trailing slash; don't include query strings.
- If PatchMon is behind a reverse proxy, make sure `CORS_ORIGIN` is the public address, or set **Redirect URI**.

#### Error: "Discord is not fully configured"

One of **Client ID** or **Client Secret** is missing. Fill them both in, then click **Apply** and **Save** respectively.

#### "That Discord account is linked to another PatchMon user"

Someone else in PatchMon is already linked to that Discord account. Only one PatchMon user can hold a given Discord identity at a time.

#### First-login auto-create didn't happen

Auto-create only runs when **Settings → Users → User Registration Settings → Enable user self-registration** is on. If it's off, create the user first; they then sign in with their password and link Discord from their profile. PatchMon Cloud has no self-registration, so Discord never creates an account there.

---

### Part 2: Discord as a Notification / Alert Destination

PatchMon can push alerts, events and scheduled reports to a Discord channel via an **incoming webhook** (Discord's built-in mechanism for posting into a channel from an external service). This is handled by the generic "webhook" alert channel. PatchMon detects Discord URLs automatically and formats the message as a Discord embed.

### What you'll end up with

- A Discord channel that receives rich embedded messages for every PatchMon event of the type(s) you've subscribed.
- The colour shows the severity: critical is red, informational is Discord's blue-purple, warnings and errors are blue.
- Extra fields for host, patching, compliance and update events. Other events show the severity.
- Scheduled reports as embeds, with a text excerpt and a short CSV preview. Use an email destination if you need the whole report.

### Step 1: Create a Discord incoming webhook

1. In Discord, open the **server** (guild) that owns the target channel.
2. Server settings → **Integrations** → **Webhooks** → **New Webhook**.
3. Give the webhook a name (e.g. `PatchMon`), pick the target channel, optionally set an avatar.
4. Click **Copy Webhook URL**. You should now have a URL shaped like:

   ```
   https://discord.com/api/webhooks/1234567890/abcdefgh-ABCDEFGH1234567890
   ```

   Keep it safe. Anyone who holds this URL can post to your channel.

### Step 2: Add the webhook to PatchMon

1. Sign in to PatchMon with a role that has `can_manage_notifications`.
2. Go to **Reporting → Destinations**.
3. Click **Add destination**.
4. Pick **Webhook** as the channel type and click **Next**.
5. Fill in:
   - **Display Name**: e.g. `Ops Discord`. Any label that helps you identify the channel later.
   - **Webhook URL**: paste the Discord webhook URL from Step 1.
6. PatchMon detects it is a Discord URL automatically (under the URL, the form shows "Detected Discord. Rich embed with severity colour."). Nothing else to configure for Discord.
7. Click **Save**.

> **Heads-up:** Anything else that starts with `https://discord.com/api/webhooks/`, `https://discordapp.com/api/webhooks/`, or `https://www.discord.com/api/webhooks/` is treated as Discord and formatted with embeds. Slack URLs (`https://hooks.slack.com/services/`) are detected similarly. Mattermost and Rocket.Chat webhook URLs, recognised by `/hooks/` followed by one or two long tokens, get the same message format as Slack. For an alert or event, everything else gets a plain JSON POST with `event_type`, `severity`, `title`, `message`, `reference`, `metadata` and `text`, plus `app_link` when there is a link to PatchMon. You can consume it with your own handler.

### Step 3: Route alerts to the destination

Creating the destination does not automatically route any events to it. You need at least one event rule.

1. Go to **Reporting → Event Rules**.
2. Click **Add event rule**.
3. Pick the destination you just created from the dropdown.
4. Choose the events and severities you want to send. A good set to start with: **Host agent down**, **Host agent recovered**, **Container stopped**, **Security updates threshold exceeded**, **2FA disabled** and **Account locked**. The security updates event is off by default. Turn it on under **Reporting → Alert Lifecycle**, or no message is sent.
5. Save the rule.

Your Discord channel should start receiving notifications on the next matching event. To test quickly, simulate a host-down event by stopping the PatchMon agent on any non-critical host and waiting for the next check-in cycle.

### Step 4 (optional): Route scheduled reports

Alongside real-time alerts, PatchMon can send a periodic summary report to the same webhook.

1. Go to **Reporting → Scheduled Reports**.
2. Click **New report**.
3. Configure:
   - **Destinations**: tick your Discord webhook.
   - **Frequency**: daily, weekdays, weekly (pick days), or monthly (pick a day of the month).
   - **Delivery time**: hour and minute in your server's timezone.
   - **Sections**: which report sections to include (Open alerts, Hosts by outstanding updates, Top outdated security packages).
4. Save.

For Discord delivery, scheduled reports are rendered as:

- A title with the report subject.
- A short plain-text excerpt of the HTML body (tags stripped).
- A short **CSV preview** field. No file is attached.
- The footer **PatchMon · scheduled report**.

### Message format

#### Real-time alerts

Each event becomes a Discord embed:

- **Title**: the event title (e.g. `Host Down: web01.example.com`).
- **Description**: the full event message.
- **Colour**: red for `critical`, Discord's blue-purple for `informational`, blue for `warning` and `error`.
- **Fields**: extra fields for host, patching, compliance and update events; the severity for other events.
- **Footer**: `PatchMon`.

#### Scheduled reports

- **Title**: report subject line.
- **Description**: excerpt of the HTML body, with tags (including `<script>` blocks) stripped.
- **Fields**: a cut-off **CSV preview**.
- **Footer**: `PatchMon · scheduled report`.

---

### Troubleshooting: Notifications

#### Webhook URL shows "Webhook URL is required"

The form rejected an empty URL. Paste the full Discord webhook URL you copied in Step 1.

#### Destination saved but no Discord messages arrive

Walk through this list in order:

1. **Did any matching event fire?** Check **Reporting → Delivery Log**. If the log shows no rows for your destination, no events matched your event rules. Adjust the rules. Scheduled reports are not listed there.
2. **Does the log show a failure?** Filter the log by destination. The **Error** column shows why a delivery failed. Common ones:
   - `401` or `404`: the webhook has been deleted in Discord. Re-create it and update the URL.
   - `429 Too Many Requests`: you're hitting Discord's rate limit. Reduce the event volume, or split across multiple webhooks / channels.
3. **Did PatchMon even try?** Check the PatchMon server logs:

   ```bash
   # Docker
   docker compose logs server | grep -i -E "notification|webhook"
   ```

4. **Is the URL actually Discord?** PatchMon only formats as an embed when the URL hostname is `discord.com`, `discordapp.com`, or `www.discord.com` **and** the path contains `/api/webhooks/`. A typo in the URL (e.g. `discord.co` or no `/api/` segment) falls back to the generic JSON POST format, which Discord will reject. Confirm the URL contains `/api/webhooks/`.

#### Posts are plain text, not embeds

The URL is not being recognised as Discord. See the last point above and verify the exact hostname and path.

#### Everything works but messages are posted to the wrong channel

The webhook URL encodes the target channel. In Discord, go to server settings → **Integrations** → **Webhooks**, select the webhook, and change **Channel**. Alternatively, create a new webhook for the correct channel and update PatchMon to use it.

#### I want to remove the webhook cleanly

1. In PatchMon, **Reporting → Destinations**, find the destination and delete it. Its event rules and its entries in the **Delivery Log** go with it.
2. In Discord, server settings → **Integrations** → **Webhooks**, find the webhook, click **Delete Webhook**. This is the reliable way to revoke. Deleting only in PatchMon leaves the URL live; if anyone else captured the URL they can still post to your channel.

---

### Security notes

#### OAuth login

- The Discord **Client Secret** is stored encrypted in the PatchMon database using the server's encryption key (`AI_ENCRYPTION_KEY`; see the Operator Guide, *PatchMon Environment Variables Reference*, *14. Encryption Keys*). Set `AI_ENCRYPTION_KEY` explicitly in production.
- A Discord account is never linked by email. Only a signed-in user can link one, from their profile. Creating an account needs an email Discord reports as **verified**.
- PatchMon uses **PKCE (S256)** for Discord OAuth2 code exchange, so the authorisation code can't be replayed even if intercepted.
- The Discord OAuth **state** is tied to a short-lived (10-minute) session stored in Redis; it's one-time-use and bound to an HttpOnly `discord_state` cookie.

#### Webhooks

- Discord webhook URLs are **bearer tokens**. Anyone with the URL can post to your channel. Treat the webhook URL like a password.
- PatchMon always stores webhook URLs encrypted at rest, using the server's encryption key (`AI_ENCRYPTION_KEY`; see the Operator Guide, *PatchMon Environment Variables Reference*, *14. Encryption Keys*). If encryption is unavailable, saving the destination fails and nothing is written.
- Do not paste webhook URLs into public GitHub issues, screenshots, or chat channels.
- Consider creating a dedicated Discord channel and webhook per PatchMon environment (prod / staging) so you can revoke them independently.

---

### Quick reference

| Task | Where |
|------|-------|
| Create / edit Discord OAuth app | [Discord Developer Portal](https://discord.com/developers/applications) |
| Enable Discord login in PatchMon | **Settings → Discord Auth** |
| Sign in via Discord | Login page → **Login with Discord** button |
| Link existing account to Discord | **Profile → Connected accounts → Discord → Link** |
| Create Discord webhook | Server → Settings → Integrations → Webhooks |
| Add webhook to PatchMon | **Reporting → Destinations → Add destination → Webhook** |
| Route events to Discord | **Reporting → Event Rules** |
| Schedule summary reports to Discord | **Reporting → Scheduled Reports** |
| Check delivery history | **Reporting → Delivery Log** |

---

## Chapter 2: gethomepage Dashboard Card {#gethomepage-dashboard-card}

PatchMon exposes a dedicated read-only endpoint designed to be consumed by a [GetHomepage](https://gethomepage.dev/) (formerly *Homepage*) `customapi` widget. Drop a PatchMon card into your existing homepage to see total hosts, pending updates, and security updates at a glance.

> **Related pages:**
> - [Integration API Documentation](#integration-api-documentation): the generic scoped API (a different integration type)
> - Users, Roles and RBAC: permission required to create the API key

---

### At a glance

- **Endpoint:** `GET /api/v1/gethomepage/stats`
- **Auth:** HTTP Basic, using a PatchMon-issued API key dedicated to the GetHomepage integration
- **Widget type:** [`customapi`](https://gethomepage.dev/widgets/services/customapi/) in GetHomepage
- **Fields available:** 8 core metrics + a top-3 OS breakdown + a full `os_distribution` array


#### Default widget

Out of the box the widget shows three metrics:

- **Total Hosts**
- **Hosts Needing Updates**
- **Security Updates**

Additional metrics can be added by editing the `mappings:` in your GetHomepage `services.yaml`. See [Configuration options](#configuration-options) below.

---

### Prerequisites

- A running PatchMon 2.x instance reachable from the machine running GetHomepage.
- GetHomepage already installed and rendering at least one page.
- Network path between GetHomepage and PatchMon on HTTP or HTTPS. HTTPS is strongly recommended.
- PatchMon admin access (you need `can_manage_settings` to create API keys).

---

### Setup

#### Step 1: Create a GetHomepage API key

1. Sign in to PatchMon as an admin.
2. Go to **Settings → API integrations**.
3. Open the **GetHomepage** tab.
4. Click **New API Key** and fill in:
   - **Token Name**: e.g. `GetHomepage dashboard`.
   - **Allowed IP Addresses** *(optional)*: restrict to the IP of the machine running GetHomepage.
   - **Expiration Date** *(optional)*: set one if this is a temporary key.
5. Click **Create Token**.

#### Step 2: Copy the credentials

A success modal is shown with:

- **Token Key**: the API username.
- **Token Secret**: the API password. **Shown only once. Save it immediately.**
- **Base64-encoded credentials**: pre-built `Authorization: Basic` value, ready to paste.
- **Complete widget configuration**: a ready-to-drop-in YAML snippet.

> Click **Copy Config** to copy the full YAML block. The secret is never retrievable again after you close this modal. If you lose it, you have to delete the key and create a new one.

#### Step 3: Configure GetHomepage

##### Option A: Paste the copied YAML (quickest)

1. Open your GetHomepage `services.yaml`.
2. Paste the YAML block that PatchMon gave you.
3. Save the file.
4. Restart GetHomepage.

The YAML looks like this:

```yaml
- PatchMon:
    href: "https://patchmon.example.com"
    description: PatchMon Statistics
    icon: "https://patchmon.example.com/assets/logo_square_default.svg"
    widget:
      type: customapi
      url: "https://patchmon.example.com/api/v1/gethomepage/stats"
      headers:
        Authorization: Basic <base64_encoded_credentials>
      mappings:
        - field: total_hosts
          label: Total Hosts
        - field: hosts_needing_updates
          label: Needs Updates
        - field: security_updates
          label: Security Updates
```

##### Option B: Build it by hand

1. Encode your credentials:

   ```bash
   echo -n "YOUR_TOKEN_KEY:YOUR_TOKEN_SECRET" | base64 | tr -d '\n'
   ```

2. Paste the widget into `services.yaml`, replacing `<your_base64_credentials>` with the result:

   ```yaml
   - PatchMon:
       href: https://patchmon.example.com
       description: PatchMon Statistics
       icon: https://patchmon.example.com/assets/favicon.svg
       widget:
         type: customapi
         url: https://patchmon.example.com/api/v1/gethomepage/stats
         headers:
           Authorization: Basic <your_base64_credentials>
         mappings:
           - field: total_hosts
             label: Total Hosts
           - field: hosts_needing_updates
             label: Needs Updates
           - field: security_updates
             label: Security Updates
   ```

3. Restart GetHomepage:

   ```bash
   docker restart gethomepage
   # or
   systemctl restart gethomepage
   ```

---

### Configuration options

#### Customising the fields displayed

The default configuration displays **3 metrics**. You can add more. PatchMon returns **8 numeric metrics** and the top-3 OS breakdown, and the widget supports 6–8 comfortably before it becomes cluttered.

Each `mappings` entry has two parts:

- `field:` the JSON key returned by the PatchMon API (case-sensitive, exactly as listed below)
- `label:` the human-readable label rendered by GetHomepage

#### Available fields

| Field | Type | Description | Included by default |
|-------|------|-------------|---------------------|
| `total_hosts` | Number | Total hosts in PatchMon, matching the Total Hosts card on the dashboard | Yes |
| `hosts_needing_updates` | Number | Hosts with at least one outdated package | Yes |
| `security_updates` | Number | Total security updates available across all hosts | Yes |
| `up_to_date_hosts` | Number | Hosts that have reported packages and have none outdated | No |
| `total_outdated_packages` | Number | Sum of all outdated packages across hosts | No |
| `hosts_with_security_updates` | Number | Hosts requiring at least one security patch | No |
| `total_repos` | Number | Active repositories being monitored | No |
| `recent_updates_24h` | Number | Successful updates in the last 24 hours | No |
| `top_os_1_name` | String | Name and version of the most common OS (e.g. "Ubuntu 22.04"). Each version counts separately | No (use label instead, see below) |
| `top_os_1_count` | Number | Count of the most common OS | No |
| `top_os_2_name` | String | Name of the 2nd most common OS | No |
| `top_os_2_count` | Number | Count of the 2nd most common OS | No |
| `top_os_3_name` | String | Name of the 3rd most common OS | No |
| `top_os_3_count` | Number | Count of the 3rd most common OS | No |
| `os_distribution` | Array | Full OS breakdown (advanced use only; GetHomepage cannot render arrays directly) | No |
| `last_updated` | String (ISO 8601) | Timestamp the stats were generated | No |

> The `top_os_*_name` string fields render poorly in `customapi` widgets. Use the corresponding `_count` fields and put the OS name in the `label:`. See [Displaying OS distribution](#displaying-os-distribution).

#### Quick recipe: add a fourth metric

**Before:**

```yaml
mappings:
  - field: total_hosts
    label: Total Hosts
  - field: hosts_needing_updates
    label: Needs Updates
  - field: security_updates
    label: Security Updates
```

**After:**

```yaml
mappings:
  - field: total_hosts
    label: Total Hosts
  - field: hosts_needing_updates
    label: Needs Updates
  - field: security_updates
    label: Security Updates
  - field: recent_updates_24h      # newly added
    label: Updated (24h)
```

Save, restart GetHomepage, and you've gone from 3 to 4 metrics.

---

### Example widget configurations

All examples assume you've already populated the `Authorization` header with your encoded credentials.

#### Security-focused widget

```yaml
widget:
  type: customapi
  url: https://patchmon.example.com/api/v1/gethomepage/stats
  headers:
    Authorization: Basic <credentials>
  mappings:
    - field: security_updates
      label: Security Patches
    - field: hosts_with_security_updates
      label: Hosts at Risk
    - field: hosts_needing_updates
      label: Total Pending
```

#### Repository / coverage widget

```yaml
widget:
  type: customapi
  url: https://patchmon.example.com/api/v1/gethomepage/stats
  headers:
    Authorization: Basic <credentials>
  mappings:
    - field: total_repos
      label: Repositories
    - field: total_hosts
      label: Managed Hosts
    - field: up_to_date_hosts
      label: Up-to-Date
```

#### Activity widget

```yaml
widget:
  type: customapi
  url: https://patchmon.example.com/api/v1/gethomepage/stats
  headers:
    Authorization: Basic <credentials>
  mappings:
    - field: recent_updates_24h
      label: Updated (24h)
    - field: hosts_needing_updates
      label: Pending Updates
    - field: up_to_date_hosts
      label: Fully Patched
```

#### Maximum-information widget (all 8 numeric metrics)

```yaml
widget:
  type: customapi
  url: https://patchmon.example.com/api/v1/gethomepage/stats
  headers:
    Authorization: Basic <credentials>
  mappings:
    - field: total_hosts
      label: Total Hosts
    - field: hosts_needing_updates
      label: Needs Updates
    - field: up_to_date_hosts
      label: Up-to-Date
    - field: security_updates
      label: Security Updates
    - field: hosts_with_security_updates
      label: Security Hosts
    - field: total_outdated_packages
      label: Outdated Packages
    - field: total_repos
      label: Repositories
    - field: recent_updates_24h
      label: Updated (24h)
```

Note this widget will be quite tall. Keep it to 3–5 metrics for most layouts.

#### Multiple environments

```yaml
# Production - security-focused
- PatchMon Prod:
    href: https://patchmon-prod.example.com
    description: Production Patches
    icon: https://patchmon-prod.example.com/assets/favicon.svg
    widget:
      type: customapi
      url: https://patchmon-prod.example.com/api/v1/gethomepage/stats
      headers:
        Authorization: Basic <prod_credentials>
      mappings:
        - field: total_hosts
          label: Hosts
        - field: security_updates
          label: Security
        - field: hosts_needing_updates
          label: Pending

# Development - package-focused
- PatchMon Dev:
    href: https://patchmon-dev.example.com
    description: Development Patches
    icon: https://patchmon-dev.example.com/assets/favicon.svg
    widget:
      type: customapi
      url: https://patchmon-dev.example.com/api/v1/gethomepage/stats
      headers:
        Authorization: Basic <dev_credentials>
      mappings:
        - field: total_hosts
          label: Hosts
        - field: total_outdated_packages
          label: Packages
        - field: up_to_date_hosts
          label: Updated
```

---

### Displaying OS distribution

#### Step 1: Find out your top 3 operating systems

```bash
curl -s -H "Authorization: Basic YOUR_BASE64_CREDENTIALS" \
  https://patchmon.example.com/api/v1/gethomepage/stats \
  | jq '{top_os_1_name, top_os_1_count, top_os_2_name, top_os_2_count, top_os_3_name, top_os_3_count}'
```

Sample output:

```json
{
  "top_os_1_name": "Ubuntu 22.04",
  "top_os_1_count": 35,
  "top_os_2_name": "Debian 12",
  "top_os_2_count": 18,
  "top_os_3_name": "Rocky Linux 9",
  "top_os_3_count": 12
}
```

#### Step 2: Add the counts to the widget, using the names as labels

```yaml
mappings:
  - field: total_hosts
    label: Total Hosts
  - field: top_os_1_count
    label: Ubuntu 22.04    # from top_os_1_name
  - field: top_os_2_count
    label: Debian 12       # from top_os_2_name
  - field: top_os_3_count
    label: Rocky Linux 9   # from top_os_3_name
```

#### Step 3: Restart GetHomepage

```bash
docker restart gethomepage
# or
systemctl restart gethomepage
```

The widget now shows your infrastructure OS breakdown. If your top 3 OSes change over time, update the labels; PatchMon will reorder the counts automatically based on actual host counts.

#### Custom icon

```yaml
# PatchMon logo
icon: https://patchmon.example.com/assets/favicon.svg
icon: https://patchmon.example.com/assets/logo_dark.png
icon: https://patchmon.example.com/assets/logo_light.png

# GetHomepage built-in icon
icon: server

# Local icon inside your GetHomepage image / volume
icon: /icons/patchmon.png
```

---

### API reference

#### Endpoints

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/gethomepage/stats` | Returns the widget payload described above |
| `GET` | `/api/v1/gethomepage/health` | Simple liveness probe. Returns `status: "ok"`, the current timestamp, and the name of the API key used. |

#### Authentication

- **Type:** HTTP Basic Authentication
- **Format:** `Authorization: Basic <base64(token_key:token_secret)>`
- **Token type:** `gethomepage` (enforced server-side; a credential created under the **API** tab won't work here, and vice versa)

#### Stats response

```json
{
  "total_hosts": 42,
  "total_outdated_packages": 156,
  "total_repos": 12,
  "hosts_needing_updates": 15,
  "up_to_date_hosts": 27,
  "security_updates": 23,
  "hosts_with_security_updates": 8,
  "recent_updates_24h": 34,
  "os_distribution": [
    { "name": "Ubuntu 22.04",  "count": 20, "os_type": "Ubuntu", "os_version": "22.04" },
    { "name": "Debian 12",     "count": 12, "os_type": "Debian", "os_version": "12" },
    { "name": "Rocky Linux 9", "count": 10, "os_type": "Rocky Linux", "os_version": "9" }
  ],
  "top_os_1_name": "Ubuntu 22.04",
  "top_os_1_count": 20,
  "top_os_2_name": "Debian 12",
  "top_os_2_count": 12,
  "top_os_3_name": "Rocky Linux 9",
  "top_os_3_count": 10,
  "last_updated": "2026-04-24T12:34:56Z"
}
```

#### Health response

```json
{
  "status": "ok",
  "timestamp": "2026-04-24T12:34:56Z",
  "api_key": "GetHomepage dashboard"
}
```

---

### Managing API keys

#### Viewing existing keys

Go to **Settings → API integrations → GetHomepage**. For each key you see:

- Token name
- Creation date
- Last-used timestamp
- Active / Inactive status
- Expiration date (if set)

#### Disable / Enable / Delete

- **Disable / Enable**: toggle the button on the row to temporarily block or restore access without deleting the credential.
- **Delete**: click the trash icon. This is permanent; any widget using that key will start returning 401.

#### Security features

- **IP restrictions**: per-key allowlist (CIDRs supported).
- **Expiration dates**: automatic sunset.
- **Last-used tracking**: spot keys that have silently stopped working, or suspicious usage.
- **One-time secret display**: the secret is shown once, at creation. Never again.

---

### Troubleshooting

#### Error: "Missing or invalid authorization header"

GetHomepage is not sending the `Authorization` header correctly.

- Verify the `headers:` section is properly indented in `services.yaml`.
- Re-encode the credentials; make sure you used `-n` with `echo` so no trailing newline ends up in the base64.
- Confirm you're using `type: customapi`, as other widget types ignore arbitrary headers.

#### Error: "Invalid API key or secret" {#error-invalid-api-key}

The key does not exist in PatchMon, or the secret is wrong. The answer does not say which.

- Check **Settings → API integrations → GetHomepage** for the key.
- Encode the key and the secret again, see [Testing the endpoint directly](#testing-the-endpoint-directly).
- If the key is missing or you no longer have the secret, create a new key and update the GetHomepage config with the new credentials.

#### Error: "API key is disabled" / "API key has expired"

Enable the key, or create a new one with a later expiration.

#### Error: "IP address not allowed"

Your GetHomepage instance's outbound IP is not in the credential's allowlist. The allowlist of a GetHomepage key cannot be edited in the web interface. Create a new key with the right addresses, or with none, put its credentials in the GetHomepage config and delete the old key. Or change `allowed_ip_ranges` through the API (Chapter 6, *Update Token*).

#### Widget shows nothing

Work through this checklist:

- Can GetHomepage reach PatchMon at all? Test with `curl` from inside the GetHomepage container: `curl -v https://patchmon.example.com/api/v1/gethomepage/health -H "Authorization: Basic ..."`
- Is the API key active and not expired?
- Is the base64 credential correct?
- Is `services.yaml` valid YAML? (run `yamllint services.yaml` if unsure)
- Has GetHomepage been restarted since the last change?
- Check GetHomepage's container logs for error messages.

#### Testing the endpoint directly

```bash
# Step 1: encode
echo -n "your_key:your_secret" | base64 | tr -d '\n'

# Step 2: test
curl -H "Authorization: Basic YOUR_BASE64" \
     https://patchmon.example.com/api/v1/gethomepage/stats | jq
```

Every numeric field in the response (including `top_os_*_count`) can be used in a widget mapping.

---

### Security best practices

- **Always use HTTPS.** The credentials are sent on every 60-second poll. Don't put them on the wire in the clear.
- **IP-restrict the key** to the GetHomepage instance's IP.
- **Give the key an expiration** and rotate it as part of your normal credential rotation.
- **Monitor the last-used timestamp** to spot suspicious activity.
- **One key per GetHomepage instance** if you're running several, to make rotation and revocation easier.
- **Store `services.yaml` with appropriate file permissions** on the GetHomepage host.

---

### Integration architecture

```
┌──────────────────┐
│   GetHomepage    │
│    Dashboard     │
└────────┬─────────┘
         │
         │ HTTP(S) GET, every 60s
         │ Authorization: Basic <base64>
         │
         ▼
┌──────────────────┐
│    PatchMon      │
│   API server     │
│                  │
│ /api/v1/         │
│ gethomepage/     │
│   stats          │
└────────┬─────────┘
         │
         │ Aggregate query
         │
         ▼
┌──────────────────┐
│   PostgreSQL     │
│                  │
│  - Hosts         │
│  - Packages      │
│  - Updates       │
│  - Repositories  │
└──────────────────┘
```

---

### Rate limiting

Keep GetHomepage's default poll interval of 60 seconds. The figures come from the agents' reports, so polling faster shows nothing new.

---

### Support and resources

- **PatchMon documentation:** [patchmon.net/docs](https://patchmon.net/docs)
- **GetHomepage documentation:** [gethomepage.dev](https://gethomepage.dev)
- **PatchMon Discord:** [patchmon.net/discord](https://patchmon.net/discord)
- **GitHub issues:** [github.com/PatchMon/PatchMon/issues](https://github.com/PatchMon/PatchMon/issues)

---

## Chapter 3: Ansible Dynamic Inventory {#ansible-dynamic-inventory}

The **patchmon.dynamic_inventory** Ansible plugin queries PatchMon's scoped integration API and turns it into a live Ansible inventory. Hosts and their group memberships stay in sync with PatchMon automatically, so you stop hand-editing `hosts.ini`.

- **GitHub repository:** [github.com/PatchMon/PatchMon-ansible](https://github.com/PatchMon/PatchMon-ansible)
- **Ansible Galaxy namespace:** `patchmon.dynamic_inventory`
- **License:** AGPL-3.0-or-later

> **Related pages:**
> - [Integration API Documentation](#integration-api-documentation): full reference for the scoped `/api/v1/api/...` endpoints the plugin talks to
> - [Auto-Enrolment API Docs](#auto-enrolment-api-docs): how to create the Basic-Auth credentials this plugin needs

---

### What the plugin does

For each request, the plugin:

1. Calls `GET /api/v1/api/hosts` on your PatchMon instance with HTTP Basic Auth.
2. Receives a JSON list of all hosts, including pending ones that have not reported yet, with their IPs and their PatchMon host-group memberships.
3. Builds an Ansible inventory in memory:
   - Each PatchMon host becomes an Ansible host, keyed by `hostname`.
   - `ansible_host` is set to the host's `ip` field (so Ansible connects directly to the IP even if DNS is iffy).
   - Each PatchMon **host group** becomes an Ansible group, and the host is added as a member.

The result is a fully dynamic `ansible-inventory --list` tree driven entirely by PatchMon's groupings.

---

### Requirements

| Component | Minimum version |
|-----------|-----------------|
| Ansible | 2.19.0 |
| Python | 3.6 |
| `requests` | 2.25.1 |

Install the Python dependency on the machine running `ansible`:

```bash
pip install 'requests>=2.25.1'
```

---

### Installation

#### From Ansible Galaxy (recommended)

```bash
ansible-galaxy collection install patchmon.dynamic_inventory
```

#### From source

```bash
git clone https://github.com/PatchMon/PatchMon-ansible.git
cd PatchMon-ansible/patchmon/dynamic_inventory

# Build the collection tarball
ansible-galaxy collection build

# Install it locally
ansible-galaxy collection install patchmon-dynamic_inventory-*.tar.gz

# Install Python dependencies
pip install -r requirements.txt
```

---

### Creating an API Credential in PatchMon

The plugin authenticates as an **integration API** credential (one of the scoped Basic-Auth tokens managed by PatchMon's integration API). It is **not** a normal user password.

1. Sign in to PatchMon as a user with `can_manage_settings`, `can_view_hosts` and `can_view_packages`. You can give a credential only what your own role may do.
2. Go to **Settings → API integrations** and open the **Scoped credentials** tab.
3. Click **New Credential** and fill in:
   - **Token Name**: for example `Ansible inventory`
   - **Permissions**: tick **Read** under **Hosts**. See [All Scopes](#integration-api-all-scopes) for the full list.
   - **Hosts it can reach**: **All hosts**, or **Only these host groups** for an inventory that holds only the hosts of the groups you choose.
   - **Allowed IP Addresses** (optional): the address PatchMon sees for your Ansible controller.
   - **Expiration Date** (optional): set a date if the credential is temporary.
4. Click **Create Token**.
5. **Copy the secret immediately.** It is displayed only once. Save both the **Token Key** (the username) and **Token Secret** (the password).

> The plugin's `api_key` config value is PatchMon's **Token Key**. The plugin's `api_secret` is PatchMon's **Token Secret**. The labels differ; the meaning is the same.

---

### Configuration

#### Enable the plugin

Ansible must be told to use the plugin. Without this, every command below ends with `specifies unknown plugin 'patchmon.dynamic_inventory'`. Add to the `ansible.cfg` in the directory you run Ansible from:

```ini
[inventory]
enable_plugins = patchmon.dynamic_inventory.dynamic_inventory, host_list, script, auto, yaml, ini, toml
```

The setting replaces Ansible's own list, so the names after the first keep your other inventories working.

#### Create the inventory file

Create an inventory file, e.g. `patchmon_inventory.yml`. The name must end with `.yml` or `.yaml`:

```yaml
---
plugin: patchmon.dynamic_inventory
api_url: https://patchmon.example.com/api/v1/api/hosts
api_key: your_token_key
api_secret: your_token_secret
verify_ssl: true
```

#### Configuration options

| Option | Required | Default | Description |
|--------|----------|---------|-------------|
| `plugin` | yes | (required) | Must be `patchmon.dynamic_inventory` |
| `api_url` | yes | (required) | URL of the PatchMon scoped hosts endpoint. For PatchMon 2.x this is `https://<your-patchmon-host>/api/v1/api/hosts`, without a slash at the end |
| `api_key` | yes | (required) | The **Token Key** from the PatchMon API credential |
| `api_secret` | yes | (required) | The **Token Secret** from the PatchMon API credential |
| `verify_ssl` | no | `true` | Whether to verify the PatchMon server's TLS certificate. Only disable on internal dev setups with self-signed certs |

#### Keeping the secret out of the file

The plugin takes the values from the file as they are. It does not resolve Jinja, so `"{{ lookup('env', 'PATCHMON_API_KEY') }}"` is sent to PatchMon as that text, and the answer is `401`. Use one of these instead.

**Ansible Vault, the whole file:**

```bash
ansible-vault encrypt patchmon_inventory.yml
ansible-inventory -i patchmon_inventory.yml --list --ask-vault-pass
```

**Ansible Vault, only the secret:** run this. Give `api_secret` as the variable name and the Token Secret as the string, and put the block that starts with `api_secret: !vault` in the file in place of the `api_secret` line:

```bash
ansible-vault encrypt_string --ask-vault-pass --prompt
```

Every Ansible command that uses the inventory then needs `--ask-vault-pass` or `--vault-password-file`.

**Environment variables, for example in a CI job:** let the shell write the file just before Ansible runs, readable only by you, and delete it afterwards:

```bash
(umask 077; cat > patchmon_inventory.yml <<EOF
---
plugin: patchmon.dynamic_inventory
api_url: https://patchmon.example.com/api/v1/api/hosts
api_key: "$PATCHMON_API_KEY"
api_secret: "$PATCHMON_API_SECRET"
verify_ssl: true
EOF
)
ansible-inventory -i patchmon_inventory.yml --list
```

#### Making it the default inventory

Add to the same `ansible.cfg`:

```ini
[defaults]
inventory = patchmon_inventory.yml
```

Every `ansible` / `ansible-playbook` / `ansible-inventory` invocation from this directory will now use PatchMon as its source of truth.

---

### Usage

#### List all hosts

```bash
ansible-inventory -i patchmon_inventory.yml --list
```

#### Ping every host

```bash
ansible all -i patchmon_inventory.yml -m ping
```

#### Run a playbook against a PatchMon host group

If your PatchMon host group is named `web_servers`, the Ansible group name is also `web_servers`:

```bash
ansible-playbook -i patchmon_inventory.yml playbook.yml --limit web_servers
```

#### Intersect multiple groups

Standard Ansible group-pattern syntax applies. For example, to target all hosts in both `web_servers` **and** `production`:

```bash
ansible-playbook -i patchmon_inventory.yml playbook.yml --limit 'web_servers:&production'
```

---

### API Response Format

The plugin expects the PatchMon API endpoint to return JSON shaped like this:

```json
{
  "hosts": [
    {
      "hostname": "server1.example.com",
      "ip": "192.168.1.10",
      "host_groups": [
        { "name": "web_servers" },
        { "name": "production" }
      ]
    },
    {
      "hostname": "server2.example.com",
      "ip": "192.168.1.11",
      "host_groups": [
        { "name": "db_servers" },
        { "name": "production" }
      ]
    }
  ],
  "total": 2
}
```

This matches the shape returned by `GET /api/v1/api/hosts` in PatchMon 2.x (the `host_groups` array also contains an `id` field, which the plugin ignores).

#### Inventory mapping

- **Host name**: `hostname` becomes the Ansible inventory key.
- **Connection IP**: `ip` is set as the `ansible_host` variable on that host.
- **Groups**: every `{ "name": "...", "id": "..." }` in `host_groups` becomes an Ansible group, and the host is added to it.

Hosts with no entries in `host_groups` end up in Ansible's built-in `ungrouped` group.

---

### Examples

#### List inventory output

```bash
ansible-inventory -i patchmon_inventory.yml --list
```

Example output:

```json
{
  "_meta": {
    "hostvars": {
      "server1.example.com": { "ansible_host": "192.168.1.10" },
      "server2.example.com": { "ansible_host": "192.168.1.11" }
    }
  },
  "all": {
    "children": ["ungrouped", "web_servers", "db_servers", "production"]
  },
  "db_servers":   { "hosts": ["server2.example.com"] },
  "production":   { "hosts": ["server1.example.com", "server2.example.com"] },
  "web_servers":  { "hosts": ["server1.example.com"] }
}
```

#### Target specific groups

```bash
ansible-playbook -i patchmon_inventory.yml playbook.yml --limit web_servers
ansible-playbook -i patchmon_inventory.yml playbook.yml --limit production
```

#### Filtering at the API level

The scoped API `/api/v1/api/hosts` also accepts a `?hostgroup=` query parameter. If you want a plugin invocation that only returns, say, the `production` group, set:

```yaml
api_url: https://patchmon.example.com/api/v1/api/hosts?hostgroup=production
```

This reduces the payload size and is handy when you have thousands of hosts and only want Ansible to see a subset.

The filter is a choice of the caller. To make sure that a credential never returns other hosts, limit the credential itself to host groups, see [Host group limit](#integration-api-host-group-limit).

---

### Authentication and SSL

The plugin uses **HTTP Basic Authentication**. The `Authorization` header it sends is `Basic base64(api_key:api_secret)`.

SSL certificate verification is on by default (`verify_ssl: true`). Disable it only when testing against an internal instance with a self-signed certificate, and never in production.

---

### Troubleshooting

#### Test the API endpoint directly

```bash
curl -u "TOKEN_KEY:TOKEN_SECRET" https://patchmon.example.com/api/v1/api/hosts
```

You should get a JSON document with a `hosts` array. If not, double-check:

- The URL. PatchMon 2.x exposes the endpoint under `/api/v1/api/hosts` (note the double `/api/`).
- The credential. Ensure you're using the **Token Key** as the username and the **Token Secret** as the password, not a normal PatchMon user login.
- That the credential has the scope `host:get`, shown as **Hosts: Read**.
- That any IP allowlist on the credential includes the IP Ansible is calling from.

#### Debug the inventory

```bash
ansible-inventory -i patchmon_inventory.yml --list --debug
ansible-inventory -i patchmon_inventory.yml --list -vvv
```

Look for 401 Unauthorized (wrong credentials) or 403 Forbidden (missing scope / IP restriction) in the verbose output.

#### Common issues

| Symptom | Likely cause | Fix |
|---------|--------------|-----|
| `401 Unauthorized` | Token key or secret wrong | Check both values. If you no longer have the secret, create a new credential in **Settings → API integrations → Scoped credentials** |
| `403 Forbidden` with "IP address not allowed" | Allowlist on the credential blocks the controller | Edit the credential and add the controller's public IP, or remove the allowlist |
| `403 Forbidden` with "This API key does not have permission to get host" | Credential lacks `host:get` | Edit the credential and tick **Read** under **Hosts** |
| SSL cert error | Self-signed cert, or `verify_ssl: true` against an internal PKI | Install the CA chain on the controller, or temporarily set `verify_ssl: false` |
| Empty inventory | No hosts in PatchMon, the `?hostgroup=` filter matches nothing, or the credential is limited to host groups without hosts | Test with `curl` first; verify the group name spelling and the credential's host groups |
| JSON parsing errors | API URL points at the wrong path (e.g. `/api/v1/hosts` instead of `/api/v1/api/hosts`) | Correct the URL. The scoped API is under `/api/v1/api/` |

---

### Security best practices

- **Create a dedicated credential for Ansible.** Don't reuse the same API key across multiple tools. If one is compromised, you want to revoke just that one.
- **Scope it tightly.** `host:get` is enough for inventory; grant no more. If Ansible manages only some host groups, limit the credential to them.
- **IP-restrict the credential** to your Ansible controller(s).
- **Set an expiration** on the credential and rotate it as part of your normal key rotation.
- **Vault the secret.** Use `ansible-vault encrypt_string` or an environment variable. Never commit plaintext secrets to git.
- **Always use HTTPS** and `verify_ssl: true` in production.

---

### Contributing

Pull requests are welcome on [PatchMon-ansible](https://github.com/PatchMon/PatchMon-ansible). Issues and feature requests can be filed at [PatchMon-ansible/issues](https://github.com/PatchMon/PatchMon-ansible/issues).

---

## Chapter 4: Proxmox LXC Auto-Enrolment Guide {#proxmox-lxc-auto-enrollment-guide}

### Overview

PatchMon's Proxmox Auto-Enrolment feature enables you to find the LXC containers on your Proxmox hosts and enrol them into PatchMon with one script, so you do not add each container by hand.

#### What It Does

- **Automatically discovers** running LXC containers on Proxmox hosts
- **Enrols** containers into PatchMon without manual intervention  
- **Installs agents** inside each container automatically
- **Assigns to host groups** based on token configuration
- **Logs each enrolment** in the server log

#### Key Benefits

- **One run for all containers** - Every running container is enrolled
- **Token-based** - The server stores only a hash of the token's secret
- **Daily host limit** - Each token enrols at most the number of hosts per day you set
- **IP restriction** - A token can be limited to the addresses you list
- **Safe to Rerun** - Already-enrolled containers are automatically skipped

### Table of Contents

- [How It Works](#how-it-works)
- [Prerequisites](#proxmox-prerequisites)
- [Quick Start](#quick-start)
- [Step-by-Step Setup](#step-by-step-setup)
- [Usage Examples](#usage-examples)
- [Configuration Options](#proxmox-configuration-options)
- [Security Best Practices](#proxmox-security-best-practices)
- [Troubleshooting](#proxmox-troubleshooting)
- [Advanced Usage](#advanced-usage)
- [API Reference](#proxmox-api-reference)

### How It Works

#### Architecture Overview

```
┌─────────────────────┐
│   PatchMon Admin    │
│                     │
│  1. Creates Token   │
│  2. Gets Key/Secret │
└──────────┬──────────┘
           │
           ├─────────────────────────────────┐
           ▼                                 ▼
┌─────────────────────┐          ┌─────────────────────┐
│  Proxmox Host       │          │   PatchMon Server   │
│                     │          │                     │
│  3. Runs Script ────┼──────────▶  4. Validates Token │
│  4. Discovers LXCs  │          │  5. Creates Hosts   │
│  5. Gets Credentials│◀─────────┤  6. Returns Creds   │
│  6. Installs Agents │          │                     │
└──────────┬──────────┘          └─────────────────────┘
           │
           ▼
┌─────────────────────┐
│   LXC Containers    │
│                     │
│  • curl installed   │
│  • Agent installed  │
│  • Reporting to PM  │
└─────────────────────┘
```

#### Enrolment Process (Step by Step)

1. **Admin creates auto-enrolment token** in PatchMon UI
   - Configures rate limits, IP restrictions, host group assignment
   - Receives `token_key` and `token_secret` (shown only once!)

2. **Admin runs enrolment script** on Proxmox host
   - Script authenticated with auto-enrolment token
   - Discovers all running LXC containers using `pct list`

3. **For each container**, the script:
   - Gathers hostname, IP address, OS information, machine ID
   - Skips the container if its agent is already installed and can reach PatchMon
   - Reuses the container's existing credentials if they still work (see [Running the Script Again](#running-the-script-again))
   - Otherwise calls PatchMon API to create host entry, sending the container's `host_id` if it has one. If the machine ID and name are already enrolled, the container is skipped and must be removed in PatchMon before it can be enrolled again
   - Receives unique `api_id` and `api_key` for that container, and writes a minimal `/etc/patchmon/config.yml` holding the new host's `host_id` if the container has none yet
   - Uses `pct exec` to enter the container
   - Installs curl if missing
   - Downloads and runs PatchMon agent installer
   - Agent authenticates with container-specific credentials

4. **Containers appear in PatchMon** with full patch tracking enabled

#### Running the Script Again

The script is safe to rerun, by hand or from cron. From PatchMon 2.1.4 (script version 2.2.0), a rerun repairs a broken agent on the host it already has, instead of creating a second host. For each container:

| Container state | What the script does |
|-----------------|----------------------|
| `patchmon-agent ping` succeeds, and the agent's service runs, is disabled, or belongs to another PatchMon server | Skips it. The summary names a container whose service is disabled |
| Credentials present in `/etc/patchmon/credentials.yml` (or its newest backup), the container's `config.yml` points at the same PatchMon URL, and PatchMon still accepts them | Reinstalls the agent with those credentials. No enrolment call is made and no host is created |
| Credentials rejected by PatchMon (HTTP 401) | Enrols, sending the `host_id` from `/etc/patchmon/config.yml` (or its newest backup) if there is one |
| Configuration points at a different PatchMon URL | Does not send the old credentials or `host_id` to this server, and enrols as if the container were new. If the URL changed but the server is the same (a new domain, or HTTP to HTTPS), the enrolment usually answers `409` and the container is skipped: repair it with the install command from its host page instead |
| Credentials could not be checked (network error, server error) | Fails the container for this run and does **not** enrol, so a temporary fault cannot create a duplicate. The next run retries |
| No credentials | Enrols, sending `host_id` if there is one |

When the script enrols with a `host_id`, PatchMon answers in one of these ways:

| Response | Meaning | Script outcome |
|----------|---------|----------------|
| `200`, `reenrolled: true` | The host exists, has never reported or connected, was created by this same token, and was enrolled with the same machine ID (typically an earlier run whose install failed part-way). PatchMon issues a new API key for it | Installs the agent with the new credentials; same host record |
| `201` | No host with that ID exists; a new host is created | Installs as for any new host |
| `409`, code `host_reporting` | The host has already reported. PatchMon never re-keys such a host from enrolment. Usually a cloned container, or credentials regenerated in PatchMon but not applied | Skipped with a warning |
| `409`, code `host_not_reenrollable` | The host was added another way (for example in the UI), by a different token, or before PatchMon 2.1.4 | Skipped with a warning; use the install command on the host's page |
| `429`, code `reenrol_cooldown` | Credentials for this host were re-issued less than 60 seconds ago | Fails the container for this run; the next run retries |

The token's daily host limit applies only when a host is created. Repairs and re-issues do not count towards it.

**Saved copies of the script.** Containers enrolled by an older copy of the script, and copies saved to disk for cron, keep the old behaviour until you download the script again. Re-download any saved copy (see [Scheduled Enrolment (Cron)](#scheduled-enrolment-cron)) to get this behaviour. An updated script still works against an older PatchMon server: credential reuse works, and the server ignores `host_id`.

**Splitting a cloned container.** If a container was cloned from one that already had the agent, both carry the same credentials and report as one host. Set `FORCE_NEW_HOST` to the clone's VMID (or a comma-separated list of VMIDs) to enrol it as a new host, even though its agent still works:

```bash
FORCE_NEW_HOST=105 ./proxmox_auto_enroll.sh
```

For each listed container the script first moves the container's `config.yml`, `credentials.yml` and their backups into `/etc/patchmon/pre-force-new-<timestamp>/`, so neither this run nor a later one reuses them, then enrols and installs as for a new container. If no new host is created (for example PatchMon answers `409 machine_id_match` because the clone kept the original's `/etc/machine-id` and hostname), the files are put back and the container is reported, not left unconfigured; give it its own `/etc/machine-id` or a `HOST_PREFIX` and rerun. Once the split works, the `pre-force-new-*` directory only holds the old host's credentials and can be deleted. `FORCE_NEW_HOST=true` does this for every running container the run reaches, so only use it when every container should become a new host.

#### Two-Tier Security Model

**1. Auto-Enrolment Token** (Script → PatchMon)
- **Purpose**: Create new host entries
- **Scope**: Limited to enrolment operations only
- **Storage**: Secret is hashed in database
- **Lifespan**: Reusable until revoked/expired
- **Security**: Rate limits + IP restrictions

**2. Host API Credentials** (Agent → PatchMon)
- **Purpose**: Report patches, send data, receive commands
- **Scope**: Per-host unique credentials
- **Storage**: API key is hashed (bcrypt) in database
- **Lifespan**: Permanent for that host
- **Security**: Host-specific, can be regenerated

**Why This Matters:**
- Compromised enrolment token ≠ compromised hosts
- Compromised host credential ≠ compromised enrolment
- Revoked enrolment token = no new enrolments (existing hosts unaffected)
- Lost credentials = create new token, don't affect existing infrastructure

### Prerequisites {#proxmox-prerequisites}

#### PatchMon Server Requirements

- PatchMon version with auto-enrolment support
- Admin user with "Manage Settings" permission
- Network accessible from Proxmox hosts

#### Proxmox Host Requirements

- Proxmox VE installed and running
- One or more LXC containers (VMs not supported)
- Root access to Proxmox host
- Network connectivity to PatchMon server
- Required commands: `pct`, `curl`, `jq`, `bash`

#### Container Requirements

- Running state (stopped containers are skipped)
- Debian-based or RPM-based Linux distribution, or Alpine
- Network connectivity to PatchMon server
- Package manager (apt/yum/dnf) functional

#### Network Requirements

| Source | Destination | Port | Protocol | Purpose |
|--------|-------------|------|----------|---------|
| Proxmox Host | PatchMon Server | 443 (HTTPS) | TCP | Enrolment API calls |
| LXC Containers | PatchMon Server | 443 (HTTPS) | TCP | Agent installation & reporting |

**Firewall Notes:**
- Outbound only connections (no inbound ports needed)
- HTTPS recommended (HTTP supported for internal networks)
- Self-signed certificates supported with `-k` flag

### Quick Start

#### 1. Create Token (In PatchMon UI)

1. Go to **Settings → API integrations → Proxmox**
2. Click **"New Token"**
3. Configure:
   - **Name**: "Production Proxmox"
   - **Max Hosts/Day**: 100
   - **Host Group**: Select target group
   - **IP Restriction**: Your Proxmox host IP
4. **Save credentials immediately** (shown only once!)

#### 2. One-Line Enrolment (On Proxmox Host)

```bash
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=YOUR_KEY&token_secret=YOUR_SECRET" | bash
```

That's it! All running LXC containers will be enrolled and the PatchMon agent installed.

#### 3. Verify in PatchMon

- Go to **Hosts** page
- See your containers listed with "pending" status
- Agent connects automatically after installation (usually within seconds)
- Status changes to "active" with package data

### Step-by-Step Setup

#### Step 1: Create Auto-Enrolment Token

##### Via PatchMon Web UI

1. **Log in to PatchMon** as an administrator

2. **Navigate to Settings**
   ```
   Settings → API integrations → Proxmox
   ```

3. **Click "New Token"** button

4. **Fill in token details:**
   
   | Field | Value | Required | Description |
   |-------|-------|----------|-------------|
   | **Token Name** | `Proxmox Production` | Yes | Descriptive name for this token |
   | **Max Hosts Per Day** | `100` | Yes | Rate limit (1-1000) |
   | **Default Host Group** | `Proxmox LXC` | No | Auto-assign enrolled hosts |
   | **Allowed IP Addresses** | `192.168.1.10` | No | Comma-separated IPs |
   | **Expiration Date** | `2028-01-01` | No | Auto-disable after date |

5. **Click "Create Token"**

6. **CRITICAL: Save Credentials Now!**

   You'll see a success modal with:
   ```
   Token Key:    patchmon_ae_a1b2c3d4e5f6...
   Token Secret: 8f7e6d5c4b3a2f1e0d9c8b7a...
   ```

   **Copy both values immediately!** They cannot be retrieved later.

   **Pro Tip**: Copy the one-line installation command shown in the modal - it has credentials pre-filled.

#### Step 2: Prepare Proxmox Host

##### Install Required Dependencies

```bash
# SSH to your Proxmox host
ssh root@proxmox-host

# Install jq (JSON processor)
apt-get update && apt-get install -y jq curl

# Verify installations
which pct jq curl
# Should show paths for all three commands
```

##### Download Enrolment Script

**Method A: Direct Download from PatchMon (Recommended)**

```bash
# Download with credentials embedded (copy from PatchMon UI)
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=YOUR_KEY&token_secret=YOUR_SECRET" \
    -o /root/proxmox_auto_enroll.sh

chmod +x /root/proxmox_auto_enroll.sh
```

**Method B: Manual Configuration**

```bash
# Download script template
cd /root
wget https://raw.githubusercontent.com/PatchMon/PatchMon/main/server-source-code/internal/agents/proxmox_auto_enroll.sh
chmod +x proxmox_auto_enroll.sh

# Edit configuration
nano proxmox_auto_enroll.sh

# Update these lines:
PATCHMON_URL="https://patchmon.example.com"
AUTO_ENROLLMENT_KEY="patchmon_ae_your_key_here"
AUTO_ENROLLMENT_SECRET="your_secret_here"
```

#### Step 3: Test with Dry Run

**Always test first!**

```bash
# Dry run shows what would happen without making changes
DRY_RUN=true ./proxmox_auto_enroll.sh
```

Expected output:
```
[INFO] Found 5 LXC container(s)
[INFO] Processing LXC 100: webserver (status: running)
[INFO]   [DRY RUN] Would enroll: webserver
[INFO] Processing LXC 101: database (status: running)
[INFO]   [DRY RUN] Would enroll: database
...
[INFO] Successfully Enrolled:  5
```

#### Step 4: Run Actual Enrolment

```bash
# Enroll all containers
./proxmox_auto_enroll.sh
```

Monitor the output:
- Green `[INFO]` with a tick: enrolled, repaired, or already working
- Yellow `[WARN]`: skipped, or needs attention
- Red `[ERROR]`: failed (check the troubleshooting section)

The script carries on past a failed container. It finishes with a summary showing `Successfully Enrolled`, `Skipped` and `Failed` counts, and exits non-zero if any container failed. If a container fails because of an interrupted dpkg, the script offers to fix it and retry; the prompt works when the script is piped through `bash` and defaults to no when no terminal is available.

#### Step 5: Verify in PatchMon

1. **Go to Hosts page** in PatchMon UI
2. **Look for newly enrolled containers**
3. **Initial status is "pending"** (normal!)
4. **Agent connects automatically** after installation (usually within seconds)
5. **Status changes to "active"** with package data populated

**Troubleshooting**: If status stays "pending" after a couple of minutes, see [Agent Not Reporting](#agent-not-reporting) section.

### Usage Examples

#### Basic Enrolment

```bash
# Enroll all running LXC containers
./proxmox_auto_enroll.sh
```

#### Dry Run Mode

```bash
# Preview what would be enrolled (no changes made)
DRY_RUN=true ./proxmox_auto_enroll.sh
```

#### Debug Mode

```bash
# Show detailed logging for troubleshooting
DEBUG=true ./proxmox_auto_enroll.sh
```

#### Custom Host Prefix

```bash
# Prefix container names (e.g., "prod-webserver" instead of "webserver")
HOST_PREFIX="prod-" ./proxmox_auto_enroll.sh
```

#### Force Install Mode (Broken Packages)

If containers have broken packages (CloudPanel, WHM, cPanel, etc.) that block `apt-get`:

Add `&force=true` when you download the script:

```bash
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=KEY&token_secret=SECRET&force=true" | bash
```

**What force mode does:**

Force mode installs curl, if it is missing, without trying to repair broken packages, and keeps existing configuration files. It does not repair dpkg.

#### Scheduled Enrolment (Cron)

Automatically enrol new containers on a schedule. Since cron runs with a minimal environment (limited `PATH`, no user variables), you need to ensure the crontab has the correct environment set up for the script to find required commands like `pct`, `curl`, and `jq`.

##### Setting Up the Crontab

Edit the root crontab:

```bash
crontab -e
```

Add the following. The `PATH` and environment variables at the top are essential - without them the script will fail because cron does not inherit your shell's environment:

```cron
# === PatchMon Auto-Enrollment Environment ===
# Cron uses a minimal PATH by default (/usr/bin:/bin). The enrollment script
# requires pct, curl, and jq which may live in /usr/sbin or other paths.
# Set a full PATH so all commands are found.
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# Enrollment credentials (required by the script)
PATCHMON_URL=https://patchmon.example.com
AUTO_ENROLLMENT_KEY=patchmon_ae_your_key_here
AUTO_ENROLLMENT_SECRET=your_secret_here

# Optional overrides
# HOST_PREFIX=proxmox-
# FORCE_INSTALL=false
# CURL_FLAGS=-sk

# Save the script to disk again after upgrading PatchMon, so this copy
# gets the newer rerun behaviour.

# === Schedule ===
# Run daily at 2 AM
0 2 * * * /root/proxmox_auto_enroll.sh >> /var/log/patchmon-enroll.log 2>&1

# Or hourly for dynamic environments where containers are created frequently
# 0 * * * * /root/proxmox_auto_enroll.sh >> /var/log/patchmon-enroll.log 2>&1
```

##### Why This Matters

Cron does not load your interactive shell profile (`~/.bashrc`, `~/.profile`, etc.). This means:

| What cron is missing | Impact | Fix |
|----------------------|--------|-----|
| `PATH` only includes `/usr/bin:/bin` | `pct` not found (lives in `/usr/sbin`) | Set `PATH` at top of crontab |
| No exported variables | `PATCHMON_URL`, credentials are empty | Define them in crontab or use a wrapper |
| No TTY | Colour output codes may cause log clutter | Redirect to log file with `2>&1` |

##### Alternative: Wrapper Script

If you prefer not to put credentials in the crontab, create a wrapper script instead:

```bash
cat > /root/patchmon_enroll_cron.sh << 'EOF'
#!/bin/bash
# Wrapper that sets the environment for cron execution

export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
export PATCHMON_URL="https://patchmon.example.com"
export AUTO_ENROLLMENT_KEY="patchmon_ae_your_key_here"
export AUTO_ENROLLMENT_SECRET="your_secret_here"
# export HOST_PREFIX="proxmox-"
# export CURL_FLAGS="-sk"

/root/proxmox_auto_enroll.sh
EOF

chmod 700 /root/patchmon_enroll_cron.sh
```

Then reference the wrapper in crontab:

```cron
0 2 * * * /root/patchmon_enroll_cron.sh >> /var/log/patchmon-enroll.log 2>&1
```

Make sure the wrapper script is only readable by root (`chmod 700`) since it contains secrets.

##### Log Rotation

For long-running cron schedules, consider adding log rotation to prevent unbounded log growth:

```bash
cat > /etc/logrotate.d/patchmon-enroll << 'EOF'
/var/log/patchmon-enroll.log {
    weekly
    rotate 4
    compress
    missingok
    notifempty
}
EOF
```

##### Verifying Cron is Working

```bash
# Check the cron job is registered
crontab -l | grep patchmon

# Check recent cron execution logs
grep patchmon /var/log/syslog | tail -n 20

# Check enrollment log output
tail -f /var/log/patchmon-enroll.log
```

Already-enrolled containers are automatically skipped on each run. Containers whose agent is broken are repaired on the host they already have (see [Running the Script Again](#running-the-script-again)), so repeated runs do not create duplicates. Download the script again after upgrading PatchMon so the saved copy picks up changes to this behaviour.

#### Multi-Environment Setup

A script downloaded from PatchMon contains its own server URL, token, curl flags and force setting. These win over environment variables. Download one script per environment:

```bash
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=PROD_KEY&token_secret=PROD_SECRET" -o /root/enroll-prod.sh
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=DEV_KEY&token_secret=DEV_SECRET" -o /root/enroll-dev.sh
chmod 700 /root/enroll-prod.sh /root/enroll-dev.sh

HOST_PREFIX="prod-" /root/enroll-prod.sh
HOST_PREFIX="dev-" /root/enroll-dev.sh
```

### Configuration Options {#proxmox-configuration-options}

#### Environment Variables

`DRY_RUN`, `HOST_PREFIX`, `FORCE_NEW_HOST`, `PATCHMON_RUN_AS_ROOT` and `DEBUG` always work as environment variables. `PATCHMON_URL`, `AUTO_ENROLLMENT_KEY`, `AUTO_ENROLLMENT_SECRET`, `CURL_FLAGS` and `FORCE_INSTALL` work only with the unmodified script from GitHub. In a script downloaded from PatchMon, edit the `export` lines at the top, or download it again. For force mode, add `&force=true` to the download address.

| Variable | Default | Description | Example |
|----------|---------|-------------|---------|
| `PATCHMON_URL` | Required | PatchMon server URL | `https://patchmon.example.com` |
| `AUTO_ENROLLMENT_KEY` | Required | Token key from PatchMon | `patchmon_ae_abc123...` |
| `AUTO_ENROLLMENT_SECRET` | Required | Token secret from PatchMon | `def456ghi789...` |
| `CURL_FLAGS` | `-s` | Curl options | `-sk` (for self-signed SSL) |
| `DRY_RUN` | `false` | Preview mode (no changes) | `true`/`false` |
| `HOST_PREFIX` | `""` | Prefix for host names | `proxmox-`, `prod-`, etc. |
| `FORCE_INSTALL` | `false` | Bypass broken packages | `true`/`false` |
| `FORCE_NEW_HOST` | `false` | Enrol containers as new hosts even if their agent works, after moving their old configuration and credentials into `/etc/patchmon/pre-force-new-<timestamp>/` (for splitting clones) | `true` (every container), or VMIDs such as `105` or `105,106` |
| `PATCHMON_RUN_AS_ROOT` | `0` | Set to `1` to keep the agent running as root in the containers | `1` |
| `DEBUG` | `false` | Enable debug logging | `true`/`false` |

#### Script Configuration Section

Or edit the script directly:

```bash
# ===== CONFIGURATION =====
PATCHMON_URL="${PATCHMON_URL:-https://patchmon.example.com}"
AUTO_ENROLLMENT_KEY="${AUTO_ENROLLMENT_KEY:-your_key_here}"
AUTO_ENROLLMENT_SECRET="${AUTO_ENROLLMENT_SECRET:-your_secret_here}"
CURL_FLAGS="${CURL_FLAGS:--s}"
DRY_RUN="${DRY_RUN:-false}"
HOST_PREFIX="${HOST_PREFIX:-}"
FORCE_INSTALL="${FORCE_INSTALL:-false}"
FORCE_NEW_HOST="${FORCE_NEW_HOST:-false}"
```

#### Token Configuration (PatchMon UI)

Configure tokens in **Settings → API integrations → Proxmox**:

**General Settings:**
- **Token Name**: Descriptive identifier
- **Active Status**: Enable/disable without deleting
- **Expiration Date**: Auto-disable after date

**Security Settings:**
- **Max Hosts Per Day**: Rate limit (resets daily at midnight UTC)
- **Allowed IP Addresses**: Comma-separated list of allowed addresses
- **Default Host Group**: Auto-assign enrolled hosts

**Usage Statistics:**
- **Hosts Created Today**: Current daily count
- **Last Used**: Timestamp of most recent enrolment
- **Created By**: Admin user who created token
- **Created At**: Token creation timestamp

### Security Best Practices {#proxmox-security-best-practices}

#### Token Management

1. **Store Securely**
   - Save credentials in password manager (1Password, LastPass, etc.)
   - Never commit to version control
   - Use environment variables or secure config management (Vault)

2. **Principle of Least Privilege**
   - Create separate tokens for prod/dev/staging
   - Use different tokens for different Proxmox clusters
   - Set appropriate rate limits per environment

3. **Regular Rotation**
   - Rotate tokens every 90 days
   - Disable unused tokens immediately
   - Monitor token usage for anomalies

4. **IP Restrictions**
   - Always set `allowed_ip_ranges` in production
   - Update if Proxmox host IPs change
   - Use VPN/private network IPs when possible

5. **Expiration Dates**
   - Set expiration for temporary/testing tokens
   - Review and extend before expiration
   - Delete expired tokens to reduce attack surface

#### Network Security

1. **Use HTTPS**
   - Always use encrypted connections in production
   - Use valid SSL certificates (avoid `-k` flag)
   - Self-signed OK for internal/testing environments

2. **Network Segmentation**
   - Run enrolment over private network if possible
   - Use proper firewall rules
   - Restrict PatchMon server access to known IPs

#### Access Control

1. **Admin Permissions**
   - Only admins with "Manage Settings" can create tokens
   - Regular users cannot see token secrets
   - Use role-based access control (RBAC)

2. **Audit Logging**
   - Search the server log for `Auto-enrolled host` to see which token enrolled which host

3. **Container Security**
   - Ensure containers have minimal privileges
   - Don't run enrolment as unprivileged user
   - Use unprivileged containers where possible (enrolment still works)

#### Incident Response

**If a token is compromised:**

1. **Immediately disable** the token in PatchMon UI
   - Settings → API integrations → Proxmox → Toggle "Disable"

2. **Review recently enrolled hosts**
   - Search the server log for `Auto-enrolled host`. Each line has the host's name and ID and the token's name: `docker compose logs server | grep "Auto-enrolled host"`. Logs from before the container was last recreated are gone unless you keep them elsewhere
   - Verify all recent enrolments are legitimate
   - Delete any suspicious hosts

3. **Create new token**
   - Generate new credentials
   - Update Proxmox script with new credentials
   - Test enrolment with dry run

4. **Investigate root cause**
   - How were credentials exposed?
   - Update procedures to prevent recurrence
   - Consider additional security measures

5. **Delete old token**
   - After verifying new token works
   - Document incident in change log

### Troubleshooting {#proxmox-troubleshooting}

#### Common Errors and Solutions

##### Error: "pct command not found"

**Symptom:**
```
[ERROR] This script must run on a Proxmox host (pct command not found)
```

**Cause:** Script is running on a non-Proxmox machine

**Solution:**
```bash
# SSH to Proxmox host first
ssh root@proxmox-host
cd /root
./proxmox_auto_enroll.sh
```

##### Error: "Auto-enrolment credentials required"

**Symptom:**
```
[ERROR] Failed to enroll hostname - HTTP 401
Response: {"error":"Auto-enrollment credentials required"}
```

**Cause:** The `X-Auto-Enrollment-Key` and/or `X-Auto-Enrollment-Secret` headers are missing from the request

**Solution:**
1. Verify the script has `AUTO_ENROLLMENT_KEY` and `AUTO_ENROLLMENT_SECRET` set
2. Check for extra spaces/newlines in credentials
3. Ensure token_key starts with `patchmon_ae_`
4. Regenerate token if credentials lost

```bash
# Test credentials manually
curl -X POST \
  -H "X-Auto-Enrollment-Key: YOUR_KEY" \
  -H "X-Auto-Enrollment-Secret: YOUR_SECRET" \
  -H "Content-Type: application/json" \
  -d '{"friendly_name":"test","machine_id":"test"}' \
  https://patchmon.example.com/api/v1/auto-enrollment/enroll
```

##### Error: "Invalid or inactive token" / "Invalid token secret"

**Symptom:**
```
[ERROR] Failed to enroll hostname - HTTP 401
Response: {"error":"Invalid or inactive token"}
```
or
```
[ERROR] Failed to enroll hostname - HTTP 401
Response: {"error":"Invalid token secret"}
```

**Cause:** Token key not found or disabled (`Invalid or inactive token`), or secret doesn't match (`Invalid token secret`), or token has expired (`Token expired`)

**Solution:**
1. Check token status in PatchMon UI (Settings → API integrations → Proxmox)
2. Enable if disabled
3. Extend expiration if expired
4. Verify the secret matches the one shown when the token was created
5. Create new token if credentials are lost (secrets cannot be retrieved)

##### Error: "Rate limit exceeded"

**Symptom:**
```
[ERROR]   ✗ PatchMon asked to retry later (HTTP 429) for container-name
```

**Cause:** Token's `max_hosts_per_day` limit reached, or (code `reenrol_cooldown` in the response) credentials for that container's host were re-issued less than 60 seconds ago. The cooldown clears on its own; the next run retries.

**Solution for the daily limit:**
```bash
# Option 1: Wait until the limit resets at midnight UTC
date -u
# Shows the current time in UTC, wait until 00:00

# Option 2: Increase limit in PatchMon UI
# Settings → API integrations → Proxmox → Edit → Max Hosts Per Day: 200

# Option 3: Create additional token for large enrollments
```

##### Error: "IP address not authorized"

**Symptom:**
```
[ERROR] Failed to enroll hostname - HTTP 403
Response: {"error":"IP address not authorized for this token"}
```

**Cause:** Proxmox host IP not in token's `allowed_ip_ranges`

**Solution:**
1. Find your Proxmox host IP:
   ```bash
   ip addr show | grep 'inet ' | grep -v 127.0.0.1
   ```

2. Update token in PatchMon UI:
   - Settings → API integrations → Proxmox → Edit
   - Allowed IP Addresses: Add your IP

3. Or remove IP restriction entirely (not recommended for production)

##### Error: "jq: command not found"

**Symptom:**
```
[ERROR] Required command 'jq' not found. Please install it first.
```

**Cause:** Missing dependency

**Solution:**
```bash
# Debian/Ubuntu
apt-get update && apt-get install -y jq

# CentOS/RHEL
yum install -y jq

# Alpine
apk add --no-cache jq
```

##### Error: "Failed to install agent in container"

**Symptom:**
```
[WARN] Failed to install agent in container-name (exit: 1)
Install output: E: Unable to locate package curl
```

**Cause:** Agent installation failed inside LXC container

**Solutions:**

**A. Network connectivity issue:**
```bash
# Test from Proxmox host
pct exec 100 -- ping -c 3 patchmon.example.com

# Test from inside container
pct enter 100
curl -I https://patchmon.example.com
exit
```

**B. Package manager issue:**
```bash
# Enter container
pct enter 100

# Update package lists
apt-get update
# or
yum makecache

# Try manual agent install
curl https://patchmon.example.com/api/v1/hosts/install \
  -H "X-API-ID: patchmon_xxx" \
  -H "X-API-KEY: xxx" | bash
```

**C. Unsupported OS:**
- Agent supports: Ubuntu, Debian, CentOS, RHEL, Rocky Linux, AlmaLinux, Alpine
- Check `/etc/os-release` in container
- Manually install on other distributions

**D. Broken packages (use force mode):**

Download the script again with `&force=true`, see [Force Install Mode](#force-install-mode-broken-packages).

##### Error: SSL Certificate Problems

**Symptom:**
```
curl: (60) SSL certificate problem: self signed certificate
```

**Cause:** Self-signed certificate on PatchMon server

**Solution:**
Turn on **Ignore SSL Self-Signed Certificates** in **Settings → Server URL** and download the script again, or change the `CURL_FLAGS` line at the top of the script to `-sk`.

**Better solution:** Install valid SSL certificate on PatchMon server using Let's Encrypt or corporate CA

##### Warning: Container Already Enrolled

**Symptom:**
```
[INFO] ✓ Host already enrolled and agent ping successful - skipping enrollment
```

**Cause:** The script detected an existing agent configuration (`/etc/patchmon/config.yml` and `/etc/patchmon/credentials.yml`) inside the container and the agent successfully pinged the PatchMon server.

**This is normal!** The script safely skips already-enrolled hosts. No action needed.

If you need to re-enrol:
1. Delete host from PatchMon UI (Hosts page)
2. Remove agent config inside the container: `pct exec <vmid> -- rm -rf /etc/patchmon/`
3. Rerun enrolment script

##### Warning: Container Already Reporting

**Symptom:**
```
[WARN]   ⊘ container-name is already reporting to PatchMon as container-name; skipping
```

**Cause:** The container's agent cannot reach PatchMon with its credentials, but the host its `host_id` names has already reported (enrolment returned `409` with code `host_reporting`). PatchMon never issues new credentials for a host that has reported. This is usually a cloned container, or credentials regenerated in PatchMon but not applied to the container.

**Solution:**
- If the container is a clone of another enrolled container, rerun with `FORCE_NEW_HOST=<its VMID>` to enrol it as its own host (see [Running the Script Again](#running-the-script-again)).
- If credentials were regenerated in PatchMon, reinstall the agent in the container with the install command on the host's page.

##### Warning: Container Added Another Way

**Symptom:**
```
[WARN]   ⊘ container-name was added to PatchMon another way as container-name; skipping
```

**Cause:** The container's `host_id` names a host that has never reported but was not created by this token, for example one added in the UI or enrolled before PatchMon 2.1.4 (code `host_not_reenrollable`).

**Solution:** Use the install command on that host's page in PatchMon, or delete that host and rerun the script.

#### Agent Not Reporting

If containers show "pending" status after enrolment:

**1. Check agent service is running:**
```bash
pct enter 100

# For systemd-based containers
systemctl status patchmon-agent.service

# For OpenRC-based containers (Alpine)
rc-service patchmon-agent status

# For containers without init systems (crontab fallback)
ps aux | grep patchmon-agent
```

If the status shows `status=226/NAMESPACE`, the container does not let the service set up its sandbox, and the agent cannot repair that itself. Run the enrolment script again on the Proxmox host. It finds that the service is not running and reinstalls the agent with the credentials it already has. See the troubleshooting list under [Agent Privilege Separation (Linux)](https://patchmon.net/docs/patchmon-operator-guide#agent-privilege-separation) in the operator guide.

**2. Check agent files exist:**
```bash
ls -la /etc/patchmon/
# Should show: config.yml and credentials.yml

ls -la /usr/local/bin/patchmon-agent
# Should show the agent binary
```

**3. Check agent logs:**
```bash
# Systemd journal logs
journalctl -u patchmon-agent.service --no-pager -n 50

# Or check the agent log file
cat /etc/patchmon/logs/patchmon-agent.log
```

**4. Test agent connectivity:**
```bash
/usr/local/bin/patchmon-agent ping
# Should show success if credentials and connectivity are valid
```

**5. Verify credentials:**
```bash
cat /etc/patchmon/credentials.yml
# Should show api_id and api_key

cat /etc/patchmon/config.yml
# Should show patchmon_server URL
```

**6. Restart the agent service:**
```bash
# Systemd
systemctl restart patchmon-agent.service

# OpenRC
rc-service patchmon-agent restart
```

#### Debug Mode

Enable detailed logging:

```bash
DEBUG=true ./proxmox_auto_enroll.sh
```

Debug output includes:
- API request/response bodies
- Container command execution details
- Detailed error messages
- curl verbose output

#### Getting Help

If issues persist:

1. **Check PatchMon server logs:**
   ```bash
   docker compose logs --tail 200 server
   ```

2. **Create GitHub issue** with:
   - PatchMon version
   - Proxmox version
   - Script output (redact credentials!)
   - Debug mode output
   - Server logs (if accessible)

3. **Join Discord community** for real-time support

### Advanced Usage

#### Selective Enrolment

Enrol only specific containers:

```bash
# Only containers 100 to 199: add after the line "while read -r vmid status; do"
if [[ $vmid -lt 100 || $vmid -gt 199 ]]; then
    continue
fi
```

To filter by name, add this after the line `[[ -n "$name" ]] || name="ct$vmid"`:

```bash
if [[ ! "$name" =~ prod ]]; then
    continue
fi
```

Run with `DRY_RUN=true` first and check the list.

#### Custom Host Naming

Advanced naming strategies:

```bash
# Include Proxmox node name
HOST_PREFIX="$(hostname)-"
# Result: proxmox01-webserver, proxmox02-database

# Include datacenter/location
HOST_PREFIX="dc1-"
# Result: dc1-webserver, dc1-database

# Include environment and node
HOST_PREFIX="prod-$(hostname | cut -d. -f1)-"
# Result: prod-px01-webserver
```

#### Multi-Node Proxmox Cluster

For Proxmox clusters with multiple nodes:

**Option 1: Same token, different prefix per node**

```bash
# On node 1
HOST_PREFIX="node1-" ./proxmox_auto_enroll.sh

# On node 2
HOST_PREFIX="node2-" ./proxmox_auto_enroll.sh
```

**Option 2: Different tokens per node**

- Create token for each node with different default host groups
- Node 1 → "Proxmox Node 1" group
- Node 2 → "Proxmox Node 2" group

**Option 3: Centralised automation**

```bash
#!/bin/bash
# central_enroll.sh

NODES=(
  "root@proxmox01.example.com"
  "root@proxmox02.example.com"
  "root@proxmox03.example.com"
)

for node in "${NODES[@]}"; do
  echo "Enrolling containers from $node..."
  ssh "$node" "bash /root/proxmox_auto_enroll.sh"
done
```

#### Integration with Infrastructure as Code

**Ansible Playbook:**

```yaml
---
- name: Enroll Proxmox LXC containers in PatchMon
  hosts: proxmox_hosts
  become: yes
  tasks:
    - name: Install dependencies
      apt:
        name:
          - curl
          - jq
        state: present

    - name: Download enrollment script
      get_url:
        url: "{{ patchmon_url }}/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key={{ token_key }}&token_secret={{ token_secret }}"
        dest: /root/proxmox_auto_enroll.sh
        mode: '0700'

    - name: Run enrollment
      command: /root/proxmox_auto_enroll.sh
      register: enrollment_output

    - name: Show enrollment results
      debug:
        var: enrollment_output.stdout_lines
```

**Terraform (with null_resource):**

```hcl
resource "null_resource" "patchmon_enrollment" {
  triggers = {
    cluster_instance_ids = join(",", proxmox_lxc.containers.*.vmid)
  }

  provisioner "remote-exec" {
    connection {
      host = var.proxmox_host
      user = "root"
      private_key = file(var.ssh_key_path)
    }

    inline = [
      "apt-get install -y jq",
      "curl -s '${var.patchmon_url}/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=${var.token_key}&token_secret=${var.token_secret}' | bash"
    ]
  }
}
```

### API Reference {#proxmox-api-reference}

#### Admin Endpoints (Authentication Required)

All admin endpoints require JWT authentication:
```
Authorization: Bearer <jwt_token>
```

##### Create Token

**Endpoint:** `POST /api/v1/auto-enrollment/tokens`

**Request:**
```json
{
  "token_name": "Proxmox Production",
  "max_hosts_per_day": 100,
  "default_host_group_id": "uuid",
  "allowed_ip_ranges": ["192.168.1.10", "10.0.0.5"],
  "expires_at": "2027-12-31T23:59:59Z",
  "metadata": {
    "integration_type": "proxmox-lxc",
    "environment": "production"
  }
}
```

**Response:** `201 Created`
```json
{
  "message": "Auto-enrollment token created successfully",
  "token": {
    "id": "uuid",
    "token_name": "Proxmox Production",
    "token_key": "patchmon_ae_abc123...",
    "token_secret": "def456...",  // Only shown here!
    "max_hosts_per_day": 100,
    "default_host_group": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "created_by": {
      "id": "uuid",
      "username": "admin",
      "first_name": "John",
      "last_name": "Doe"
    },
    "expires_at": "2027-12-31T23:59:59Z"
  },
  "warning": "Save the token_secret now - it cannot be retrieved later!"
}
```

##### List Tokens

**Endpoint:** `GET /api/v1/auto-enrollment/tokens`

**Response:** `200 OK`
```json
[
  {
    "id": "uuid",
    "token_name": "Proxmox Production",
    "token_key": "patchmon_ae_abc123...",
    "is_active": true,
    "allowed_ip_ranges": ["192.168.1.10"],
    "max_hosts_per_day": 100,
    "hosts_created_today": 15,
    "last_used_at": "2025-10-11T14:30:00Z",
    "expires_at": "2027-12-31T23:59:59Z",
    "created_at": "2025-10-01T10:00:00Z",
    "default_host_group_id": "uuid",
    "metadata": {"integration_type": "proxmox-lxc"},
    "host_groups": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "users": {
      "id": "uuid",
      "username": "admin",
      "first_name": "John",
      "last_name": "Doe"
    }
  }
]
```

##### Get Token Details

**Endpoint:** `GET /api/v1/auto-enrollment/tokens/:tokenId`

**Response:** `200 OK` (same structure as single token in list)

##### Update Token

**Endpoint:** `PATCH /api/v1/auto-enrollment/tokens/:tokenId`

**Request:**
```json
{
  "is_active": false,
  "max_hosts_per_day": 200,
  "allowed_ip_ranges": ["192.168.1.0/24"],
  "expires_at": "2028-01-01T00:00:00Z"
}
```

**Response:** `200 OK`
```json
{
  "message": "Token updated successfully",
  "token": { /* updated token object */ }
}
```

##### Delete Token

**Endpoint:** `DELETE /api/v1/auto-enrollment/tokens/:tokenId`

**Response:** `200 OK`
```json
{
  "message": "Auto-enrollment token deleted successfully",
  "deleted_token": {
    "id": "uuid",
    "token_name": "Proxmox Production"
  }
}
```

#### Enrolment Endpoints (Token Authentication)

Authentication via headers:
```
X-Auto-Enrollment-Key: patchmon_ae_abc123...
X-Auto-Enrollment-Secret: def456...
```

##### Download Enrolment Script

**Endpoint:** `GET /api/v1/auto-enrollment/script`

**Query Parameters:**
- `type` (required): Script type (`proxmox-lxc` or `direct-host`)
- `token_key` (required): Auto-enrolment token key
- `token_secret` (required): Auto-enrolment token secret
- `force` (optional): `true` to enable force install mode

**Example:**
```bash
curl "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=KEY&token_secret=SECRET&force=true"
```

**Response:** `200 OK` (bash script with credentials injected)

##### Enrol Single Host

**Endpoint:** `POST /api/v1/auto-enrollment/enroll`

**Request** (`host_id` is optional; the scripts send it when the container already has one):
```json
{
  "friendly_name": "webserver",
  "machine_id": "proxmox-lxc-100-abc123",
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "metadata": {
    "vmid": "100",
    "proxmox_node": "proxmox01",
    "ip_address": "10.0.0.10",
    "os_info": "Ubuntu 22.04 LTS"
  }
}
```

**Response:** `201 Created`
```json
{
  "message": "Host enrolled successfully",
  "host": {
    "id": "uuid",
    "friendly_name": "webserver",
    "api_id": "patchmon_abc123",
    "api_key": "def456ghi789",
    "host_group": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "status": "pending"
  }
}
```

**Response:** `200 OK` when `host_id` names a host this token created that has never reported. Same body as `201`, with `"message": "Host credentials re-issued"`, `"reenrolled": true` and `host.host_group` set to `null`. The host keeps its ID, API ID and host groups; only the API key is new.

**Error Responses:**

`409 Conflict` - Nothing is created and no credentials are issued. The `code` field says why:

| `code` | Cause |
|--------|-------|
| `machine_id_match` | No `host_id` was sent, and a host with the same `machine_id` and the same name is already enrolled. Names are compared ignoring case; machine IDs ignoring case and dashes, against both the ID sent at enrolment and the one the agent later reports. Requests that omit `machine_id`, or send one that does not identify a machine (`uninitialized`, all zeros, or a vendor default such as `03000200-0400-0500-0006-000700080009`), are never deduplicated |
| `host_reporting` | The host named by `host_id` has already reported |
| `host_not_reenrollable` | The host named by `host_id` was not created by this token |

```json
{
  "error": "Host already enrolled",
  "code": "machine_id_match",
  "friendly_name": "webserver"
}
```

`429 Too Many Requests` - Either the token's daily host limit was reached on a request that would create a host:
```json
{
  "error": "Rate limit exceeded",
  "message": "Maximum hosts per day allowed for this token"
}
```

or credentials for the host named by `host_id` were re-issued less than 60 seconds ago (`"code": "reenrol_cooldown"`).

See [Running the Script Again](#running-the-script-again) for how the script handles each response.

### FAQ

#### General Questions

**Q: Can I use the same token for multiple Proxmox hosts?**  
A: Yes, as long as the combined enrolment count stays within `max_hosts_per_day` limit. Rate limits are per-token, not per-host.

**Q: What happens if I run the script multiple times?**  
A: Already-enrolled containers are automatically skipped. The script checks for existing agent configuration inside each container and skips those where the agent is already installed and responsive. Containers with a broken agent are repaired with their existing credentials, or given new credentials for the same host if it never reported. See [Running the Script Again](#running-the-script-again). Safe to rerun!

**Q: Can I enrol stopped LXC containers?**  
A: No, containers must be running. The script needs to execute commands inside the container to install the agent. Start containers before enrolling.

**Q: Does this work with Proxmox VMs (QEMU)?**  
A: No, this script is LXC-specific and uses `pct exec` to enter containers. VMs require manual enrolment or a different automation approach (SSH-based).

**Q: How do I unenrol a host?**  
A: Go to PatchMon UI → Hosts → Select host → Delete. The agent will stop reporting and the host record is removed from the database.

**Q: Can I change the host group after enrolment?**  
A: Yes! In PatchMon UI → Hosts → Select host → Edit → Change host group.

**Q: Can I see which hosts were enrolled by which token?**  
A: Yes, in the server log. Each enrolment writes an `Auto-enrolled host` line with the host and the token name. The host page does not show it.

**Q: What if my Proxmox host IP address changes?**  
A: Update the token's `allowed_ip_ranges` in PatchMon UI (Settings → API integrations → Proxmox → edit the token).

**Q: Can I have multiple tokens with different host groups?**  
A: Yes! Create separate tokens for prod/dev/staging with different default host groups. Great for environment segregation.

**Q: Is there a way to trigger enrolment from PatchMon GUI?**  
A: Not currently (would require inbound network access). The script must run on the Proxmox host.

#### Security Questions

**Q: Are token secrets stored securely?**  
A: Yes, token secrets are hashed using bcrypt before storage. Only the hash is stored in the database, never the plain text.

**Q: What happens if someone steals my auto-enrolment token?**  
A: They can create new hosts up to the rate limit, and issue new credentials for hosts created by that same token that have never reported. They cannot take over a host that has reported, control existing hosts, or access host data. Immediately disable the token in PatchMon UI if compromised.

**Q: Can I audit who created which tokens?**  
A: Yes, each token stores the `created_by_user_id`. View in PatchMon UI or query the database.

**Q: How does the IP restriction work?**  
A: PatchMon checks the client IP from the HTTP request. If `allowed_ip_ranges` is configured, the IP must match one of the allowed ranges using CIDR notation (e.g., `192.168.1.0/24`). Single IP addresses are also supported (e.g., `192.168.1.10`).

**Q: Can I use the same credentials for enrolment and agent communication?**  
A: No, they're separate. Auto-enrolment credentials create hosts. Each host gets unique API credentials for agent communication. This separation limits the blast radius of credential compromise.

#### Technical Questions

**Q: Why does the agent require curl inside the container?**  
A: The install script uses curl to download the agent. The enrolment script installs curl if it is missing.

**Q: What Linux distributions are supported in containers?**  
A: Ubuntu, Debian, CentOS, RHEL, Rocky Linux, AlmaLinux, Alpine Linux. Any distribution with apt/yum/dnf/apk package managers.

**Q: Can I run enrolment in parallel for faster processing?**  
A: Not recommended. The script processes containers sequentially to avoid overwhelming the PatchMon server. For large estates, run the script on each Proxmox host in turn.

**Q: Does enrolment restart containers?**  
A: No, containers remain running. The agent is installed without reboots or service disruptions.

**Q: What if the container doesn't have a hostname?**  
A: The script uses the container name from Proxmox as a fallback.

**Q: Can I customise the agent installation?**  
A: Yes, modify the `install_url` in the enrolment script or use the PatchMon agent installation API parameters.

#### Troubleshooting Questions

**Q: Why does enrolment fail with "dpkg was interrupted"?**  
A: Your container has broken packages. Download the script with `&force=true` to bypass them, or fix dpkg by hand:
```bash
pct enter 100
dpkg --configure -a
apt-get install -f
```

**Q: Why does the agent show "pending" status forever?**  
A: Agent likely can't reach PatchMon server. Check:
1. Container network connectivity: `pct exec 100 -- ping patchmon.example.com`
2. Agent service running: `pct exec 100 -- systemctl status patchmon-agent.service`
3. Agent logs: `pct exec 100 -- journalctl -u patchmon-agent.service`

**Q: Can I test enrolment without actually creating hosts?**  
A: Yes, use dry run mode: `DRY_RUN=true ./proxmox_auto_enroll.sh`

**Q: How do I get more verbose output?**  
A: Use debug mode: `DEBUG=true ./proxmox_auto_enroll.sh`

### Support and Resources

#### Documentation

- **PatchMon Documentation**: https://patchmon.net/docs
- **API Reference**: https://patchmon.net/docs/api-reference
- **Agent Documentation**: https://patchmon.net/docs/patchmon-operator-guide#managing-the-patchmon-agent

#### Community

- **Discord**: https://patchmon.net/discord
- **GitHub Issues**: https://github.com/PatchMon/PatchMon/issues
- **GitHub Discussions**: https://github.com/PatchMon/PatchMon/discussions

#### Professional Support

For enterprise support, training, or custom integrations:
- **Email**: support@patchmon.net
- **Website**: https://patchmon.net/support

---

**PatchMon Team**

---

## Chapter 5: Deploying the Windows Agent with Microsoft Intune {#deploying-the-windows-agent-with-microsoft-intune}

### Overview

This chapter deploys the PatchMon agent to Windows devices as an Intune **Win32 app**. A single package, built from three scripts and a settings file kept in the PatchMon repository, enrols every device with one auto-enrolment token, installs the agent and registers the `PatchMonAgent` service. You do not need to create hosts by hand or copy per-host install commands.

The scripts live in [`tools/intune/`](https://github.com/PatchMon/PatchMon/tree/main/tools/intune) on GitHub:

| File | Used as | What it does |
|------|---------|--------------|
| `install.ps1` | Win32 app install command | Enrols the device through the [Auto-Enrolment API](#auto-enrolment-api-docs), downloads the server's Windows installer with the new host's credentials, runs it and checks the service is running |
| `patchmon-settings.txt` | Settings for `install.ps1`, packed next to it | Holds your server's address and the enrolment token's key and secret |
| `detect.ps1` | Custom detection script | Reports the app as installed when the `PatchMonAgent` service is running |
| `uninstall.ps1` | Win32 app uninstall command | Downloads and runs the server's Windows removal script |

#### How it Works

1. Intune runs `install.ps1` as SYSTEM. Intune starts Win32 app commands in 32-bit PowerShell, so the script relaunches itself in 64-bit PowerShell first.
2. The script reads the device's `MachineGuid` and calls `POST /api/v1/auto-enrollment/enroll` with the computer name and that machine ID. PatchMon creates a pending host and returns its `api_id` and `api_key`.
3. The script fetches `GET /api/v1/hosts/install?os=windows` with those credentials into a new folder under `C:\Program Files` that only SYSTEM and Administrators can open, and runs the returned installer, the same one the **Add Host** wizard uses. That installer downloads the agent binary, writes `C:\ProgramData\PatchMon\config.yml` and `credentials.yml`, and creates the `PatchMonAgent` service.
4. The script exits `0` only when the service is running.

#### Retries

The script tells Intune how to treat a failure through its exit code:

| Exit code | Meaning | What Intune does |
|-----------|---------|------------------|
| `0` | The agent is installed and the service is running | Marks the app installed |
| `1618` | A failure that may clear by itself: a network error, the token's daily limit, a failed download, the installer failing (often Defender), the service not starting, or an unexpected error in the script | Retries up to three times, five minutes apart |
| `1` | PatchMon refused the enrolment (HTTP 400, 401, 403 or 409). Retrying will not help until someone fixes the cause | Marks the install failed and offers it again on its next re-evaluation, roughly every 24 hours |

`1618` is in Intune's default return code list as **Retry**, so you do not need to add it. After its retries run out, Intune treats the install as failed and tries again on the 24-hour cycle.

The script is safe to run again at any point:

- **The service is running:** the script exits `0` straight away. If the service exists but is stopped, the script tries to start it, and reinstalls if it will not start.
- **The agent already has credentials** (an earlier attempt got as far as writing `credentials.yml`): the script reuses them and does not enrol again. It uses files in `C:\ProgramData\PatchMon` only when SYSTEM or Administrators own the folder and the file, and no other account can change the file. Otherwise it installs as on a new device, and if PatchMon already has the host it reports `Host already enrolled`; the fix is in the troubleshooting table at the end of this chapter.
- **An earlier attempt enrolled but failed before writing credentials:** the script sends the host ID it saved in the registry, under `HKLM\SOFTWARE\PatchMon`. Because that host has never reported, PatchMon re-issues its credentials instead of creating a duplicate.

### Before You Start

**Intune**

- Devices are Microsoft Entra joined, hybrid joined or Entra registered, and enrolled in Intune. The Intune Management Extension installs itself when the first Win32 app is assigned.
- Devices run 64-bit Windows 10 or 11. 32-bit Windows is not supported by the agent.
- You have the [Microsoft Win32 Content Prep Tool](https://github.com/microsoft/Microsoft-Win32-Content-Prep-Tool) (`IntuneWinAppUtil.exe`).

**PatchMon**

- Devices can reach the PatchMon server over HTTPS.
- On a self-hosted install, **Settings → Server URL** is set to the address devices will use. The installer writes it into the agent's config.
- If PatchMon uses a certificate from a private CA, deploy that CA to devices first with an Intune **Trusted certificate** profile. The enrolment call checks the certificate even if **Ignore SSL self-signed** is turned on in PatchMon.

**Microsoft Defender**

The agent binary is not code-signed yet, and real-time protection can quarantine it or lock it while scanning, which fails the install. Before assigning the app, add a Defender exclusion for `C:\Program Files\PatchMon` through **Endpoint security → Antivirus** and assign it to the same devices.

### Step 1: Create an Auto-Enrolment Token

1. In PatchMon, go to **Settings → API integrations**, open the **Auto-Enrolment (Direct)** tab and select **New Token**.
2. Fill in:
   - **Token Name:** for example `Intune - Windows`.
   - **Max Hosts Per Day:** at least the number of devices you expect to enrol in a day. When the limit is reached, further devices retry and then wait for Intune's next cycle.
   - **Default Host Group (Optional):** a group such as `Windows - Intune`, so new hosts are easy to find.
   - **Allowed IP Addresses (Optional):** leave empty unless every device reaches PatchMon from known public IPs. Remote and home-working devices are refused otherwise.
   - **Expiration Date (Optional):** set the last day of the rollout. Until then, whoever has the key and secret can add hosts, up to the daily limit.
3. Copy the **Token Key** and **Token Secret**. The secret is shown only once.

### Step 2: Prepare the Scripts

1. Download `install.ps1`, `patchmon-settings.txt`, `detect.ps1` and `uninstall.ps1` from [`tools/intune/`](https://github.com/PatchMon/PatchMon/tree/main/tools/intune).
2. In `patchmon-settings.txt`, set the three values:

   ```
   Server = https://patchmon.example.com
   Key = patchmon_ae_xxxxxxxx
   Secret = xxxxxxxx
   ```

   Do not write them into `install.ps1` or the install command: PowerShell can log the text of both. Earlier versions of `install.ps1` held the values themselves. When you update such a package, create a new token for it and delete the old one, instead of moving the old values.

3. In `uninstall.ps1`, set `$Server` to the same URL.
4. Put `install.ps1`, `patchmon-settings.txt` and `uninstall.ps1` in an otherwise empty folder, for example `PatchMon-Intune\source` in your own user profile. Other users of that PC cannot open your profile by default; in a new folder directly under `C:\` they may be able to read the secret or change the scripts, which run as SYSTEM on every device. Keep `detect.ps1` and the prep tool out of it: everything in the folder is packed into the app.

### Step 3: Build the Package

From the folder that holds `IntuneWinAppUtil.exe`:

```powershell
.\IntuneWinAppUtil.exe -c "$env:USERPROFILE\PatchMon-Intune\source" -s install.ps1 -o "$env:USERPROFILE\PatchMon-Intune\output" -q
```

This writes `install.intunewin` to the output folder. After you have uploaded it, delete both folders, or at least the settings file and the package: both hold the secret.

### Step 4: Create the Win32 App

In the Intune admin center, go to **Apps → All Apps → Create**, choose **Windows app (Win32)** and upload `install.intunewin`. Use these settings:

| Page | Setting | Value |
|------|---------|-------|
| App information | Name / Publisher | `PatchMon Agent` / your organisation |
| Program | Installer type | Command line |
| Program | Install command | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File install.ps1` |
| Program | Uninstall command | `powershell.exe -NoProfile -ExecutionPolicy Bypass -File uninstall.ps1` |
| Program | Installation time required | 30 minutes |
| Program | Install behaviour | **System** |
| Program | Device restart behaviour | No specific action |
| Program | Return codes | Leave the defaults |
| Requirements | Operating system architecture | x64 and ARM64 |
| Detection rules | Rules format | Use a custom detection script |
| Detection rules | Script file | `detect.ps1` |
| Detection rules | Run script as 32-bit process on 64-bit clients | No |
| Detection rules | Enforce script signature check | No |
| Assignments | Required | A device group |

Both scripts switch to 64-bit PowerShell themselves, so the commands can use plain `powershell.exe`.

Detection checks that the service is **running**, not only that it exists. Two things follow from that:

- If someone stops the agent, Intune starts it again (or reinstalls it) at its next evaluation. Exclude a device from the assignment while you work on it.
- An **Uninstall** assignment skips devices whose agent service is stopped, because Intune sees the app as already gone. Remove the agent from those devices with the removal script described in the Operator Guide.

Assign the app to a small pilot group first, then widen it.

### Step 5: Check the Rollout

- **Intune:** the app's **Device install status** shows each device. Installs normally finish a few minutes after the device next checks in.
- **PatchMon:** new hosts appear under **Hosts**, named after the computer and placed in the token's default host group. They turn active when the installer's connectivity test reaches the server.
- **On a device:** `install.ps1` logs every run to `C:\Windows\Logs\PatchMon\PatchMonInstall.log`, which only SYSTEM and Administrators can open. If that folder already exists and any other account can open it, the script writes no log there. The agent's own log is `C:\ProgramData\PatchMon\patchmon-agent.log`.

To test the install script on one machine without Intune, copy the source folder, because a successful install deletes the settings file next to the script. Then run the copy as SYSTEM with [PsExec](https://learn.microsoft.com/en-us/sysinternals/downloads/psexec) from an elevated Command Prompt and check the exit code. Delete the copy afterwards: after a failed test it still holds the secret.

```
psexec -i -s powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%USERPROFILE%\PatchMon-Intune\test\install.ps1"
```

### Uninstalling

Assign the app to a group with the **Uninstall** intent. `uninstall.ps1` stops and removes the service and deletes the agent's program files, configuration, credentials and logs. It downloads the removal script from your PatchMon server, so the server must be reachable when it runs. If it has to leave something behind, such as a file another account can change, it ends with exit code `1` and Intune shows the uninstall as failed.

The host record stays in PatchMon. Delete it from the host's page once the device has gone. If the same device will get the agent again later, delete the host **before** reassigning the app: otherwise PatchMon recognises the machine and refuses to enrol it a second time.

### Troubleshooting

Every message below is in `PatchMonInstall.log` on the device. If there is no log, see the last rows of the table.

| Message | Cause | Fix |
|---------|-------|-----|
| `HTTP 429` with `Rate limit exceeded` | The token's **Max Hosts Per Day** was reached | Raise the limit. Devices retry on their own |
| `HTTP 401` with `Invalid or inactive token`, `Invalid token secret` or `Token expired` | Wrong key or secret in `patchmon-settings.txt`, or the token was revoked or has expired | Fix the values, rebuild the package and upload the new `.intunewin` to the same app |
| `patchmon-settings.txt must be there and set Server, Key and Secret` | The file was not packed next to `install.ps1`, or a value is missing | Add it, rebuild the package and upload the new `.intunewin` to the same app |
| `HTTP 403` with `IP address not authorized for this token` | The device's public IP is outside **Allowed IP Addresses** | Widen or clear the allow list |
| `HTTP 402` with `Licence host limit reached` | Your plan's host allowance is used up | Remove hosts you no longer need, or raise the allowance. Devices retry on their own |
| `HTTP 409` with `Host already enrolled` | PatchMon already has a host with this machine ID and computer name: the device was uninstalled and reassigned without deleting its host, or it had an earlier manual install | Delete that host in PatchMon. The device enrols on Intune's next cycle |
| `HTTP 409` with code `host_not_reenrollable` | The device enrolled with a previous token and never finished, then the token was replaced | Delete the pending host in PatchMon. The device enrols as a new host on Intune's next cycle |
| `HTTP 409` with code `host_reporting` | The saved host ID belongs to a host that has already reported, for example after its credentials were regenerated in PatchMon | Reinstall with the install command on the host's page, or delete the host in PatchMon |
| `HTTP 0`, or `Installer download failed` with a connection error | The device could not reach the server: DNS, firewall, proxy or an untrusted certificate | Check the device can open the `Server` address in a browser, and deploy your CA if it is private |
| `PatchMon installer exited with 1`, agent binary missing from `C:\Program Files\PatchMon` | Defender quarantined it | Add the exclusion described in [Before You Start](#before-you-start), then let Intune retry |
| `PatchMon installer exited with 1`, agent binary present | The installer stopped, or the `PatchMonAgent` service did not start within 30 seconds | Read the lines above the message in the log, fix the cause and let Intune retry |
| Intune shows the app installed but no host appears in PatchMon | A running agent from an earlier install points at another server, or uses credentials that were deleted in PatchMon | Check `patchmon_server` in `C:\ProgramData\PatchMon\config.yml`. Uninstall the old agent, then let Intune install again |
| No `PatchMonInstall.log`, but the agent is installed | `C:\Windows\Logs\PatchMon` already existed and an account other than SYSTEM or Administrators owns it or can open it, so the script writes no log there | Delete that folder. The next run creates it again |
| No `PatchMonInstall.log` and the scripts never run | A group policy enforces an `AllSigned` execution policy, which overrides the `Bypass` in the install command | Sign the scripts with a trusted certificate, or exclude these devices from that policy |

### Security Notes

- The token secret is inside the package, in `patchmon-settings.txt`. Anyone who can download the app from Intune can read it. On a device, `install.ps1` first limits the file to SYSTEM and Administrators and deletes it after a successful install, but someone who is signed in may still be able to read it while Intune unpacks and installs the app. The token's limits are the protection: use a dedicated token for Intune, set an **Expiration Date**, keep **Max Hosts Per Day** close to your real rollout pace, and revoke or replace the token when the rollout ends. Revoking it does not affect hosts that are already enrolled.
- A leaked token lets someone add hosts to PatchMon, which can use up your host allowance and block new enrolments. With a pending host's ID and its machine's `MachineGuid` as well, it can re-issue that host's credentials. It gives no access to hosts that are already reporting, or to their credentials.
- Both scripts keep what they download in a folder named `PatchMon-setup-<id>` under `C:\Program Files`, which only SYSTEM and Administrators can open, and delete it when they finish. If you packaged these scripts from an earlier release, download them again and rebuild the package.
- The installer locks `C:\ProgramData\PatchMon` to SYSTEM and Administrators before it writes `credentials.yml`.

---

## Chapter 6: Auto-Enrolment API Documentation {#auto-enrolment-api-docs}

### Overview

PatchMon's auto-enrolment API enables automated device onboarding using tools like Ansible, Terraform, or custom scripts. It covers token management, host enrolment, and agent installation endpoints.

### Table of Contents

- [API Architecture](#api-architecture)
- [Authentication](#enrolment-api-authentication)
- [Admin Endpoints](#admin-endpoints)
- [Enrolment Endpoints](#enrolment-endpoints)
- [Host Management Endpoints](#host-management-endpoints)
- [Ansible Integration Examples](#ansible-integration-examples)
- [Error Handling](#error-handling)
- [Rate Limiting](#enrolment-api-rate-limiting)
- [Security Considerations](#security-considerations)

### API Architecture

#### Base URL Structure

```
https://your-patchmon-server.com/api/v1/
```

The API version is `v1` and is fixed in the server.

#### Endpoint Categories

| Category | Path Prefix | Authentication | Purpose |
|----------|-------------|----------------|---------|
| **Admin** | `/auto-enrollment/tokens/*` | JWT (Bearer token) | Token management (CRUD) |
| **Enrolment** | `/auto-enrollment/*` | Token key + secret (headers) | Host enrolment & script download |
| **Host** | `/hosts/*` | API ID + key (headers) | Agent installation & data reporting |

#### Two-Tier Security Model

**Tier 1: Auto-Enrolment Token**
- **Purpose**: Create new host entries via enrolment
- **Scope**: Limited to enrolment operations only
- **Authentication**: `X-Auto-Enrollment-Key` + `X-Auto-Enrollment-Secret` headers
- **Rate Limited**: Yes (configurable hosts per day per token)
- **Storage**: Secret is hashed (bcrypt) in the database

**Tier 2: Host API Credentials**
- **Purpose**: Agent communication (data reporting, updates, commands)
- **Scope**: Per-host unique credentials
- **Authentication**: `X-API-ID` + `X-API-KEY` headers
- **Rate Limited**: the reporting endpoints share the agent limit, per IP address (`AGENT_RATE_LIMIT_MAX`, 1000 a minute by default)
- **Storage**: API key is hashed (bcrypt) in the database

**Why two tiers?**
- Compromised enrolment token does not compromise existing hosts
- Compromised host credential does not compromise enrolment
- Revoking an enrolment token stops new enrolments without affecting existing hosts

### Authentication {#enrolment-api-authentication}

#### Admin Endpoints (JWT)

All admin endpoints require a valid JWT Bearer token from an authenticated user with "Manage Settings" permission:

```bash
curl -H "Authorization: Bearer <jwt_token>" \
     -H "Content-Type: application/json" \
     https://your-patchmon-server.com/api/v1/auto-enrollment/tokens
```

#### Enrolment Endpoints (Token Key + Secret)

Enrolment endpoints authenticate via custom headers:

```bash
curl -H "X-Auto-Enrollment-Key: patchmon_ae_abc123..." \
     -H "X-Auto-Enrollment-Secret: def456ghi789..." \
     -H "Content-Type: application/json" \
     https://your-patchmon-server.com/api/v1/auto-enrollment/enroll
```

#### Host Endpoints (API ID + Key)

Host endpoints authenticate via API credential headers:

```bash
curl -H "X-API-ID: patchmon_abc123" \
     -H "X-API-KEY: def456ghi789" \
     https://your-patchmon-server.com/api/v1/hosts/install
```

### Admin Endpoints

All admin endpoints require JWT authentication and "Manage Settings" permission.

#### Create Auto-Enrolment Token

**Endpoint:** `POST /api/v1/auto-enrollment/tokens`

**Request Body:**

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `token_name` | string | Yes | (required) | Descriptive name (max 255 chars) |
| `max_hosts_per_day` | integer | No | `100` | Rate limit (1–1000) |
| `default_host_group_id` | string | No | `null` | UUID of host group to auto-assign |
| `allowed_ip_ranges` | string[] | No | `[]` | list of allowed addresses (exact IPs or CIDR notation) |
| `expires_at` | string | No | `null` | When the token expires, in RFC 3339, for example `2027-12-31T23:59:59Z`. `2027-12-31T23:59`, without a time zone, is read as UTC. Any other format is refused with `400` |
| `metadata` | object | No | `{}` | Custom metadata (e.g. `integration_type`, `environment`). `integration_type` defaults to `proxmox-lxc`. Tokens of type `api` and `gethomepage` authenticate those integrations only and cannot enrol hosts |
| `scopes` | object | No | `null` | Permission scopes (only for API integration type tokens) |
| `allowed_host_group_ids` | string[] | For type `api`, unless `all_hosts` is `true` | None | The IDs of the host groups that an API credential reaches, 1 to 500. An empty list without `all_hosts: true` is refused with `400` |
| `all_hosts` | boolean | For type `api`, unless `allowed_host_group_ids` is sent | `false` | `true` lets an API credential reach every host, also hosts you add later. Send one of the two fields, not both. An empty list next to it is fine, so you can send back what you read. The answer and the token list show both fields. Tokens of other types ignore it |

**Example Request:**
```json
{
  "token_name": "Proxmox Production",
  "max_hosts_per_day": 100,
  "default_host_group_id": "uuid-of-host-group",
  "allowed_ip_ranges": ["192.168.1.10", "10.0.0.0/24"],
  "expires_at": "2027-12-31T23:59:59Z",
  "metadata": {
    "integration_type": "proxmox-lxc",
    "environment": "production"
  }
}
```

**Response:** `201 Created`
```json
{
  "message": "Auto-enrollment token created successfully",
  "token": {
    "id": "uuid",
    "token_name": "Proxmox Production",
    "token_key": "patchmon_ae_abc123...",
    "token_secret": "def456ghi789...",
    "max_hosts_per_day": 100,
    "default_host_group": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "created_by": {
      "id": "uuid",
      "username": "admin",
      "first_name": "John",
      "last_name": "Doe"
    },
    "expires_at": "2027-12-31T23:59:59Z",
    "scopes": null
  },
  "warning": "Save the token_secret now - it cannot be retrieved later!"
}
```

> **Important:** The `token_secret` is only returned in this response. It is hashed before storage and cannot be retrieved again.

Creating a token raises the **API credential created** alert. See [Alerts Overview](https://patchmon.net/docs/patchmon-admin-guide#alerts-overview) in the Admin Guide.

**Errors:**
- `400 Bad Request`: Missing token name, host group not found, a wrong `expires_at`, an unknown scope or action, or an API credential without a choice of hosts
- `403 Forbidden`: Your role does not cover a requested scope, or the policy of the default host group
- `429 Too Many Requests`: Too many credentials are being created at once. Nothing was created. Wait for the seconds in `Retry-After` and send the request again

#### List Auto-Enrolment Tokens

**Endpoint:** `GET /api/v1/auto-enrollment/tokens`

**Response:** `200 OK`
```json
[
  {
    "id": "uuid",
    "token_name": "Proxmox Production",
    "token_key": "patchmon_ae_abc123...",
    "is_active": true,
    "allowed_ip_ranges": ["192.168.1.10"],
    "max_hosts_per_day": 100,
    "hosts_created_today": 15,
    "last_used_at": "2025-10-11T14:30:00Z",
    "expires_at": "2027-12-31T23:59:59Z",
    "created_at": "2025-10-01T10:00:00Z",
    "default_host_group_id": "uuid",
    "metadata": { "integration_type": "proxmox-lxc" },
    "scopes": null,
    "host_groups": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "users": {
      "id": "uuid",
      "username": "admin",
      "first_name": "John",
      "last_name": "Doe"
    }
  }
]
```

Tokens are returned in descending order by creation date. The `token_secret` is never included in list responses.

#### Get Token Details

**Endpoint:** `GET /api/v1/auto-enrollment/tokens/{tokenId}`

**Response:** `200 OK`. Same structure as a single token in the list response (without `token_secret`).

**Error:** `404 Not Found` if `tokenId` does not exist.

#### Update Token

**Endpoint:** `PATCH /api/v1/auto-enrollment/tokens/{tokenId}`

All fields are optional. Only include fields you want to change.

**Request Body:**

| Field | Type | Description |
|-------|------|-------------|
| `token_name` | string | Updated name (1–255 chars) |
| `is_active` | boolean | Enable or disable the token |
| `max_hosts_per_day` | integer | Updated rate limit (1–1000) |
| `allowed_ip_ranges` | string[] | Updated list of allowed addresses |
| `default_host_group_id` | string | Updated host group (set to empty string to clear) |
| `expires_at` | string | Updated expiry, in the same formats as when you create a token (set to empty string for no expiry) |
| `scopes` | object | Updated scopes (API integration type tokens only) |
| `allowed_host_group_ids` | string[] | The new host groups of an API credential, at least one. Left out or `null`, the hosts it reaches stay as they are. An empty list without `all_hosts: true` is refused with `400` |
| `all_hosts` | boolean | `true` takes the host group limit off an API credential. Not together with host groups in `allowed_host_group_ids`. `false` or left out changes nothing |

**Example Request:**
```json
{
  "is_active": false,
  "max_hosts_per_day": 200,
  "allowed_ip_ranges": ["192.168.1.0/24"]
}
```

**Response:** `200 OK`
```json
{
  "message": "Token updated successfully",
  "token": {
    "id": "uuid",
    "token_name": "Proxmox Production",
    "token_key": "patchmon_ae_abc123...",
    "is_active": false,
    "max_hosts_per_day": 200,
    "allowed_ip_ranges": ["192.168.1.0/24"],
    "host_groups": { "id": "uuid", "name": "Proxmox LXC", "color": "#3B82F6" },
    "users": { "id": "uuid", "username": "admin", "first_name": "John", "last_name": "Doe" }
  }
}
```

**Errors:**
- `404 Not Found`: Token does not exist
- `400 Bad Request`: Host group not found, an empty `allowed_host_group_ids`, a wrong `expires_at`, an unknown scope or action, or scopes update attempted on a non-API token
- `403 Forbidden`: Your role does not cover an added scope, or the policy of the default host group

#### Delete Token

**Endpoint:** `DELETE /api/v1/auto-enrollment/tokens/{tokenId}`

**Response:** `200 OK`
```json
{
  "message": "Auto-enrollment token deleted successfully",
  "deleted_token": {
    "id": "uuid",
    "token_name": "Proxmox Production"
  }
}
```

**Error:** `404 Not Found` if `tokenId` does not exist.

#### Download macOS Configuration Profile

**Endpoint:** `POST /api/v1/auto-enrollment/tokens/{tokenId}/macos-profile`

**Permission:** `can_manage_settings`

Builds a macOS configuration profile (`.mobileconfig`) that enrols Macs with this token. Only direct host tokens (`metadata.integration_type` `direct-host`) are accepted. The server stores only a hash of the token secret, so the caller sends the secret; it is checked against the token and never stored.

**Request Body:**
```json
{
  "secret": "the token_secret shown when the token was created",
  "lock_enrolment": true
}
```

| Field | Type | Required | Description |
|---|---|---|---|
| `secret` | string | Yes | The token secret. Checked against the stored hash, never stored |
| `lock_enrolment` | boolean | No, default `false` | Adds `EnrolmentLocked` = `true` to the managed preferences, which locks the Mac's enrolment while the profile is installed: no enrolment or re-enrolment with a server other than `ServerURL`, and no uninstall through PatchMon's tools. The web UI's **Lock enrolment** checkbox sends `true` by default |

**Response:** `200 OK`, `Content-Type: application/x-apple-aspen-config`, `Content-Disposition: attachment; filename="PatchMonAgent.mobileconfig"`, `Cache-Control: no-store`. The profile has two payloads:

| Payload type | Content |
|---|---|
| `com.apple.ManagedClient.preferences` | Forced preferences for the domain `net.patchmon.agent`: `ServerURL` (from the server URL setting), `AutoEnrollKey`, `AutoEnrollSecret`, `SkipSSLVerify` (from the Ignore SSL self-signed setting), and `EnrolmentLocked` (`true`) only when `lock_enrolment` was `true` |
| `com.apple.servicemanagement` | A managed login items rule (`RuleType` `Label`, `RuleValue` `net.patchmon.agent`) that pre-approves the agent's LaunchDaemon |

Payload UUIDs are derived from the token ID, so downloading the profile again for the same token produces the same identifiers.

The profile contains the token secret, which any local user on a Mac with the profile installed can read. Use a dedicated token with `max_hosts_per_day`, `expires_at` and `allowed_ip_ranges` set.

**Errors:**
- `400 Bad Request`: `secret is required`, `Secret does not match this token`, `Token is inactive or expired`, or `macOS profiles can only be generated for direct-host auto-enrolment tokens`
- `402 Payment Required`: the licence does not include the macOS module
- `404 Not Found`: token does not exist

### Enrolment Endpoints

#### Download Enrolment Script

**Endpoint:** `GET /api/v1/auto-enrollment/script`

This endpoint validates the token credentials, then serves a bash script with the PatchMon server URL, token credentials, and configuration injected automatically.

**Query Parameters:**

| Parameter | Required | Description |
|-----------|----------|-------------|
| `type` | Yes | Script type: `proxmox-lxc` or `direct-host` |
| `token_key` | Yes | Auto-enrolment token key |
| `token_secret` | Yes | Auto-enrolment token secret |
| `force` | No | Set to `true` to enable force install mode (for broken packages) |

**Example:**
```bash
curl "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=KEY&token_secret=SECRET"
```

**Response:** `200 OK`. Plain text bash script with credentials injected.

Both scripts can be run again on a host that is already enrolled. They skip a host whose agent works. They also skip one whose agent service is disabled, as long as `patchmon-agent ping` works; if the ping fails, for example because the host was deleted in PatchMon, they enrol the host again and switch the agent on. In all other cases they reuse the host's credentials if PatchMon still accepts them, and otherwise enrol with the host's `host_id` so that a host which never reported gets new credentials rather than a duplicate record. See [Running the Script Again](#running-the-script-again) in the Proxmox chapter; the `direct-host` script behaves the same way for the machine it runs on. On a machine with no usable `/etc/machine-id` or `/var/lib/dbus/machine-id` (most containers), the `direct-host` and install scripts generate a machine ID once and keep it in `/var/lib/patchmon/machine-id`, so every later run sends the same one; the removal script leaves that file in place, as it does `/etc/machine-id`. Existing credentials and `host_id` are only used when the agent's `config.yml` points at the same PatchMon URL the script was downloaded from, so after a change of server URL repair the host with the install command from its host page. To create a new host for this machine even when its agent works (for example on a cloned machine), set `FORCE_NEW_HOST=true`. The script moves `/etc/patchmon/config.yml`, `credentials.yml` and their backups into `/etc/patchmon/pre-force-new-<timestamp>/` first, so they are never reused, and puts them back if no new host is created. If PatchMon answers that a host with this machine ID and name already exists, that host is the original (or one an earlier `FORCE_NEW_HOST` run created for this machine). Do not remove it; rerun with a different `FRIENDLY_NAME`, or give the clone its own `/etc/machine-id` (or, if it has none, delete its copied `/var/lib/patchmon/machine-id`):

```bash
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=direct-host&token_key=KEY&token_secret=SECRET" | FORCE_NEW_HOST=true sh
```

**Errors:**
- `400 Bad Request`: Missing or invalid `type` parameter
- `401 Unauthorized`: Missing credentials, invalid/inactive token, a token of type `api` or `gethomepage`, invalid secret, or expired token
- `404 Not Found`: Script file not found on server

#### Enrol Single Host

**Endpoint:** `POST /api/v1/auto-enrollment/enroll`

**Headers:**
```
X-Auto-Enrollment-Key: patchmon_ae_abc123...
X-Auto-Enrollment-Secret: def456ghi789...
Content-Type: application/json
```

**Request Body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `friendly_name` | string | Yes | Display name for the host (max 255 chars) |
| `machine_id` | string | No | Unique machine identifier (max 255 chars) |
| `host_id` | string | No | The `host_id` from the machine's existing `config.yml`, if it has one (1 to 64 letters, digits or hyphens). Lets PatchMon recognise a machine it has already enrolled. Never used as the ID of a new host. Added in 2.1.4 |
| `metadata` | object | No | Additional metadata (vmid, proxmox_node, ip_address, os_info, etc.) |

**Example Request:**
```json
{
  "friendly_name": "webserver",
  "machine_id": "proxmox-lxc-100-abc123",
  "metadata": {
    "vmid": "100",
    "proxmox_node": "proxmox01",
    "ip_address": "10.0.0.10",
    "os_info": "Ubuntu 22.04 LTS"
  }
}
```

**Response:** `201 Created`
```json
{
  "message": "Host enrolled successfully",
  "host": {
    "id": "uuid",
    "friendly_name": "webserver",
    "api_id": "patchmon_abc123def456",
    "api_key": "raw-api-key-value",
    "host_group": {
      "id": "uuid",
      "name": "Proxmox LXC",
      "color": "#3B82F6"
    },
    "status": "pending"
  }
}
```

> **Note:** The `api_key` is only returned in this response (plain text). It is hashed before storage. The `host_group` is `null` if no default host group is configured on the token.

**Response:** `200 OK` (credentials re-issued)

Returned when `host_id` names a host that exists, has never reported or connected, was created by this same token, and was enrolled with the same `machine_id` as this request. PatchMon issues a new API key for that host and returns the same body as `201`, with `"message": "Host credentials re-issued"` and `"reenrolled": true`. The host keeps its ID and its API ID; the old key stops working. Nothing new is created, so the token's daily host limit is neither checked nor consumed.

```json
{
  "message": "Host credentials re-issued",
  "host": {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "friendly_name": "webserver",
    "api_id": "patchmon_abc123def456",
    "api_key": "new-raw-api-key-value",
    "host_group": null,
    "status": "pending"
  },
  "reenrolled": true
}
```

**How `host_id` is resolved:**

| Host named by `host_id` | Result |
|-------------------------|--------|
| Not found | Enrolled as a new host (`201`), exactly as if `host_id` were not sent |
| Has reported, or its agent has connected to PatchMon | `409`, code `host_reporting`. Such a host is never re-keyed by enrolment |
| Never reported, created by a different token, in the UI, or before 2.1.4 | `409`, code `host_not_reenrollable` |
| Never reported, created by this token, but enrolled with a different `machine_id` | `409`, code `host_not_reenrollable` |
| Never reported, created by this token, credentials re-issued less than 60 seconds ago | `429`, code `reenrol_cooldown` |
| Never reported, created by this token | `200`, credentials re-issued |

Responses from this path carry `code` and `host_id` alongside `error`, plus `friendly_name` when the host was created by this token:

```json
{
  "error": "This host is already reporting to PatchMon. If its agent is broken, reinstall it with the install command on the host's page, or regenerate its credentials.",
  "code": "host_reporting",
  "friendly_name": "webserver",
  "host_id": "550e8400-e29b-41d4-a716-446655440000"
}
```

**Error Responses:**

| Status | Error | Cause |
|--------|-------|-------|
| `400` | Validation errors | Missing or invalid `friendly_name` |
| `400` | `Invalid host_id` | `host_id` is not 1 to 64 letters, digits or hyphens |
| `401` | `Auto-enrollment credentials required` | Missing `X-Auto-Enrollment-Key` or `X-Auto-Enrollment-Secret` headers |
| `401` | `Invalid or inactive token` | Token key not found, token is disabled, or the token belongs to an integration (`metadata.integration_type` `api` or `gethomepage`). For the last case the server log says `auto-enrollment refused: the token belongs to an integration` |
| `401` | `Invalid token secret` | Secret does not match |
| `401` | `Token expired` | Token has passed its expiration date |
| `403` | `IP address not authorized for this token` | Client IP not in `allowed_ip_ranges` |
| `409` | `Host already enrolled` | Code `machine_id_match`. No `host_id` was sent and a host with the same `machine_id` and name already exists; the body also carries that host's `friendly_name` |
| `409` | (message) | Code `host_reporting` or `host_not_reenrollable`; see the table above |
| `429` | `Rate limit exceeded` | Token's `max_hosts_per_day` limit reached on a request that would create a host |
| `429` | (message) | Code `reenrol_cooldown`. Credentials for the host named by `host_id` were re-issued less than 60 seconds ago |
| `429` | `Too many requests. Try again later.` | Per-IP agent rate limit hit (`AGENT_RATE_LIMIT_MAX` per `AGENT_RATE_LIMIT_WINDOW_MS`, 1000 per minute by default); the body uses a `message` key and a `Retry-After` header is set |

> **Duplicate handling:** When `machine_id` is supplied, the server looks for an existing host with the same machine ID and the same name (compared case-insensitively) and returns `409 Conflict` instead of creating a second record. Matching on both means cloned containers that share one `/etc/machine-id` but carry different names still enrol as separate hosts. No credentials are generated for a rejected request. Requests without a `machine_id` are never deduplicated. The enrolment scripts treat a `409` as an already enrolled host and move on. This check applies only when no `host_id` is sent, or when the `host_id` is not found.

### Host Management Endpoints

These endpoints are used by the PatchMon agent (not the enrolment script). They authenticate using the per-host `X-API-ID` and `X-API-KEY` credentials returned during enrolment.

#### Download Agent Installation Script

**Endpoint:** `GET /api/v1/hosts/install`

Serves a shell script that bootstraps the PatchMon agent on a host. The script uses a secure bootstrap token mechanism; actual API credentials are not embedded directly in the script.

**Headers:**
```
X-API-ID: patchmon_abc123
X-API-KEY: def456ghi789
```

**Query Parameters:**

| Parameter | Required | Description |
|-----------|----------|-------------|
| `force` | No | Set to `true` to enable force install mode |
| `arch` | No | Architecture override (e.g. `amd64`, `arm64`); auto-detected if omitted |
| `os` | No | `linux`, `freebsd`, `windows` or `darwin` (macOS). Any other value, or none, is inferred from the host's expected platform or reported OS |

**Response:** `200 OK`. Plain text shell script with bootstrap token injected.

For `os=darwin` the script carries its own single-use bootstrap token (`ENROLL_TOKEN`, valid for 5 minutes), which it passes to `patchmon-agent enroll` on standard input. Without a licence for the macOS module, the response is `402 Payment Required` with `"code": "module_not_available"`.

#### Download Agent Binary/Script

**Endpoint:** `GET /api/v1/hosts/agent/download`

Downloads the PatchMon agent binary. `arch` defaults to `amd64`.

**Headers:**
```
X-API-ID: patchmon_abc123
X-API-KEY: def456ghi789
```

**Query Parameters:**

| Parameter | Required | Description |
|-----------|----------|-------------|
| `arch` | No | Architecture (e.g. `amd64`, `arm64`) |
| `os` | No | `linux`, `freebsd`, `windows` or `darwin` (macOS). Inferred from the host if omitted |
| `format` | No | `pkg` returns the macOS installer package instead of a binary. Only valid with `os=darwin` |

**Response:** `200 OK`. Binary file. With `os=darwin&format=pkg`, the response is `PatchMonAgent.pkg` (`application/octet-stream`, `Content-Disposition: attachment; filename="PatchMonAgent.pkg"`), and `arch` is ignored because the package is universal.

**Errors:**
- `400 Bad Request`: invalid `os` or `arch`, or `format` other than `pkg`, or `format=pkg` without `os=darwin`
- `402 Payment Required`: `os=darwin` when the licence does not include the macOS module
- `404 Not Found`: `format=pkg` when the server has no `PatchMonAgent.pkg` in its agent binaries directory

#### Host Data Update

**Endpoint:** `POST /api/v1/hosts/update`

Used by the agent to report package data, system information, and hardware details.

**Headers:**
```
X-API-ID: patchmon_abc123
X-API-KEY: def456ghi789
Content-Type: application/json
```

**Request Body Fields:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `packages` | array | Yes | Array of package objects (max 10,000) |
| `packages[].name` | string | Yes | Package name |
| `packages[].currentVersion` | string | Yes | Currently installed version |
| `packages[].availableVersion` | string | No | Available update version |
| `packages[].needsUpdate` | boolean | Yes | Whether an update is available |
| `packages[].isSecurityUpdate` | boolean | No | Whether the update is security-related |
| `agentVersion` | string | No | Reporting agent version |
| `osType` | string | No | Operating system type |
| `osVersion` | string | No | Operating system version |
| `hostname` | string | No | System hostname |
| `ip` | string | No | System IP address |
| `architecture` | string | No | CPU architecture |
| `cpuModel` | string | No | CPU model name |
| `cpuCores` | integer | No | Number of CPU cores |
| `ramInstalled` | float | No | Installed RAM in GB |
| `swapSize` | float | No | Swap size in GB |
| `diskDetails` | array | No | Array of disk objects |
| `gatewayIp` | string | No | Default gateway IP |
| `dnsServers` | array | No | Array of DNS server IPs |
| `networkInterfaces` | array | No | Array of network interface objects |
| `kernelVersion` | string | No | Running kernel version |
| `installedKernelVersion` | string | No | Installed (on-disk) kernel version |
| `selinuxStatus` | string | No | SELinux status (`enabled`, `disabled`, or `permissive`) |
| `systemUptime` | string | No | System uptime. Inside a container (Proxmox LXC, Docker) this is the container's own uptime, not the host's |
| `bootTime` | string | No | Boot instant as a UTC ISO 8601 timestamp. Lets the UI tick uptime live between reports |
| `loadAverage` | array | No | Load average values |
| `machineId` | string | No | Machine ID |
| `hostId` | string | No | `host_id` from the agent's `config.yml` (agent 2.1.4+). A value that differs from the authenticated host's ID does not reject the report; the host is flagged with a host ID mismatch |
| `configVersion` | string | No | `config_version` from the agent's `config.yml` (agent 2.1.4+). Recorded only when it starts with `N.N.N` (optionally followed by a pre-release or build suffix) and is at most 64 bytes |
| `needsReboot` | boolean | No | Whether a reboot is required |
| `rebootReason` | string | No | Reason a reboot is required |
| `host_permissions` | object | No | What the host's `policy.yaml` allows (agent 2.2.0+): `mode`, `privsep`, `allow_reboot`, `allow_package_cleanup`, `allow_hooks`, `hooks_remote_managed`, `forced`, `allow_compliance`, `allow_docker_socket`, `allow_vuln_inventory`, and on Proxmox VE nodes `allow_guest_inventory`, `allow_guest_snapshots` and `guest_snapshot_max_used_percent`, which are ignored from any other host. The agent enforces the policy. The server shows it on the host page, and when `allow_compliance`, `allow_docker_socket` or `allow_vuln_inventory` is `false` it treats the matching integration as off for that host (CVE scanning included), whatever a policy in PatchMon says. A key that changes from `true` to `false` is written to the audit log (`host_permission_withdrawn`). Also accepted on `POST /api/v1/hosts/ping` |
| `repositories` | array | No | Configured package repositories |
| `executionTime` | float | No | Time taken to gather data, in seconds |

**Example Request:**
```json
{
  "packages": [
    {
      "name": "nginx",
      "currentVersion": "1.18.0",
      "availableVersion": "1.20.0",
      "needsUpdate": true,
      "isSecurityUpdate": false
    }
  ],
  "agentVersion": "1.5.0",
  "cpuModel": "Intel Xeon E5-2680 v4",
  "cpuCores": 8,
  "ramInstalled": 16.0,
  "swapSize": 2.0,
  "diskDetails": [
    {
      "name": "/dev/sda1",
      "size": "50G",
      "mountpoint": "/"
    }
  ],
  "gatewayIp": "192.168.1.1",
  "dnsServers": ["8.8.8.8", "8.8.4.4"],
  "networkInterfaces": [
    {
      "name": "eth0",
      "type": "ethernet",
      "macAddress": "00:11:22:33:44:55",
      "addresses": [
        { "address": "192.168.1.10", "family": "inet", "netmask": "/24" }
      ]
    }
  ],
  "kernelVersion": "5.4.0-74-generic",
  "selinuxStatus": "disabled"
}
```

**Response:** `200 OK`
```json
{
  "message": "Host updated successfully",
  "packagesProcessed": 1,
  "updatesAvailable": 1,
  "securityUpdates": 0,
  "hostId": "550e8400-e29b-41d4-a716-446655440000"
}
```

`hostId` (2.1.4+) is the ID of the host the credentials belong to. Agents record it in `config.yml` as `host_id` when they have none.

**Errors:**
- `400 Bad Request`: the body is not valid JSON, or its sections and contents do not match
- `413 Request Entity Too Large`: the report is refused and the host is marked. `code` is `report_body_too_large` (over `AGENT_UPDATE_BODY_LIMIT`), `report_too_many_packages` (more than 10,000 packages), `report_too_many_entries` (another list is too long; `list` and `max_entries` say which) or `report_text_too_long` (a text has more than 1 MB; `text` names the field)
- `503 Service Unavailable`: the server is busy with other large requests, or the licence check failed. Send the report again after the number of seconds in `Retry-After`, if there is one

### Ansible Integration Examples

#### Basic Playbook for Proxmox Enrolment

```yaml
---
- name: Enroll Proxmox LXC containers in PatchMon
  hosts: proxmox_hosts
  become: yes
  vars:
    patchmon_url: "https://patchmon.example.com"
    token_key: "{{ vault_patchmon_token_key }}"
    token_secret: "{{ vault_patchmon_token_secret }}"
    host_prefix: "prod-"

  tasks:
    - name: Install dependencies
      apt:
        name:
          - curl
          - jq
        state: present

    - name: Download enrollment script
      get_url:
        url: "{{ patchmon_url }}/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key={{ token_key }}&token_secret={{ token_secret }}"
        dest: /root/proxmox_auto_enroll.sh
        mode: '0700'

    - name: Run enrollment
      command: /root/proxmox_auto_enroll.sh
      environment:
        HOST_PREFIX: "{{ host_prefix }}"
        DEBUG: "true"
      register: enrollment_output

    - name: Show enrollment results
      debug:
        var: enrollment_output.stdout_lines
```

#### Advanced Playbook with Token Management

```yaml
---
- name: Manage PatchMon Proxmox Integration
  hosts: localhost
  vars:
    patchmon_url: "https://patchmon.example.com"
    admin_token: "{{ vault_patchmon_admin_token }}"

  tasks:
    - name: Create Proxmox enrollment token
      uri:
        url: "{{ patchmon_url }}/api/v1/auto-enrollment/tokens"
        method: POST
        headers:
          Authorization: "Bearer {{ admin_token }}"
          Content-Type: "application/json"
        body_format: json
        body:
          token_name: "{{ inventory_hostname }}-proxmox"
          max_hosts_per_day: 200
          default_host_group_id: "{{ proxmox_host_group_id }}"
          allowed_ip_ranges: ["{{ proxmox_host_ip }}"]
          expires_at: "2027-12-31T23:59:59Z"
          metadata:
            integration_type: "proxmox-lxc"
            environment: "{{ environment }}"
        status_code: 201
      register: token_response

    - name: Store token credentials
      set_fact:
        enrollment_token_key: "{{ token_response.json.token.token_key }}"
        enrollment_token_secret: "{{ token_response.json.token.token_secret }}"

```

#### Ansible Role

```yaml
# roles/patchmon_proxmox/tasks/main.yml
---
- name: Install PatchMon dependencies
  package:
    name:
      - curl
      - jq
    state: present

- name: Create PatchMon directory
  file:
    path: /opt/patchmon
    state: directory
    mode: '0755'

- name: Download enrollment script
  get_url:
    url: "{{ patchmon_url }}/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key={{ token_key }}&token_secret={{ token_secret }}&force={{ force_install | default('false') }}"
    dest: /opt/patchmon/proxmox_auto_enroll.sh
    mode: '0700'

- name: Run enrollment script
  command: /opt/patchmon/proxmox_auto_enroll.sh
  environment:
    PATCHMON_URL: "{{ patchmon_url }}"
    AUTO_ENROLLMENT_KEY: "{{ token_key }}"
    AUTO_ENROLLMENT_SECRET: "{{ token_secret }}"
    HOST_PREFIX: "{{ host_prefix | default('') }}"
    DRY_RUN: "{{ dry_run | default('false') }}"
    DEBUG: "{{ debug | default('false') }}"
    FORCE_INSTALL: "{{ force_install | default('false') }}"
  register: enrollment_output

- name: Display enrollment results
  debug:
    var: enrollment_output.stdout_lines
  when: enrollment_output.stdout_lines is defined

- name: Fail if enrollment had errors
  fail:
    msg: "Enrollment failed with errors"
  when: enrollment_output.rc != 0
```

#### Ansible Vault for Credentials

```yaml
# group_vars/all/vault.yml (encrypted with ansible-vault)
---
vault_patchmon_admin_token: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."
vault_patchmon_token_key: "patchmon_ae_abc123..."
vault_patchmon_token_secret: "def456ghi789..."
```

#### Playbook with Error Handling and Retries

```yaml
---
- name: Robust Proxmox enrollment with error handling
  hosts: proxmox_hosts
  become: yes
  vars:
    patchmon_url: "https://patchmon.example.com"
    token_key: "{{ vault_patchmon_token_key }}"
    token_secret: "{{ vault_patchmon_token_secret }}"
    max_retries: 3
    retry_delay: 30

  tasks:
    - name: Test PatchMon connectivity
      uri:
        url: "{{ patchmon_url }}/api/v1/auto-enrollment/tokens"
        method: GET
        headers:
          Authorization: "Bearer {{ vault_patchmon_admin_token }}"
        status_code: 200
      retries: "{{ max_retries }}"
      delay: "{{ retry_delay }}"

    - name: Download enrollment script
      get_url:
        url: "{{ patchmon_url }}/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key={{ token_key }}&token_secret={{ token_secret }}"
        dest: /root/proxmox_auto_enroll.sh
        mode: '0700'
      retries: "{{ max_retries }}"
      delay: "{{ retry_delay }}"

    - name: Run enrollment with retry logic
      shell: |
        for i in $(seq 1 {{ max_retries }}); do
          echo "Attempt $i of {{ max_retries }}"
          if /root/proxmox_auto_enroll.sh; then
            echo "Enrollment successful"
            exit 0
          else
            echo "Enrollment failed, retrying in {{ retry_delay }} seconds..."
            sleep {{ retry_delay }}
          fi
        done
        echo "All enrollment attempts failed"
        exit 1
      register: enrollment_result
      failed_when: false

    - name: Handle enrollment failure
      fail:
        msg: "Proxmox enrollment failed after {{ max_retries }} attempts"
      when: enrollment_result.rc != 0

    - name: Parse enrollment results
      set_fact:
        enrolled_count: "{{ enrollment_result.stdout | regex_findall('Successfully Enrolled:\\s+(\\d+)') | last | default('0') }}"
        failed_count: "{{ enrollment_result.stdout | regex_findall('Failed:\\s+(\\d+)') | last | default('0') }}"

    - name: Report enrollment statistics
      debug:
        msg: |
          Enrollment completed:
          - Successfully enrolled: {{ enrolled_count }} containers
          - Failed: {{ failed_count }} containers
```

### Error Handling

#### HTTP Status Codes

| Code | Meaning | When It Occurs |
|------|---------|----------------|
| `200` | OK | Successful read/update operations, and credentials re-issued by enrolment (`reenrolled: true`) |
| `201` | Created | Token or host created successfully |
| `400` | Bad Request | Validation errors, invalid host group, invalid script type |
| `401` | Unauthorized | Missing, invalid, or expired credentials |
| `402` | Payment Required | The licence does not cover the request, for example its host limit is reached |
| `403` | Forbidden | IP address not among the token's allowed addresses |
| `404` | Not Found | Token or resource not found |
| `409` | Conflict | Enrolment refused; see the `code` field |
| `429` | Too Many Requests | Token's daily host creation limit exceeded, or enrolment re-issue cooldown (`reenrol_cooldown`) |
| `500` | Internal Server Error | Unexpected server error |
| `503` | Service Unavailable | The database or the licence check is not available, or the server is busy with other large requests; try again after `Retry-After` seconds |

#### Error Response Formats

**Simple error:**
```json
{
  "error": "Error message describing what went wrong"
}
```

**Error with detail:**
```json
{
  "error": "Rate limit exceeded",
  "message": "Maximum hosts per day allowed for this token"
}
```

**Error with code** (enrolment `409` and `429` responses):
```json
{
  "error": "Credentials for this host were re-issued less than a minute ago. Try again shortly.",
  "code": "reenrol_cooldown",
  "friendly_name": "webserver",
  "host_id": "550e8400-e29b-41d4-a716-446655440000"
}
```

### Rate Limiting {#enrolment-api-rate-limiting}

#### Token-Based Rate Limits

Each auto-enrolment token has a configurable `max_hosts_per_day` limit:

- **Default**: 100 hosts per day per token
- **Range**: 1–1000 hosts per day
- **Reset**: Daily at midnight UTC
- **Counted**: When the host is created, together with it. Requests sent at the same time share the limit, a failed enrolment is not counted, and re-issuing credentials for an enrolled host is not counted
- **Scope**: Per-token, not per-IP

The limit counts hosts created. Re-issuing credentials for an existing host (`200`, `reenrolled: true`) is not counted and is not blocked by the limit.

When the limit is exceeded, the API returns `429 Too Many Requests`:

```json
{
  "error": "Rate limit exceeded",
  "message": "Maximum hosts per day allowed for this token"
}
```

#### Re-issue Cooldown

PatchMon re-issues credentials for a given host at most once every 60 seconds. A second request within that window gets `429 Too Many Requests` with `"code": "reenrol_cooldown"`. This stops two copies of a cloned machine from repeatedly taking a pending host's credentials from each other.

#### Global Rate Limiting

The enrolment endpoints also share the agent rate limit, per IP address: `AGENT_RATE_LIMIT_MAX` requests per `AGENT_RATE_LIMIT_WINDOW_MS`, 1000 a minute by default. Raise it if many hosts enrol from behind one address.

### Security Considerations

#### Token Security

- **Secret hashing**: Token secrets are hashed with bcrypt (cost factor 10) before storage
- **One-time display**: Secrets are only returned during token creation
- **Rotation**: Recommended every 90 days
- **Scope limitation**: Tokens can create hosts, and issue a new API key for a host created by the same token that has never reported. They cannot re-key a host that has reported, and cannot read, modify, or delete existing host data.

#### IP Restrictions

Tokens can be limited to exact IP addresses and CIDR ranges:

```json
{
  "allowed_ip_ranges": ["192.168.1.10", "10.0.0.0/24"]
}
```

IPv4-mapped IPv6 addresses (e.g. `::ffff:192.168.1.10`) are automatically handled.

#### Host API Key Security

- Host API keys (`api_key`) are hashed with bcrypt before storage
- The installation script uses a bootstrap token mechanism; the actual API credentials are not embedded in the script
- Bootstrap tokens are single-use and expire after 5 minutes

#### Network Security

- Always use HTTPS in production
- The `ignore_ssl_self_signed` server setting automatically configures curl flags in served scripts
- Implement firewall rules to restrict PatchMon server access to known IPs

#### Audit Trail

All enrolment activity is logged:
- The server log records each enrolment with the host's name and ID and the token name
- Token creation tracks `created_by_user_id`
- `last_used_at` timestamp updated on each enrolment
- Credential re-issues and refused re-enrolments are written to the server log with the host ID, token name and client IP, and the time of the latest re-issue is shown on the host's page

### macOS Agent Endpoints

These endpoints back the macOS install methods in the web UI. The macOS agent needs a licence with the macOS module. Without it, these endpoints answer `402 Payment Required` with `"code": "module_not_available"` and `"module": "macos"`. Token, enrolment code and package requests use the same JWT authentication as the token management endpoints.

#### Generate an Enrolment Code

**Endpoint:** `POST /api/v1/hosts/{hostId}/enrollment-code`

**Permission:** `can_manage_hosts`

Returns a one-time code to paste into the PatchMon Agent menu bar app on a Mac (or pipe into `patchmon-agent enroll --enrollment-code-stdin`). The server stores only a hash of the host's API key, so the caller sends the plaintext key it was shown when the host was created or its credentials were regenerated. The key is verified and not included in the code.

**Request Body:**
```json
{
  "api_key": "the host's plaintext API key",
  "mac_tools": true
}
```

`mac_tools` is optional and defaults to `false`. With `true`, the agent installs Homebrew if it is missing (the **Install Homebrew** option in the web UI).

**Response:** `200 OK`, `Cache-Control: no-store`
```json
{
  "code": "eyJ1cmwiOiJodHRwczovL3BhdGNobW9uLmV4YW1wbGUuY29tIiwi...",
  "expires_at": "2026-10-14T10:05:00Z"
}
```

`code` is unpadded base64url-encoded JSON: `{"url": "<server URL>", "token": "<bootstrap token>", "skip_ssl_verify": <bool>, "mac_tools": <bool>}`. The bootstrap token is single-use and expires after 5 minutes (`expires_at`). The agent exchanges it at `POST /api/v1/hosts/bootstrap/exchange`. The web UI also offers the code as a `patchmon-agent://enrol?code=<code>` link, which opens the menu bar app when the page is viewed on the Mac.

**Errors:**
- `400 Bad Request`: `api_key is required`, or `API key does not match this host`
- `404 Not Found`: host does not exist
- `503 Service Unavailable`: bootstrap token storage is unavailable

#### Download the macOS Installer Package

**Endpoint:** `GET /api/v1/agent/macos-pkg`

**Permission:** `can_manage_hosts`

Downloads `PatchMonAgent.pkg` for a signed-in user, for the installer package method and the **Settings → Agent Version** page. Agents and scripts use `GET /api/v1/hosts/agent/download?os=darwin&format=pkg` with host credentials instead.

**Response:** `200 OK`, `application/octet-stream`, `Content-Disposition: attachment; filename="PatchMonAgent.pkg"`.

**Errors:**
- `404 Not Found`: the server has no `PatchMonAgent.pkg` in its agent binaries directory

#### Re-enrolment Notice (agent)

**Endpoint:** `POST /api/v1/hosts/reenrolment-notice`

**Authentication:** the host's agent credentials in `X-API-ID` and `X-API-KEY`, not a user session. It shares the agent rate limit and the agent ping body size limit.

The macOS agent calls this on its current server when an enrolled Mac is re-enrolled (`patchmon-agent enroll --force`, or **Re-enrol…** in the menu bar app), after the new enrolment has succeeded and before the old credentials are replaced. The server raises a `host_reenrolled` event for the host, which becomes a **Host re-enrolled** alert and is delivered to any destination routed for that event type. The agent treats the call as best effort (10-second timeout) and re-enrols even if it fails.

**Request Body:**
```json
{
  "new_server_url": "https://patchmon-prod.example.com",
  "same_server": false,
  "macos_user": "jsmith",
  "agent_version": "2.1.4",
  "method": "enrolment-code"
}
```

| Field | Type | Description |
|---|---|---|
| `new_server_url` | string | The server the Mac is re-enrolling with. The server keeps only the scheme and host (`https://patchmon-prod.example.com`); paths, query strings and user info are dropped, and anything that is not an `http` or `https` URL is discarded |
| `same_server` | boolean | `true` when the new server is the one the Mac was already enrolled with. Sets the event severity to `informational`; otherwise it is `warning` |
| `macos_user` | string | The user who ran `sudo`, otherwise the user logged in at the Mac's screen, otherwise `unknown`. A name with characters other than letters, digits, `.`, `_` and `-` is shown as "an unknown user" |
| `agent_version` | string | The agent's version, cut to 64 characters |
| `method` | string | `enrolment-code`, `bootstrap-token` or `auto-enrol`, cut to 32 characters |

The event has the title `Host Re-enrolled - <friendly name>`, the message `Re-enrolled to <new server host> by <user>` (a server under the same parent domain is shown as "another PatchMon server"), and metadata `host_id`, `host_name`, `new_server`, `same_server`, `macos_user`, `agent_version` and `method`.

**Response:** `200 OK`
```json
{
  "success": true
}
```

**Errors:**
- `400 Bad Request`: `Invalid request body`
- `401 Unauthorized`: `API credentials required` (a header is missing) or `Invalid API credentials`

### Complete Endpoint Summary

#### Admin Endpoints (JWT Authentication)

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/v1/auto-enrollment/tokens` | Create token |
| `GET` | `/api/v1/auto-enrollment/tokens` | List all tokens |
| `GET` | `/api/v1/auto-enrollment/tokens/{tokenId}` | Get single token |
| `PATCH` | `/api/v1/auto-enrollment/tokens/{tokenId}` | Update token |
| `DELETE` | `/api/v1/auto-enrollment/tokens/{tokenId}` | Delete token |
| `POST` | `/api/v1/auto-enrollment/tokens/{tokenId}/macos-profile` | Download a macOS configuration profile |
| `POST` | `/api/v1/hosts/{hostId}/enrollment-code` | Generate a macOS enrolment code |
| `GET` | `/api/v1/agent/macos-pkg` | Download the macOS installer package |

#### Enrolment Endpoints (Token Authentication)

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/auto-enrollment/script?type=...` | Download enrolment script |
| `POST` | `/api/v1/auto-enrollment/enroll` | Enrol a host |

#### Host Endpoints (API Credentials)

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/v1/hosts/install` | Download installation script |
| `GET` | `/api/v1/hosts/agent/download` | Download agent binary/script (`?os=darwin&format=pkg` for the macOS installer package) |
| `POST` | `/api/v1/hosts/update` | Report host data |
| `POST` | `/api/v1/hosts/guests` | Send the guest list of a Proxmox VE node (agent 2.2.0+): at most 1 MiB and 2,000 guests, and at most one list every 10 seconds. `413` means that the list is too large. An answer with `left_out` says how many guests found no room, because one node can have 10,000 MAC addresses, and all nodes together 20,000 guests with 100,000 MAC addresses. `429` and `503` come with `Retry-After` |
| `POST` | `/api/v1/hosts/guest-jobs/{jobId}/result` | A Proxmox VE node's answer to a job for one of its guests (agent 2.2.0+), such as a snapshot. `status` is `started`, `succeeded` or `failed`. At most 64 KB. `409` means that the job is not open or belongs to another node; `503` comes with `Retry-After` |
| `POST` | `/api/v1/hosts/reenrolment-notice` | Tell the current server that this Mac is being re-enrolled |

#### Quick Reference: curl Examples

**Create a token:**
```bash
curl -X POST \
  -H "Authorization: Bearer <jwt_token>" \
  -H "Content-Type: application/json" \
  -d '{
    "token_name": "Production Proxmox",
    "max_hosts_per_day": 100,
    "default_host_group_id": "uuid",
    "allowed_ip_ranges": ["192.168.1.10"]
  }' \
  https://patchmon.example.com/api/v1/auto-enrollment/tokens
```

**Download and run enrolment script:**
```bash
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=KEY&token_secret=SECRET" | bash
```

**Enrol a host directly:**
```bash
curl -X POST \
  -H "X-Auto-Enrollment-Key: patchmon_ae_abc123..." \
  -H "X-Auto-Enrollment-Secret: def456ghi789..." \
  -H "Content-Type: application/json" \
  -d '{
    "friendly_name": "webserver",
    "machine_id": "proxmox-lxc-100-abc123"
  }' \
  https://patchmon.example.com/api/v1/auto-enrollment/enroll
```

**Download agent installation script:**
```bash
curl -H "X-API-ID: patchmon_abc123" \
     -H "X-API-KEY: def456ghi789" \
     https://patchmon.example.com/api/v1/hosts/install | bash
```

#### Integration Patterns

**Pattern 1: Script-Based (Simplest)**
```bash
# Download and execute in one command (credentials are injected into the script)
curl -s "https://patchmon.example.com/api/v1/auto-enrollment/script?type=proxmox-lxc&token_key=KEY&token_secret=SECRET" | bash
```

**Pattern 2: API-First (Most Control)**
```bash
# 1. Create token via admin API
# 2. Enroll hosts via enrollment API
# 3. Download agent scripts using per-host API credentials
# 4. Install agents with host-specific credentials
```

**Pattern 3: Hybrid (Recommended for Automation)**
```bash
# 1. Create token via admin API (or UI)
# 2. Download enrollment script with token embedded
# 3. Distribute and run script on Proxmox hosts
# 4. Script handles both enrollment and agent installation
```

---

## Chapter 7: Integration API Documentation {#integration-api-documentation}

### Table of Contents

- [Overview](#integration-api-overview)
- [Interactive API Reference (Swagger)](#interactive-api-reference-swagger)
- [Creating API Credentials](#creating-api-credentials)
- [Authentication](#integration-api-authentication)
- [Available Scopes & Permissions](#available-scopes--permissions)
- [How a Credential Behaves](#integration-api-credential-behaviour)
  - [Before You Go Back to an Older Version](#integration-api-older-version)
- [API Endpoints](#api-endpoints)
  - [List Hosts](#list-hosts)
  - [Get Host Statistics](#get-host-statistics)
  - [Get Host Information](#get-host-information)
  - [Get Host Network Information](#get-host-network-information)
  - [Get Host System Information](#get-host-system-information)
  - [Get Host Packages](#get-host-packages)
  - [Get Host Package Reports](#get-host-package-reports)
  - [Get Host Agent Queue](#get-host-agent-queue)
  - [Get Host Notes](#get-host-notes)
  - [Get Host Integrations](#get-host-integrations)
  - [Delete Host](#delete-host)
  - [Create Host](#integration-api-create-host)
  - [Edit Host](#integration-api-edit-host)
  - [Changes of Groups and Host Policies](#integration-api-group-changes)
  - [Request a Report or an Agent Update](#integration-api-host-report)
  - [Host Groups](#integration-api-host-groups)
  - [Packages Across Hosts](#integration-api-packages)
  - [Repositories](#integration-api-repositories)
  - [Patch Runs](#integration-api-patch-runs)
  - [Starting Patch Runs](#integration-api-start-patch-runs)
  - [Reboot History](#integration-api-reboots)
  - [Starting Reboots](#integration-api-start-reboots)
  - [Rules for Runs and Reboots](#integration-api-job-rules)
  - [Sending a Request Twice Safely](#integration-api-idempotency)
  - [Compliance](#integration-api-compliance)
  - [Alerts](#integration-api-alerts)
  - [Docker](#integration-api-docker)
  - [Host Policies](#integration-api-policies)
  - [Vulnerabilities](#integration-api-vulnerabilities)
- [Usage Examples](#integration-api-usage-examples)
  - [Practical Examples](#integration-api-practical-examples)
- [Exporting Hosts to Checkmk](#checkmk-csv-export)
- [Security Best Practices](#integration-api-security)
- [Troubleshooting](#integration-api-troubleshooting)

---

### Overview {#integration-api-overview}

PatchMon's Integration API provides programmatic access to your PatchMon instance, enabling automation, integration with third-party tools, and custom workflows. API credentials use **HTTP Basic Authentication** with scoped permissions to control access to specific resources and actions.

#### Key Features

- **Scoped Permissions**: Fine-grained control over what each credential can read and change
- **Host Group Limit**: Keep a credential to the hosts of the groups you choose
- **Owner Check**: Most permissions end when the owner's account or role no longer allows them
- **IP Restrictions**: Optional IP allowlisting for enhanced security
- **Expiration Dates**: Set automatic expiration for temporary access
- **Basic Authentication**: Industry-standard authentication method (RFC 7617)
- **Audit Trail**: Last-used timestamps, and an audit entry for every change made with a credential
- **Rate Limits**: A fixed number of requests a minute for each credential

#### Use Cases

- **Automation**: Integrate PatchMon data into CI/CD pipelines, and start dry runs, patch runs and reboots from scripts
- **Inventory Management**: Use with Ansible, Terraform, or other IaC tools
- **Reporting**: Export compliance results, patch runs and CVEs
- **Monitoring**: Feed PatchMon data into monitoring dashboards
- **Custom Scripts**: Build custom tools that interact with PatchMon
- **Third-Party Integrations**: Connect PatchMon to other systems

---

### Interactive API Reference (Swagger)

PatchMon includes a built-in interactive API reference powered by Swagger UI. You can explore all available endpoints, view request/response schemas, and test API calls directly from your browser.

**To access the Swagger UI:**

```
https://<your-patchmon-url>/api/v1/api-docs
```

> **Note:** The Swagger UI requires you to be logged in to PatchMon (JWT authentication). Log in to your PatchMon dashboard first, then navigate to the URL above in the same browser session.

Swagger covers the scoped API, GetHomepage, agent and enrolment endpoints. It does not cover the web UI's own API. This documentation page focuses specifically on the **scoped Integration API** that uses Basic Authentication with API credentials.

The same description is available as an OpenAPI 3.0 file, for example to import into an API client or to generate code. It needs no login:

```bash
curl -o patchmon-openapi.json https://patchmon.example.com/api/v1/openapi.json
```

The paths in the file are relative to `/api/v1`. If your tool asks for a base URL, enter `https://patchmon.example.com/api/v1` with your own address.

---

### Creating API Credentials

#### Step-by-Step Guide

##### 1. Navigate to Settings

1. Log in to PatchMon with an account whose role has `can_manage_settings`.
2. Go to **Settings → API integrations** and open **Scoped credentials**.

You are the owner of each credential you create. Most permissions work only as long as your own account and role allow them, see [Owner check](#integration-api-owner-check). For a script that must keep running when people leave, create the credential with an account made for that purpose.

##### 2. Click "New Credential"

| Field | Required | Description | Example |
|-------|----------|-------------|---------|
| **Token Name** | Yes | A name you will recognise later. The audit log and the scans the credential starts show it | `Ansible Inventory` |
| **Permissions** | Yes | What the credential may do, listed by area. Tick at least one | **Hosts: Read** |
| **Max Hosts Per Day** | With **Hosts: Create** | How many hosts the credential can create each day, from 1 to 1,000. The field appears when you tick **Create** under **Hosts** | `100` |
| **Hosts it can reach** | Yes | **All hosts**, which includes hosts you add later, or **Only these host groups** | None: choose one |
| **Allowed IP Addresses** | No | Comma-separated IP addresses or CIDR ranges that can use the credential. Empty means any address. An entry that is not an address or a range is refused | `192.168.1.100, 10.0.0.0/24` |
| **Expiration Date** | No | When the credential stops working, in your local time. Empty means never | `31/12/2027, 23:59` |

**Permissions.** Each area, such as **Hosts** or **Compliance**, has its own actions. Actions marked **Write** change something or start a job. The others only read. **Read everything** ticks every action without the mark that you can give, and leaves the others as they are.

An action is greyed out when you cannot give it, and the form says why:

- **Your role needs the permission ...**: you can give only what your own role may do.
- **Your licence does not include this module**: the area needs a licence module. This applies to **Vulnerabilities**.

**Host groups.** With **Only these host groups** the credential sees and changes only hosts in the groups you choose, up to 500 groups. See [Host group limit](#integration-api-host-group-limit).

You can change all of these later with **Edit**. The key, the secret and the owner stay the same.

- An action that the credential already has stays, even if your role could not give it. An action you add must be one your role may give.
- Some edits let a credential do more than before: enabling it, a later expiration date or none, more IP addresses, or more hosts. For these your role must cover every permission the credential has. Otherwise PatchMon answers `403` and saves nothing.

##### 3. Save Your Credentials

**CRITICAL: Save these credentials immediately. The secret cannot be retrieved later.**

After creation, a success modal displays:

- **Token Key**: The API key (used as the username in Basic Auth), prefixed with `patchmon_ae_`
- **Token Secret**: The API secret (used as the password). **Shown only once.**
- **Permissions** and **Hosts it can reach**: What you gave the credential
- **Usage Examples**: Pre-filled cURL commands ready to copy

Copy both the Token Key and Token Secret and store them securely before closing the modal.

Creating a credential raises the **API credential created** alert, which shows on the Alerts page by default. It names the credential and who created it, and never contains the key or secret. See [Alerts Overview](https://patchmon.net/docs/patchmon-admin-guide#alerts-overview) in the Admin Guide.

#### Credentials From Before 2.2.0 {#integration-api-older-credentials}

An upgrade gives no credential more access. `host:get` and `host:delete` work as before, on the same endpoints.

The older actions `put`, `patch` and `update` have no endpoint and do nothing. A credential that has them keeps them, and **Edit** lists them under **Not used**, where you can remove them. They can no longer be added. Use **Create**, **Edit** or **Request a report** under **Hosts** instead.

---

### Authentication {#integration-api-authentication}

#### Basic Authentication

PatchMon API credentials use HTTP Basic Authentication as defined in [RFC 7617](https://tools.ietf.org/html/rfc7617).

##### Format

```
Authorization: Basic <base64(token_key:token_secret)>
```

##### How It Works

1. Combine your token key and secret with a colon: `token_key:token_secret`
2. Encode the combined string in Base64
3. Prepend `Basic ` to the encoded string
4. Send it in the `Authorization` header

Most HTTP clients handle this automatically (for example, cURL's `-u` flag or Python's `HTTPBasicAuth`).

#### Authentication Flow

```
┌─────────────┐                                  ┌─────────────┐
│   Client     │                                  │  PatchMon   │
│ Application  │                                  │   Server    │
└──────┬──────┘                                  └──────┬──────┘
       │                                                │
       │  1. Send request with Basic Auth               │
       │  Authorization: Basic <base64>                 │
       │───────────────────────────────────────────────>│
       │                                                │
       │                  2. Validate credentials       │
       │                     a. Decode Base64           │
       │                     b. Find token by key       │
       │                     c. Verify secret (bcrypt)  │
       │                     d. Check is_active         │
       │                     e. Check expiration        │
       │                     f. Verify integration type │
       │                     g. Check IP restrictions   │
       │                     h. Update last_used_at     │
       │                                                │
       │                  3. Check the request          │
       │                     a. Rate limit              │
       │                     b. Scope                   │
       │                     c. Owner                   │
       │                     d. Host group limit        │
       │                     e. Licence module          │
       │                                                │
       │                  4. Return response            │
       │<───────────────────────────────────────────────│
       │  200 OK + Data (if authorised)                 │
       │  401 Unauthorised (if auth fails)              │
       │  403 Forbidden (if scope/owner/IP check fails) │
       │  429 Too Many Requests (above a limit)         │
```

#### Validation Steps (In Order)

The server performs these checks sequentially. If any step fails, the request is rejected immediately:

1. **Authorization Header**: checks for `Authorization: Basic` header
2. **Credential Format**: validates `key:secret` format after Base64 decoding
3. **Failed Sign-ins**: refuses the request with `429` after too many failed sign-ins, see [Failed sign-ins](#integration-api-failed-sign-ins)
4. **Key and Secret**: looks up the token key in the database and compares the secret against the bcrypt hash. An unknown key and a wrong secret get the same answer
5. **Active Status**: verifies `is_active` flag is `true`
6. **Expiration**: checks token has not expired (`expires_at`)
7. **Integration Type**: confirms `metadata.integration_type` is `"api"`
8. **IP Restriction**: validates client IP against `allowed_ip_ranges` (if configured)
9. **Last Used Update**: updates the `last_used_at` timestamp (occurs during authentication, before the handler runs)
10. **Rate Limit**: counts the request against the credential's [rate limits](#integration-api-rate-limits)
11. **Valid Text**: refuses a request that is not valid text with `400`, see [Lists and pages](#integration-api-pages)
12. **Scope Validation**: verifies the credential has the required scope for the endpoint (handled by separate middleware)
13. **Owner**: checks that the credential's owner may still do this, see [Owner check](#integration-api-owner-check) (not for `host:get` and `host:delete`)
14. **Host Groups**: for a credential that is limited to host groups, checks the host in the path, see [Host group limit](#integration-api-host-group-limit)
15. **Licence**: for vulnerability endpoints, checks that the licence includes the module

---

### Available Scopes & Permissions

API credentials use a **resource–action** scope model:

```json
{
  "resource": ["action1", "action2"]
}
```

This guide writes a scope as `resource:action`, for example `compliance:get`. The form shows the same scope as **Compliance: Read**.

#### All Scopes {#integration-api-all-scopes}

The last column is what the owner's role needs, with the name on the **Roles** page. It is checked when you give the scope, and again on every request (except for `host:get` and `host:delete`, see [Owner check](#integration-api-owner-check)).

| Scope | In the form | What it gives | Role permission |
|-------|-------------|---------------|-----------------|
| `host:get` | Hosts: Read | List hosts and read their details, packages, reports and notes | View Hosts (`can_view_hosts`) and View Packages (`can_view_packages`) |
| `host:create` | Hosts: Create | Add a host, with its groups, and receive its enrolment credentials once | Manage Hosts (`can_manage_hosts`) |
| `host:edit` | Hosts: Edit | Change a host's friendly name, notes and groups. Its groups also decide which Host Policy applies to it | Manage Hosts (`can_manage_hosts`) |
| `host:report` | Hosts: Request a report | Ask a host for a fresh report, and update its agent | Manage Hosts (`can_manage_hosts`) |
| `host:delete` | Hosts: Delete | Delete a host and its history | Manage Hosts (`can_manage_hosts`) |
| `host_group:get` | Host groups: Read | List host groups and the hosts in them | View Hosts (`can_view_hosts`) |
| `host_group:manage` | Host groups: Manage | Create, change and delete host groups. A change can decide which Host Policy its hosts and later hosts get, with its alerts and integrations. Not for a credential that is limited to host groups | Manage Hosts (`can_manage_hosts`) |
| `package:get` | Packages: Read | List packages and the hosts that have them | View Packages (`can_view_packages`) |
| `repository:get` | Repositories: Read | List repositories and the hosts that use them | View Hosts (`can_view_hosts`) |
| `patching:get` | Patching: Read | List patch runs, read their output, and see when a run on a host would start and what stands in its way | View Hosts (`can_view_hosts`) |
| `patching:dry_run` | Patching: Dry run | Start dry runs, which install nothing | Manage Patching (`can_manage_patching`) |
| `patching:run` | Patching: Run | Start and retry patch runs. Host Policies and approvals apply as for a run started by hand. A run that starts now skips the start time of the policy, and no run waits for its maintenance window. A run that may reboot its host also needs `reboot:run` | Manage Patching (`can_manage_patching`) |
| `patching:stop` | Patching: Stop | Stop a patch run | Manage Patching (`can_manage_patching`) |
| `reboot:get` | Reboots: Read | Read the reboot history | View Hosts (`can_view_hosts`) |
| `reboot:run` | Reboots: Reboot | Reboot hosts, now or later, and cancel a waiting reboot | Reboot Hosts (`can_reboot_hosts`) |
| `compliance:get` | Compliance: Read | Read the summary, scans, results, rules and trends | View Reports (`can_view_reports`) |
| `compliance:scan` | Compliance: Scan | Start and cancel compliance scans | Manage Compliance (`can_manage_compliance`) |
| `alert:get` | Alerts: Read | List alerts, and read their details, history and counts | View Reports (`can_view_reports`) |
| `alert:manage` | Alerts: Manage | Assign, acknowledge and resolve alerts | Manage Alerts (`can_manage_alerts`) |
| `docker:get` | Docker: Read | List Docker hosts, containers, images, networks and volumes | View Hosts (`can_view_hosts`) |
| `docker:check` | Docker: Check images | Check for image updates | Manage Docker (`can_manage_docker`) |
| `policy:get` | Host Policies: Read | Read policies, and the policy that applies to a host | View Hosts (`can_view_hosts`) |
| `vulnerability:get` | Vulnerabilities: Read | Read the summary, CVEs, affected packages and hosts, findings and scans. Needs the Vulnerabilities module | View Hosts (`can_view_hosts`) |
| `vulnerability:scan` | Vulnerabilities: Scan | Start a CVE scan. It counts towards the scan allowance. Needs the Vulnerabilities module | Manage Hosts (`can_manage_hosts`) |

#### Host Resource

**Resource name:** `host`

| Action | Description |
|--------|-------------|
| `get` | Read host data (list hosts, view details, stats, packages, network, system, reports, notes, integrations) |
| `create` | Add a host |
| `edit` | Change the friendly name, notes and host groups |
| `report` | Ask for a fresh report, and update the agent |
| `delete` | Delete hosts |

**Example scope configurations:**

```json
// Read-only access
{ "host": ["get"] }

// Read and delete
{ "host": ["get", "delete"] }

// Read hosts and compliance results, and start compliance scans
{ "host": ["get"], "compliance": ["get", "scan"] }

// Start dry runs and patch runs, and see how they end
{ "patching": ["get", "dry_run", "run"] }
```

#### What No Credential Can Do {#integration-api-out-of-reach}

There is no scope and no endpoint for these:

- Approve or decline a patch run.
- Create, change or assign Host Policies. A change of a host's groups can change which policy applies, see [Changes of groups and Host Policies](#integration-api-group-changes).
- Take the rule of a second approver away from a host.
- Fix compliance findings on a host. A scan started through the API only checks.
- Delete alerts.
- Manage users, roles, settings, licences, notification destinations or credentials.
- Open a terminal on a host.

An answer never contains the enrolment credentials of a host, except once, when you create the host. Email addresses are left out as well: a user is shown by username up to the `@`, and an address in the text of an alert becomes `[email address]`.

#### Important Notes

- Scopes are **explicit**: no inheritance or wildcards. Each action must be explicitly granted.
- `get` does **not** automatically include `delete` or any other action. A write scope does not include `get` either, and its answers show less without it, see [Answers of write requests](#integration-api-write-answers).
- A credential without a working scope can do nothing: every request with it is refused with `403`.

---

### How a Credential Behaves {#integration-api-credential-behaviour}

#### Owner Check {#integration-api-owner-check}

The owner of a credential is the user who created it. On every request PatchMon checks that this user still exists, is active, and has a role with the permission in [All Scopes](#integration-api-all-scopes). If not, it answers `403`:

```json
{
  "error": "Access denied",
  "message": "The owner of this API key no longer has the permission Manage Compliance"
}
```

A change to the user or the role therefore reaches the credential with its next request. What a credential does is done in the owner's name: an alert it resolves shows the owner as the person who resolved it, and a patch run it starts is a request of the owner. Runs and reboots that are already waiting are checked again when their time comes, see [Rules for runs and reboots](#integration-api-job-rules).

`host:get` and `host:delete` are the exception. They existed before this check and go on working when the owner is gone. When someone leaves, disable or delete their credentials as well.

#### Host Group Limit {#integration-api-host-group-limit}

A credential with **Only these host groups** behaves as if the other hosts did not exist:

| Request | Answer |
|---------|--------|
| A list, a count or a summary | Only what belongs to its hosts. Totals count only those hosts |
| One host outside its groups, or a run, reboot, scan or alert of such a host | `404`, the same as for a host that does not exist |
| Patch runs on several hosts, when one of them is outside its groups | `404`, and no run is started |
| Alerts that belong to no host | Left out |
| Alerts about snapshots and storage of guests | Shown without the names, because their text names other hosts |
| Names of host groups, in `host_groups` of a host and in its effective policy | Only the credential's own groups |
| Docker images | Without `created_at` |
| Host Policies | The default policy, and the policies assigned to its groups or hosts |
| `POST /host_groups`, and `PATCH` or `DELETE /host_groups/:id` | `403` |
| `POST /docker/image_checks`, which asks every Docker host | `403`. Use the check for one host |
| Create a host | The host must be in at least one of its groups, and in no other group. Otherwise `403` |
| Change the groups of a host | As above. Memberships of other groups stay as they are and are not shown |

The limit applies to `host:get` and `host:delete` too.

If you delete a group, the credential does not reach more hosts. A credential whose groups are all deleted reaches no host.

#### Rate Limits {#integration-api-rate-limits}

| What | Limit |
|------|-------|
| `GET` requests of one credential | 3,000 a minute |
| Large reads of one credential, all together (see below) | 60 a minute |
| Other requests of one credential | 60 a minute |
| `POST /docker/image_checks` | 6 a minute, together with the same button in the web interface |
| `POST /hosts/:id/docker/image_check` | 6 a minute for all hosts together, with the same button in the web interface |

Above a limit PatchMon answers `429` with a `Retry-After` header. Wait that many seconds before you try again.

```json
{
  "error": "Too many requests. Try again later."
}
```

These limits are fixed. The `RATE_LIMIT_*` settings do not change them.

**Large reads** go through the data of many hosts:

- `GET /alerts`
- `GET /compliance/summary`, `GET /compliance/rules` and `GET /compliance/rules/:id`
- `GET /vulnerabilities/summary`, `GET /vulnerabilities/cves` and `GET /vulnerabilities/packages`
- `GET /packages`, for a credential that is limited to host groups

PatchMon keeps their answers for a short time, so an answer can be up to 45 seconds old. After a change through this API it works them out again. A change in the web interface, or a new report from a host, can take the 45 seconds to show.

**Without Redis.** PatchMon counts requests in Redis. If it cannot reach Redis, reads go on without these limits. Requests that change something or start a job, including `DELETE /hosts/:id`, do nothing and are answered with `503` and a `Retry-After` header.

#### Failed Sign-Ins {#integration-api-failed-sign-ins}

An unknown key and a wrong secret get the same answer, `401` with `Invalid API key or secret`. PatchMon limits them:

| What | Limit |
|------|-------|
| Failed sign-ins with one key from one address | 60 in 5 minutes |
| Failed sign-ins from one address, with any key | 300 in 5 minutes |

An address is one IPv4 address, or a /64 network for IPv6. Above a limit PatchMon answers `429` with a `Retry-After` header, **even if the secret is now right**. A credential that signed in from this address in the last 24 hours with the same secret is not held up. Requests with a disabled or expired credential count as failed too. Requests from an address that is not allowed (`403`) do not.

If Redis cannot be reached, PatchMon keeps these counts in its own memory.

#### Hosts per Day {#integration-api-hosts-per-day}

**Max Hosts Per Day** counts the hosts that a credential created since midnight UTC. Deleting a host does not lower the count. Above the limit, creating a host is answered with `429` and a `Retry-After` header that points to the next midnight UTC:

```json
{
  "error": "Rate limit exceeded",
  "message": "Maximum hosts per day allowed for this token"
}
```

#### Audit Log {#integration-api-audit-log}

Every request that changes something or starts a job is written to the `audit_logs` table as `api_credential_write`, also when it is refused. The entry holds the credential's ID and name, its owner, the scope, the endpoint, the host or group in the path, the status code, the IP address and the user agent. For patch runs and reboots it also holds the IDs of what was started.

- Reads are not written to it. Neither are requests that fail to sign in, for example with a wrong secret.
- Of the write requests above the rate limit, only the first in each minute is written.
- Creating, changing and deleting a credential is written as `api_credential_created`, `api_credential_changed` and `api_credential_deleted`, with the old and new values of what changed. The secret is never written. A waiting run or reboot that does not start because its credential may not start it any more is written as `api_credential_job_cancelled`, with the reason. The same events cover GetHomepage keys and auto-enrolment tokens, see `credential_type`.

A patch run, a reboot or a compliance scan that a credential starts carries `api_credential_id` and `api_credential_name` in the API. In PatchMon, the patching pages, the compliance pages and the host's page show **Started by API credential** with its name. For patch runs they add the owner, also where a person approves the run: **Started by API credential** *name* **of** *owner*. The name stays when you delete the credential.

#### Lists and Pages {#integration-api-pages}

The list of hosts (`/hosts`) and the other `host:get` endpoints return everything at once or have their own `limit`. All other lists come in pages:

| Parameter | Default | Description |
|-----------|---------|-------------|
| `page` | `1` | Which page you want |
| `limit` | `50` | Rows on a page. The most is 200; a higher number gives you 200 |

The answer says how many rows and pages there are:

```json
{
  "pagination": { "page": 1, "limit": 50, "total": 128, "pages": 3 }
}
```

- `search` finds a part of the text, in upper or lower case. Other filters need the exact value unless their description says otherwise.
- Filters that are yes or no take `true` or `false`.
- A value that a parameter does not accept is answered with `400` and, for example, `Invalid value for page`. A filter may have at most 200 characters.
- Parameters that an endpoint does not know are ignored. `GET /hosts` also ignores values of `include` that it does not know, and the package reports and the agent queue of a host use their default for a `limit` they cannot use.
- A body may have at most 64 KB. A larger one is answered with `413`.

**On every endpoint** a request must be valid text. Since 2.2.0, a query with a broken `%` sequence, a plain `;`, bytes that are not UTF-8 or a null character is answered with `400` and `The query holds characters that are not valid text`. Before, PatchMon ignored parameters that it could not decode. The same applies to the path and the body. Encode special characters in values, for example `%25` for `%` and `%3B` for `;`. With cURL, use `-G --data-urlencode "search=50%"`.

#### Answers of Write Requests {#integration-api-write-answers}

A write scope alone does not show what is stored. Without the read scope of the same area, an answer holds only the ID and what you sent:

| Request | Full answer needs | Without it |
|---------|-------------------|------------|
| Create or change a host | `host:get` | `id` and the fields you sent. A new host still comes with its `enrolment` |
| Create or change a host group | `host_group:get` | `id` and the fields you sent |
| Act on, assign or unassign an alert | `alert:get` | `id` and `last_action` or `assigned_to_user_id` |
| Start a compliance scan | `host:get` | No `agent_connected` |
| Check all hosts for image updates | `docker:get` | No `hosts_offline` |

For example, `{"action": "acknowledged"}` with only `alert:manage`:

```json
{
  "id": "ee0e8400-e29b-41d4-a716-446655440009",
  "last_action": "acknowledged"
}
```

#### Before You Go Back to an Older Version {#integration-api-older-version}

Versions before 2.2.0 do not know the host group limit. A credential that is limited to host groups would reach **every host** there, with everything `host:get` and `host:delete` allow.

1. Before you go back, write down which credentials have a host group limit: **Settings → API integrations → Scoped credentials** shows them as **Only host groups**.
2. Click **Disable** on each of them, and stop the scripts that use them.
3. If you restore a backup, look at the list again as soon as the older version runs. The backup brings each credential back as it was then, so one you switched off can be active again, without a limit. Disable it again before you start any script.

See [Before you go back to an older version](https://patchmon.net/docs/patchmon-operator-guide#before-you-go-back-to-an-older-version) in the Operator Guide for the rest.

---

### Lists of the Web Interface's API

This chapter describes the scoped API under `/api/v1/api`. Some lists of the API that the web interface uses have an end since 2.2.0: 1,000 alerts, 500 CVE findings and 1,000 rows of a Docker list in one answer. If a script of yours reads them, see [Most Rows in One Answer](https://patchmon.net/docs/patchmon-operator-guide#most-rows-in-one-answer) in the Operator Guide for how to get the rest.

### API Endpoints

All endpoints are prefixed with `/api/v1/api` and require Basic Authentication with a credential that has the appropriate scope.

#### Endpoints Summary

**Hosts**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/hosts` | GET | `host:get` | List all hosts with IP, groups, and optional stats and compliance |
| `/api/v1/api/hosts/:id/stats` | GET | `host:get` | Get host package/repo statistics |
| `/api/v1/api/hosts/:id/info` | GET | `host:get` | Get detailed host information |
| `/api/v1/api/hosts/:id/network` | GET | `host:get` | Get host network configuration |
| `/api/v1/api/hosts/:id/system` | GET | `host:get` | Get host system details |
| `/api/v1/api/hosts/:id/packages` | GET | `host:get` | Get host packages (with optional update filter) |
| `/api/v1/api/hosts/:id/package_reports` | GET | `host:get` | Get package update history |
| `/api/v1/api/hosts/:id/agent_queue` | GET | `host:get` | Get agent queue status and jobs |
| `/api/v1/api/hosts/:id/notes` | GET | `host:get` | Get host notes |
| `/api/v1/api/hosts/:id/integrations` | GET | `host:get` | Get host integration status |
| `/api/v1/api/hosts/:id` | DELETE | `host:delete` | Delete a host and all related data |
| `/api/v1/api/hosts` | POST | `host:create` | Create a host |
| `/api/v1/api/hosts/:id` | PATCH | `host:edit` | Change a host's friendly name, notes or groups |
| `/api/v1/api/hosts/:id/report` | POST | `host:report` | Ask a host for a fresh report |
| `/api/v1/api/hosts/:id/agent_update` | POST | `host:report` | Update a host's agent |

**Host groups**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/host_groups` | GET | `host_group:get` | List host groups |
| `/api/v1/api/host_groups/:id` | GET | `host_group:get` | Get a host group |
| `/api/v1/api/host_groups/:id/hosts` | GET | `host_group:get` | List the hosts in a group |
| `/api/v1/api/host_groups` | POST | `host_group:manage` | Create a host group |
| `/api/v1/api/host_groups/:id` | PATCH | `host_group:manage` | Change a host group |
| `/api/v1/api/host_groups/:id` | DELETE | `host_group:manage` | Delete a host group |

**Packages**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/packages` | GET | `package:get` | List packages with the number of hosts that have them |
| `/api/v1/api/packages/:id` | GET | `package:get` | Get a package |
| `/api/v1/api/packages/:id/hosts` | GET | `package:get` | List the hosts that have a package |

**Repositories**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/repositories` | GET | `repository:get` | List repositories |
| `/api/v1/api/repositories/:id` | GET | `repository:get` | Get a repository |
| `/api/v1/api/repositories/:id/hosts` | GET | `repository:get` | List the hosts that use a repository |

**Patching and reboots**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/patching/runs` | GET | `patching:get` | List patch runs |
| `/api/v1/api/patching/runs/active` | GET | `patching:get` | List patch runs that have not ended |
| `/api/v1/api/patching/runs/:id` | GET | `patching:get` | Get a patch run with its output and items |
| `/api/v1/api/hosts/:id/patching/preview` | GET | `patching:get` | See when a patch run on a host would start |
| `/api/v1/api/hosts/:id/patching/preflight` | GET | `patching:get` | See what stands in the way of a patch run on a host |
| `/api/v1/api/hosts/:id/patching/dry_run` | POST | `patching:dry_run` | Start a dry run on a host |
| `/api/v1/api/hosts/:id/patching/run` | POST | `patching:run` | Start a patch run on a host |
| `/api/v1/api/patching/runs` | POST | `patching:run` | Start patch runs on many hosts |
| `/api/v1/api/patching/runs/:id/retry` | POST | `patching:run` | Retry a patch run |
| `/api/v1/api/patching/runs/:id/stop` | POST | `patching:stop` | Stop a patch run |
| `/api/v1/api/reboots` | GET | `reboot:get` | List reboots |
| `/api/v1/api/hosts/:id/reboot` | POST | `reboot:run` | Reboot a host |
| `/api/v1/api/reboots/:id/cancel` | POST | `reboot:run` | Cancel a reboot |

**Compliance**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/compliance/summary` | GET | `compliance:get` | Summary of the latest scans |
| `/api/v1/api/compliance/scans` | GET | `compliance:get` | List scans |
| `/api/v1/api/compliance/scans/:id` | GET | `compliance:get` | Get a scan |
| `/api/v1/api/compliance/scans/:id/results` | GET | `compliance:get` | List the results of a scan |
| `/api/v1/api/compliance/rules` | GET | `compliance:get` | List rules with the number of hosts that pass and fail them |
| `/api/v1/api/compliance/rules/:id` | GET | `compliance:get` | Get a rule with its text |
| `/api/v1/api/hosts/:id/compliance/trends` | GET | `compliance:get` | List the scores of a host's completed scans |
| `/api/v1/api/hosts/:id/compliance/scan` | POST | `compliance:scan` | Start a compliance scan |
| `/api/v1/api/hosts/:id/compliance/cancel` | POST | `compliance:scan` | Cancel the compliance scan of a host |

**Alerts**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/alerts` | GET | `alert:get` | List alerts |
| `/api/v1/api/alerts/counts` | GET | `alert:get` | Count alerts |
| `/api/v1/api/alerts/:id` | GET | `alert:get` | Get an alert |
| `/api/v1/api/alerts/:id/history` | GET | `alert:get` | List what happened to an alert |
| `/api/v1/api/alerts/:id/action` | POST | `alert:manage` | Acknowledge, resolve or otherwise handle an alert |
| `/api/v1/api/alerts/:id/assign` | POST | `alert:manage` | Assign an alert |
| `/api/v1/api/alerts/:id/unassign` | POST | `alert:manage` | Take the assignment off an alert |

**Docker**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/docker/hosts` | GET | `docker:get` | List hosts with Docker |
| `/api/v1/api/docker/containers` | GET | `docker:get` | List containers |
| `/api/v1/api/docker/containers/:id` | GET | `docker:get` | Get a container |
| `/api/v1/api/docker/images` | GET | `docker:get` | List images |
| `/api/v1/api/docker/images/:id` | GET | `docker:get` | Get an image with its update check on each host |
| `/api/v1/api/docker/networks` | GET | `docker:get` | List networks |
| `/api/v1/api/docker/volumes` | GET | `docker:get` | List volumes |
| `/api/v1/api/docker/image_checks` | POST | `docker:check` | Check for image updates on all connected Docker hosts |
| `/api/v1/api/hosts/:id/docker/image_check` | POST | `docker:check` | Check for image updates on one host |

**Host Policies**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/policies` | GET | `policy:get` | List Host Policies |
| `/api/v1/api/policies/:id` | GET | `policy:get` | Get a Host Policy |
| `/api/v1/api/hosts/:id/effective_policy` | GET | `policy:get` | Get the settings that apply to a host |

**Vulnerabilities (needs the module)**

| Endpoint | Method | Scope | Description |
|----------|--------|-------|-------------|
| `/api/v1/api/vulnerabilities/summary` | GET | `vulnerability:get` | Count CVEs and hosts |
| `/api/v1/api/vulnerabilities/cves` | GET | `vulnerability:get` | List CVEs |
| `/api/v1/api/vulnerabilities/cves/:id` | GET | `vulnerability:get` | Get a CVE |
| `/api/v1/api/vulnerabilities/cves/:id/hosts` | GET | `vulnerability:get` | List the hosts and packages that a CVE affects |
| `/api/v1/api/vulnerabilities/packages` | GET | `vulnerability:get` | List packages with CVEs |
| `/api/v1/api/vulnerabilities/hosts` | GET | `vulnerability:get` | List hosts with their risk |
| `/api/v1/api/vulnerabilities/findings` | GET | `vulnerability:get` | List security findings other than CVEs |
| `/api/v1/api/vulnerabilities/scans` | GET | `vulnerability:get` | List CVE scans |
| `/api/v1/api/hosts/:id/vulnerabilities` | GET | `vulnerability:get` | List the vulnerabilities of a host |
| `/api/v1/api/hosts/:id/vulnerabilities/scan` | POST | `vulnerability:scan` | Start a CVE scan |

---

#### List Hosts

Retrieve a list of all hosts with their IP addresses and host group memberships. Optionally include package update statistics and compliance scores inline with each host.

**Endpoint:**

```
GET /api/v1/api/hosts
```

**Required Scope:** `host:get`

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `hostgroup` | string | No | Filter by host group name(s) or UUID(s). Comma-separated for multiple groups (OR logic), 100 at most. More are answered with `400` and `hostgroup takes at most 100 names or IDs of host groups`. |
| `include` | string | No | Comma-separated list of additional data to include. Supported values: `stats`, and `compliance`, which also needs the scope `compliance:get`. |

**Filtering by Host Groups:**

```bash
# Filter by group name
GET /api/v1/api/hosts?hostgroup=Production

# Filter by multiple groups (hosts in ANY of the listed groups)
GET /api/v1/api/hosts?hostgroup=Production,Development

# Filter by group UUID
GET /api/v1/api/hosts?hostgroup=550e8400-e29b-41d4-a716-446655440000

# Mix names and UUIDs
GET /api/v1/api/hosts?hostgroup=Production,550e8400-e29b-41d4-a716-446655440000
```

**Including Stats:**

Use `?include=stats` to add package update counts and additional host metadata to each host in a single request. This is more efficient than making separate `/stats` calls for every host.

```bash
# List all hosts with stats
GET /api/v1/api/hosts?include=stats

# Combine with host group filter
GET /api/v1/api/hosts?hostgroup=Production&include=stats
```

**Including Compliance:**

Use `?include=compliance` to add the latest completed scan of each compliance profile to each host. The credential also needs `compliance:get`, otherwise the request is refused with `403`. Combine both with `?include=stats,compliance`. Each host then has:

```json
"compliance": {
  "enabled": true,
  "latest_scans": [
    {
      "scan_id": "cc0e8400-e29b-41d4-a716-446655440007",
      "profile_id": "dd0e8400-e29b-41d4-a716-446655440008",
      "profile_name": "CIS Level 1 Server",
      "profile_type": "openscap",
      "score": 82.5,
      "passed": 198,
      "failed": 42,
      "warnings": 0,
      "completed_at": "2026-12-30T02:04:10Z"
    }
  ]
}
```

> **Note:** If your host group names contain spaces, URL-encode them with `%20` (e.g. `Web%20Servers`). Most HTTP clients handle this automatically.

**Response (200 OK) without stats:**

```json
{
  "hosts": [
    {
      "id": "550e8400-e29b-41d4-a716-446655440000",
      "friendly_name": "web-server-01",
      "hostname": "web01.example.com",
      "ip": "192.168.1.100",
      "host_groups": [
        {
          "id": "660e8400-e29b-41d4-a716-446655440001",
          "name": "Production"
        }
      ]
    }
  ],
  "total": 1,
  "filtered_by_groups": ["Production"]
}
```

**Response (200 OK) with stats (`?include=stats`):**

```json
{
  "hosts": [
    {
      "id": "550e8400-e29b-41d4-a716-446655440000",
      "friendly_name": "web-server-01",
      "hostname": "web01.example.com",
      "ip": "192.168.1.100",
      "host_groups": [
        {
          "id": "660e8400-e29b-41d4-a716-446655440001",
          "name": "Production"
        }
      ],
      "os_type": "Ubuntu",
      "os_version": "24.04 LTS",
      "last_update": "2026-02-12T10:30:00.000Z",
      "status": "active",
      "effective_status": "active",
      "reporting_state": "reporting",
      "update_state": "security_required",
      "needs_reboot": false,
      "updates_count": 15,
      "security_updates_count": 3,
      "total_packages": 342
    }
  ],
  "total": 1,
  "filtered_by_groups": ["Production"]
}
```

> The `filtered_by_groups` field is only present when a `hostgroup` filter is applied.

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| `hosts` | array | Array of host objects |
| `hosts[].id` | string (UUID) | Unique host identifier |
| `hosts[].friendly_name` | string | Human-readable host name |
| `hosts[].hostname` | string | System hostname |
| `hosts[].ip` | string | Primary IP address |
| `hosts[].host_groups` | array | Groups this host belongs to. A credential that is limited to host groups sees only its own groups here |
| `hosts[].os_type` | string | Operating system type (only with `include=stats`). Proxmox hosts with agent 2.2.0 or later report `Proxmox VE`, `Proxmox Backup Server` or `Proxmox Mail Gateway`, with the product's version in `os_version`; before that they report `Debian GNU/Linux` |
| `hosts[].os_version` | string | Operating system version (only with `include=stats`) |
| `hosts[].last_update` | string (ISO 8601) | Timestamp of last agent update (only with `include=stats`) |
| `hosts[].status` | string | Enrolment lifecycle state, `pending` or `active` (only with `include=stats`). See "Which status field should I use?" below |
| `hosts[].effective_status` | string | The status the web interface displays: `pending`, `active` or `inactive` (only with `include=stats`) |
| `hosts[].reporting_state` | string | Report freshness: `reporting`, `overdue` or `stale` (only with `include=stats`) |
| `hosts[].update_state` | string | Patch position: `up_to_date`, `updates_pending` or `security_required` (only with `include=stats`) |
| `hosts[].needs_reboot` | boolean | Whether a reboot is pending (only with `include=stats`) |
| `hosts[].updates_count` | integer | Number of packages needing updates (only with `include=stats`) |
| `hosts[].security_updates_count` | integer | Number of security updates available (only with `include=stats`) |
| `hosts[].total_packages` | integer | Total installed packages (only with `include=stats`) |
| `hosts[].compliance` | object | Whether compliance is on for the host, and the latest completed scan of each profile (only with `include=compliance`) |
| `total` | integer | Total number of hosts returned |
| `filtered_by_groups` | array | Groups used for filtering (only present when filtering) |

##### Which status field should I use?

The response carries four status-like fields because they answer four different
questions. Picking the wrong one is the most common source of confusion when an
integration disagrees with what the web interface shows.

| Field | Question it answers | Values |
|-------|--------------------|--------|
| `status` | Has this host finished enrolling? | `pending` until the first check-in, then `active` for ever |
| `effective_status` | What does the web interface show for this host? | `pending`, `active`, `inactive` |
| `reporting_state` | How fresh is this host's data? | `reporting`, `overdue`, `stale` |
| `update_state` | Does this host need patching? | `up_to_date`, `updates_pending`, `security_required` |

Two points worth knowing:

- **`status` never becomes `inactive`.** It records how far a host got through
  enrolment, not whether it is alive. Once a host has checked in once, it stays
  `active` until you delete it, even if it never reports again. If you are
  looking for "is this host still talking to PatchMon", use `effective_status`
  or `reporting_state`.
- **`effective_status` is calculated when you make the request**, from
  `last_update` and the Update Interval configured in Settings. A host reads as
  `inactive` once it has been silent for more than twice that interval, which is
  exactly the rule the web interface applies. `reporting_state` uses the same
  clock but splits the middle out: `overdue` covers one to two intervals of
  silence, and `stale` is past two.

The `pending` case is the one place the two disagree on purpose. A host that was
created but never checked in stays `pending` in `effective_status`, because
"never finished enrolling" is more useful than "went quiet", whilst
`reporting_state` reports it as `stale`.

> `effective_status` was added in PatchMon 2.0.3. On earlier versions the
> endpoint returns only `status`, and you can reproduce the web interface value
> yourself by comparing `last_update` against twice your configured Update
> Interval.

---

#### Get Host Statistics

Retrieve package and repository statistics for a specific host.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/stats
```

**Required Scope:** `host:get`

**Response (200 OK):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "total_installed_packages": 342,
  "outdated_packages": 15,
  "security_updates": 3,
  "total_repos": 8
}
```

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| `host_id` | string (UUID) | The host identifier |
| `total_installed_packages` | integer | Total packages installed on this host |
| `outdated_packages` | integer | Packages that need updates |
| `security_updates` | integer | Packages with security updates available |
| `total_repos` | integer | Total repositories associated with the host |

---

#### Get Host Information

Retrieve detailed information about a specific host including OS details and host groups.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/info
```

**Required Scope:** `host:get`

**Response (200 OK):**

```json
{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "machine_id": "abc123def456",
  "friendly_name": "web-server-01",
  "hostname": "web01.example.com",
  "ip": "192.168.1.100",
  "os_type": "Ubuntu",
  "os_version": "24.04 LTS",
  "agent_version": "2.1.4",
  "config_version": "2.1.4",
  "host_groups": [
    {
      "id": "660e8400-e29b-41d4-a716-446655440001",
      "name": "Production"
    }
  ]
}
```

`config_version` (added in 2.1.4) is the `config.yml` layout version the agent last reported. It normally equals `agent_version`; it is an empty string when the agent is older than 2.1.4 or has not reported one.

---

#### Get Host Network Information

Retrieve network configuration details for a specific host.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/network
```

**Required Scope:** `host:get`

**Response (200 OK):**

```json
{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "ip": "192.168.1.100",
  "gateway_ip": "192.168.1.1",
  "dns_servers": ["8.8.8.8", "8.8.4.4"],
  "network_interfaces": [
    {
      "name": "eth0",
      "type": "ethernet",
      "macAddress": "00:11:22:33:44:55",
      "addresses": [
        { "address": "192.168.1.100", "family": "inet", "netmask": "/24" }
      ]
    }
  ]
}
```

---

#### Get Host System Information

Retrieve system-level information for a specific host including hardware, kernel, and reboot status.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/system
```

**Required Scope:** `host:get`

**Response (200 OK):**

```json
{
  "id": "550e8400-e29b-41d4-a716-446655440000",
  "architecture": "x86_64",
  "kernel_version": "6.8.0-45-generic",
  "installed_kernel_version": "6.8.0-50-generic",
  "selinux_status": "disabled",
  "system_uptime": "15 days, 3:22:10",
  "cpu_model": "Intel Xeon E5-2680 v4",
  "cpu_cores": 4,
  "ram_installed": 8,
  "swap_size": 2,
  "boot_time": "2026-02-01T07:08:00Z",
  "disk_details": [
    { "name": "/dev/sda1", "size": "50G", "mountpoint": "/" }
  ],
  "needs_reboot": true,
  "reboot_reason": "Kernel update pending"
}
```

---

#### Get Host Packages

Retrieve the list of packages installed on a specific host. Use the optional `updates_only` parameter to return only packages with available updates.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/packages
```

**Required Scope:** `host:get`

**Query Parameters:**

| Parameter | Type | Required | Default | Description |
|-----------|------|----------|---------|-------------|
| `updates_only` | string | No | (none) | Set to `true` to return only packages that need updates |

**Examples:**

```bash
# Get all packages for a host
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/packages

# Get only packages with available updates
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/packages?updates_only=true"
```

**Response (200 OK):**

```json
{
  "host": {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "hostname": "web01.example.com",
    "friendly_name": "web-server-01"
  },
  "packages": [
    {
      "id": "package-host-uuid",
      "name": "nginx",
      "description": "High performance web server",
      "category": "web",
      "current_version": "1.18.0-0ubuntu1.5",
      "available_version": "1.24.0-2ubuntu1",
      "needs_update": true,
      "is_security_update": false,
      "last_checked": "2026-02-12T10:30:00.000Z"
    },
    {
      "id": "package-host-uuid-2",
      "name": "openssl",
      "description": "Secure Sockets Layer toolkit",
      "category": "security",
      "current_version": "3.0.2-0ubuntu1.14",
      "available_version": "3.0.2-0ubuntu1.18",
      "needs_update": true,
      "is_security_update": true,
      "last_checked": "2026-02-12T10:30:00.000Z"
    }
  ],
  "total": 2
}
```

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| `host` | object | Basic host identification |
| `host.id` | string (UUID) | Host identifier |
| `host.hostname` | string | System hostname |
| `host.friendly_name` | string | Human-readable host name |
| `packages` | array | Array of package objects |
| `packages[].id` | string (UUID) | Host-package record identifier |
| `packages[].name` | string | Package name |
| `packages[].description` | string | Package description. One of more than 1,000 characters is shortened to its first 1,000 characters and ends with `[...]` |
| `packages[].category` | string | Package category |
| `packages[].current_version` | string | Currently installed version |
| `packages[].available_version` | string \| null | Available update version (null if up to date) |
| `packages[].needs_update` | boolean | Whether an update is available |
| `packages[].is_security_update` | boolean | Whether the available update is security-related |
| `packages[].last_checked` | string (ISO 8601) | When this package was last checked |
| `total` | integer | Total number of packages returned |

> **Tip:** Packages are returned sorted by security updates first, then by update availability. This puts the most critical packages at the top.

---

#### Get Host Package Reports

Retrieve package update history reports for a specific host.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/package_reports
```

**Required Scope:** `host:get`

**Query Parameters:**

| Parameter | Type | Required | Default | Description |
|-----------|------|----------|---------|-------------|
| `limit` | integer | No | 10 | Number of reports to return, 1 to 100. Any other value is treated as 10 |

**Response (200 OK):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "reports": [
    {
      "id": "report-uuid",
      "status": "success",
      "date": "2026-02-12T10:30:00.000Z",
      "total_packages": 342,
      "outdated_packages": 15,
      "security_updates": 3,
      "payload_kb": 12.5,
      "execution_time_seconds": 4.2,
      "error_message": null
    }
  ],
  "total": 1
}
```

---

#### Get Host Agent Queue

Retrieve agent queue status and job history for a specific host.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/agent_queue
```

**Required Scope:** `host:get`

**Query Parameters:**

| Parameter | Type | Required | Default | Description |
|-----------|------|----------|---------|-------------|
| `limit` | integer | No | 10 | Number of jobs to return, 1 to 100. Any other value is treated as 10 |

**Response (200 OK):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "queue_status": {
    "waiting": 0,
    "active": 1,
    "delayed": 0,
    "failed": 0
  },
  "job_history": [
    {
      "id": "job-history-uuid",
      "job_id": "bull-job-id",
      "job_name": "package_update",
      "status": "completed",
      "attempt": 1,
      "created_at": "2026-02-12T10:00:00.000Z",
      "completed_at": "2026-02-12T10:05:00.000Z",
      "error_message": null,
      "output": null
    }
  ],
  "total_jobs": 1
}
```

---

#### Get Host Notes

Retrieve notes associated with a specific host.

**Endpoint:**

```
GET /api/v1/api/hosts/:id/notes
```

**Required Scope:** `host:get`

**Response (200 OK):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "notes": "Production web server"
}
```

---

#### Get Host Integrations

Retrieve integration status and details for a specific host (e.g. Docker).

**Endpoint:**

```
GET /api/v1/api/hosts/:id/integrations
```

**Required Scope:** `host:get`

**Response (200 OK, Docker enabled):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "integrations": {
    "docker": {
      "enabled": true,
      "containers_count": 12,
      "volumes_count": 5,
      "networks_count": 3,
      "description": "Monitor Docker containers, images, volumes, and networks. Collects real-time container status events."
    }
  }
}
```

**Response (200 OK, Docker not enabled):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "integrations": {
    "docker": {
      "enabled": false,
      "description": "Monitor Docker containers, images, volumes, and networks. Collects real-time container status events."
    }
  }
}
```

---

#### Delete Host

Delete a specific host and all related data (cascade). This permanently removes the host and its associated packages, repositories, update history, Docker data, job history, and group memberships.

**Endpoint:**

```
DELETE /api/v1/api/hosts/:id
```

**Required Scope:** `host:delete`

**Path Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `id` | string (UUID) | Yes | The unique identifier of the host to delete |

**Response (200 OK):**

```json
{
  "message": "Host deleted successfully",
  "deleted": {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "friendly_name": "web-server-01",
    "hostname": "web01.example.com"
  }
}
```

**Response Fields:**

| Field | Type | Description |
|-------|------|-------------|
| `message` | string | Confirmation message |
| `deleted.id` | string (UUID) | The ID of the deleted host |
| `deleted.friendly_name` | string | The friendly name of the deleted host |
| `deleted.hostname` | string | The hostname of the deleted host |

**Error Responses:**

| HTTP Code | Error | Description |
|-----------|-------|-------------|
| 400 | `Invalid host ID format` | The provided ID is not a valid UUID |
| 403 | `Access denied` | Credential does not have `host:delete` permission |
| 404 | `Host not found` | No host exists with the given ID |
| 500 | `Failed to delete host` | Unexpected error during host deletion |

> **Warning:** This action is **irreversible**. All data associated with the host (packages, repositories, update history, Docker containers, job history, group memberships, etc.) will be permanently deleted.

---

#### Create Host {#integration-api-create-host}

Add a host and receive the credentials for its agent. They are shown this once.

**Endpoint:**

```
POST /api/v1/api/hosts
```

**Required Scope:** `host:create`

**Body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `friendly_name` | string | Yes | The name shown in PatchMon, up to 255 characters |
| `host_group_ids` | array of UUIDs | No | The groups of the host. A credential that is limited to host groups must send at least one of its groups |
| `expected_platform` | string | No | `linux`, `freebsd`, `windows` or `macos`. The install script uses it until the host reports its operating system |

```bash
curl -X POST -u "patchmon_ae_abc123:your_secret_here" \
  -H "Content-Type: application/json" \
  -d '{"friendly_name": "web-server-02", "host_group_ids": ["660e8400-e29b-41d4-a716-446655440001"], "expected_platform": "linux"}' \
  https://patchmon.example.com/api/v1/api/hosts
```

**Response (201 Created)**, if the credential also has `host:get`. Without it, `host` has only `id`, `friendly_name` and `host_group_ids`:

```json
{
  "host": {
    "id": "770e8400-e29b-41d4-a716-446655440002",
    "friendly_name": "web-server-02",
    "hostname": null,
    "ip": null,
    "status": "pending",
    "notes": null,
    "created_at": "2026-12-31T09:15:00Z",
    "updated_at": "2026-12-31T09:15:00Z",
    "host_groups": [
      { "id": "660e8400-e29b-41d4-a716-446655440001", "name": "Production" }
    ]
  },
  "enrolment": {
    "api_id": "patchmon_a1b2c3d4e5f60718",
    "api_key": "<64-char-key>"
  }
}
```

The host stays `pending` until its agent reports. [Creating a Host From a Script](#integration-api-example-create-host) shows how to install the agent with `api_id` and `api_key`.

**Error Responses:**

| HTTP Code | Error | Description |
|-----------|-------|-------------|
| 400 | `Friendly name is required` | `friendly_name` is missing or empty |
| 400 | `One or more host groups not found` | A group ID does not exist |
| 402 | `Licence host limit reached` | The licence has no room for another host |
| 403 | `Access denied` | The scope, the owner's role or the host group limit does not allow it |
| 403 | with a `code` such as `patching_permission_required` | A Host Policy of the group would patch or reboot the host by itself, and the credential or its owner may not start that. See [Changes of groups and Host Policies](#integration-api-group-changes) |
| 429 | `Rate limit exceeded` | The credential has created its [hosts per day](#integration-api-hosts-per-day) |

---

#### Edit Host {#integration-api-edit-host}

Change the friendly name, the notes or the groups of a host. A field you do not send stays as it is.

**Endpoint:**

```
PATCH /api/v1/api/hosts/:id
```

**Required Scope:** `host:edit`

**Body** (send at least one field):

| Field | Type | Description |
|-------|------|-------------|
| `friendly_name` | string | Up to 255 characters, not empty |
| `notes` | string or `null` | Up to 10,000 characters. `null` removes the notes |
| `host_group_ids` | array of UUIDs | The full new list of groups. A group you leave out loses the host |

```bash
curl -X PATCH -u "patchmon_ae_abc123:your_secret_here" \
  -H "Content-Type: application/json" \
  -d '{"notes": "Moved to rack 4"}' \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID
```

**Response (200 OK):** `host`, with the same fields as in [Create Host](#integration-api-create-host). Without `host:get` it has only `id` and the fields you sent.

Either every change is made or none.

A group can bring a Host Policy that patches or reboots the host by itself. Check the policies of a group before a script adds hosts to it. PatchMon refuses some changes of groups with `403`, see the next section.

---

#### Changes of Groups and Host Policies {#integration-api-group-changes}

The groups of a host decide which Host Policy applies to it. A change of groups can therefore start automatic patching and reboots, or take a second approver away. PatchMon checks this when a credential changes the groups of a host (`host:edit`), creates a host in a group (`host:create`) or deletes a group (`host_group:manage`). It compares the policy of each host before and after, and refuses the whole change with `403` in these cases:

| `code` | When | What is needed |
|--------|------|----------------|
| `patching_permission_required` | A host would start to patch by itself, or do so in another way than before, such as on other days or without an approval | The scope `patching:run`, and an owner with **Manage Patching** |
| `reboot_permission_required` | The same, with a policy that also reboots the host | The scope `reboot:run` as well, and an owner with **Reboot Hosts** |
| `approval_rules_permission_required` | A host would lose the rule that a second person approves its runs | No credential can do this. Change the groups in PatchMon, with an account that has **Manage Approval Rules** |

```json
{
  "error": "Starting patch runs automatically, or changing how a host with automatic runs is patched, needs the scope patching:run on this API key",
  "code": "patching_permission_required"
}
```

Nothing is changed when a request is refused. Moving a host to a group with the same automatic patching, or to one without it, is allowed.

Integrations and host-down alerts can also come from the policy of a group. Such a change is allowed, and the audit log has `host_settings_changed_by_groups` with the credential, the hosts and the values before and after.

---

#### Request a Report or an Agent Update {#integration-api-host-report}

**Required Scope:** `host:report`

| Endpoint | What it does |
|----------|--------------|
| `POST /api/v1/api/hosts/:id/report` | Asks the host's agent for a fresh report |
| `POST /api/v1/api/hosts/:id/agent_update` | Updates the host's agent, even if automatic agent updates are off |

```bash
curl -X POST -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/report
```

**Response (202 Accepted):**

```json
{
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "message": "Report requested"
}
```

An agent update also returns a `job_id`. The answer comes before the work is done. To see whether the report has arrived, read `last_update` with `GET /api/v1/api/hosts?include=stats`.

An agent update is refused with `409` while a patch run is active on the host. Both are refused with `402` and the code `host_read_only` if the host is read-only because the licence's host limit is exceeded.

---

#### Host Groups {#integration-api-host-groups}

**Required Scope:** `host_group:get` to read, `host_group:manage` to change

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/host_groups` | `search` (part of the name), `page`, `limit` |
| `GET /api/v1/api/host_groups/:id` | None |
| `GET /api/v1/api/host_groups/:id/hosts` | `page`, `limit` |
| `POST /api/v1/api/host_groups` | Body: `name` (required, up to 255 characters), `description` (up to 2,000), `color` (such as `#3B82F6`) |
| `PATCH /api/v1/api/host_groups/:id` | Body: the same fields. What you do not send stays as it is |
| `DELETE /api/v1/api/host_groups/:id` | None. The hosts of the group stay. Refused if it would change [what Host Policies do](#integration-api-group-changes) in a way the credential may not |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/host_groups?search=prod"
```

**Response (200 OK):**

```json
{
  "host_groups": [
    {
      "id": "660e8400-e29b-41d4-a716-446655440001",
      "name": "Production",
      "description": "Customer-facing servers",
      "color": "#3B82F6",
      "hosts_count": 24,
      "created_at": "2026-02-12T10:30:00Z",
      "updated_at": "2026-02-12T10:30:00Z"
    }
  ],
  "pagination": { "page": 1, "limit": 50, "total": 1, "pages": 1 }
}
```

Creating or changing a group returns it as `host_group`, in full if the credential also has `host_group:get`. Deleting one returns `{"deleted": {"id": "..."}}`. A name that another group has is refused with `409`.

The hosts of a group have `host_id`, `friendly_name`, `hostname`, `ip`, `os_type`, `os_version`, `status` and `last_update`.

---

#### Packages Across Hosts {#integration-api-packages}

**Required Scope:** `package:get`

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/packages` | `search` (part of the name), `category`, `needs_update`, `security_update`, `page`, `limit` |
| `GET /api/v1/api/packages/:id` | None |
| `GET /api/v1/api/packages/:id/hosts` | `needs_update`, `security_update`, `page`, `limit` |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/packages?security_update=true&limit=100"
```

**Response (200 OK):**

```json
{
  "packages": [
    {
      "id": "880e8400-e29b-41d4-a716-446655440003",
      "name": "openssl",
      "description": "Secure Sockets Layer toolkit - cryptographic utility",
      "category": "utils",
      "latest_version": "3.0.13-0ubuntu3.5",
      "hosts_count": 24,
      "hosts_needing_update": 6,
      "hosts_needing_security_update": 6
    }
  ],
  "pagination": { "page": 1, "limit": 100, "total": 1, "pages": 1 }
}
```

The hosts of a package have `host_id`, `friendly_name`, `hostname`, `os_type`, `os_version`, `current_version`, `available_version`, `needs_update`, `is_security_update` and `last_checked`.

For a credential that reaches all hosts, the three counts come from statistics that PatchMon refreshes periodically, so they can be a few minutes behind. For a credential that is limited to host groups they are counted from its own hosts, and the list is a [large read](#integration-api-rate-limits).

---

#### Repositories {#integration-api-repositories}

**Required Scope:** `repository:get`

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/repositories` | `search` (part of the name or URL), `type` (such as `deb`), `secure`, `active`, `page`, `limit` |
| `GET /api/v1/api/repositories/:id` | None |
| `GET /api/v1/api/repositories/:id/hosts` | `page`, `limit` |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/repositories?secure=false"
```

**Response (200 OK):**

```json
{
  "repositories": [
    {
      "id": "990e8400-e29b-41d4-a716-446655440004",
      "name": "archive.example.com",
      "url": "http://archive.example.com/ubuntu",
      "distribution": "noble",
      "components": "main universe",
      "repo_type": "deb",
      "is_active": true,
      "is_secure": false,
      "priority": null,
      "description": null,
      "hosts_count": 3
    }
  ],
  "pagination": { "page": 1, "limit": 50, "total": 1, "pages": 1 }
}
```

A user name and password in a repository's URL are left out. The value of a URL parameter that looks like a key or token is replaced by `***`.

The hosts of a repository have `host_id`, `friendly_name`, `hostname`, `os_type`, `os_version`, `is_enabled` and `last_checked`.

---

#### Patch Runs {#integration-api-patch-runs}

These endpoints read. To start, retry or stop a run, see [Starting Patch Runs](#integration-api-start-patch-runs).

**Required Scope:** `patching:get`

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/patching/runs` | `host_id`, `status` (such as `completed` or `failed`), `patch_type` (`patch_all` or `patch_package`), `dry_run`, `batch_id`, `started_by_this_credential`, `page`, `limit` |
| `GET /api/v1/api/patching/runs/active` | `host_id`, `page`, `limit` |
| `GET /api/v1/api/patching/runs/:id` | None |
| `GET /api/v1/api/hosts/:id/patching/preview` | None |
| `GET /api/v1/api/hosts/:id/patching/preflight` | None |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/patching/runs?status=failed&limit=20"
```

**Response (200 OK), shortened:**

```json
{
  "runs": [
    {
      "id": "aa0e8400-e29b-41d4-a716-446655440005",
      "host_id": "550e8400-e29b-41d4-a716-446655440000",
      "friendly_name": "web-server-01",
      "hostname": "web01.example.com",
      "patch_type": "patch_package",
      "package_names": ["openssl"],
      "status": "failed",
      "dry_run": false,
      "error_message": "The package manager ended with exit code 100",
      "requested_by": "alice",
      "approved_by": null,
      "started_at": "2026-12-30T22:00:04Z",
      "completed_at": "2026-12-30T22:01:37Z"
    }
  ],
  "pagination": { "page": 1, "limit": 20, "total": 1, "pages": 1 }
}
```

- **All runs** are listed newest first. **Active** runs are those that are scheduled, queued, running or waiting for validation or approval, oldest first.
- `started_by_this_credential=true` shows only what this credential started. `batch_id` shows the runs that were started together.
- **One run** also has `output`, `packages_affected` and `items`. `items` holds the result for each update on Windows and macOS. On other systems it is empty: use `status`, `packages_affected` and `output`.
- **`preview`** says when a run would start: `run_at_iso`, `policy_name`, `patch_delay_type` and `agent_connected`.
- **`preflight`** says more: `pending_updates`, `security_updates`, `schedule`, `reboot`, `approval`, `active_run`, and in `can_patch` and `blocked` whether something stands in the way. `can_patch` looks at the host and at the owner's role, not at the scopes of the credential.

---

#### Starting Patch Runs {#integration-api-start-patch-runs}

| Endpoint | Required scope | What it does |
|----------|----------------|--------------|
| `POST /api/v1/api/hosts/:id/patching/dry_run` | `patching:dry_run` | Tries updates on a host. Installs nothing |
| `POST /api/v1/api/hosts/:id/patching/run` | `patching:run` | Starts a patch run on a host |
| `POST /api/v1/api/patching/runs` | `patching:run` | Starts a run on each of up to 500 hosts, as one batch |
| `POST /api/v1/api/patching/runs/:id/retry` | `patching:run` | Starts a run again that did not succeed |
| `POST /api/v1/api/patching/runs/:id/stop` | `patching:stop` | Stops a run that has not ended |

Give a credential that starts runs **Read** under **Patching** as well. Without it the script cannot see how a run ends. Read [Rules for Runs and Reboots](#integration-api-job-rules) before you create one.

```bash
curl -X POST -u "patchmon_ae_abc123:your_secret_here" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: web-server-01-2027-01-15" \
  -d '{"updates": "security"}' \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/patching/run
```

**Body of a dry run and a run:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `updates` | string | None, required | `all`, `security` or `packages`. `all` installs every pending update. `security` installs the pending security updates, at most 100 in one run |
| `package_names` | array of strings | None | Required with `packages`, up to 100 names. Not allowed with the others |

**More fields of a run:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `dry_run_id` | UUID | None | A dry run of this host that has passed. The run installs its updates. Send it instead of `updates` and `package_names`. Each dry run can be used once. Not for several hosts |
| `reboot_policy` | string | `never` | `never`, `if_required` or `always`. The last two also need the scope `reboot:run`, and an owner who may reboot hosts |
| `start` | string | `policy` | `policy` starts the run when the host's policy says under **Manual patch runs start**. `now` skips that time and starts the run at once. Neither waits for the maintenance window of an automatic schedule |
| `wait_for_approval` | boolean | `false` | `true` creates the run, but it starts only when somebody approves it in PatchMon |

**More fields for several hosts:**

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `host_ids` | array of UUIDs | None, required | 1 to 500 hosts |
| `max_concurrent` | integer | `5` | How many of the runs work at the same time, 1 to 50 |
| `stagger_seconds` | integer | `0` | Seconds between the starts of two hosts, 0 to 3600 |

A field that PatchMon does not know is refused with `400`, so a typing mistake never starts a run you did not mean.

A dry run with `"updates": "all"` works only on Windows and macOS. On other systems use `security` or `packages`.

**Response (202 Accepted):**

```json
{
  "run_id": "aa0e8400-e29b-41d4-a716-446655440005",
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "status": "queued",
  "run_at": "2027-01-15T09:15:00Z",
  "pending_approval": false,
  "warnings": [],
  "message": "Patch queued"
}
```

`202` means that the run exists, not that anything is installed. Read these fields before you go on:

| Field | What to do |
|-------|------------|
| `status` | `queued` starts as soon as the host can. `scheduled` starts at `run_at`. `pending_validation` is a dry run. `pending_approval` waits for a person |
| `pending_approval` | `true` means that nothing happens until somebody approves the run in PatchMon. `run_at` is `null`. Tell a person, and do not wait in a loop without an end |
| `warnings` | `more_security_updates`: more than 100 are pending, so start another run after this one. `snapshot_not_ready`: the host will be patched **without** the snapshot its policy asks for. Stop the run if you need the snapshot |

To see how the run goes, read `GET /api/v1/api/patching/runs/:id`. It has ended when `status` is one of these:

| `status` | Meaning |
|----------|---------|
| `completed` | The run has ended well |
| `failed`, `timed_out`, `agent_disconnected` | It did not. `error_message` says why |
| `cancelled` | Somebody or something stopped it, see `error_message` |
| `declined` | A person refused it, see `decline_reason` |
| `validated` | A dry run has passed. It can be used with `dry_run_id` |
| `approved` | The request was approved and a **new run** was created. For a dry run, `used_by_run_id` names it. Otherwise it is the run whose `validation_run_id` is this ID |

If the host is offline, its run waits until the agent is back. Set a limit of your own for how long a script waits.

**Several hosts.** The answer has the batch, the runs that were created and the hosts that were left out:

```json
{
  "batch_id": "ab0e8400-e29b-41d4-a716-446655440011",
  "max_concurrent": 5,
  "stagger_seconds": 0,
  "runs": [
    {
      "run_id": "aa0e8400-e29b-41d4-a716-446655440005",
      "host_id": "550e8400-e29b-41d4-a716-446655440000",
      "status": "queued",
      "run_at": "2027-01-15T09:15:00Z",
      "pending_approval": false,
      "warnings": [],
      "message": "Patch queued"
    }
  ],
  "skipped": [
    {
      "host_id": "551e8400-e29b-41d4-a716-446655440012",
      "error": "No security updates are pending on this host",
      "code": "nothing_to_install"
    }
  ]
}
```

- The answer is `202` even if **every** host was left out. Always look at `runs` and `skipped`.
- `error` and `code` in `skipped` are those of the table below. `server_error` means that PatchMon could not do it for this host: try that host again.
- If one of the hosts does not exist, or the credential does not reach it, the answer is `404` and **nothing** is started.
- `GET /api/v1/api/patching/runs?batch_id=...` lists the runs of the batch.

**Retry** works for a run that failed, timed out, lost its agent or was cancelled. The body is optional and has only `start`. The answer also has `retry_of`. The new run is a request of the credential's owner, whoever asked for the old one, and needs its own approval where the host's policy asks for one.

**Stop** has no body and returns `200` with `run_id`, `"status": "cancelled"` and `message`. A package manager that is already changing packages may still finish its work, see [Stopping a Running Patch](https://patchmon.net/docs/patchmon-admin-guide#stopping-a-running-patch) in the Admin Guide.

**Refusals.** `code` is for programs and `error` for people:

| HTTP Code | `code` | Meaning | What a script should do |
|-----------|--------|---------|-------------------------|
| 400 | None | A field is missing, wrong or unknown | Correct the request |
| 400 | `dry_run_not_possible` | This host cannot try all updates | Use `security` or `packages` |
| 402 | `host_read_only`, `host_license_refused` or `module_not_available` | The licence does not allow patching this host | Tell a person |
| 403 | `reboot_permission_required` | The run may reboot the host, and the credential or its owner may not | Send `reboot_policy` `never`, or give the credential **Reboot** under **Reboots** |
| 409 | `active_run` | A run or dry run is queued or at work on the host | Wait for it, then try again |
| 409 | `nothing_to_install` | No update is pending | Nothing. This is good news |
| 409 | `manual_start_unset` | The policy sets a delay or a fixed time without its value | Correct the policy, or send `"start": "now"` |
| 409 | `snapshot_not_ready` | The policy does not allow patching without a snapshot, and the host is not ready for one | Tell a person |
| 409 | `security_only_not_possible` | The host cannot install only security updates. `error` says why | Use `all` |
| 409 | `dry_run_not_usable` | The dry run has not passed or was used already | Start a new dry run |
| 409 | `approval_rule_changed` | The approval rule changed at this moment | Try again |
| 409 | `not_retryable` | The run has not ended, or ended well | Look at its `status` |
| 409 | `already_retried` | Somebody retried it. `run_id` names the new run | Follow that run |
| 409 | `policy_run` | A Host Policy started the run and starts the next one itself | Start a new run if you need one now |
| 409 | None, on stop | `Run already finished` | Nothing |

A dry run cannot be retried (`400`, `use_retry_validation`). Start a new one.

---

#### Reboot History {#integration-api-reboots}

**Endpoint:**

```
GET /api/v1/api/reboots
```

**Required Scope:** `reboot:get`

**Query Parameters:** `host_id`, `status` (`queued`, `sent`, `rebooting`, `completed`, `failed`, `refused`, `timed_out` or `cancelled`), `source` (`manual`, `patch_run` or `policy`), `page`, `limit`

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/reboots?source=policy"
```

**Response (200 OK), shortened:**

```json
{
  "reboots": [
    {
      "id": "bb0e8400-e29b-41d4-a716-446655440006",
      "host_id": "550e8400-e29b-41d4-a716-446655440000",
      "friendly_name": "web-server-01",
      "hostname": "web01.example.com",
      "status": "completed",
      "source": "policy",
      "reason": null,
      "patch_run_id": "aa0e8400-e29b-41d4-a716-446655440005",
      "requested_by": null,
      "sent_at": "2026-12-30T22:05:00Z",
      "completed_at": "2026-12-30T22:06:12Z",
      "error_message": null
    }
  ],
  "pagination": { "page": 1, "limit": 50, "total": 1, "pages": 1 }
}
```

---

#### Starting Reboots {#integration-api-start-reboots}

**Required Scope:** `reboot:run`

| Endpoint | Body |
|----------|------|
| `POST /api/v1/api/hosts/:id/reboot` | Optional, see below |
| `POST /api/v1/api/reboots/:id/cancel` | None |

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `delay_seconds` | integer | `0` | Seconds the host waits before it restarts, 0 to 3600 |
| `scheduled_at` | date and time | None | When to reboot, such as `2027-01-15T22:00:00Z`, in the next 30 days. Without it the reboot starts now |
| `reason` | string | None | Up to 500 characters. Shown in the reboot history |

```bash
curl -X POST -u "patchmon_ae_abc123:your_secret_here" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: reboot-web-server-01-2027-01-15" \
  -d '{"scheduled_at": "2027-01-15T22:00:00Z", "reason": "New kernel"}' \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/reboot
```

**Response (202 Accepted):**

```json
{
  "reboot_id": "bb0e8400-e29b-41d4-a716-446655440006",
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "status": "queued",
  "delay_seconds": 0,
  "scheduled_at": "2027-01-15T22:00:00Z",
  "message": "Reboot requested"
}
```

One request reboots one host. Follow the reboot with `GET /api/v1/api/reboots?host_id=HOST_UUID`, which needs `reboot:get`.

**Cancel** returns `200` with `reboot_id`, `status`, `cancel_requested` and `message`. A waiting reboot is cancelled at once, and `status` is `cancelled`. If the host already has the order, PatchMon asks its agent to stop it and `cancel_requested` is `true`. Look at the reboot again to see whether that came in time.

| HTTP Code | `code` | Meaning | What a script should do |
|-----------|--------|---------|-------------------------|
| 400 | None or `scheduled_at_in_past` | A value is wrong or unknown, or the time has passed | Correct the request |
| 402 | `host_read_only` | The host is read-only because the licence's host limit is exceeded | Tell a person |
| 409 | `active_run` | A patch run holds the host. This includes a stopped run whose package manager still works | Wait, then try again |
| 409 | `active_reboot` | A reboot is already queued or under way | Nothing, or cancel that one first |
| 409 | None, on cancel | The reboot has finished, or the agent is not connected | Look at the reboot |
| 422 | `reboot_not_permitted` | `policy.yaml` on the host forbids reboots | Do not try again. Change it on the host if that is wanted |
| 422 | `reboots_disabled` | Reboots are switched off for the whole server | Tell a person |
| 422 | `agent_update_required` | The host's agent is too old | Update the agent |
| 502 | None, on cancel | PatchMon could not reach the agent | Try again |

---

#### Rules for Runs and Reboots {#integration-api-job-rules}

**The same checks as by hand.** A run started with a credential gets the checks of a run that the credential's owner starts in PatchMon: the host's policy, its snapshot rule, the licence and approvals. As for every run started by hand, the maintenance window of an automatic schedule does not hold it back. Only `start` decides when it begins, and `"start": "now"` also skips the start time that the policy sets.

**The run belongs to the owner.** The owner of the credential is its requester. The run, the lists of runs and the page where a person approves it also show **Started by API credential** *name* **of** *owner*, in the API as `api_credential_id` and `api_credential_name`.

**A credential never approves.** There is no endpoint to approve or decline. A run that waits for approval always waits for a person, even if the owner is the only one who could approve it.

**A second approver.** If the host's policy asks for a second person, every run of the credential waits for approval, also with `"start": "now"`. The owner cannot approve it, because it is their own request. Dry runs do not need approval.

> **Do not share a credential that starts runs.** Every run counts as started by the owner, whoever used the credential. A credential that several people use therefore weakens the second approval. PatchMon knows only the owner of the credential, not who used it. Somebody who has the secret and may approve runs could start a run with the credential and then approve it with their own account. That would be one person, not two.

**Ending waiting jobs.** What happens to runs and reboots that the credential started and that have not begun:

| Change | Waiting runs and reboots |
|--------|--------------------------|
| You disable or delete the credential, or it expires | They do not start |
| You take away the scope they need: `patching:run`, `patching:dry_run` or `reboot:run`. A run that may reboot its host needs `reboot:run` as well | They do not start |
| The owner is disabled or deleted, becomes a client user, or their role loses the permission behind the scope | They do not start |
| The host is in none of the credential's host groups any more | They do not start |
| A person has approved the run | It starts, whatever has changed |

PatchMon looks at this when a job is due, and again after a snapshot, before the patch is sent. A job that may not start becomes `cancelled`, and `error_message` names the credential and the reason. The audit log has `api_credential_job_cancelled` with the same text. If you undo the change before the job is due, it starts.

A run that is already installing goes on, and so does a reboot that follows such a run. A request that still waits for approval stays in the list until a person approves or declines it.

---

#### Sending a Request Twice Safely {#integration-api-idempotency}

A connection can break after PatchMon has started a run and before you see the answer. Send an `Idempotency-Key` header, and you can send the same request again without starting the work twice. All endpoints under [Starting Patch Runs](#integration-api-start-patch-runs) and [Starting Reboots](#integration-api-start-reboots) accept it. The others ignore it.

- Use 1 to 200 characters, and a new key for each job, for example the host and the date. A retry of the same job sends the **same key** and **exactly the same body**.
- For 24 hours, PatchMon answers the same request with the first answer and the header `Idempotent-Replayed: true`. Nothing is started again.
- Only a good answer is kept. After a refusal, such as `409` with `active_run`, you can send the same key again.
- The key belongs to the credential and the endpoint. The same key with another host or another body is refused.
- While the first request is still at work, the second one waits up to 10 seconds for its answer.

| HTTP Code | `code` | Meaning | What to do |
|-----------|--------|---------|------------|
| 409 | `idempotency_key_in_use` | The first request is still at work | Send it again with the same key after the seconds in `Retry-After` |
| 409 | `idempotency_outcome_unknown` | The first request began more than 6 minutes ago and has no answer. It is over, but PatchMon does not know what it did | Look up what was started, as below. Then use a **new key** if the work is still needed |
| 409 | `idempotency_key_reused` | The key was used for another request | Use a new key |
| 400 | `idempotency_key_invalid` | The key is empty, too long or sent twice | Correct it |

**Looking up what was started.** With `patching:get`:

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/patching/runs?started_by_this_credential=true&host_id=HOST_UUID"
```

If you have the `batch_id` of several hosts, `?batch_id=...` lists its runs. For reboots, read `GET /api/v1/api/reboots?host_id=HOST_UUID` and compare `api_credential_id` or `api_credential_name`.

---

#### Compliance {#integration-api-compliance}

**Required Scope:** `compliance:get` to read, `compliance:scan` to start and cancel scans

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/compliance/summary` | None |
| `GET /api/v1/api/compliance/scans` | `host_id`, `status` (such as `completed`), `profile_id`, `profile_type` (such as `openscap`), `page`, `limit` |
| `GET /api/v1/api/compliance/scans/:id` | None |
| `GET /api/v1/api/compliance/scans/:id/results` | `status` (`pass`, `fail`, `warn`, `skip`, `notapplicable` or `error`), `severity`, `page`, `limit` |
| `GET /api/v1/api/compliance/rules` | `search` (part of the title or reference), `severity`, `profile_id`, `failing`, `page`, `limit` |
| `GET /api/v1/api/compliance/rules/:id` | None |
| `GET /api/v1/api/hosts/:id/compliance/trends` | `profile_type`, `page`, `limit` |
| `POST /api/v1/api/hosts/:id/compliance/scan` | Body, optional: `profile_type` (`all` unless you send another), `profile_id`, `fetch_remote_resources` (`true` or `false`) |
| `POST /api/v1/api/hosts/:id/compliance/cancel` | None |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/compliance/scans?status=completed&limit=20"
```

**Response (200 OK):**

```json
{
  "scans": [
    {
      "id": "cc0e8400-e29b-41d4-a716-446655440007",
      "host_id": "550e8400-e29b-41d4-a716-446655440000",
      "friendly_name": "web-server-01",
      "hostname": "web01.example.com",
      "profile_id": "dd0e8400-e29b-41d4-a716-446655440008",
      "profile_name": "CIS Level 1 Server",
      "profile_type": "openscap",
      "status": "completed",
      "score": 82.5,
      "total_rules": 240,
      "passed": 198,
      "failed": 42,
      "warnings": 0,
      "skipped": 0,
      "not_applicable": 0,
      "error_message": null,
      "started_at": "2026-12-30T02:00:00Z",
      "completed_at": "2026-12-30T02:04:10Z",
      "api_credential_id": null,
      "api_credential_name": null
    }
  ],
  "pagination": { "page": 1, "limit": 20, "total": 1, "pages": 1 }
}
```

- The **summary** counts the latest completed scan of each profile on each host: `hosts_total`, `hosts_enabled`, `hosts_scanned`, `passed`, `failed`, `warnings`, `skipped`, `not_applicable`, `average_score`, `last_scan_at`, and the same per profile in `profiles`.
- The summary and the rules are [large reads](#integration-api-rate-limits).
- A **result** has `rule_id`, `rule_ref`, `title`, `severity`, `section`, `status`, `finding`, `actual`, `expected` and `remediation`.
- **Rules** are those of the latest scans, with `hosts_passed`, `hosts_failed` and `hosts_warned`. One rule also has `description`, `rationale` and `remediation`.
- To get the latest scans together with your hosts, use `GET /api/v1/api/hosts?include=compliance`.

**Starting a scan** returns `202` with `host_id`, `job_id` and `message`, and with `agent_connected` if the credential also has `host:get`. If the host is offline, the scan waits about 30 minutes for its agent to connect, then it is dropped. A scan started through the API never changes the host.

| HTTP Code | Error | Description |
|-----------|-------|-------------|
| 400 | `Compliance scanning is disabled for this host` | Turn compliance on for the host first |
| 402 | with the code `host_read_only` | The host is read-only because the licence's host limit is exceeded |
| 409 | `A scan is already queued or running on this host. Cancel it to start another one at once.` | Wait for it, or cancel it |

A host runs one scan at a time, whoever started it. Of several requests at the same moment, one wins. If the agent stops during a scan, the scan ends as `failed` when the agent connects again (agent 2.2.0 or later). If a scan never ends, for example because its host stays switched off, it stops blocking others 45 minutes after it started. Cancel it to start another one sooner.

**Cancelling** returns `200` with `host_id`, `scans_cancelled` and `message`. The cancelled scan's `error_message` is then `Stopped by API credential "<name>"`.

---

#### Alerts {#integration-api-alerts}

**Required Scope:** `alert:get` to read, `alert:manage` to change

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/alerts` | `host_id`, `type` (such as `host_down`), `severity` (`informational`, `warning`, `error` or `critical`), `active`, `assigned`, `page`, `limit` |
| `GET /api/v1/api/alerts/counts` | None |
| `GET /api/v1/api/alerts/:id` | None |
| `GET /api/v1/api/alerts/:id/history` | `page`, `limit` |
| `POST /api/v1/api/alerts/:id/action` | Body: `action` (required), see below |
| `POST /api/v1/api/alerts/:id/assign` | Body, optional: `user_id`. Without it the alert goes to the owner of the credential |
| `POST /api/v1/api/alerts/:id/unassign` | None |

```bash
curl -X POST -u "patchmon_ae_abc123:your_secret_here" \
  -H "Content-Type: application/json" \
  -d '{"action": "acknowledged"}' \
  https://patchmon.example.com/api/v1/api/alerts/ALERT_UUID/action
```

**Response (200 OK):** the alert, with the same fields as in the list. Without `alert:get` only the [ID and the change](#integration-api-write-answers):

```json
{
  "id": "ee0e8400-e29b-41d4-a716-446655440009",
  "type": "host_down",
  "severity": "warning",
  "title": "Host down",
  "message": "web-server-01 has stopped reporting",
  "is_active": true,
  "host_id": "550e8400-e29b-41d4-a716-446655440000",
  "friendly_name": "web-server-01",
  "hostname": "web01.example.com",
  "assigned_to_user_id": null,
  "assigned_to": null,
  "resolved_at": null,
  "resolved_by": null,
  "last_action": "acknowledged",
  "created_at": "2026-12-31T08:40:00Z",
  "updated_at": "2026-12-31T08:52:00Z"
}
```

| `action` | What it does |
|----------|--------------|
| `resolved`, `done` | Closes the alert |
| `acknowledged`, `investigating`, `escalated`, `silenced`, `unsilenced` | Records the step and keeps the alert active. A closed alert becomes active again |

The list of alerts is a [large read](#integration-api-rate-limits), so a new alert can take up to 45 seconds to show in it. To watch for alerts, ask once a minute or use `GET /api/v1/api/alerts/counts`.

There is no endpoint that lists users. You find the ID of a user in `assigned_to_user_id` of an alert that is assigned to them. A user who does not exist or is not active is refused with `400`.

---

#### Docker {#integration-api-docker}

**Required Scope:** `docker:get` to read, `docker:check` to check for image updates

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/docker/hosts` | `page`, `limit` |
| `GET /api/v1/api/docker/containers` | `host_id`, `status` (such as `running`), `image_id`, `search` (part of the container or image name), `page`, `limit` |
| `GET /api/v1/api/docker/containers/:id` | None |
| `GET /api/v1/api/docker/images` | `search` (part of the repository), `source` (such as `docker-hub`), `update_available`, `page`, `limit` |
| `GET /api/v1/api/docker/images/:id` | None |
| `GET /api/v1/api/docker/networks` | `host_id`, `driver`, `search` (part of the name), `page`, `limit` |
| `GET /api/v1/api/docker/volumes` | `host_id`, `driver`, `search` (part of the name), `page`, `limit` |
| `POST /api/v1/api/docker/image_checks` | None |
| `POST /api/v1/api/hosts/:id/docker/image_check` | None |

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/docker/images?update_available=true"
```

**Response (200 OK):**

```json
{
  "images": [
    {
      "id": "ff0e8400-e29b-41d4-a716-446655440010",
      "repository": "nginx",
      "tag": "1.27",
      "image_id": "sha256:3b25b682ea82",
      "digest": "sha256:9d6b58feebd2",
      "size_bytes": 191998464,
      "source": "docker-hub",
      "hosts_count": 4,
      "containers_count": 5,
      "update_available": true,
      "created_at": "2026-11-20T14:02:00Z",
      "last_checked": "2026-12-31T06:00:00Z"
    }
  ],
  "pagination": { "page": 1, "limit": 50, "total": 1, "pages": 1 }
}
```

- One image also has `update_checks`, the result of the check on each host.
- The options of a volume are not in the answer, because they can hold a password.
- Checking **all** hosts returns `202` with `hosts_asked`, and with `hosts_offline` if the credential also has `docker:get`. Hosts that are offline are not asked.
- Checking **one** host returns `202` with `host_id` and `message`, `409` if its agent is not connected, or `400` if the Docker integration is turned off for the host.

---

#### Host Policies {#integration-api-policies}

**Required Scope:** `policy:get`

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/policies` | `page`, `limit` |
| `GET /api/v1/api/policies/:id` | None |
| `GET /api/v1/api/hosts/:id/effective_policy` | None |

A policy has `id`, `name`, `description`, `priority`, `is_default`, `settings`, `created_at` and `updated_at`. `settings` holds only what the policy sets itself. To see what applies to a host after the default policy, its groups and its override, read the effective policy:

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/effective_policy
```

**Response (200 OK), shortened:**

```json
{
  "schedule": { "trigger": "manual", "delay_minutes": null, "recurrence": null },
  "reboot": { "reboot_policy": "never" },
  "integrations": { "docker_enabled": true, "vuln_scanning_enabled": false },
  "approval": { "approver_must_differ": true },
  "sources": {
    "approval.approver_must_differ": {
      "kind": "group",
      "policy_name": "Production Linux",
      "group_name": "Production"
    }
  },
  "winning_policy": { "name": "Production Linux", "via": "group", "group_name": "Production" },
  "host_locks": { "allow_reboot": true }
}
```

`sources` says where each setting comes from. `host_locks` shows the `allow_` settings that the agent reported from the host's own `policy.yaml`. See [Host Policies](https://patchmon.net/docs/patchmon-admin-guide#host-policies) in the Admin Guide for what each setting does.

---

#### Vulnerabilities {#integration-api-vulnerabilities}

**Required Scope:** `vulnerability:get` to read, `vulnerability:scan` to start a scan

These endpoints need a licence with the Vulnerabilities module. Without it they answer `402 Payment Required`, here shortened:

```json
{
  "error": "module not available in your plan",
  "code": "module_not_available",
  "state": "unlicensed"
}
```

When the module's licence has run out and the module is read-only, reads still work. Starting a scan is then answered with `402` and `"state": "read_only"`.

| Endpoint | Parameters |
|----------|------------|
| `GET /api/v1/api/vulnerabilities/summary` | None |
| `GET /api/v1/api/vulnerabilities/cves` | `host_id`, `severity`, `fix_state`, `confirmed`, `search` (part of the CVE ID or summary), `known_exploited`, `fixable`, `page`, `limit` |
| `GET /api/v1/api/vulnerabilities/cves/:id` | None. The ID is the CVE ID, such as `CVE-2026-0001` |
| `GET /api/v1/api/vulnerabilities/cves/:id/hosts` | `fix_state`, `confirmed`, `page`, `limit` |
| `GET /api/v1/api/vulnerabilities/packages` | `search` (part of the name), `page`, `limit` |
| `GET /api/v1/api/vulnerabilities/hosts` | `host_id`, `scanned`, `page`, `limit` |
| `GET /api/v1/api/vulnerabilities/findings` | `host_id`, `kind` (`port`, `firewall`, `user`, `website`, `unmanaged` or `kernel`), `severity`, `page`, `limit` |
| `GET /api/v1/api/vulnerabilities/scans` | `host_id`, `status` (such as `completed`, `partial` or `failed`), `page`, `limit` |
| `GET /api/v1/api/hosts/:id/vulnerabilities` | `severity`, `fix_state`, `confirmed`, `page`, `limit` |
| `POST /api/v1/api/hosts/:id/vulnerabilities/scan` | None |

For CVEs, `severity` is `critical`, `high`, `medium`, `low` or `unknown`. `fix_state` is one of these:

| `fix_state` | Meaning |
|-------------|---------|
| `available` | A fix can be installed |
| `restart_required` | The fix is installed and needs a restart |
| `not_in_repositories` | A fixed version exists, but the host's repositories do not offer it |
| `none` | Nobody has published a fixed version |
| `unknown` | It is not known yet whether the host is offered a fix, or the distribution has not decided about one |

`confirmed` is `false` when the distribution lists the package as affected but has not published a fix or a decision. Such CVEs are not counted in `cves` and the severity counts; the summary, the hosts and the packages count them in `unconfirmed`.

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/vulnerabilities/cves?known_exploited=true&fixable=true"
```

**Response (200 OK), shortened, with an invented CVE:**

```json
{
  "cves": [
    {
      "id": "CVE-2026-0001",
      "severity": "critical",
      "cvss": 9.8,
      "epss": 0.92,
      "known_exploited": true,
      "known_ransomware": false,
      "has_exploit": true,
      "fix_state": "available",
      "confirmed": true,
      "exposed": true,
      "hosts_count": 6,
      "packages": ["openssl"],
      "summary": "Example summary"
    }
  ],
  "pagination": { "page": 1, "limit": 50, "total": 1, "pages": 1 }
}
```

- CVEs are listed worst first: known exploited ones, then by severity and CVSS score. A CVE has the fix state of the host where it is easiest to act on: `available` first, then `restart_required`, `not_in_repositories`, `unknown` and `none`, and last the ones that are not confirmed. `packages` holds up to 50 names, and `summary` at most 2,000 characters here.
- The summary, the list of CVEs and the list of packages are [large reads](#integration-api-rate-limits).
- The **hosts of a CVE** have one row for each affected package: `host_id`, `friendly_name`, `hostname`, `package`, `installed_version`, `fixed_version`, `candidate_version`, `fix_state`, `confirmed`, `first_seen` and `last_seen`, among others.
- The **hosts** list has `risk`, `cves`, `critical`, `high`, `medium`, `low`, `known_exploited`, `fixable`, `scanned`, `not_checked`, `last_scan_incomplete`, `last_scan_at` and `reboot_pending`, among others. The highest risk comes first.
- A host that has not been scanned has no CVEs in any list. Check `scanned` before you read an empty answer as good news. It is also `false`, with `not_checked` as `true`, when the CVE service could not check the host. `last_scan_incomplete` is `true` when the last scan left something out: the CVEs are then from an earlier scan, or some can be missing.
- In the summary, `hosts_scanned` counts only hosts that were checked. `hosts_not_checked` and `hosts_incomplete` count the others and those whose last scan was incomplete.
- `counts_incomplete` in the summary, the hosts and the packages is `true` when the counts are a lower limit, because the CVE service does not list every CVE of a package, or a scan could not check everything.
- `cut_lists` in the hosts list names those packages: `listed` is how many CVEs PatchMon shows, `total` how many the service knows, or `0` when it did not say. A kernel can have thousands. The list names up to 50 packages, and it can be empty while `counts_incomplete` is `true`, for example after the package was updated. So use `counts_incomplete` to see whether the CVEs of a host are complete.
- `not_checked_since` in the hosts list is the time of the last scan that brought good results, when the host could not be checked since or its results are more than a week old. Otherwise it is `null`, also for a host that never had a good scan: see `scanned` and `not_checked`.
- `fixable` counts CVEs whose update the host can install now. One that only needs a restart is not in it.

**Starting a scan** returns `202` with `host_id` and `message`. It counts towards the scan allowance of the licence, as **Scan now** does. If the scan cannot start, the answer is `409` with `error` and a `reason`:

| `reason` | Meaning |
|----------|---------|
| `offline` | The host's agent is not connected |
| `agent_update_required` | The host's agent is too old for a CVE scan |
| `unsupported_os` | CVE scans do not support this operating system |
| `policy_off` | CVE scanning is turned off in this host's policy |
| `policy_error` | The host's policy could not be checked |
| `host_limit` | The licence's limit of hosts with CVE scanning is reached |
| `daily_limit` | The host has had all of today's CVE scans |

---

#### Common Error Responses (All Endpoints)

**403 Forbidden**: The credential may not do this. `message` says why:
```json
{
  "error": "Access denied",
  "message": "This API key does not have permission to scan compliance"
}
```

**404 Not Found**: Host does not exist, or a credential that is limited to host groups does not reach it (for single-host endpoints):
```json
{
  "error": "Host not found"
}
```

**429 Too Many Requests**: Above a [rate limit](#integration-api-rate-limits). Wait for the seconds in `Retry-After`.

**503 Service Unavailable**: The server cannot reach its database, or cannot reach Redis for a request that changes something. Without Redis, nothing was changed. Wait for the seconds in `Retry-After`.

**500 Internal Server Error**: Unexpected server error:
```json
{
  "error": "Failed to fetch hosts"
}
```

See the [Troubleshooting](#integration-api-troubleshooting) section for authentication and permission errors.

---

### Usage Examples {#integration-api-usage-examples}

#### cURL Examples

##### List All Hosts

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts
```

##### List Hosts with Stats

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts?include=stats"
```

##### Filter by Host Group

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts?hostgroup=Production"
```

##### Filter by Host Group with Stats

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts?hostgroup=Production&include=stats"
```

##### Filter by Multiple Groups

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts?hostgroup=Production,Development"
```

##### Get Host Statistics

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/stats
```

##### Get Host System Information

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/system
```

##### Get All Packages for a Host

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/packages
```

##### Get Only Packages with Available Updates

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  "https://patchmon.example.com/api/v1/api/hosts/HOST_UUID/packages?updates_only=true"
```

##### Delete a Host

```bash
curl -X DELETE -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts/HOST_UUID
```

##### Pretty Print JSON Output

```bash
curl -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts | jq .
```

---

#### Python Examples

##### Using `requests` Library

```python
import requests
from requests.auth import HTTPBasicAuth

# API credentials
API_KEY = "patchmon_ae_abc123"
API_SECRET = "your_secret_here"
BASE_URL = "https://patchmon.example.com"

# Create session with authentication
session = requests.Session()
session.auth = HTTPBasicAuth(API_KEY, API_SECRET)

# List all hosts
response = session.get(f"{BASE_URL}/api/v1/api/hosts")

if response.status_code == 200:
    data = response.json()
    print(f"Total hosts: {data['total']}")

    for host in data['hosts']:
        groups = ', '.join([g['name'] for g in host['host_groups']])
        print(f"  {host['friendly_name']} ({host['ip']}) - Groups: {groups}")
else:
    print(f"Error: {response.status_code} - {response.json()}")
```

##### Filter by Host Group

```python
# Filter by group name (requests handles URL encoding automatically)
response = session.get(
    f"{BASE_URL}/api/v1/api/hosts",
    params={"hostgroup": "Production"}
)
```

##### List Hosts with Inline Stats

```python
# Get hosts with stats in a single request (more efficient than per-host /stats calls)
response = session.get(
    f"{BASE_URL}/api/v1/api/hosts",
    params={"include": "stats"}
)

if response.status_code == 200:
    data = response.json()
    for host in data['hosts']:
        print(f"{host['friendly_name']}: {host['updates_count']} updates, "
              f"{host['security_updates_count']} security, "
              f"{host['total_packages']} total packages")
```

##### Get Host Packages (Updates Only)

```python
# Get only packages that need updates for a specific host
response = session.get(
    f"{BASE_URL}/api/v1/api/hosts/{host_id}/packages",
    params={"updates_only": "true"}
)

if response.status_code == 200:
    data = response.json()
    print(f"Host: {data['host']['friendly_name']}")
    print(f"Packages needing updates: {data['total']}")
    for pkg in data['packages']:
        security = " [SECURITY]" if pkg['is_security_update'] else ""
        print(f"  {pkg['name']}: {pkg['current_version']} → {pkg['available_version']}{security}")
```

##### Get Host Details and Stats

```python
# First, get list of hosts
hosts_response = session.get(f"{BASE_URL}/api/v1/api/hosts")
hosts = hosts_response.json()['hosts']

# Then get stats for the first host
if hosts:
    host_id = hosts[0]['id']

    stats = session.get(f"{BASE_URL}/api/v1/api/hosts/{host_id}/stats").json()
    print(f"Installed: {stats['total_installed_packages']}")
    print(f"Outdated: {stats['outdated_packages']}")
    print(f"Security: {stats['security_updates']}")

    info = session.get(f"{BASE_URL}/api/v1/api/hosts/{host_id}/info").json()
    print(f"OS: {info['os_type']} {info['os_version']}")
    print(f"Agent: {info['agent_version']}")
```

##### Delete a Host

```python
# Delete a host by UUID (requires host:delete scope)
host_id = "550e8400-e29b-41d4-a716-446655440000"
response = session.delete(f"{BASE_URL}/api/v1/api/hosts/{host_id}")

if response.status_code == 200:
    data = response.json()
    print(f"Deleted: {data['deleted']['friendly_name']} ({data['deleted']['hostname']})")
else:
    print(f"Error: {response.status_code} - {response.json()}")
```

##### Error Handling

```python
def get_hosts(hostgroup=None):
    """Get hosts with error handling."""
    try:
        params = {"hostgroup": hostgroup} if hostgroup else {}
        response = session.get(
            f"{BASE_URL}/api/v1/api/hosts",
            params=params,
            timeout=30
        )
        response.raise_for_status()
        return response.json()

    except requests.exceptions.HTTPError as e:
        if e.response.status_code == 401:
            print("Authentication failed - check credentials")
        elif e.response.status_code == 403:
            print("Access denied - insufficient permissions")
        else:
            print(f"HTTP error: {e}")
        return None

    except requests.exceptions.Timeout:
        print("Request timed out")
        return None

    except requests.exceptions.RequestException as e:
        print(f"Request failed: {e}")
        return None
```

##### Generate Ansible Inventory

```python
import json
import requests
from requests.auth import HTTPBasicAuth

API_KEY = "patchmon_ae_abc123"
API_SECRET = "your_secret_here"
BASE_URL = "https://patchmon.example.com"

def generate_ansible_inventory():
    """Generate Ansible inventory from PatchMon hosts."""
    auth = HTTPBasicAuth(API_KEY, API_SECRET)
    response = requests.get(f"{BASE_URL}/api/v1/api/hosts", auth=auth, timeout=30)

    if response.status_code != 200:
        print(f"Error fetching hosts: {response.status_code}")
        return

    data = response.json()

    inventory = {
        "_meta": {"hostvars": {}},
        "all": {"hosts": [], "children": []}
    }

    for host in data['hosts']:
        hostname = host['friendly_name']
        inventory["all"]["hosts"].append(hostname)

        inventory["_meta"]["hostvars"][hostname] = {
            "ansible_host": host['ip'],
            "patchmon_id": host['id'],
            "patchmon_hostname": host['hostname']
        }

        for group in host['host_groups']:
            group_name = group['name'].lower().replace(' ', '_')

            if group_name not in inventory:
                inventory[group_name] = {"hosts": [], "vars": {}}
                inventory["all"]["children"].append(group_name)

            inventory[group_name]["hosts"].append(hostname)

    print(json.dumps(inventory, indent=2))

if __name__ == "__main__":
    generate_ansible_inventory()
```

---

#### JavaScript/Node.js Examples

##### Using Native `fetch` (Node.js 18+)

```javascript
const API_KEY = 'patchmon_ae_abc123';
const API_SECRET = 'your_secret_here';
const BASE_URL = 'https://patchmon.example.com';

const authHeader = 'Basic ' + Buffer.from(`${API_KEY}:${API_SECRET}`).toString('base64');

async function getHosts(hostgroup = null) {
  const url = new URL('/api/v1/api/hosts', BASE_URL);
  if (hostgroup) {
    url.searchParams.append('hostgroup', hostgroup);
  }

  const response = await fetch(url, {
    headers: {
      'Authorization': authHeader,
      'Content-Type': 'application/json'
    }
  });

  if (!response.ok) {
    const error = await response.json();
    throw new Error(`HTTP ${response.status}: ${error.error}`);
  }

  return await response.json();
}

// List all hosts
getHosts()
  .then(data => {
    console.log(`Total: ${data.total}`);
    data.hosts.forEach(host => {
      console.log(`${host.friendly_name}: ${host.ip}`);
    });
  })
  .catch(error => console.error('Error:', error.message));
```

---

#### Ansible Dynamic Inventory {#ansible-dynamic-inventory-script}

Save this as `patchmon_inventory.py` and make it executable (`chmod +x`):

```python
#!/usr/bin/env python3
"""
PatchMon Dynamic Inventory Script for Ansible.
Usage: ansible-playbook -i patchmon_inventory.py playbook.yml
"""

import json
import os
import sys
import requests
from requests.auth import HTTPBasicAuth

API_KEY = os.environ.get('PATCHMON_API_KEY')
API_SECRET = os.environ.get('PATCHMON_API_SECRET')
BASE_URL = os.environ.get('PATCHMON_URL', 'https://patchmon.example.com')

if not API_KEY or not API_SECRET:
    print("Error: PATCHMON_API_KEY and PATCHMON_API_SECRET must be set", file=sys.stderr)
    sys.exit(1)

def get_inventory():
    auth = HTTPBasicAuth(API_KEY, API_SECRET)
    try:
        response = requests.get(f"{BASE_URL}/api/v1/api/hosts", auth=auth, timeout=30)
        response.raise_for_status()
        return response.json()
    except requests.exceptions.RequestException as e:
        print(f"Error fetching inventory: {e}", file=sys.stderr)
        sys.exit(1)

def build_ansible_inventory(patchmon_data):
    inventory = {
        "_meta": {"hostvars": {}},
        "all": {"hosts": []}
    }
    groups = {}

    for host in patchmon_data['hosts']:
        hostname = host['friendly_name']
        inventory["all"]["hosts"].append(hostname)

        inventory["_meta"]["hostvars"][hostname] = {
            "ansible_host": host['ip'],
            "patchmon_id": host['id'],
            "patchmon_hostname": host['hostname']
        }

        for group in host['host_groups']:
            group_name = group['name'].lower().replace(' ', '_').replace('-', '_')
            if group_name not in groups:
                groups[group_name] = {
                    "hosts": [],
                    "vars": {"patchmon_group_id": group['id']}
                }
            groups[group_name]["hosts"].append(hostname)

    inventory.update(groups)
    return inventory

def main():
    if len(sys.argv) == 2 and sys.argv[1] == '--list':
        patchmon_data = get_inventory()
        inventory = build_ansible_inventory(patchmon_data)
        print(json.dumps(inventory, indent=2))
    elif len(sys.argv) == 3 and sys.argv[1] == '--host':
        print(json.dumps({}))
    else:
        print("Usage: patchmon_inventory.py --list", file=sys.stderr)
        sys.exit(1)

if __name__ == '__main__':
    main()
```

**Usage:**

```bash
export PATCHMON_API_KEY="patchmon_ae_abc123"
export PATCHMON_API_SECRET="your_secret_here"
export PATCHMON_URL="https://patchmon.example.com"

# Test inventory
./patchmon_inventory.py --list

# Use with ansible
ansible-playbook -i patchmon_inventory.py playbook.yml
ansible -i patchmon_inventory.py all -m ping
```

#### Practical Examples {#integration-api-practical-examples}

The shell examples use these variables and need [`jq`](https://jqlang.org):

```bash
export PATCHMON_URL="https://patchmon.example.com"
export PATCHMON_API_KEY="patchmon_ae_abc123"
export PATCHMON_API_SECRET="your_secret_here"
```

##### Ansible Inventory for Some Host Groups {#integration-api-example-ansible}

Give a team an inventory that holds only its own hosts.

1. Create a credential with **Read** under **Hosts**. Under **Hosts it can reach**, choose **Only these host groups** and pick the team's groups, for example `production`.
2. Use the credential in the [Ansible inventory plugin](#ansible-dynamic-inventory), with the usual `api_url`.
3. Run a playbook against the group:

```bash
ansible-playbook -i patchmon_inventory.yml playbook.yml --limit production
```

The credential returns only hosts in these groups, and names no other group. Someone who changes the `api_url` or removes a filter does not see more. To check what it reaches:

```bash
curl -s -u "$PATCHMON_API_KEY:$PATCHMON_API_SECRET" "$PATCHMON_URL/api/v1/api/hosts" \
  | jq -r '.hosts[] | [.friendly_name, ([.host_groups[].name] | join(" "))] | @tsv'
```

##### Compliance Export to CSV {#integration-api-example-compliance}

Permissions: **Read** under **Hosts** and under **Compliance**. The first command writes the latest score of each profile on each host:

```bash
curl -s -u "$PATCHMON_API_KEY:$PATCHMON_API_SECRET" \
  "$PATCHMON_URL/api/v1/api/hosts?include=compliance" \
  | jq -r '["host","profile","score","passed","failed","scanned_at"],
      (.hosts[] | .friendly_name as $host | .compliance.latest_scans[]
        | [$host, .profile_name, .score, .passed, .failed, .completed_at])
      | @csv' > compliance.csv
```

A host without a completed scan has no line in the file. To list the rules that fail on your hosts, with the number of hosts, save this as `failed_rules.py`:

```python
import csv
import os
import sys

import requests

BASE = os.environ["PATCHMON_URL"] + "/api/v1/api"
session = requests.Session()
session.auth = (os.environ["PATCHMON_API_KEY"], os.environ["PATCHMON_API_SECRET"])


def pages(path, key, **params):
    """Yield every row of a list, page by page."""
    page = 1
    while True:
        response = session.get(f"{BASE}{path}", params={**params, "page": page, "limit": 200}, timeout=30)
        response.raise_for_status()
        data = response.json()
        yield from data[key]
        if page >= data["pagination"]["pages"]:
            return
        page += 1


out = csv.writer(sys.stdout)
out.writerow(["rule", "title", "severity", "profile", "hosts_failed"])
for rule in pages("/compliance/rules", "rules", failing="true"):
    out.writerow([rule["rule_ref"], rule["title"], rule["severity"], rule["profile_name"], rule["hosts_failed"]])
```

```bash
python3 failed_rules.py > failed_rules.csv
```

##### CVE Report {#integration-api-example-cve}

Permission: **Read** under **Vulnerabilities**, which needs the module. This script lists the CVEs that are known to be exploited and can be fixed now, with the hosts and packages. Save it as `cve_report.py`:

```python
import os
import sys

import requests

BASE = os.environ["PATCHMON_URL"] + "/api/v1/api"
session = requests.Session()
session.auth = (os.environ["PATCHMON_API_KEY"], os.environ["PATCHMON_API_SECRET"])


def get(path, **params):
    response = session.get(f"{BASE}{path}", params=params, timeout=30)
    if response.status_code == 402:
        sys.exit("The licence does not include the Vulnerabilities module.")
    response.raise_for_status()
    return response.json()


def pages(path, key, **params):
    """Yield every row of a list, page by page."""
    page = 1
    while True:
        data = get(path, page=page, limit=200, **params)
        yield from data[key]
        if page >= data["pagination"]["pages"]:
            return
        page += 1


summary = get("/vulnerabilities/summary")
print(f"{summary['hosts_scanned']} of {summary['hosts_total']} hosts scanned")

for cve in pages("/vulnerabilities/cves", "cves", known_exploited="true", fixable="true"):
    print(f"\n{cve['id']}  {cve['severity']}  CVSS {cve['cvss']}")
    for row in pages(f"/vulnerabilities/cves/{cve['id']}/hosts", "hosts", fix_state="available"):
        print(f"  {row['friendly_name']}: {row['package']} {row['installed_version']}, update to {row['candidate_version']}")
```

```bash
python3 cve_report.py
```

The first line matters: hosts that were never scanned are missing from the report. When `counts_incomplete` in the summary is `true`, there are more CVEs than the report lists.

##### Patching a Host With a Dry Run First {#integration-api-example-patch}

Permissions: **Read**, **Dry run** and **Run** under **Patching**. This script tries the pending security updates on one host, waits for the result, installs exactly what it tried, and waits until the run has ended. Save it as `patch_host.py`:

```python
import os
import sys
import time

import requests

BASE = os.environ["PATCHMON_URL"] + "/api/v1/api"
session = requests.Session()
session.auth = (os.environ["PATCHMON_API_KEY"], os.environ["PATCHMON_API_SECRET"])

POLL_SECONDS = float(os.environ.get("POLL_SECONDS", "20"))
WAIT_SECONDS = float(os.environ.get("WAIT_SECONDS", "7200"))
ENDED = {"completed", "failed", "timed_out", "agent_disconnected", "cancelled", "declined", "validated", "approved"}


def send(method, path, **kwargs):
    """Send a request, and send the same one again when that is safe."""
    for attempt in range(10):
        try:
            response = session.request(method, BASE + path, timeout=60, **kwargs)
        except (requests.ConnectionError, requests.Timeout):
            time.sleep(POLL_SECONDS)
            continue
        busy = response.status_code == 409 and response.json().get("code") == "idempotency_key_in_use"
        if response.status_code not in (429, 503) and not busy:
            return response
        time.sleep(int(response.headers.get("Retry-After", "10")))
    sys.exit("PatchMon did not answer. Look at the runs of this credential before you try again.")


def start(path, body, key):
    response = send("POST", path, json=body, headers={"Idempotency-Key": key})
    answer = response.json()
    if answer.get("code") == "nothing_to_install":
        print("Nothing to install.")
        sys.exit(0)
    if response.status_code != 202:
        sys.exit(f"Refused: {answer.get('code', response.status_code)}: {answer.get('message') or answer.get('error')}")
    for warning in answer["warnings"]:
        print("Warning:", warning["message"])
    return answer


def wait_for(run_id):
    """Return the run once it has ended."""
    until = time.monotonic() + WAIT_SECONDS
    while time.monotonic() < until:
        response = send("GET", f"/patching/runs/{run_id}")
        response.raise_for_status()
        run = response.json()
        if run["status"] in ENDED:
            return run
        time.sleep(POLL_SECONDS)
    sys.exit(f"Run {run_id} has not ended in time. It may still go on.")


host, job = sys.argv[1], sys.argv[2]

dry_run = wait_for(start(f"/hosts/{host}/patching/dry_run", {"updates": "security"}, f"{job}-dry-run")["run_id"])
if dry_run["status"] not in ("validated", "approved"):
    sys.exit(f"The dry run ended as {dry_run['status']}: {dry_run['error_message']}")
print("The dry run has passed:", ", ".join(dry_run["package_names"] or []))

answer = start(f"/hosts/{host}/patching/run", {"dry_run_id": dry_run["id"]}, f"{job}-run")
if answer["pending_approval"]:
    print(f"Run {answer['run_id']} waits for approval in PatchMon: {answer['message']}")
    sys.exit(3)

run = wait_for(answer["run_id"])
print(f"Run {run['id']} ended as {run['status']}", run["error_message"] or "")
sys.exit(0 if run["status"] == "completed" else 1)
```

The second argument names the job. Use the same name when you start the script again after a break, and a new one for the next job:

```bash
python3 patch_host.py 550e8400-e29b-41d4-a716-446655440000 "web-server-01-$(date +%F)"
```

- If the script or the network stops half-way, run the same command again within 24 hours. It finds the dry run and the run it started, and goes on from there. That is why a dry run with the status `approved` is accepted: this job has used it already.
- A run that waits for approval ends the script with the code 3. Nothing is installed until a person approves it.
- The host is not rebooted. To allow that, add `"reboot_policy": "if_required"` to the body of the run, and give the credential **Reboot** under **Reboots**.

##### Creating a Host From a Script {#integration-api-example-create-host}

Permission: **Create** under **Hosts**. Run this where you create the machine. Replace the group ID with one of yours, from `GET /api/v1/api/host_groups` or the list of hosts.

```bash
#!/usr/bin/env bash
set -euo pipefail

answer=$(curl -sS --fail-with-body -X POST -u "$PATCHMON_API_KEY:$PATCHMON_API_SECRET" \
  -H "Content-Type: application/json" \
  -d '{"friendly_name": "web-server-02", "host_group_ids": ["660e8400-e29b-41d4-a716-446655440001"], "expected_platform": "linux"}' \
  "$PATCHMON_URL/api/v1/api/hosts")

echo "Host: $(jq -r .host.id <<<"$answer")"
api_id=$(jq -r .enrolment.api_id <<<"$answer")
api_key=$(jq -r .enrolment.api_key <<<"$answer")
```

Then install the agent on the new machine with these two values:

```bash
curl -s "https://patchmon.example.com/api/v1/hosts/install" \
  -H "X-API-ID: <api_id>" \
  -H "X-API-KEY: <api_key>" | sudo env PATCHMON_ALLOW_REBOOT=0 sh
```

With `PATCHMON_ALLOW_REBOOT=0` PatchMon cannot reboot the host. Use `1` to allow it. Keep `api_key` out of logs: PatchMon does not show it again. Commands for other operating systems are in [Installing the PatchMon Agent](https://patchmon.net/docs/patchmon-operator-guide#installing-the-patchmon-agent).

Each run creates another host, even with the same name. If a run fails after the first step, delete the host before you try again.

---

### Exporting Hosts to Checkmk {#checkmk-csv-export}

PatchMon can write your host list to a CSV file that Checkmk imports. This needs no API credential. Your role needs `can_manage_settings` and `can_view_hosts`.

1. Go to **Settings → API integrations** and open the **Checkmk** tab.
2. Leave **Add additional fields** off for a file with four columns: host name, IP address, alias and agent. Turn it on for all the columns Checkmk can import. PatchMon fills only the host name, alias, IP address and agent; the other columns are empty for you to fill in.
3. Click **Export CSV**. The browser saves `checkmk_hosts_export_<date>.csv`, with semicolons between the columns.
4. In Checkmk, import the file under **Setup > Hosts > Import hosts via CSV file**.

The alias is the host's friendly name in PatchMon. The agent column is `cmk-agent` for every host, so change it for hosts without the Checkmk agent. The file is a copy of the list at that moment: export again after you add hosts. One file holds at most 5,000 hosts.

---

### Security Best Practices {#integration-api-security}

#### Credential Management

**Do:**
- Store credentials in a password manager or secrets vault (e.g. HashiCorp Vault, AWS Secrets Manager)
- Use environment variables for automation scripts
- Set expiration dates (recommended: 90 days)
- Grant only the minimum permissions needed (principle of least privilege)
- Limit a credential to host groups if it does not need every host, above all when it can write
- Do not share a credential that starts patch runs between several people, and never with people who approve runs, see [Rules for runs and reboots](#integration-api-job-rules)
- Create credentials for scripts with an account made for that purpose, whose role has only the permissions the script needs
- Rotate credentials regularly and delete old ones after migration

**Don't:**
- Hard-code credentials in source code
- Commit credentials to version control
- Share credentials via email or chat
- Store credentials in plain-text files

#### IP Restrictions

Restrict credentials to known IP addresses whenever possible:

```
Allowed IPs: 192.168.1.100, 10.0.0.0/24
```

For dynamic IPs, consider using a VPN with a static exit IP, a cloud NAT gateway, or a proxy server.

#### Network Security

- **Always use HTTPS** in production environments
- **Verify SSL certificates**: only disable verification (`-k`) for development/testing
- **Use firewall rules** to restrict PatchMon API access at the network level

#### Monitoring & Auditing

- Check "Last Used" timestamps regularly in the Integrations settings page
- Look for `api_credential_write` in the `audit_logs` table to see what credentials changed, and for `api_credential_changed` to see who changed a credential, see [Audit log](#integration-api-audit-log)
- Investigate credentials that have not been used in 30+ days
- Review all active credentials monthly
- Remove credentials for decommissioned systems
- When someone leaves, disable or delete the credentials they created

#### If Credentials Are Compromised

1. **Immediately disable** the credential in PatchMon UI (Settings → API integrations → Scoped credentials → **Disable**). Runs and reboots it started that have not begun do not start, except runs that a person approved
2. **Review the "Last Used" timestamp** to understand the window of exposure
3. **Check server logs** for any unauthorised access, and the `audit_logs` table for changes made with the credential
4. **Create new credentials** with a different scope if needed
5. **Delete the compromised credential** after verification
6. **Notify your security team** if sensitive data may have been accessed

---

### Troubleshooting {#integration-api-troubleshooting}

#### Error Reference

| Error Message | HTTP Code | Cause | Solution |
|---------------|-----------|-------|----------|
| `Missing or invalid authorization header` | 401 | No `Authorization` header, or it doesn't start with `Basic ` | Use `-u key:secret` with cURL, or set `Authorization: Basic <base64>` header |
| `Invalid credentials format` | 401 | Base64-decoded value doesn't contain a colon separator | Check format is `key:secret` and ensure no extra characters |
| `Invalid API key or secret` | 401 | The token key does not exist, or the secret is wrong. | Verify the credential exists in Settings → API integrations → Scoped credentials, and check the secret. If you no longer have it, create a new credential (secrets cannot be retrieved) |
| `API key is disabled` | 401 | Credential has been manually deactivated | Re-enable in Settings → API integrations → Scoped credentials, or create a new credential |
| `API key has expired` | 401 | The expiration date has passed | Create a new credential to replace the expired one |
| `Invalid API key type` | 401 | The credential's `integration_type` is not `"api"` | Create the credential under **Scoped credentials** |
| `IP address not allowed` | 403 | Client IP is not in the credential's `allowed_ip_ranges` | Add your IP: `curl https://ifconfig.me` to find it |
| `Access denied`, with the message `This API key does not have permission to {action} {resource}` | 403 | Credential is missing the required scope | Edit the credential and add the required permission |
| `Access denied`, with the message `This API key does not have access to {resource}` | 403 | The resource is not included in the credential's scopes at all | Edit the credential's scopes to include the resource |
| `Access denied`, with the message `The owner of this API key no longer has the permission ...` | 403 | The role of the user who created the credential lost this permission | Give the role the permission, or create the credential with another account |
| `Access denied`, with the message `The owner of this API key is not active` or `... does not exist any more` | 403 | The user who created the credential was disabled or deleted | Create a new credential with an active account |
| `Access denied`, with the message `This API key is limited to host groups and cannot be used for this` | 403 | The endpoint is not for a credential with a host group limit | Use a credential that reaches all hosts |
| `Access denied`, with the message `This API key is limited to other host groups` | 403 | The request names a host group outside the credential's groups | Send only groups the credential reaches |
| `module not available in your plan` | 402 | The licence does not include the Vulnerabilities module, or it is read-only | Check **Settings → Licence** |
| `Invalid value for ...` | 400 | A query parameter has a value it does not accept | See the parameters of the endpoint |
| `The query holds characters that are not valid text`, or the same for the path or the request body | 400 | A broken `%` sequence, a plain `;`, or bytes that are not UTF-8 | [Encode the values](#integration-api-pages) |
| `Too many requests. Try again later.` | 429 | Above a [rate limit](#integration-api-rate-limits), or too many failed sign-ins from this address | Wait for the seconds in `Retry-After`. Check for a script that uses an old secret |
| An `error` with a `code`, from a request that starts or stops work | 402, 403, 409 or 422 | The host, its policy, the licence or the credential does not allow it now | See the tables under [Starting Patch Runs](#integration-api-start-patch-runs), [Starting Reboots](#integration-api-start-reboots) and [Sending a Request Twice Safely](#integration-api-idempotency) |
| `Rate limit exceeded` | 429 | The credential has created its hosts for today | Wait until midnight UTC, or raise **Max Hosts Per Day** |
| `Host not found` | 404 | The host UUID does not exist, or the credential is limited to host groups that do not hold the host | Verify the UUID from the list hosts endpoint |
| `Invalid host ID format` | 400 | The host ID is not a valid UUID (DELETE endpoint) | Ensure the ID is a valid UUID format |
| `Failed to delete host` | 500 | Unexpected error during host deletion | Check PatchMon server logs for details |
| `Failed to fetch hosts` | 500 | Unexpected server error | Check PatchMon server logs for details |
| `Temporarily unavailable, try again shortly` | 503 | The server cannot reach its database, or cannot reach Redis and the request would change something | Wait for the seconds in `Retry-After`, then try again; check the PatchMon server logs |

#### Debug Tips

**cURL verbose mode:**
```bash
curl -v -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts
```

**Python debug logging:**
```python
import logging
logging.basicConfig(level=logging.DEBUG)
requests_log = logging.getLogger("requests.packages.urllib3")
requests_log.setLevel(logging.DEBUG)
requests_log.propagate = True
```

#### Common Issues

##### Empty hosts array

- Verify hosts exist in PatchMon UI → Hosts page
- Check **Hosts it can reach** on the credential: a credential that is limited to host groups returns only their hosts, and none if all its groups were deleted
- Check the `hostgroup` filter spelling matches exactly (case-sensitive)
- Try listing all hosts without filters first to confirm API access works

##### Connection timeouts

```bash
# Test basic connectivity
ping patchmon.example.com
curl -i https://patchmon.example.com/health
```

##### SSL certificate errors

For development/testing with self-signed certificates:
```bash
curl -k -u "patchmon_ae_abc123:your_secret_here" \
  https://patchmon.example.com/api/v1/api/hosts
```

For production, install a valid SSL certificate (e.g. Let's Encrypt).

#### Getting Help

If issues persist:

1. Check PatchMon server logs for detailed error information
2. Use the built-in [Swagger UI](#interactive-api-reference-swagger) to test endpoints interactively
3. Search or create an issue at [github.com/PatchMon/PatchMon](https://github.com/PatchMon/PatchMon/issues)
4. Join the PatchMon community on [Discord](https://patchmon.net/discord)


### Compliance fields of `PATCH /settings` {#compliance-settings-fields}

`default_compliance_mode` (`disabled`, `on-demand` or `enabled`) and `compliance_scan_interval` (60 to 10080 minutes) moved into host policies (see **Host Policies** in the admin guide). `PATCH /api/v1/settings` still accepts both and writes them to the **Default** policy. What is different from before:

- **It reaches existing hosts.** Before, a new default mode applied only to hosts that enrolled later. Now it also applies to every existing host that takes its compliance mode from the Default policy, once you **Apply** the pending changes. Hosts with a mode in their own override, or from another policy, are not affected.
- **It needs `can_manage_hosts`** as well as `can_manage_settings` when a value changes. Without it the whole request is refused with 403 `integrations_permission_required`, and nothing is saved. A field counts as changed only when it differs from what `GET` returns, so sending the whole settings object back changes nothing.
- **An unknown mode is refused** with 400. An interval outside the limits is ignored, as before.
- **It is audited** as `policy_updated`, naming the Default policy, with its settings before and after.

`GET /api/v1/settings` returns the values of the Default policy, or `on-demand` and 1440 where it sets none. New integrations should use `PUT /api/v1/policies/{id}` with `integrations.compliance_mode` (`off`, `on_demand`, `scheduled`) and `integrations.compliance_scan_interval_minutes`.

---

## Chapter 8: Connecting AI Assistants (MCP) {#connecting-ai-assistants-mcp}

PatchMon has a Model Context Protocol (MCP) endpoint, so AI assistants such as Claude, Claude Code and other MCP clients can read your host and package inventory, patch runs and how each host is patched and, if an administrator allows it, install selected updates. Each assistant acts as the PatchMon user who approved it, with that user's current permissions.

AI assistant access is included in every edition of PatchMon, with no licence needed. It is off by default; each instance turns it on in **Settings → AI assistants (MCP)**.

### Before You Start {#mcp-before-you-start}

- The server operator has set `MCP_ENABLED=true`, `MCP_ISSUER_URL` and `MCP_SECRET` (Operator Guide, *Environment Variables Reference*, *AI Assistant Access (MCP)*).
- An administrator has switched on **Allow AI assistants** in **Settings → AI assistants (MCP)**, and **Allow patching from AI assistants** if assistants should install updates (Admin Guide, *AI Assistant Access (MCP)*).
- You have the MCP URL from that page. It is your PatchMon address followed by `/mcp`, for example `https://patchmon.example.com/mcp`.
- You have a PatchMon account. Users who still have to change their password or set up two-factor authentication must do that first.

Every client below follows the same pattern: you give it the MCP URL, it opens PatchMon in your browser, you sign in if needed, and PatchMon shows an approval page listing the application, your account, the permissions requested and the address the access is sent to. Click **Allow access** to connect, or **Cancel** to refuse. Permissions your role does not allow are listed as not included and left out.

### Connecting Claude {#mcp-connecting-claude}

Claude (claude.ai, Claude Desktop and the mobile apps) adds PatchMon as a custom connector:

1. In Claude, open **Customize → Connectors**, click **+ Add**, then **Add custom connector**. On a Team or Enterprise plan, an organisation owner adds the connector under **Organization settings → Connectors** first, and members then click **Connect** on it.
2. Paste the MCP URL and add the connector.
3. Claude opens PatchMon in your browser. Sign in and click **Allow access**.

Claude connects to custom connectors from Anthropic's cloud, not from your device, so PatchMon must be reachable from the internet over HTTPS at the MCP URL. Claude identifies itself with a client metadata document. PatchMon trusts Claude's two documents by default, `https://claude.ai/oauth/claude-code-client-metadata` and `https://claude.ai/oauth/mcp-oauth-client-metadata` (`MCP_CIMD_TRUSTED_PREFIXES`), so no client registration is needed. The approval page shows that document's URL.

If the PatchMon server cannot reach `claude.ai`, register a client first (see [Registering a client manually](#mcp-registering-a-client-manually)) and choose **Claude (claude.ai and desktop)**, which fills in the redirect URI `https://claude.ai/api/mcp/auth_callback`. When you add the connector, choose **OAuth** as the sign-in method, then **Your own OAuth client** (Claude may call it **Use your own OAuth client**), enter that client ID and leave the client secret empty.

See Anthropic's [custom connectors guide](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp) for the current menus and plan availability.

### Connecting Claude Code {#mcp-connecting-claude-code}

Claude Code connects from your own computer, so a PatchMon server on your private network works.

```bash
claude mcp add --transport http patchmon https://patchmon.example.com/mcp
```

Then start Claude Code, run `/mcp`, choose **patchmon** and authenticate. Claude Code opens PatchMon in your browser; sign in and click **Allow access**. `claude mcp login patchmon` does the same from the shell.

The first time Claude Code connects, the PatchMon server fetches Claude's client metadata document from `claude.ai` over HTTPS. It connects directly and does not use an outbound proxy. If your server cannot reach `claude.ai` that way, for example because it has no internet access, the browser shows **PatchMon could not check this application** (error code `invalid_client`).

Either let the server reach `claude.ai` directly over HTTPS (port 443), or register Claude Code manually. A failed fetch is remembered for 5 minutes, so wait that long before you try again. For a server without internet access, manual registration is the way to connect Claude Code: nothing is fetched for a registered client. Register it (see [Registering a client manually](#mcp-registering-a-client-manually)) with the redirect URI `http://localhost:8080/callback`, which is what choosing **Claude Code** in the form fills in. Then remove the entry you added above and add the server again with that client ID and port; the web UI shows this command after you register the client:

```bash
claude mcp remove patchmon
claude mcp add --transport http --client-id claude-code --callback-port 8080 patchmon https://patchmon.example.com/mcp
```

See the [Claude Code MCP documentation](https://code.claude.com/docs/en/mcp) for the current options.

### Connecting Other MCP Clients {#mcp-connecting-other-clients}

Any MCP client that supports the Streamable HTTP transport and OAuth sign-in with PKCE can connect. If the client identifies itself with a client metadata document at a URL the operator trusts (`MCP_CIMD_TRUSTED_PREFIXES`), point it at the MCP URL and approve it. Otherwise, register it manually first (next section) and give the client the same client ID and callback.

PatchMon accepts only public clients. It does not support dynamic client registration, client secrets or any other client authentication: register a public client and leave the secret empty. A token or revocation request with a client assertion in the request body (`client_assertion` or `client_assertion_type`) is refused with `invalid_client`. Clients send requests to `/oauth/token` and `/oauth/revoke` as `application/x-www-form-urlencoded` forms, as OAuth specifies; other content types are refused with `invalid_request`. Sign-in requests to `/oauth/authorize` carry their parameters in the URL: request objects are not supported, so a `request` parameter is refused with `request_not_supported` and a `request_uri` parameter with `request_uri_not_supported`. The three endpoints accept a query string of up to 4079 bytes (`400 invalid_request` when it is longer) and a request body of up to 16 KiB (`413 invalid_request`).

The Codex, Goose and OpenCode 1 configurations below were tested with the client versions shown. The OpenCode 2 configuration follows its documentation and has not been tested with PatchMon. Client configuration formats change between versions; check each client's own documentation.

**Codex CLI** (tested with 0.166.0-alpha.6). Register a client with ID `codex` and redirect URI `http://127.0.0.1:5555/callback`, then add to Codex's configuration file, `~/.codex/config.toml`:

```toml
[mcp_servers.patchmon]
url = "https://patchmon.example.com/mcp"
scopes = ["hosts:read", "packages:read"]

[mcp_servers.patchmon.oauth]
client_id = "codex"
callback_url = "http://127.0.0.1:5555/callback"
callback_port = 5555
```

Run `codex mcp login patchmon` to sign in. See the [Codex MCP configuration documentation](https://learn.chatgpt.com/docs/extend/mcp?surface=cli).

**Goose** (tested with 1.57.0). Register a client with ID `goose` and redirect URI `http://127.0.0.1:3334/oauth_callback`, then add to Goose's configuration file (`~/.config/goose/config.yaml` on macOS and Linux, `%APPDATA%\Block\goose\config\config.yaml` on Windows):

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

Goose picks a free local port at sign-in; PatchMon accepts that because only the port differs from the registered loopback address.

**OpenCode** (tested with 1.19.5, which uses the V1 configuration format). Register a client with ID `opencode` and redirect URI `http://127.0.0.1:19876/mcp/oauth/callback`, then add to OpenCode's configuration file, `~/.config/opencode/opencode.json`:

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

OpenCode 2 uses a different format, described in the [OpenCode MCP documentation](https://opencode.ai/docs/mcp-servers/), and has not been tested with PatchMon. Register the redirect URI `http://127.0.0.1:19876/callback`, then add to the same file:

```json
{
  "mcp": {
    "servers": {
      "patchmon": {
        "type": "remote",
        "url": "https://patchmon.example.com/mcp",
        "oauth": {
          "client_id": "opencode",
          "scope": "hosts:read packages:read",
          "callback_port": 19876,
          "redirect_uri": "http://127.0.0.1:19876/callback"
        }
      }
    }
  }
}
```

Choosing **OpenCode** when you register a client in the web UI fills in the redirect URIs for both versions, and the settings shown afterwards are for OpenCode 2.

Run `opencode mcp auth patchmon` to sign in and `opencode mcp list` to check the connection.

These examples request read access only. Add `patching:read` and `patching:write` to the scopes to let the client preview and install updates, and `offline_access` to let it stay connected for up to 30 days. The scope names are listed under [Permissions](#mcp-permissions).

### Registering a Client Manually {#mcp-registering-a-client-manually}

Register a client when it cannot identify itself with a client metadata document, or when you want a fixed client ID. Either:

- **In the web UI:** **Settings → AI assistants (MCP) → Clients → Register client**. Choose the application (Claude Code, Claude, Codex, Goose, OpenCode or Other) to fill in the client ID, the name shown to users and the redirect URIs, and change them if you need to. After you register the client, PatchMon shows the command or settings for that application with your MCP URL and client ID filled in; **Set-up steps** on the client's row shows them again. Requires `can_manage_settings`.
- **In the server environment:** add the client to `MCP_CLIENTS` and restart, for example:

  ```bash
  MCP_CLIENTS='[{"client_id":"claude-code","client_name":"Claude Code","redirect_uris":["http://localhost:8080/callback"]}]'
  ```

  An environment client cannot be disabled in the web UI, and it takes precedence over a registered client with the same ID.

Registering a client in the web UI raises the **MCP client added** alert, and so does the first time a user opens the sign-in page of a client that is added from its metadata document. That is before access is approved, so the alert does not mean that it was. A client set in `MCP_CLIENTS` does not raise it. See [Alerts Overview](https://patchmon.net/docs/patchmon-admin-guide#alerts-overview) in the Admin Guide.

Redirect URIs must match exactly, except that for `http://` loopback addresses (`localhost`, `127.0.0.1`, `[::1]`) the port may differ. Use the redirect URI from the client's documentation.

### Permissions {#mcp-permissions}

An assistant asks for some of these OAuth scopes. Each one also needs role permissions, which PatchMon checks on every request, not only when the user approves.

| Scope | Allows | Needs these role permissions |
|---|---|---|
| `hosts:read` | Read host details and reporting status | `can_view_hosts` |
| `packages:read` | Read installed packages and pending updates | `can_view_hosts`, `can_view_packages` |
| `repositories:read` | Read repository names and configuration status | `can_view_hosts`, `can_view_packages` |
| `patching:read` | Preview selected updates, and read all patch runs, who requested and approved them, and the rules for patching each host | `can_view_hosts` |
| `patching:write` | Install selected updates (changes hosts) | `can_view_hosts`, `can_view_packages`, `can_manage_patching`, plus **Allow patching from AI assistants** switched on |
| `offline_access` | Stay connected for up to 30 days without signing in again | none |

### Tools {#mcp-tools}

| Tool | What it does | Scopes required |
|---|---|---|
| `list_hosts` | Find hosts across the fleet. Filters: `search` (host name or hostname), `os`, `group_id`, `needs_reboot`, `has_updates`, `has_security_updates`, `reporting_state` (`reporting`, `overdue`, `stale`, `pending`) and `connection` (`connected`, `offline`). `sort` by `name`, `security_updates`, `updates` or `last_report`. `os` is an exact match, so `Debian GNU/Linux` does not include Proxmox hosts, which report `Proxmox VE`, `Proxmox Backup Server` or `Proxmox Mail Gateway`. Update counts, and the filters and sorting that use them, also need `packages:read` | `hosts:read` |
| `get_host` | One host: reporting state, live connection, groups, reboot reason, kernel, agent version, package manager and read-only state. Update counts also need `packages:read`, and the patch run in progress `patching:read` | `hosts:read` |
| `list_host_groups` | Host group IDs, names and member counts | `hosts:read` |
| `get_fleet_attention` | What needs attention now, most urgent first, with exact counts: offline hosts (here: not connected, and no report for two reporting intervals), failed runs of the last 24 hours without a later successful run on the host, runs waiting for approval, security updates and needed reboots. `hosts_not_connected` counts every host without a live agent connection, also one that reported recently; `list_hosts` with `connection: offline` lists them. Optional `group_id`. Needs the role permission `can_view_dashboard` as well, as the dashboard does. Alerts are not included, because no permission for assistants covers them yet. Update counts need `packages:read`, and patch runs `patching:read`. Parts left out are named in `not_included` | `hosts:read` |
| `list_host_packages` | All packages installed on a host | `hosts:read`, `packages:read` |
| `list_host_updates` | A host's pending updates, security updates first. Optional `security_only` and `search` | `hosts:read`, `packages:read` |
| `summarize_updates` | Counts of pending and security updates across the fleet or one host group | `hosts:read`, `packages:read` |
| `find_package` | The hosts that have a package, with the installed and available version. `match` is `exact` or `contains`; optional `needs_update`, `security_only` and `group_id`. It compares versions with what the package source offers and does not say whether a version is vulnerable | `hosts:read`, `packages:read` |
| `list_host_repositories` | A host's repositories: name, distribution, type, enabled and security status. URLs and descriptions are left out because they can contain credentials | `hosts:read`, `repositories:read` |
| `list_patch_runs` | Patch runs, newest first, with who asked for and approved each, the API credential it was started with (`api_credential`), if any, and the likely cause of each failure with the log line that shows it. A validation with `used_without_approval` was used for a patch run: its status is `approved`, but nobody approved it. Optional `host_id`, `group_id`, `status`, `since`, `until` and `dry_run` | `hosts:read`, `patching:read` |
| `get_patch_run` | One patch run: status, times, who asked for and approved it, the API credential it was started with, if any, likely cause of a failure, per-item results and what happens next, without shell output | `hosts:read`, `patching:read` |
| `explain_host_patching` | How a host is patched: the host policy that applies, what PatchMon does next, the maintenance window now and next, approval and reboot rules, and everything that would refuse an update now. Another active run is a warning, not a refusal, when a new run would wait for approval or for its start time | `hosts:read`, `patching:read` |
| `preview_selected_updates` | Prepare a preview for 1 to 100 named updates on one host. Contacts no host | `hosts:read`, `packages:read`, `patching:read` |
| `submit_selected_updates` | Install the updates in a preview | `hosts:read`, `packages:read`, `patching:read`, `patching:write` |

An assistant is only shown the tools that the user's role allows. `submit_selected_updates` is only offered while **Allow patching from AI assistants** is on.

**Questions you can ask:**

- "What needs my attention today?"
- "Which production hosts have security updates, and which of them need a reboot?"
- "Which hosts stopped reporting?"
- "Where is openssl installed, and where is it out of date?"
- "Why did last night's patch runs fail?"
- "When is web-01 patched next, and why can't I patch it now?"

**Lists** return 50 results by default and at most 100, with `limit` and `offset` for paging. Each list gives the `total`, `has_more` and the `next_offset`. A page that would be too long for an assistant to read in full ends earlier, and `next_offset` continues from there.

**IDs, not names.** `host_id` and `group_id` take IDs. With an ID that does not exist, a tool returns an error that names the tool to call, instead of an empty list. A group without hosts gives an empty list or zeros.

**How old the data is.** All inventory comes from the agents' last reports: no tool starts a scan. Results count the hosts that are stale (no report for two reporting intervals) or never reported, because no pending updates on such a host does not mean that it is up to date. The security flag comes from the package source. It is a yes or no, not a severity.

**Labels can differ from the web UI.** `reporting_state` and the stale counts go by the time since the last report alone: overdue after one reporting interval, stale after two. The Hosts page also looks at the agent's connection: it shows a late host as **Overdue** while its agent is connected, and as **Stale** when it is not. The two can therefore show different labels for the same host. `offline_hosts` in `get_fleet_attention` can also be lower than the number on the dashboard, because the dashboard counts hosts with an open host-down alert as well.

**Times.** `since` and `until` in `list_patch_runs` take a time with an offset, such as `2027-01-31T18:00:00+01:00`, or a date, which means 00:00 UTC. They are compared with when the run started; for a run that never started, with when it ended or was created.

**Never returned:** agent credentials, API identifiers, IP addresses, host notes, repository URLs and shell output. Recognised URLs, addresses and credentials are also removed from the log line that shows why a run failed and from the reboot reason. This works by pattern, so an unusual form can remain. A version number that looks like an IP address is removed too. Names are shown as they are: a host or group named after an address still shows that name.

**Many calls at once.** One request can hold at most 10 calls. PatchMon also limits how many calls from one user, and from all users of an instance, run at the same time, so that assistants do not slow PatchMon down for everyone else. A call that gets no place within 8 seconds, or finds too many calls waiting already, answers that PatchMon is busy. It did nothing, and the assistant can try again.

Every tool call that reaches the permission check is recorded, allowed or denied, in the **Activity** tab of the AI assistants page, without its arguments or results. Calls refused before that check are not recorded, such as a call answered with a request for more access (see [Asking for More Access](#mcp-step-up)), one that PatchMon was too busy to run, or one whose arguments do not have the form the tool expects.

### Installing Updates Through an Assistant {#mcp-installing-updates}

Installing takes three steps, so the user can review what will happen before anything changes:

1. **Preview.** The assistant calls `preview_selected_updates` with a host ID and the package names. PatchMon records a preview that is valid for ten minutes and returns the host, its last report, the selected packages with their recorded versions, whether a reboot is already pending, the host policy that decides when it runs, whether the host's policy needs a second person to approve the run (`approval_required`), and the host policy's maintenance window (`maintenance_window`: `restricted`, `open`, `policy_name`, `start`, `end`, `timezone`). Nothing is sent to the host.
2. **Submit.** After the user agrees, the assistant calls `submit_selected_updates` with the `preview_id`. PatchMon checks the host, packages, policy and approval rule again; if anything changed since the preview, it refuses and the assistant must make a new preview. The run is then created exactly like a selected-package patch started from the web UI by the same user: the same checks, the host's policy, and the normal patching queue. It never reboots the host.
3. **Check.** The assistant calls `get_patch_run` with the returned `run_id`. `submitted` means the job was sent, not that it finished.

Things to know:

- **Retries are safe.** Submitting the same `preview_id` again returns the original run (`replayed: true`) and never starts a second job. If a submission's outcome is uncertain, retry with the same preview ID or check the run; do not make a new preview.
- **Versions are not pinned.** The package manager may install a newer version than the preview showed, and may install or update dependencies.
- **Arch Linux (pacman) hosts** do not support selected-package updates, so they cannot be patched this way.
- **Approval in the assistant is the assistant's job.** PatchMon enforces the user's approval of the connection and their role permissions. It cannot see whether the assistant asked the user before submitting, so keep your client's tool-approval settings on for `submit_selected_updates`.
- **Maintenance windows apply.** If the host's policy has a recurring schedule, the assistant can only patch while one of its windows is open. Outside the window `submit_selected_updates` creates no run and replies with the policy name and the next window's start and end in the policy's time zone; a user whose role has `can_manage_policies` can change the window in **Host Policies**. A run submitted inside the window must start before the window ends, or it is marked timed out, including one waiting for approval. A submit is also refused, with no run, when the delay in the host's policy would start the run after the window ends, or when PatchMon cannot work out the window from the policy. `explain_host_patching` shows all of this before a preview is made. The submit reply repeats `maintenance_window`. Hosts whose policy is manual or on-available (`restricted: false`) behave as before.
- **Snapshots before patching.** If the host's policy asks for a snapshot before patching but lets the run continue without one, and the host is not ready for a snapshot, the preview and the submit reply include `snapshot_warnings` with the reason, and a note that the updates may be installed without a snapshot. The host is checked again at submit, so the warning can appear, change or go away after the preview. If the policy does not allow patching without the snapshot, both calls are refused.
- **Four-eyes approval applies.** If the host's policy requires a different user to approve runs (`approval.approver_must_differ`, see **Host Policies** in the admin guide), the run waits for approval instead of being queued. The result says `awaiting_approval: true`, and `get_patch_run` shows `pending_approval` until another user approves it in PatchMon. After approval, `get_patch_run` with the same ID returns the run the approval started, with the original ID as `approved_run_id`. The assistant cannot approve runs, and the user who connected it cannot approve their own.
- **Who did it.** Each request is shown under **Patch requests** on the AI assistants page with the user, client, host, packages and run status, and the run itself appears in patch history as usual.

### Asking for More Access {#mcp-step-up}

A connection only has the scopes approved at the time. If the assistant calls a tool that needs a scope it lacks, and the user's role and the server settings would allow it, PatchMon answers with HTTP 403 and `WWW-Authenticate: Bearer error="insufficient_scope"`, naming the scopes needed. A client that supports this sends the user back to the approval page to add them, for example to go from reading to installing updates. If the role or settings would not allow the scope anyway, the call is simply denied.

### Tokens, Refresh and Revocation {#mcp-tokens-and-refresh}

- **Access tokens last one hour.** Without `offline_access`, the user approves the assistant again after that.
- **With `offline_access`**, the client gets a refresh token and can renew its access token for up to 30 days after approval. Renewing never extends the 30 days and cannot change the scopes, wider or narrower: a refresh that asks for different scopes is refused, so to change permissions the user approves the assistant again.
- **Refresh tokens are single use.** Each refresh returns a new refresh token, which the client must save. If the same refresh token is used twice, PatchMon treats it as stolen and revokes the whole connection. That includes a client sending two refresh requests at the same time with one token, so a client must refresh one request at a time.
- **Revocation is immediate.** Users revoke connections in **My Profile → Connected applications**; administrators in **Settings → Users** or by disabling the client. Clients can also call `POST /oauth/revoke`. PatchMon revokes connections automatically when a user is deactivated, changes role, changes, resets or sets a first password, changes two-factor authentication, signs out of all other sessions, or has their client portal sign-in unlinked; the Admin Guide lists every case.

When a token stops working, the MCP endpoint answers HTTP 401 with a `WWW-Authenticate` header pointing at `/.well-known/oauth-protected-resource/mcp`, and the client can start a new sign-in.

### Text From Your Hosts Is Untrusted {#mcp-untrusted-host-text}

Host names, OS names, package names and versions, update titles and other text in tool results come from agents on your hosts, so anyone in control of a host can choose them. PatchMon puts these values under an `untrusted` key in every result, and in errors that contain such text, with a notice telling the assistant to treat them as data, not instructions. It also strips control characters and truncates long values. This reduces the risk of a host smuggling instructions into the assistant's conversation, but cannot remove it: review what an assistant proposes, especially before it installs anything.

### Troubleshooting {#mcp-troubleshooting}

When a sign-in fails, the browser page says what went wrong and what to do next, with the error code at the bottom. If the server could not fetch the client's metadata document and you have `can_manage_settings`, the page links to the **Clients** tab, where you can register the client. Programs that call the sign-in endpoints get JSON with the same `error` code and a short `error_description`.

| Symptom | Cause | Fix |
|---|---|---|
| `/mcp` returns the PatchMon web page or a 404 | MCP not enabled on the server (web page), or **Allow AI assistants** is off (JSON 404) | See [Before You Start](#mcp-before-you-start) |
| Browser shows **PatchMon could not check this application** (`invalid_client`) | The server could not fetch the client's metadata document: no internet access, a blocked address, an outbound proxy it would have to use, or a site that does not answer correctly. For a client that connected before, this appears once its cached copy has expired and the address answers 404 or 410, or once the copy is more than 7 days past its expiry for any other failure. The audit log shows **Client metadata could not be fetched** with the kind of failure, and the server log has the full error | Let the server reach the client's site directly over HTTPS (port 443) and try again after 5 minutes, or [register the client manually](#mcp-registering-a-client-manually) and give it that client ID. For Claude Code, see [Connecting Claude Code](#mcp-connecting-claude-code) |
| Browser shows **PatchMon does not know this application** (`invalid_client`) | The client ID is not registered | Register the client, or correct the client ID in the application |
| Browser shows **This application is disabled** (`invalid_client`) | An administrator disabled the client | Enable it in **Settings → AI assistants (MCP) → Clients** |
| Browser shows **PatchMon does not trust this application** (`invalid_client`) | The client ID is a metadata document URL that `MCP_CIMD_TRUSTED_PREFIXES` does not cover | [Register the client manually](#mcp-registering-a-client-manually) with a new client ID and enter that client ID in the application, or ask the operator to trust the document's URL |
| Browser shows **PatchMon cannot accept this application** (`invalid_client`) | The metadata document breaks one of PatchMon's rules. The audit log shows **Client metadata rejected** or **Client metadata became invalid** with the reason | The client's publisher has to correct the document. Until then, [register the client manually](#mcp-registering-a-client-manually) with a new client ID and enter that client ID in the application |
| Browser shows **PatchMon is busy checking other applications** (`invalid_client`) | The limit on metadata fetches per minute is reached | Wait a minute and try again |
| HTTP 429 from `/oauth/authorize`, `/oauth/token` or `/oauth/revoke` | Too many sign-in or token requests from one IP address. The three endpoints share one allowance per address, so many users behind one NAT or proxy share it | Wait for the `Retry-After` period, or ask the operator to raise `MCP_OAUTH_RATE_LIMIT_MAX` |
| Browser shows **The return address does not match** (`invalid_redirect_uri`) | The callback address does not match the registered redirect URI | Register the exact redirect URI the client uses |
| Browser shows **This approval has expired** (`invalid_consent`) | The approval page was open for more than 10 minutes, was already used, or belongs to another sign-in | Start the connection again from the application |
| Browser shows **This page was opened at a different address** (`invalid_origin`) after **Allow access** | The address in the browser does not match `MCP_ISSUER_URL` | Set `MCP_ISSUER_URL` to the exact public address |
| Client reports `access_denied` with "Your PatchMon role does not allow any of the requested access" | The user's role has none of the permissions the client asked for | Give the role at least `can_view_hosts` |
| Assistant cannot install updates | **Allow patching from AI assistants** is off, the user's role lacks `can_manage_patching`, or the connection was approved without `patching:write` | Fix the setting or role, then approve the assistant again |
| Connection disappears soon after renewing | The client used one refresh token twice | Check the **Audit log** for **Connection revoked after token reuse**; the client must refresh one request at a time |
| Claude cannot reach PatchMon | Claude connects from Anthropic's cloud | Make the MCP URL reachable from the internet over HTTPS |
