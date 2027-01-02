---
title: "PatchMon Operator Guide"
description: "Install, configure, and maintain PatchMon on Docker, Kubernetes, or behind a reverse proxy. Includes OIDC SSO and agent lifecycle."
---

# PatchMon Operator Guide

This is the deployment, configuration, and maintenance guide for PatchMon operators running the platform. For day-to-day app usage in the web UI, see the **Admin Guide**. For integrations and the REST API, see the **API & Integrations Guide**.

## Table of Contents

- [Chapter 1: Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker)
- [Chapter 2: Installing PatchMon on Kubernetes](#installing-patchmon-on-kubernetes-helm)
- [Chapter 3: Reverse Proxy Examples](#reverse-proxy-examples)
- [Chapter 4: First-Time Admin Setup](#first-time-admin-setup)
- [Chapter 5: PatchMon Environment Variables Reference](#patchmon-environment-variables-reference)
- [Chapter 6: Setting Up OIDC SSO](#setting-up-oidc-sso)
- [Chapter 7: Setting Up Azure Entra ID SSO](#setting-up-azure-entra-id-sso)
- [Chapter 8: Installing the PatchMon Agent](#installing-the-patchmon-agent)
- [Chapter 9: Managing the PatchMon Agent](#managing-the-patchmon-agent)
- [Chapter 10: Uninstalling the PatchMon Agent](#uninstalling-the-patchmon-agent)
- [Chapter 11: Agent config.yml Reference](#agent-config-yml-reference)
- [Chapter 12: Server Troubleshooting](#server-troubleshooting)
- [Chapter 13: Agent Troubleshooting](#agent-troubleshooting)
- [Chapter 14: Errors on Dashboard After Proxmox Community Update](#errors-on-dashboard-after-proxmox-community-update)
- [Chapter 15: Verifying Release Artefacts (SBOM and Provenance)](#verifying-release-artefacts)

---

## Chapter 1: Installing PatchMon Server on Docker {#installing-patchmon-server-on-docker}

### Overview

PatchMon runs as a single container backed by two supporting services. The PatchMon server binary serves both the API and the embedded React frontend. There is no separate frontend container.

| Service | Image | Purpose |
|---------|-------|---------|
| `server` | `ghcr.io/patchmon/patchmon-server` | PatchMon application (API + frontend + migrations) |
| `database` | `postgres:17-alpine` | Primary data store |
| `redis` | `redis:7-alpine` | Background job queues (asynq) |

The services communicate over an isolated internal Docker network (`patchmon-internal`). Only the `server` port is exposed to the host.

---

### Prerequisites

- Docker Engine 24+ and Docker Compose v2
- A reverse proxy with a valid TLS certificate (Nginx Proxy Manager, Traefik, Caddy, or similar), strongly recommended for any non-localhost deployment
- Minimum 1 GB RAM, 2 GB recommended

---

### Quick Start

#### 1. Run the setup script

The fastest way to get started is the official setup script. It downloads the compose file, generates secrets, and creates your `.env` in one step:

```bash
mkdir patchmon && cd patchmon
bash -c "$(curl -fsSL https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/docker/setup-env.sh)"
```

If a `.env` already exists, the script keeps it and its secrets. It generates secrets only for keys that are missing or empty, and runs on Linux and macOS.

> **Running it on an install that is already in use:** answer `y` when it asks about a reverse proxy if you use one. Answering `n` sets `TRUST_PROXY=false`. If your `.env` has no `AI_ENCRYPTION_KEY`, the script creates one, which changes the encryption key. Secrets already stored (SSO, Discord, notification destinations, the AI provider key) must then be entered again.

Once it completes, skip to [step 3](#3-configure-your-access-url).

**No Docker on the machine yet?** On Ubuntu, Debian, RHEL, CentOS Stream, Rocky Linux, AlmaLinux and Fedora, one script does the whole install:

```bash
curl -fsSL https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/setup-docker.sh | sudo bash
```

It installs Docker Engine and Compose if needed, creates `/opt/patchmon` with the compose file and `.env`, asks for your access URL, and starts PatchMon. Use it on a machine that runs no other containers. If Docker 24 or newer is not installed and running, the script installs Docker and first removes the packages that conflict with it, on Ubuntu and Debian also `containerd` and `runc`. That stops the containers running there, and a Kubernetes node would lose its container runtime. When it has finished, open your URL and create the admin account. To update such an install, see [Updating PatchMon](#updating-patchmon).

#### 2. Manual setup (alternative)

If you prefer to set things up yourself:

```bash
mkdir patchmon && cd patchmon

# Download the compose file and example env
curl -fsSL -o docker-compose.yml https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/docker/docker-compose.yml
curl -fsSL -o env.example https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/docker/env.example

# Create your .env and generate the five secrets (on macOS write: sed -i '' "s/...")
cp env.example .env
chmod 600 .env
sed -i "s/^POSTGRES_PASSWORD=$/POSTGRES_PASSWORD=$(openssl rand -hex 32)/" .env
sed -i "s/^REDIS_PASSWORD=$/REDIS_PASSWORD=$(openssl rand -hex 32)/" .env
sed -i "s/^JWT_SECRET=$/JWT_SECRET=$(openssl rand -hex 64)/" .env
sed -i "s/^SESSION_SECRET=$/SESSION_SECRET=$(openssl rand -hex 64)/" .env
sed -i "s/^AI_ENCRYPTION_KEY=$/AI_ENCRYPTION_KEY=$(openssl rand -hex 64)/" .env
```

Set all five before the first start. `AI_ENCRYPTION_KEY` protects the secrets PatchMon stores in its database (see [Encryption Keys](#14-encryption-keys)). If both `AI_ENCRYPTION_KEY` and `SESSION_SECRET` are empty, that key is derived from `DATABASE_URL`, and a later change of the database password makes the stored secrets unreadable.

#### 3. Configure your access URL

Open `.env` and set `CORS_ORIGIN` to the full URL that PatchMon will be reachable at in a browser. This is the only URL you need to set in `.env` for a basic install; single sign-on and AI assistant access have their own:

```env
CORS_ORIGIN=https://patchmon.example.com
```

For a local test without a reverse proxy:

```env
CORS_ORIGIN=http://localhost:3000
```

If users reach PatchMon on more than one URL (for example an external domain and an internal LAN address), comma-separate the values with no spaces:

```env
CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan
```

Changes made while signed in to the web UI (saving, deleting, triggering patches, signing out) are accepted only from a page served by PatchMon itself or from an origin listed in `CORS_ORIGIN`; anything else gets 403 `origin_mismatch`. Integrations that authenticate with an API key or a bearer token are not affected. If your reverse proxy rewrites the `Host` header without sending `X-Forwarded-Host`, list the URL users type in `CORS_ORIGIN` (not `*`), or every save will be refused.

After first login, go to **Settings** in the PatchMon UI to configure the server URL that agents use to connect back (protocol, host, port). These are stored in the database, not in `.env`. The Settings page is also where you configure update intervals, auto-update behaviour, and other server-level options.

> **Tip:** Do not edit the `docker-compose.yml` file to add env vars. The compose file uses `env_file: .env` to pass your entire `.env` into each container, except the [fleet join code](#fleet-join-code), which only the server gets. All configuration lives in `.env`.

For the full list of available environment variables (rate limiting, logging, OIDC SSO, TOTP, database pool tuning, session timeouts, and more), see the [PatchMon Environment Variables Reference](#patchmon-environment-variables-reference).

#### 4. Start PatchMon

```bash
docker compose up -d
```

Docker will pull the images, wait for each service to pass its health check, and start the server. The server automatically runs database migrations on startup.

Once all containers are healthy, open the URL you configured in your browser and complete the first-time setup to create your admin account.

You can check the startup logs at any time with:

```bash
docker compose logs -f server
```

> **Upgrading from 2.0.2 or earlier?** `ENABLE_LOGGING` used to default to `false`, and with it off the server wrote no application logs at all, which made every "check the logs" step in this guide useless. From 2.0.3 it defaults to `true`. If you explicitly set `ENABLE_LOGGING=false` in your `.env`, or turned logging off in **Settings > Environment**, that choice is preserved and you will still see no logs.

---

### Container Image

The PatchMon server image is published at:

```
ghcr.io/patchmon/patchmon-server
```

#### Available Tags

| Tag | Description |
|-----|-------------|
| `latest` | Latest stable release |
| `x.y.z` | Exact version pin (e.g. `2.2.0`) |
| `x.y` | Latest patch in a minor series (e.g. `2.2`) |
| `x` | Latest minor and patch in a major series (e.g. `2`) |
| `edge` | Latest development build from the main branch, published separately as `ghcr.io/patchmon/patchmon-server-edge:edge`. Unstable, for testing only. |

---

### Compose File Reference

This is the `docker-compose.yml` that PatchMon ships. You do not need to edit it; all configuration is controlled via your `.env` file.

```yaml
name: patchmon

services:

  server:
    image: ghcr.io/patchmon/patchmon-server:latest
    restart: unless-stopped
    # Keep this name. The server uses it to recognise its own agent connections
    # after the container is recreated. If several servers share one Redis, give
    # each its own POD_ID in .env instead.
    hostname: patchmon-server
    env_file: .env
    ports:
      - "${PORT:-3000}:${PORT:-3000}"
    networks:
      - patchmon-internal
    depends_on:
      database:
        condition: service_healthy
      redis:
        condition: service_healthy
    logging:
      driver: "json-file"
      options:
        max-size: "10m"
        max-file: "3"

  database:
    image: postgres:17-alpine
    restart: unless-stopped
    env_file: .env
    environment:
      PATCHMON_FLEET_JOIN: ""
    volumes:
      - postgres_data:/var/lib/postgresql/data
    networks:
      - patchmon-internal
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${POSTGRES_USER} -d ${POSTGRES_DB}"]
      interval: 3s
      timeout: 5s
      retries: 7
    logging:
      driver: "json-file"
      options:
        max-size: "10m"
        max-file: "3"

  redis:
    image: redis:7-alpine
    restart: unless-stopped
    env_file: .env
    environment:
      PATCHMON_FLEET_JOIN: ""
    command: redis-server --requirepass ${REDIS_PASSWORD}
    volumes:
      - redis_data:/data
    networks:
      - patchmon-internal
    healthcheck:
      test: ["CMD", "redis-cli", "--no-auth-warning", "-a", "${REDIS_PASSWORD}", "ping"]
      interval: 3s
      timeout: 5s
      retries: 7
    logging:
      driver: "json-file"
      options:
        max-size: "10m"
        max-file: "3"

volumes:
  postgres_data:
  redis_data:

networks:
  patchmon-internal:
    driver: bridge
```

---

### Volumes

| Volume | Purpose |
|--------|---------|
| `postgres_data` | PostgreSQL data directory |
| `redis_data` | Redis persistence |

Agent binaries and SCAP compliance content are embedded directly in the `patchmon-server` image. No additional volumes are required for them.

You can bind either volume to a host path by editing the compose file:

```yaml
volumes:
  postgres_data:
    driver: local
    driver_opts:
      type: none
      o: bind
      device: /opt/patchmon/postgres
```

> **Note:** The server container runs as a non-root user. If you bind volumes to host paths, ensure that user has read/write access to those directories.

---

### Updating PatchMon

By default the compose file uses the `latest` tag. To update to the newest release:

**Coming from 2.1.8 or older? Work through [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0) first.** The first start changes the database, and without the backup described there you cannot go back.

```bash
docker compose pull
docker compose up -d
```

This pulls the latest image, recreates the `server` container, and runs any new database migrations automatically on startup. Your data is preserved in the named volumes.

If you installed with `setup-docker.sh`, run the two commands as root in `/opt/patchmon`, or run the script again with `--update`:

```bash
curl -fsSL https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/setup-docker.sh | sudo bash -s -- --update
```

It pulls the server image named in your `docker-compose.yml` and restarts PatchMon. It makes no backup and does not change `docker-compose.yml`. Do not leave out `--update`: without it the script offers to reinstall, which replaces your `docker-compose.yml`.

#### Pinning to a specific version

If you prefer to control when you update, pin the image tag in your `docker-compose.yml`:

```yaml
services:
  server:
    image: ghcr.io/patchmon/patchmon-server:2.2.0
```

Then pull and restart when you are ready to upgrade:

```bash
docker compose pull
docker compose up -d
```

Check the [GitHub releases page](https://github.com/PatchMon/PatchMon/releases) for version-specific changes and migration notes before upgrading.

#### Before you go back to an older version {#before-you-go-back-to-an-older-version}

Going back needs the backup you made before the upgrade. For versions before 2.2.0, follow [Going Back to Your Old Version](#going-back-from-2-2-0).

**API credentials with a host group limit.** Versions before 2.2.0 do not know this limit. Such a credential would reach **every host** there: its script could read all hosts and, with **Delete** under **Hosts**, delete any of them. Switch these credentials off first:

1. Open **Settings → API integrations → Scoped credentials** and write down every credential that shows **Only host groups**.
2. Click **Disable** on each of them, and stop the scripts that use them.
3. Go back to the older version.
4. Look at the list again before you start any script. A restored backup brings each credential back as it was when you made the backup. One that existed then can be active again, without its limit. Disable it again.

Switch them on again only after you have upgraded to 2.2.0 or later and have checked their host groups.

#### Before you upgrade to 2.2.0 {#before-you-upgrade-to-2-2-0}

PatchMon 2.2.0 changes the database the first time it starts, and an earlier version will not start against the upgraded database. Do steps 1 to 9 while your current version is still running. Agents with auto-update on follow by themselves within about 10 minutes of the server, so prepare the hosts first too. Steps that do not apply to you take a minute to rule out:

| Step | Applies to |
|------|------------|
| 1 and 2: backup, duplicate accounts | Everyone |
| 3: a way in besides SSO | Installs where administrators sign in with SSO |
| 4: reverse proxy | Installs behind a proxy that replaces the `Host` header |
| 5: mail relay on the server | Email destinations that use `localhost` |
| 6: saved SSH host keys | Installs that set `PATCHMON_SSH_KNOWN_HOSTS` |
| 7: own folder with agent files | Installs that set `AGENTS_DIR` or `AGENT_BINARIES_DIR` themselves |
| 8: Linux agents and Docker | Linux hosts, above all those with Docker monitoring |
| 9: `policy.yaml` | Hosts that have this file |
| 10 and 11: `guacd`, first start | Everyone |
| 12: after the upgrade | Everyone |

**1. Back up the database**

```bash
[ -e patchmon-before-2.2.0.sql ] && echo 'STOP: this file exists already' || \
docker compose exec -T database pg_dump -U patchmon_user -d patchmon_db > patchmon-before-2.2.0.sql
```

The command never overwrites an existing backup. If it says `STOP`, you have made this backup already: keep it. Use your own `POSTGRES_USER` and `POSTGRES_DB` if you changed them in `.env`. If you installed PatchMon with the Proxmox community script, follow [Community-script installs](#before-you-upgrade-community-script) instead of this step.

Then check that the file is complete:

```bash
grep -q '^-- PostgreSQL database dump complete' patchmon-before-2.2.0.sql && echo complete
```

This must print `complete`. If it prints nothing, the file is empty or cut off, for example because the disk was full. Only then, and only while your old version is still running, delete the file and make the backup again before you continue. A backup you made yourself with `pg_dump -Fc` needs another check, which must print `complete` too: `docker compose exec -T database pg_restore -f /dev/null < file.dump && echo complete`.

##### Going Back to Your Old Version {#going-back-from-2-2-0}

**Do not run the backup command above again.** You need the backup you made before the upgrade. One made with 2.2.0 does not work with an older version.

Switching back to the old image alone is not a way back: the old server refuses to start against the upgraded database and Docker restarts it in a loop. Going back means pinning the image tag to the version you were running (for example `ghcr.io/patchmon/patchmon-server:2.1.8`; `latest` now pulls 2.2.0), putting back your old compose file if you changed it, restoring this backup into an empty database, and starting the stack.

**If you limited API credentials to host groups,** switch them off first and check them again afterwards: see [Before you go back to an older version](#before-you-go-back-to-an-older-version).

**If you have a PatchMon PRO licence, remove it before you go back,** while 2.2.0 is still running: **Remove licence** under **Settings → Licence** (see [Licence](https://patchmon.net/docs/patchmon-admin-guide#licence) in the admin guide). This releases the licence, and works only while the licence service can be reached. After you upgrade again, enter your licence key. If you don't have it, if PatchMon says the licence is in use on another server, or if 2.2.0 no longer starts, contact us at support@patchmon.net.

If your licence comes from your IT provider, skip this step and do not leave the fleet; ask your provider for a new code after you have upgraded again.

Then restore:

```bash
{ grep -q '^-- PostgreSQL database dump complete' patchmon-before-2.2.0.sql || { echo 'STOP: the backup is missing or incomplete'; false; }; } && \
N=$(awk '/^COPY public.schema_migrations /{getline; print $1; exit}' patchmon-before-2.2.0.sql) && \
{ [ "${N:-0}" -le 121 ] || { echo 'STOP: this backup was made with 2.2.0, not before it'; false; }; } && \
P=$(docker compose config | sed -n 's/^name: //p') && [ -n "$P" ] && \
docker compose down && \
docker volume rm -f "${P}_postgres_data" "${P}_redis_data" && \
{ [ -z "$(docker volume ls -q -f label=com.docker.compose.project="$P" -f label=com.docker.compose.volume=postgres_data)" ] || { echo 'STOP: the database volume is still there'; false; }; } && \
{ [ -z "$(docker volume ls -q -f label=com.docker.compose.project="$P" -f label=com.docker.compose.volume=redis_data)" ] || { echo 'STOP: the Redis volume is still there'; false; }; } && \
docker compose up -d --wait database && \
docker compose exec -T database psql -v ON_ERROR_STOP=1 -1 -U patchmon_user -d patchmon_db < patchmon-before-2.2.0.sql && \
docker compose up -d
```

Paste it as one block. It first checks the backup, and stops before it deletes anything if something is wrong with it. If it stops with an error later on, your backup file is not changed. Correct the cause and paste the block again.

If it says that a volume is still there, your volumes have names of their own: find them with `docker volume ls`, remove them with `docker volume rm`, and paste the block again. If your compose file declares the volumes as `external` or keeps the data in folders instead of volumes, the block cannot tell: remove the volumes, or empty the folders, of `database` and `redis` yourself after `docker compose down`.

Anything recorded after the backup was taken is lost.

The block also deletes the Redis data, because jobs that 2.2.0 left there could otherwise still start on your hosts. With it go waiting jobs, the job history under **Automation** and alerts that were not sent yet. Your accounts, hosts and settings are in the database.

Patch runs that were waiting or planned for later when you made the backup still show as **Queued** or **Scheduled**, but no longer start. A queued one also blocks new runs on its host for up to 24 hours. Delete them all under **Patching** and create them again.

##### Community-Script Installs (Proxmox LXC) {#before-you-upgrade-community-script}

The community script always installs the newest version. It cannot install an older one, so your way back is a Proxmox backup of the whole container.

**Before the upgrade**

1. Do steps 2 to 9 below while PatchMon is still running. Instead of `docker compose exec database psql ...`, use `sudo -u postgres psql -d patchmon_db`. Step 10 is for Docker only.
2. In the container, as root, stop PatchMon and keep it from starting by itself. A container restored from the backup then starts without it:

   ```bash
   systemctl disable --now patchmon-server
   ```

3. In Proxmox, back up the container: select it, open **Backup** and click **Backup now**, or use `vzdump`. Check that the backup finished without an error.
4. In the container, switch the service on again:

   ```bash
   systemctl enable patchmon-server
   ```

5. Run the script's update straight away. It starts PatchMon. If it finds no newer version, PatchMon stays off: start it with `systemctl start patchmon-server`.
6. Check that the server can offer every agent. As root in the container, with the version you have now:

   ```bash
   /opt/patchmon/patchmon-server agent-files --without-macos 2.2.0 /opt/patchmon/agents
   ```

   This must list ten files and end without an error.

**Going back**

1. If you have a PatchMon PRO licence, remove it first, as described above.
2. In Proxmox, restore the backup and start the container. PatchMon stays off.
3. In the container, as root, clear the Redis data of PatchMon. Otherwise patch runs that have come due since the backup start at once:

   ```bash
   redis-cli -n 0 FLUSHDB
   redis-cli SAVE
   ```

   This deletes everything in database number 0. The script gives PatchMon a Redis of its own, so nothing else is in it. If you changed the Redis settings in `/opt/patchmon/.env`, use the number from `REDIS_DB` after `-n`, and add `-h`, `-p`, `--user` or `--askpass` to both commands to match the others. Never use `FLUSHALL`.
4. Start PatchMon:

   ```bash
   systemctl enable --now patchmon-server
   ```

Anything recorded after the backup is lost. Patch runs that show as **Queued** or **Scheduled** no longer start: delete them and create them again.

> We tried the Redis commands in a container, but not the whole way back on a community-script install. If you can, try it on a copy of the container first, with its network disconnected.

**Compliance scans on Linux.** The script downloads the scan content (SCAP) without our signatures, and agents from 2.2.0 on install only signed content. Hosts keep the content they have. A new host gets none from such a server, so OpenSCAP can only use content that the host already has, for example from its own packages.

**2. Check for duplicate usernames and emails**

From 2.2.0, usernames and email addresses are unique regardless of letter case, and a username cannot equal another account's email address. Earlier versions allowed both, and the upgrade stops part-way if your install holds such accounts. Connect to the database:

```bash
docker compose exec database psql -U patchmon_user -d patchmon_db
```

and run these three queries, which only read:

```sql
SELECT LOWER(username) AS duplicate, COUNT(*) FROM users GROUP BY LOWER(username) HAVING COUNT(*) > 1;

SELECT LOWER(email) AS duplicate, COUNT(*) FROM users GROUP BY LOWER(email) HAVING COUNT(*) > 1;

SELECT a.id, a.username, b.id AS email_owner_id, b.email
FROM users a JOIN users b ON LOWER(b.email) = LOWER(a.username) AND b.id <> a.id;
```

All three must return no rows. If any returns rows, resolve them now, before upgrading, with steps 1 to 3 of [Fix: Duplicate Usernames or Emails Block Startup](#fix-duplicate-usernames-or-emails). Skip step 4 of that section: there is no migration marker to clear until an upgrade has failed.

**3. Keep a way in besides SSO**

Keep at least one active `superadmin` that is not linked to SSO, with a PatchMon password and two-factor authentication of its own, and sign in with it once before you upgrade. If SSO does not work straight after the upgrade, that account lets you correct the settings. If **Disable local auth** is on, such an account can sign in only while the identity provider is unreachable and **Superadmin password login if SSO is down** is on; see [Password Login When the SSO Provider Is Unreachable](#sso-provider-unreachable-password-login). For any other SSO fault there is the database step in [Re-enable Local Login When OIDC is Broken](#workaround-re-enable-local-login-when-oidc-is-broken).

**4. Check that your reverse proxy keeps the host name**

From 2.2.0, changes made in the web interface (saving, deleting, starting a patch run, signing out) are accepted only from a page that PatchMon itself served or from an address listed in `CORS_ORIGIN`. If your proxy replaces the `Host` header and does not send the original name in `X-Forwarded-Host`, every save is refused with 403 `origin_mismatch`. The examples in [Reverse Proxy Examples](#reverse-proxy-examples) pass the name on and need no change. Otherwise make the proxy send it, or list the URL your users type in `CORS_ORIGIN`. A `*` there is not enough.

**5. Check mail relays on the PatchMon server itself**

If an email destination uses `localhost`, `127.0.0.1` or `::1` as its SMTP host, it keeps working on ports 25, 465, 587 and 2525. On any other port 2.2.0 refuses it: before you upgrade, move the relay to one of those ports, or use the server's LAN address as the SMTP host. When it starts, 2.2.0 logs `a saved email destination will not deliver` for each enabled destination it refuses.

**6. Check where saved SSH host keys are kept**

If you set `PATCHMON_SSH_KNOWN_HOSTS`, it must point to a file inside a mounted folder that the server can write to, for example `/data/ssh/known_hosts` with `/data/ssh` mounted. Do not mount the file on its own. 2.2.0 carries your saved keys over by writing a new file next to the old one and renaming it into place, and a file that is itself a mount cannot be replaced that way. Until the keys are carried over, the Web SSH Terminal does not connect in Direct mode, and the server logs `saved SSH host keys not carried over; direct SSH stays off until they are`.

**7. Clean up your own folder of agent files**

This applies only if you set `AGENTS_DIR` or `AGENT_BINARIES_DIR` to a folder of your own. Install and removal scripts in `AGENTS_DIR` replace the ones built into the server, so delete old copies of `patchmon_install.sh`, `patchmon_remove.sh`, `patchmon_install_windows.ps1` and `patchmon_remove_windows.ps1` there, or new hosts are set up with the old scripts. Agents from 2.2.0 also install an update only with its release signature. The published server carries the signatures of the agents of its own release, so server and agent files must be from the same release. For any other agent file, put `<binary>.sig` next to the binary. A `.sig` file that belongs to another file, for example one left from an older release, is ignored and logged. The simplest way is to unset both variables: the official image contains all of these files.

**8. Prepare Linux hosts, above all those with Docker**

On Linux hosts with systemd or OpenRC, the 2.2.0 agent runs as the user `patchmon` instead of root, and a small root helper does the work that needs root. The agent converts the host itself when it starts for the first time.

This also works in containers. Where a container does not let a service set up its own mounts, such as a privileged LXC container with nesting turned off, the agent runs as `patchmon` with a smaller sandbox, and you do not have to prepare anything. See [Agent Privilege Separation (Linux)](#agent-privilege-separation).

On a host where `systemctl` is installed but systemd is not running, as in some containers, the agent stays down after its update from 2.1.8 to 2.2.0. [Start it once by hand](#agent-down-without-running-systemd).

Two kinds of very old agents need your help. The host's page shows the version of its agent:

- **Agent 1.3.6** updates itself, but its service then stays stopped and the host goes offline. Run `sudo systemctl start patchmon-agent` on the host.
- **Agents older than 1.3.0** are shell scripts and cannot update themselves, although **Update Now** says that the update was queued. Run the install command from the host's page on the host.

##### Docker Monitoring After the Upgrade {#docker-monitoring-after-2-2-0}

**Docker monitoring stops on these hosts until you allow it.** The host's Docker status then says that `policy.yaml` blocks it. The **Docker** page lists the hosts this affects, once they run the new agent. To allow it, run this on each host whose containers you want to see:

```bash
sudo sh -c 'cd /etc/patchmon && [ -n "$(find . -prune -type d -user 0 \( ! -perm -020 ! -perm -002 -o -perm -1000 \))" ] || { echo "Nothing was changed: other accounts can replace files in /etc/patchmon, or it does not exist." >&2; exit 1; }; if [ -e policy.yaml ] || [ -L policy.yaml ]; then old=policy.yaml; [ -n "$(find policy.yaml -prune -type f -user 0 -links 1 ! -perm -020 ! -perm -002)" ] || { echo "Nothing was changed: /etc/patchmon/policy.yaml is not a plain file that only root can write." >&2; exit 1; }; else old=/dev/null; fi && d=$(mktemp -d .policy.XXXXXX) && sed "/^allow_docker_socket:/d" "$old" > "$d/policy.yaml" && printf "\nallow_docker_socket: true\n" >> "$d/policy.yaml" && chmod 0644 "$d/policy.yaml" && mv "$d/policy.yaml" policy.yaml && rmdir "$d"'
```

It sets `allow_docker_socket: true` in `/etc/patchmon/policy.yaml`. This gives the agent's account, `patchmon`, access to the Docker socket, which is equivalent to root on that host.

- **Before the upgrade:** Docker data carries on without a gap.
- **After the upgrade:** Docker data stops until you run the command, and is back within about two minutes. The agent restarts itself.

The command keeps the other settings in the file, and you can run it twice. If the file is not a plain file that only root can write, it changes nothing and says so. Then check the settings in the file, replace it with the command in step 9 below, and run this one again. If it says that other accounts can replace files in the folder, run `sudo chown root /etc/patchmon && sudo chmod o-w,+t /etc/patchmon`. A file or link that somebody put there stays, so replace the file with the command in step 9 below, check its settings, and run this command again. It expects one setting per line, as PatchMon writes them: edit a file in another form, such as `{allow_reboot: true}`, by hand. Do the same if it has `---` below the first setting, or line ends other than the usual Linux ones, for example from Windows. After editing the file by hand, check it with `sudo cat /etc/patchmon/policy.yaml`: no setting may appear twice.

On a host with `mode: report-only`, `allow_docker_socket: true` alone is not enough, because that mode refuses Docker access too. Such a host also needs another `mode`.

**Many hosts at once.** This works before and after the upgrade. Save the script below as `allow-docker.sh`. It does the same as the command above, and it leaves out hosts that have no Docker socket or no PatchMon agent. It changes nothing and says so if others can write to the file or replace it, if the file has more than one setting on a line, a setting twice, a second document after `---` or Windows line endings. You can run it as often as you like.

**On every host it changes, the account `patchmon` gets access that is equivalent to root.** Name only the hosts whose containers you want to see.

```sh
#!/bin/sh
set -eu
export LC_ALL=C
refuse() { echo "Refused, nothing was changed: $1" >&2; exit 1; }

[ "$(id -u)" = 0 ] || refuse "run this as root"
[ -S /var/run/docker.sock ] || { echo "Skipped: no Docker on this host"; exit 0; }
[ -d /etc/patchmon ] || { echo "Skipped: no PatchMon agent on this host"; exit 0; }

cd /etc/patchmon
[ -n "$(find . -prune -type d -user 0 \( ! -perm -020 ! -perm -002 -o -perm -1000 \))" ] ||
  refuse "other accounts can replace files in /etc/patchmon"

old=/dev/null
if [ -e policy.yaml ] || [ -L policy.yaml ]; then
  [ -n "$(find policy.yaml -prune -type f -user 0 -links 1 ! -perm -020 ! -perm -002)" ] ||
    refuse "/etc/patchmon/policy.yaml is not a plain file that only root can write"
  old=policy.yaml
fi
awk '
  /[\001-\010\013-\037\177]|\302\205|\342\200[\250\251]/ { bad = 1; exit }
  /^[ \t]*(#.*)?$/ { next }
  /^---[ \t]*$/ && !started { started = 1; next }
  !/^[a-z_]+:([ \t]|$)/ { bad = 1; exit }
  { started = 1; key = $0; sub(/:.*/, "", key) }
  key != "allow_docker_socket" && seen[key]++ { bad = 1; exit }
  END { exit bad }
' "$old" || refuse "/etc/patchmon/policy.yaml is not a simple list of settings, one per line and each only once. Edit it by hand"

if [ "$(grep -c '^allow_docker_socket:' "$old")" = 1 ] &&
  grep -Eq '^allow_docker_socket:[[:space:]]+true[[:space:]]*(#.*)?$' "$old"; then
  echo "Unchanged: Docker monitoring is already allowed"
  exit 0
fi

new=$(mktemp -d .policy.XXXXXX)
trap 'rm -f "$new/policy.yaml"; rmdir "$new"' EXIT
sed '/^allow_docker_socket:/d' "$old" > "$new/policy.yaml"
printf '\nallow_docker_socket: true\n' >> "$new/policy.yaml"
chmod 0644 "$new/policy.yaml"
mv "$new/policy.yaml" policy.yaml
echo "Changed: Docker monitoring is allowed"
```

- **With Ansible,** save this playbook as `allow-docker.yml` in the same folder:

  ```yaml
  - name: Allow PatchMon to read Docker
    hosts: "{{ docker_hosts }}"
    become: true
    gather_facts: false
    tasks:
      - name: Set allow_docker_socket in policy.yaml
        ansible.builtin.script:
          cmd: allow-docker.sh
          executable: /bin/sh
        register: docker_access
        changed_when: "'Changed:' in (docker_access.stdout | default(''))"

      - name: Show the result
        ansible.builtin.debug:
          msg: "{{ docker_access.stdout | trim }}"
        when: docker_access.stdout is defined
  ```

  Run it with your inventory, and put the group of hosts you chose in place of `docker_monitoring`. Without a group it stops with an error and changes nothing. Add `--ask-become-pass` if `sudo` asks for a password. With `--check`, Ansible skips the script, so that does not show what would change:

  ```bash
  ansible-playbook -i inventory.ini allow-docker.yml -e docker_hosts=docker_monitoring
  ```

- **Without Ansible,** list the hosts you chose in `hosts.txt`, one per line, and run this in the same folder. It needs a login with an SSH key and a `sudo` that asks for no password: a host where it asks is reported as `FAILED` and stays as it was. If you sign in as root, write `sh -s` instead of `sudo -n sh -s`:

  ```bash
  while read -r host || [ -n "$host" ]; do
    [ -n "$host" ] || continue
    echo "== $host"
    ssh -o BatchMode=yes -o ConnectTimeout=10 -- "$host" 'sudo -n sh -s' < allow-docker.sh ||
      echo "FAILED: $host" >&2
  done < hosts.txt
  ```

Each host answers with `Changed`, `Unchanged`, `Skipped` or `Refused`. Refused hosts are left as they were: check the file and the folder there, as described above.

To keep an agent running as root instead, write `run_as_root: true` into the file before the agent updates. Such an agent reads the Docker socket itself. See [Agent Privilege Separation (Linux)](#agent-privilege-separation).

**9. Check `policy.yaml` on hosts that already have it**

Version 2.1.8 and earlier ignore this file. The 2.2.0 agent follows `policy.yaml` in every patch run, also where it runs as root: on Windows, macOS and FreeBSD, and on Linux with `run_as_root: true` or without systemd or OpenRC. A host without the file is patched as before. `mode: report-only` stops patch runs on the host. `mode: security-only` stops them too, except on `dnf` and `yum`, where a run now installs security updates only, also when an agent that runs as root used to install everything. **A file the agent does not trust counts as `report-only`.** A refused run ends as failed, and its message names the file, the reason and the fix. Look at the file before you upgrade the agents:

| Platform | Command | Ready for 2.2.0 when |
|----------|---------|----------------------|
| Linux, FreeBSD, macOS | `sudo ls -l /etc/patchmon/policy.yaml; sudo cat /etc/patchmon/policy.yaml` | There is no such file, or the first line starts with `-rw-r--r--` and names `root` as the owner, and `mode` is missing or is the one you want |
| Windows, in PowerShell as administrator | `Get-Acl "$env:ProgramData\PatchMon\policy.yaml" \| Format-List Owner, AccessToString; Get-Content "$env:ProgramData\PatchMon\policy.yaml"` | There is no such file, or the owner is Administrators or SYSTEM, only those two have access, and `mode` is missing or is the one you want. If the file exists, also follow [Windows hosts with a `policy.yaml`](#windows-policy-file) once your server runs 2.2.0 |

On Linux, FreeBSD and macOS this replaces the file with a copy that only root can write. Run it only if the file exists:

```bash
sudo sh -c 'cd /etc/patchmon && [ -n "$(find . -prune -type d -user 0 \( ! -perm -020 ! -perm -002 -o -perm -1000 \))" ] || { echo "Nothing was changed: other accounts can replace files in /etc/patchmon, or it does not exist." >&2; exit 1; }; plain() { [ -n "$(find policy.yaml -prune -type f -links 1)" ]; }; plain && chown -h root policy.yaml && [ -n "$(find policy.yaml -prune -type f -user 0 -links 1)" ] || { echo "The file was not replaced: /etc/patchmon/policy.yaml is missing, a link or not a plain file." >&2; exit 1; }; d=$(mktemp -d .policy.XXXXXX) && cat policy.yaml > "$d/policy.yaml" && chmod 0644 "$d/policy.yaml" && mv "$d/policy.yaml" policy.yaml && rmdir "$d"'
```

It checks the folder and the file first:

- **Other accounts can replace files in the folder:** run `sudo chown root /etc/patchmon && sudo chmod o-w,+t /etc/patchmon`, then run the command above again. Repairing the folder does not make the file in it safe, so always do both.
- **The file is a link or not a plain file:** do not use its contents, because it can point to any file on the host. Remove it with `sudo rm /etc/patchmon/policy.yaml` and write the settings you want into a new file. Without the file the host is patched as before, whatever `mode` it had, so make sure no patch run is due until the new file is in place.

Afterwards, check the settings in the file: another account may have written them.

##### Windows Hosts With a `policy.yaml` {#windows-policy-file}

The 2.2.0 agent trusts the file only in a data folder that the 2.2.0 installer made. Until you have run that installer, it refuses patch runs on the host. **The installer moves an older data folder aside and does not bring `policy.yaml` back. Without the file, the host is patched and may be rebooted.** So save the file first and put it back straight after the install. Do this once your server runs 2.2.0, and make sure no patch run is queued or due for the host until you have finished. Use one PowerShell window, opened as administrator:

1. Save the file in a new folder that only administrators can open:

   ```powershell
   $save = "$env:ProgramFiles\PatchMon-policy-copy"
   New-Item -ItemType Directory -Path $save -ErrorAction Stop | Out-Null
   icacls $save /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F"
   Copy-Item -LiteralPath "$env:ProgramData\PatchMon\policy.yaml" -Destination "$save\policy.yaml" -ErrorAction Stop
   ```

2. Read the copy and check every setting, because on an old install other people may have been able to change the file. If something is wrong, correct it in the copy. If this shows an error or nothing, stop here:

   ```powershell
   Get-Content -LiteralPath "$save\policy.yaml"
   ```

3. On the host's page in PatchMon, choose **Actions > API keys**, then **Regenerate** on the **Quick Install** tab. Copy the install command and run it in the PowerShell window.

4. As soon as it has finished, put the file back:

   ```powershell
   Stop-Service PatchMonAgent
   Copy-Item -LiteralPath "$save\policy.yaml" -Destination "$env:ProgramData\PatchMon\policy.yaml" -ErrorAction Stop
   icacls "$env:ProgramData\PatchMon\policy.yaml" /reset
   icacls "$env:ProgramData\PatchMon\policy.yaml" /setowner "*S-1-5-32-544"
   Start-Service PatchMonAgent
   ```

5. Check what the agent makes of it:

   ```powershell
   & "$env:ProgramFiles\PatchMon\patchmon-agent.exe" diagnostics
   ```

   The **Host Policy** section must show the mode from your file. If it says that the file does not exist or is not trusted, do step 4 again.

6. When it is right, delete the copy:

   ```powershell
   Remove-Item -LiteralPath $save -Recurse
   ```

Later installs keep the file, because the folder is then the new one, as long as the PatchMon service is still on the machine. On a machine without the service, before the first install or after the agent was removed, the installer moves any existing data folder aside, `policy.yaml` included. Put the file in place after such an install, not before it.

##### What the Agent Makes of the File

Once an agent runs 2.2.0, it tells you itself what it makes of the file. `sudo patchmon-agent diagnostics` (on Windows, `& 'C:\Program Files\PatchMon\patchmon-agent.exe' diagnostics` as administrator) has a **Host Policy** section with the mode, whether patch runs are allowed, and the reason and the fix when they are not.

Two more things change with the 2.2.0 agent:

- **Docker Bench** runs one exact version of its image, so a host needs access to Docker Hub (or a registry mirror set up in Docker) for the first scan. An image you loaded onto the host by hand is no longer used.
- **SCAP content** from the server needs a signature, also where the agent runs as root. The official server images carry signed content. A server image you built yourself does not, so its agents keep the SCAP content they have.

**10. Remove the `guacd` service and upgrade**

In-browser RDP has been removed and the server no longer uses the `guacd` container. Follow [Upgrading to 2.2.0: in-browser RDP removed](#upgrading-to-2-2-0-rdp-removed), which ends with the `docker compose pull` and `docker compose up -d --remove-orphans` that perform the upgrade.

If several PatchMon servers use the same database, stop all of them before you start the first one on 2.2.0. A server that is still on the old version signs people out once the database is upgraded.

**11. Let the first start finish**

On its first start the new server applies its database migrations before it listens for connections, so PatchMon is unavailable until they finish. They add new tables and columns, copy your existing patch policies and each host's integration settings into Host Policies (see [what the upgrade changes](#upgrading-rollout-rings)), and add the uniqueness rules checked in step 2. No existing table or column is removed.

How long this takes depends mostly on how many patch runs the database holds. These figures were measured in a lab (Postgres 17 on a shared, busy server) and are examples, not guarantees:

| Install | Database size | Migrations | `docker compose up -d` to healthy |
|---------|---------------|------------|-----------------------------------|
| 6 hosts, 60 patch runs | under 10 MB | about 2 seconds | about 5 seconds |
| 200 hosts, 200,000 patch runs, 200,000 host package rows | about 300 MB | about 4 seconds | about 6 seconds |
| 2,000 hosts, 2 million patch runs, 2 million host package rows | about 3.4 GB | about 21 seconds | about 23 seconds |

Do not restart or stop the server while the migrations run. If the first start is interrupted, the next start stops with a `[migrate]` block that names the statement to run; see "Fix: Stuck on Dirty" in [Server Troubleshooting](#server-troubleshooting).

The upgrade is complete when `docker compose logs server` shows a `[migrate]` line ending `applied successfully (version N)` and `curl http://localhost:3000/health` returns `healthy`.

**12. After the upgrade**

- **`JWT_SECRET`.** Check that its value in your `.env` is a generated one, for example the 128 characters that `openssl rand -hex 64` prints, and not a command. If it is not: run `openssl rand -hex 64`, put the value it prints in place of the old one, and run `docker compose up -d server`. Everybody then has to sign in again; hosts, settings and saved passwords are not affected. You can do this before or after the upgrade. Leave `AI_ENCRYPTION_KEY` and `SESSION_SECRET` as they are, even if one of them is empty: PatchMon encrypts saved passwords and keys with them, and could no longer read those after a change.
- **Backup codes.** If you ever regenerated your two-factor backup codes in an earlier version, do it again in **My Profile**. That page did not show the new codes, so the ones you wrote down no longer work.
- **Gemini.** The Gemini API key is now sent in a request header. If you use Gemini, we recommend creating a new key after upgrading.
- **Scripts that use the API.** Some lists now have an end, for example 1,000 alerts in one answer: [Most Rows in One Answer](#most-rows-in-one-answer) shows how to get the rest. Requests that change the old patch policies (`/api/v1/patching/policies`) are answered with `410`.
- **Notification rules.** Rules set to **All events** also receive the new event types.
- **Windows machines.** If other people sign in to a Windows machine that runs the agent, [renew its key](#renewing-the-key-of-a-windows-host) after the upgrade.
- **Intune.** Download the scripts and `patchmon-settings.txt` again and build the package again. Your server's address and the token now go into `patchmon-settings.txt`. Create a new token for it, upload the package to the same app, then delete the old token. A package built earlier keeps the old scripts. See *Deploying the Windows Agent with Microsoft Intune* in the API & Integrations Guide.
- **Sign-in settings.** Changing the Discord sign-in settings or the SSO scopes now needs the **Manage Superusers** permission as well as **Manage Settings**. The built-in `admin` role does not have it; `superadmin` does.
- **Custom roles that manage administrators.** 2.2.0 adds the permissions **Manage licence**, **Reboot Hosts**, **Manage Approval Rules**, **View Fleet** and **Manage Fleet**. The upgrade gives them to the built-in `superadmin` and `admin` roles (and **Reboot Hosts** to `host_manager`), not to custom roles. A custom role can edit only users whose permissions it holds itself, so a role that was meant to do everything can no longer edit administrators.
  - **To allow it again:** a `superadmin` opens **Settings → Roles**, clicks the edit icon of that role, ticks the five permissions and saves.
  - **If the role should not reboot hosts,** leave **Reboot Hosts** off. It then cannot edit administrators, which is on purpose.
  - **Without a `superadmin`:** an `admin` can do the same, unless the role has **Manage Superusers**. In that case, make one account `superadmin` with the first `UPDATE` in step 2 of [Recovering administrator access](#recovering-administrator-access), and sign in again with it.
- **Hosts you had excluded from a patch policy.** Host Policies have no exclusions. The **Host Policies** page lists each of these hosts with what the upgrade did. Read the list before you give a policy an automatic trigger: see [below](#upgrading-rollout-rings).
- **Rollout rings.** If you already use Host Policies with rollout rings, open each policy and check its first ring. A rollout leaves out hosts whose trigger is **Manual**. If the first ring holds only such hosts, the policy patches nothing until you add another host to the ring or change the trigger.
- **Hosts that have never sent a report.** The server does not know their agent version, so it does not update their agent on its own. If such a host is connected, open it, go to the **Overview** tab and click **Update Now**. If the **Host Setup** window opens first, close it.
- **Proxmox hosts.** Once their agent is updated, they are listed as Proxmox VE, Proxmox Backup Server or Proxmox Mail Gateway instead of Debian. Change saved filters and integrations that look for `Debian`.
- **Guest names on Proxmox VE nodes.** The agent on a node sends PatchMon the names of all virtual machines and containers on it, and everyone who can view hosts sees them. To turn that off for a node, set `allow_guest_inventory: false` in its `policy.yaml`: see *Guest list of a Proxmox VE node* under [Agent Privilege Separation (Linux)](#agent-privilege-separation).
- **Log searches.** Server logs name an agent by `host_id` or by a short `agent_ref` instead of its API ID. See [Following One Agent in the Server Log](#following-one-agent-in-the-server-log).

#### What the upgrade to 2.2.0 changes in the database and in Host Policies {#upgrading-rollout-rings}

Some of the database migrations add indexes to the `patch_runs` table, and these are not built `CONCURRENTLY`. While they are being built, new patch runs and patch run output cannot be written, so the server finishes starting only once they are done. How long that takes depends on how many patch runs the database holds. On an install with a large patch history, upgrade outside a patching window.

The upgrade also copies each host's current Docker, compliance mode, OpenSCAP and Docker Bench settings into a host override, so the upgrade changes nothing on any host. Until those settings are removed from a host's override, or the override is removed, in **Host Policies > Host overrides**, the integration settings of the host's policies do not apply to it. The **Host Policies** page lists these hosts in an upgrade-notes banner until they are acknowledged. See Host Policies in the admin guide.

Patch policies are copied into Host Policies, which have no exclusions. Where the policy a host was excluded from now applies to it through a group, the upgrade to 2.2.0 sets the host's trigger to **Manual** in its own override, so no policy patches it on its own. This also happens on an install that already has Host Policies. Three kinds of excluded host are not changed: a host that a rollout ring of the policy names, a host whose override already has a schedule of its own, and a host to which that policy does not apply now, because another policy comes first or the host is not in its group. Such a host is patched if a policy with an automatic trigger applies to it, now or later. The same banner lists every excluded host with what the upgrade did, so check it before you give a policy an automatic trigger.

Names longer than 255 characters are shortened to 255. This applies to the names of hosts, notification destinations and scheduled reports, and to the first and last names of users.

#### Upgrading to 2.2.0: when manual patch runs start {#upgrading-to-2-2-0-manual-runs}

From 2.2.0 the host policy decides when a run that a person or an AI assistant starts begins: **Manual patch runs start** in the **Schedule** section of the policy or host override. The old patch policies no longer count. Automatic runs do not change.

Most hosts start as before. If you come from 2.1.8 or older, only hosts that are in several groups with different patch policies can start at another time. During the upgrade PatchMon compares the old and the new start of every host. Where they differ, the **Host Policies** page lists the host in a banner with both starts. Hosts with the same change are grouped; open a group to page through its hosts or search them, or click **Download CSV** for the whole list. Check this list before you start the next patch runs:

- **Manual patch runs start at another time.** The host is in several groups whose old patch policies differed, and which one applied was not defined. On a server that already had Host Policies before this upgrade, there are three more reasons:
  - The host policy has its own time zone. A fixed time is now in that zone, before it was in the organisation time zone.
  - The trigger of the policy is **When updates are available, after a delay**. Its number of minutes is now also the delay of manual runs.
  - The host was moved to a host policy that sets no manual timing. Its runs now start immediately.
- **Manual patch runs are refused until a start time is set.** This can only happen on a server that already had Host Policies before this upgrade. The policy editor there dropped the number of minutes of a delay when a policy was saved. The upgrade puts the number back from the old patch policy, except where it is not certain or where it would also delay automatic runs. Where it is missing, a run starts only with **Run immediately** until you enter the number. If one host of the policy has the trigger **When updates are available, after a delay** in its own override, the upgrade writes the delay its automatic runs have now into that override, so that they stay the same. That host then keeps its own delay: a later change to the Default policy no longer reaches it.

To change a start time, open the policy or the host override, set **Manual patch runs start** and save. Then click **Acknowledge** in the banner. The button names how many hosts it covers and clears the list for all of them.

#### Upgrading to 2.2.0: in-browser RDP removed {#upgrading-to-2-2-0-rdp-removed}

PatchMon 2.2.0 no longer includes in-browser RDP for Windows hosts, and the server no longer uses the `guacd` container. Everything else, including the SSH terminal, works as before.

`docker compose pull` does not change your compose file, so tidy it up by hand:

1. Delete the `guacd` service from your `docker-compose.yml`.
2. In the `server` service, delete the `GUACD_ADDRESS` line under `environment:` (and the `environment:` key itself if nothing else is under it). Delete any `GUACD_ADDRESS` or `GUACD_PATH` line from `.env` as well. The server ignores both variables, so leaving them in place does no harm.
3. Pull and recreate the stack. `--remove-orphans` removes the old `guacd` container:

   ```bash
   docker compose pull
   docker compose up -d --remove-orphans
   ```

4. Optionally, delete the image: `docker image rm guacamole/guacd:1.6.0`.

On Windows hosts, the agent ignores an `integrations.rdp-proxy-enabled` key left in `config.yml` and removes it the next time it writes the file.

#### Migrating from 1.4.2 to 2.0.0 {#migrating-from-1-4-2-to-2-0-0}

PatchMon 2.0.0 replaced the separate `backend` and `frontend` containers with a single `server` container, so a 1.4.2 stack cannot be upgraded with `docker compose pull` alone. The migration script `tools/migrate1-4-2_to_2-0-0.sh` in the PatchMon repository converts your compose directory to the new layout.

**What the script does**

1. Checks that `docker-compose.yml` exists, that Docker and the Compose plugin are installed, and that the compose file still uses the 1.4.2 layout. It stops without changing anything if the stack is already migrated.
2. Downloads the current `docker/docker-compose.yml` and `docker/env.example` from the `main` branch and checks that they look valid. Because these use the `latest` image tag, you end up on the newest 2.x release rather than exactly 2.0.0. Set `UPSTREAM` to a different raw base URL if you need to pull them from somewhere else.
3. Copies your `docker-compose.yml` and `.env` (if you have one) into a `backup-1-4-2-<timestamp>/` folder next to them.
4. Runs `docker compose down`, then installs the new compose file and `.env` template.
5. Fills in each variable the new template contains with its value from your old `.env`, falls back to values written directly in the old compose file where `.env` had none (for example `JWT_SECRET`, `CORS_ORIGIN`, the Postgres settings, and the Redis password from either the backend environment or `--requirepass`), and merges `CORS_ORIGIN` and `CORS_ORIGINS` into a single `CORS_ORIGIN`. Variables the 2.x template no longer has are dropped; they remain in the backup folder.
6. Writes `COMPOSE_PROJECT_NAME` if your project was not called `patchmon`, so the existing data volumes are reused.
7. If the old `frontend` service was published on a port other than 3000, sets `PORT` to that port.

The script does **not** start the new stack, and it does **not** back up your database.

**Before you start**

- Bash, `curl`, Docker and the Docker Compose plugin on the host.
- Back up the database while the 1.4.2 stack is still running. The 2.0.0 server migrates the schema on first start, so restoring the old compose files alone is not enough to go back:

  ```bash
  [ -e patchmon-1.4.2.sql ] && echo 'STOP: this file exists already' || \
  docker compose exec -T database pg_dump -U patchmon_user -d patchmon_db > patchmon-1.4.2.sql
  ```

  Check that the file is complete. This must print `complete`. If it prints nothing, delete the file and make the backup again, while 1.4.2 is still running:

  ```bash
  grep -q '^-- PostgreSQL database dump complete' patchmon-1.4.2.sql && echo complete
  ```
- You end up on the newest 2.x release, which has stricter rules for accounts. Run the three queries in step 2 of [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0) as well, and resolve any duplicates first.

**Run the migration**

From your PatchMon compose directory (the one containing `docker-compose.yml` and `.env`):

```bash
curl -fsSL -o migrate1-4-2_to_2-0-0.sh https://raw.githubusercontent.com/PatchMon/PatchMon/refs/heads/main/tools/migrate1-4-2_to_2-0-0.sh
less migrate1-4-2_to_2-0-0.sh
bash migrate1-4-2_to_2-0-0.sh
```

You can also pass the compose directory as the first argument instead of running it from there. Review the new `.env` and `docker-compose.yml`, then start the stack:

```bash
docker compose up -d
```

**Verify**

- `docker compose ps` shows `server`, `database` and `redis` running, and `server` becomes healthy.
- `docker compose logs server` contains a `[migrate]` line ending `applied successfully (version N)`, where `N` is a number, and no errors after it.
- You can log in with your existing account, and your hosts, packages and history are present.
- Agents reconnect and their last check-in time updates.

If the server exits straight after the `applied successfully` line, check the server logs (see **Troubleshooting** below) and that `REDIS_PASSWORD` and the database settings in `.env` are set.

**Roll back**

**Do not run the backup command above again.** You need the backup you made with 1.4.2.

If the script fails part-way, it prints the commands to restore your original files from the backup folder. If 2.0.0 has already started against your database, restore the database as well:

```bash
{ grep -q '^-- PostgreSQL database dump complete' patchmon-1.4.2.sql || { echo 'STOP: the backup is missing or incomplete'; false; }; } && \
P=$(docker compose config | sed -n 's/^name: //p') && [ -n "$P" ] && \
docker compose down && \
cp backup-1-4-2-<timestamp>/docker-compose.yml docker-compose.yml && \
cp backup-1-4-2-<timestamp>/.env .env && \
docker volume rm -f "${P}_postgres_data" && \
{ [ -z "$(docker volume ls -q -f label=com.docker.compose.project="$P" -f label=com.docker.compose.volume=postgres_data)" ] || { echo 'STOP: the database volume is still there'; false; }; } && \
docker compose up -d --wait database && \
docker compose exec -T database psql -v ON_ERROR_STOP=1 -1 -U patchmon_user -d patchmon_db < patchmon-1.4.2.sql && \
docker compose up -d
```

Paste it as one block. It first checks the backup, and stops before it deletes anything if something is wrong with it. If it stops with an error later on, your backup file is not changed. Correct the cause and paste the block again.

Replace `<timestamp>` with the one of your backup folder. If you had no `.env` before migrating, replace the line that copies `.env` with `rm -f .env && \`.

**Clean up**

The `agent_files` and `branding_assets` volumes from 1.4.2 are no longer used. Once you are sure 2.0.0 is working, remove them with `docker volume rm <project>_agent_files <project>_branding_assets`. Keep `patchmon-1.4.2.sql` until then as well.

#### Why the newest version can take a day to appear

Publishing a release and announcing it to running instances are two separate steps.

Your instance checks for a newer server version once a day, and that check reads a value we only update after a release has been through our phased rollout. So for roughly the first 24 hours after a new version appears on GitHub, it is normal for PatchMon to keep showing an older version as the latest available, and for the `server_update` alert not to have fired yet. Nothing is wrong with your install. It will pick the new version up on a following daily check.

The delay is deliberate. Releasing in phases means a version is running in the wild for a while before every instance is told about it, so any problem is caught before the whole community is prompted to upgrade.

If you would rather not wait, pull the new image whenever you like. The version check only controls the notification, never your ability to upgrade.

---

### Reverse Proxy Setup

PatchMon listens on port `3000` inside the container, mapped to port `3000` on the host by default. Point your reverse proxy at `http://<host>:3000`.

When deploying behind a reverse proxy, ensure:

- WebSocket connections are passed through. PatchMon uses WebSockets for agent communication, the SSH terminal, and live patch logs.
- `X-Forwarded-For` and `X-Forwarded-Proto` are sent, so PatchMon knows the client's address and that the connection is HTTPS.
- The host name users type reaches PatchMon, in `X-Forwarded-Host` or in `Host`, and is listed in `CORS_ORIGIN`. Any other name gets 403 (`cors_mismatch` or `host_mismatch`).

If you use Nginx Proxy Manager, enable "Websockets Support" on the proxy host entry.

---

### Troubleshooting

#### Server fails to start: database connection refused

The server waits for the database health check before starting. It then retries its first connection to the database, and then to Redis, logging a `[startup] database not ready (attempt n/max)` or `[startup] redis not ready` line for each failure, up to `PM_DB_CONN_MAX_ATTEMPTS` times, `PM_DB_CONN_WAIT_INTERVAL` seconds apart. When the connection is refused this takes about a minute by default. Each attempt can also wait up to `DB_CONNECT_TIMEOUT` seconds, so a database or Redis that drops packets instead of refusing them can take several minutes (up to about six each with the defaults) before the server gives up. A wrong password, a database that does not exist or a certificate error stops it straight away. If it still fails:

```bash
# Check that the database container is healthy
docker compose ps

# Check database logs
docker compose logs database
```

Verify that `POSTGRES_USER`, `POSTGRES_PASSWORD`, and `POSTGRES_DB` in your `.env` are set and consistent.

#### Server fails to start: Redis connection refused

```bash
docker compose logs redis
```

Verify that `REDIS_PASSWORD` in your `.env` is set. The Redis container uses this value in its startup command (`--requirepass`).

At startup the server logs a `connecting to redis` line whose `addr` field shows the Redis address it resolved (for example `redis:6379`), and the same address appears in the `[fatal] redis` line if the connection fails. If it shows `localhost:6379`, `REDIS_HOST` is not reaching the `server` container: check the variable is set in `.env` (or the service's `environment:` block) and recreate the container.

#### Server exits straight after the migrations are applied

The server stopped on a fatal startup error, most often Redis being unreachable or rejecting `REDIS_PASSWORD`. Fatal startup errors are always printed to the container output as a line starting `[fatal]`, even when `ENABLE_LOGGING=false`, so check `docker compose logs server` for it.

#### Checking server logs

```bash
# Follow live logs
docker compose logs -f server

# Last 100 lines
docker compose logs --tail=100 server
```

#### Resetting to a clean state

> **Warning:** This deletes all PatchMon data. Only do this on a fresh install where you want to start over.

```bash
docker compose down -v
docker compose up -d
```

#### Port 3000 already in use

Set another port in `.env` and update `CORS_ORIGIN` to match. The published port follows `PORT`, so the compose file needs no change:

```env
PORT=8080
CORS_ORIGIN=http://localhost:8080
```

Then run `docker compose up -d`. If agents connect to that port directly, change it in **Settings → Server URL** as well.

---

## Chapter 2: Installing PatchMon on Kubernetes {#installing-patchmon-on-kubernetes-helm}

### Overview

There are two ways to run PatchMon on Kubernetes:

- **The community Helm chart**, covered by most of this chapter. Best if you want values-driven configuration and upgrades handled for you.
- **Plain manifests**, covered by [Deploying with plain manifests](#deploying-with-plain-manifests). Best if you deploy with Argo CD or Flux, or you simply want to see and own every object. This is also the route to follow on k3s.

Either way, read the "Important: PatchMon 2.0 architecture" note below first, because it explains what changed from the 1.4.x Node.js stack.

The community Helm chart for PatchMon deploys the server on any Kubernetes 1.19+ cluster. It is maintained in a separate repository:

- Chart repository: [github.com/RuTHlessBEat200/PatchMon-helm](https://github.com/RuTHlessBEat200/PatchMon-helm)
- Application repository: [github.com/PatchMon/PatchMon](https://github.com/PatchMon/PatchMon)

> **Verify against the latest chart.** This page describes the chart values shape. The chart is community-maintained and may be a version or two behind the latest PatchMon release. Always check the [chart's own README](https://github.com/RuTHlessBEat200/PatchMon-helm) for the current value names and defaults before upgrading.

#### Important: PatchMon 2.0 architecture

The Helm chart was originally written against the 1.4.x Node.js stack, which shipped a separate `patchmon-backend` and `patchmon-frontend` image and used BullMQ for background jobs. **PatchMon 2.0 consolidates everything into a single Go binary**: the React frontend is embedded, `chi` serves both `/api/*` and the SPA, background jobs run on [Asynq](https://github.com/hibiken/asynq), and schema migrations are applied automatically at boot by [golang-migrate](https://github.com/golang-migrate/migrate).

Practical implications for the chart:

| Concept | 1.4.x (Node) | 2.0+ (Go) |
|---|---|---|
| Containers | `patchmon-backend` + `patchmon-frontend` | Single `patchmon-server` |
| Queue | BullMQ | Asynq |
| Migrations | Prisma | golang-migrate (embedded, automatic) |
| Listen port | backend 3001, frontend 3000 | server 3000 (both `/api/*` and SPA) |

If your version of the chart still ships with separate backend and frontend deployments, set the frontend deployment to `enabled: false` and point your Ingress exclusively at the backend image tagged `ghcr.io/patchmon/patchmon-server:2.0.0` or later, exposed on port 3000. Where the chart's values file uses `backend.env.*` keys, those now map to the single `patchmon-server` container's environment.

---

### Prerequisites

- Kubernetes 1.19+
- Helm 3.0+
- A PersistentVolume provisioner in the cluster (for PostgreSQL and Redis data)
- An Ingress controller (e.g. NGINX Ingress) for external access (strongly recommended)
- cert-manager for automatic TLS certificate management (optional)

---

### Container Images

| Component | Image | Default Tag |
|-----------|-------|-------------|
| Server | `ghcr.io/patchmon/patchmon-server` | See the chart's `values.yaml` |
| Database | `docker.io/postgres` | `18-alpine` |
| Redis | `docker.io/redis` | `8-alpine` |

#### Available tags (server image)

| Tag | Description |
|-----|-------------|
| `latest` | Latest stable release |
| `x.y.z` | Exact version pin (e.g. `2.2.0`) |
| `x.y` | Latest patch in a minor series (e.g. `2.2`) |
| `x` | Latest minor and patch in a major series (e.g. `2`) |
| `edge` | Latest development build from the main branch, published separately as `ghcr.io/patchmon/patchmon-server-edge:edge`. Unstable, for testing only. |

---

### Quick Start

The quickest way to try PatchMon on Kubernetes is the provided `values-quick-start.yaml`. It contains placeholder secrets and sensible defaults for a single-command install.

> **Warning:** `values-quick-start.yaml` ships with placeholder secrets and is intended for evaluation only. Never use it in production without replacing all secret values.

#### 1. Install the chart

```bash
wget https://raw.githubusercontent.com/RuTHlessBEat200/PatchMon-helm/refs/heads/main/examples/values-quick-start.yaml

helm install patchmon oci://ghcr.io/ruthlessbeat200/charts/patchmon \
  --namespace patchmon \
  --create-namespace \
  --values values-quick-start.yaml
```

#### 2. Wait for pods to become ready

```bash
kubectl get pods -n patchmon -w
```

The server pod runs embedded migrations on first boot. Follow the logs to watch them apply:

```bash
kubectl logs -n patchmon statefulset/patchmon-dev-server -f
```

#### 3. Access PatchMon

If an Ingress is configured, open the host you set (e.g. `https://patchmon.example.com`).

Without Ingress, use port-forwarding:

```bash
kubectl port-forward -n patchmon svc/patchmon-dev-server 3000:3000
```

Then open `http://localhost:3000` and complete the [first-time admin setup](#first-time-admin-setup).

---

### Production Deployment

For production, start from `examples/values-prod.yaml` in the chart repository. The example below demonstrates how to:

- Use an external Kubernetes Secret (managed by SOPS, Sealed Secrets, or External Secrets Operator) instead of inline passwords
- Configure HTTPS with cert-manager
- Set `corsOrigin` to the external URL your users access (comma-separate multiple URLs with no spaces if PatchMon is reached from more than one origin)

#### 1. Create your secrets

The chart does **not** auto-generate secrets. You must supply them yourself.

Required secrets for a PatchMon 2.0 deployment:

| Key | Description |
|-----|-------------|
| `postgres-password` | PostgreSQL password |
| `redis-password` | Redis password |
| `jwt-secret` | JWT signing secret used by the server |
| `ai-encryption-key` | Encryption key used for AI provider credentials, bootstrap tokens, and other secrets at rest |
| `oidc-client-secret` | OIDC client secret (only when OIDC is enabled) |

**Example: creating a Secret manually**

```bash
kubectl create namespace patchmon

kubectl create secret generic patchmon-secrets \
  --namespace patchmon \
  --from-literal=postgres-password="$(openssl rand -hex 32)" \
  --from-literal=redis-password="$(openssl rand -hex 32)" \
  --from-literal=jwt-secret="$(openssl rand -hex 64)" \
  --from-literal=ai-encryption-key="$(openssl rand -hex 32)"
```

**Recommended secret-management tools for production:**

- [SOPS](https://github.com/getsops/sops): encrypt secrets in Git
- [Sealed Secrets](https://github.com/bitnami-labs/sealed-secrets): cluster-only decryption
- [External Secrets Operator](https://external-secrets.io/): sync secrets from Vault, AWS Secrets Manager, etc.

#### 2. Create your values file

Start from `examples/values-prod.yaml` in the chart repository and adjust:

```yaml
global:
  storageClass: "your-storage-class"
  imageTag: "2.2.0"

fullnameOverride: "patchmon-prod"

server:
  env:
    # Comma-separate with no spaces to allow multiple origins, e.g.
    # "https://patchmon.example.com,https://patchmon.internal.lan"
    corsOrigin: "https://patchmon.example.com"
    serverProtocol: "https"
    serverHost: "patchmon.example.com"
    serverPort: "443"
    enableHsts: "true"
    trustProxy: "true"
  existingSecret: "patchmon-secrets"
  existingSecretJwtKey: "jwt-secret"
  existingSecretAiEncryptionKey: "ai-encryption-key"

database:
  auth:
    existingSecret: "patchmon-secrets"
    existingSecretPasswordKey: "postgres-password"

redis:
  auth:
    existingSecret: "patchmon-secrets"
    existingSecretPasswordKey: "redis-password"

secret:
  create: false

ingress:
  enabled: true
  className: nginx
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt-prod
    nginx.ingress.kubernetes.io/proxy-read-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
  hosts:
    - host: patchmon.example.com
      paths:
        - path: /
          pathType: Prefix
          service:
            name: server
            port: 3000
  tls:
    - secretName: patchmon-tls
      hosts:
        - patchmon.example.com
```

> **Verify against the latest chart.** The exact value keys (`server.*` vs `backend.*`) depend on whether the chart has been updated for 2.0. If your chart still splits backend and frontend, set `frontend.enabled: false` and expose only the backend on port 3000.

#### 3. Install

```bash
helm install patchmon oci://ghcr.io/ruthlessbeat200/charts/patchmon \
  --namespace patchmon \
  --create-namespace \
  --values values-prod.yaml
```

---

### Configuration Reference

> **Verify against the latest chart.** The table below reflects the original chart value names. 2.0 versions of the chart are expected to drop the separate `frontend.*` block and consolidate everything under a single `server.*` block. Always diff against the chart's `values.yaml` before changing things.

#### Global Settings

| Parameter | Description | Default |
|-----------|-------------|---------|
| `global.imageRegistry` | Override the image registry for all components | `""` |
| `global.imageTag` | Override the image tag for the PatchMon image (takes priority over individual tags) | `""` |
| `global.imagePullSecrets` | Image pull secrets applied to all pods | `[]` |
| `global.storageClass` | Default storage class for all PVCs | `""` |
| `nameOverride` | Override the chart name used in resource names | `""` |
| `fullnameOverride` | Override the full resource name prefix | `""` |
| `commonLabels` | Labels added to all resources | `{}` |
| `commonAnnotations` | Annotations added to all resources | `{}` |

#### Database (PostgreSQL)

| Parameter | Description | Default |
|-----------|-------------|---------|
| `database.enabled` | Deploy the PostgreSQL StatefulSet | `true` |
| `database.image.registry` | Image registry | `docker.io` |
| `database.image.repository` | Image repository | `postgres` |
| `database.image.tag` | Image tag | `18-alpine` |
| `database.auth.database` | Database name | `patchmon_db` |
| `database.auth.username` | Database user | `patchmon_user` |
| `database.auth.password` | Database password (required unless `existingSecret` is set) | `""` |
| `database.auth.existingSecret` | Existing Secret containing the password | `""` |
| `database.auth.existingSecretPasswordKey` | Key inside the existing Secret | `postgres-password` |
| `database.persistence.enabled` | Enable persistent storage | `true` |
| `database.persistence.size` | PVC size | `5Gi` |
| `database.resources.requests.cpu` | CPU request | `100m` |
| `database.resources.requests.memory` | Memory request | `128Mi` |
| `database.resources.limits.memory` | Memory limit | `1Gi` |
| `database.service.port` | Service port | `5432` |

#### Redis

| Parameter | Description | Default |
|-----------|-------------|---------|
| `redis.enabled` | Deploy the Redis StatefulSet | `true` |
| `redis.image.tag` | Image tag | `8-alpine` |
| `redis.auth.password` | Redis password (required unless `existingSecret` is set) | `""` |
| `redis.auth.existingSecret` | Existing Secret containing the password | `""` |
| `redis.auth.existingSecretPasswordKey` | Key inside the existing Secret | `redis-password` |
| `redis.persistence.enabled` | Enable persistent storage | `true` |
| `redis.persistence.size` | PVC size | `5Gi` |
| `redis.resources.requests.memory` | Memory request | `10Mi` |
| `redis.resources.limits.memory` | Memory limit | `512Mi` |
| `redis.service.port` | Service port | `6379` |

#### Server (PatchMon 2.0)

In 2.0 the server is a single Go binary that serves `/api/*` and the embedded React SPA on port 3000. In chart versions that have not yet been updated for 2.0, the equivalent values live under `backend.*` and `frontend.enabled` should be set to `false`.

| Parameter | Description | Default |
|-----------|-------------|---------|
| `server.enabled` | Deploy the PatchMon server | `true` |
| `server.image.registry` | Image registry | `ghcr.io` |
| `server.image.repository` | Image repository | `patchmon/patchmon-server` |
| `server.image.tag` | Image tag (overridden by `global.imageTag` if set) | `2.0.2` |
| `server.replicaCount` | Number of replicas | `1` |
| `server.jwtSecret` | JWT signing secret (required unless `existingSecret` is set) | `""` |
| `server.aiEncryptionKey` | Encryption key for secrets at rest | `""` |
| `server.existingSecret` | Name of an existing Secret for JWT and encryption key | `""` |
| `server.existingSecretJwtKey` | Key for `JWT_SECRET` inside the existing Secret | `jwt-secret` |
| `server.existingSecretAiEncryptionKey` | Key for `AI_ENCRYPTION_KEY` inside the existing Secret | `ai-encryption-key` |
| `server.resources.requests.cpu` | CPU request | `100m` |
| `server.resources.requests.memory` | Memory request | `256Mi` |
| `server.resources.limits.memory` | Memory limit | `1Gi` |
| `server.service.port` | Service port | `3000` |
| `server.autoscaling.enabled` | Enable HPA | `false` |

> **Migrations:** The PatchMon server runs migrations automatically at boot via embedded `golang-migrate`. You do **not** need a dedicated migration Job; remove it from the chart if one is present.

##### Server environment variables

The chart sets the environment variables of the server from its `server.env.*` keys. It passes on only the keys it knows, written as in `corsOrigin`: a key such as `CORS_ORIGIN` there has no effect. Set any other variable under `server.extraEnv`, as a list of `name` and `value`. The chart's `values.yaml` lists the keys your chart version has. See the [Environment Variables Reference](#patchmon-environment-variables-reference) for the full list.

| Key | Description | Default |
|-----|-------------|---------|
| `corsOrigin` | Browser origin(s) allowed to use PatchMon; must match the URL users type in their browser. Comma-separate to allow more than one, e.g. `https://patchmon.example.com,https://patchmon.internal.lan` | `http://patchmon.example.com` |
| `enableHsts` | Enable HSTS header for HTTPS | `false` |
| `trustProxy` | Trust proxy headers when behind an Ingress controller | `true` |
| `enableLogging` | Enable structured logging to stdout | `true` |
| `logLevel` | Log level (`debug`, `info`, `warn`, `error`) | `info` |

> **Tip:** Many of these can be changed later from the Settings UI without a restart of the whole cluster. See Settings in the web UI.

##### OIDC / SSO

The chart sets these from `server.oidc.*`:

| Key | Description | Default |
|-----|-------------|---------|
| `enabled` | Enable OIDC authentication | `false` |
| `issuerUrl` | OIDC issuer URL | `""` |
| `clientId` | OIDC client ID | `""` |
| `clientSecret` | OIDC client secret. If you use `server.existingSecret`, store it there under the key `oidc-client-secret` instead, and name that Secret in `server.oidc.existingSecret` too | `""` |
| `scopes` | Space-separated scopes | `openid profile email` |
| `autoCreateUsers` | Auto-provision users on first login | `true` |
| `defaultRole` | Default role for new OIDC users | `user` |
| `syncRoles` | Sync roles from OIDC group claims on each login | `true` |
| `disableLocalAuth` | Disable local username/password authentication | `false` |

Full OIDC configuration and group-to-role mapping variables are documented in the [Environment Variables Reference](#patchmon-environment-variables-reference).

#### Ingress

| Parameter | Description | Default |
|-----------|-------------|---------|
| `ingress.enabled` | Enable Ingress resource | `true` |
| `ingress.className` | Ingress class name | `""` |
| `ingress.annotations` | Ingress annotations | `{}` |
| `ingress.hosts` | List of Ingress host rules | see chart `values.yaml` |
| `ingress.tls` | TLS configuration | `[]` |

**Required annotations for WebSocket support (agent WS and live patch streaming):**

```yaml
ingress:
  annotations:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
```

For detailed reverse proxy configuration (Nginx, Caddy, Traefik), see [Reverse proxy examples](#reverse-proxy-examples).

---

### Persistent Volumes

| PVC | Component | Purpose | Default Size |
|-----|-----------|---------|--------------|
| `postgres-data` | Database | PostgreSQL data directory | `5Gi` |
| `redis-data` | Redis | Redis data directory | `5Gi` |

> **No agent files volume in 2.0.** In 1.4.x, agent binaries and SCAP compliance content were stored on a `agent-files` PVC. From 2.0 both are **part of the server image**, so no application-specific volume is required. If your chart still declares `backend.persistence`, it can be removed.

---

### Updating PatchMon

#### Using `global.imageTag`

```bash
helm upgrade patchmon oci://ghcr.io/ruthlessbeat200/charts/patchmon \
  -n patchmon \
  -f values-prod.yaml \
  --set global.imageTag=2.2.0
```

When the new pod starts, `golang-migrate` applies any pending schema migrations automatically. No manual Job is required.

Before moving to 2.2.0, work through [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0), and at least back up the database and run its duplicate username and email check against your PatchMon database. An earlier image will not start against a database that 2.2.0 has upgraded. Stop the old server first, so that both versions never run at the same time:

```bash
kubectl scale -n patchmon statefulset/patchmon-prod-server --replicas=0
```

The name is your `fullnameOverride` followed by `-server`. With the plain manifests below it is `deploy/patchmon-server`.

The upgrade then starts the new version. If your chart or manifest does not set the number of replicas, scale it back to `1` afterwards.

#### Pinning individual tags

```yaml
server:
  image:
    tag: "2.2.0"
```

#### Upgrading the chart version

```bash
helm upgrade patchmon oci://ghcr.io/ruthlessbeat200/charts/patchmon \
  --namespace patchmon \
  --values values-prod.yaml \
  --wait --timeout 10m
```

Check the [chart releases page](https://github.com/RuTHlessBEat200/PatchMon-helm/releases) and the [PatchMon releases page](https://github.com/PatchMon/PatchMon/releases) before upgrading.

> **Note:** For about the first 24 hours after a release is published, PatchMon may still report an older version as the latest available. That is expected and is part of our phased rollout. See [Why the newest version can take a day to appear](#why-the-newest-version-can-take-a-day-to-appear) in the Docker chapter.

---

### Uninstalling

```bash
# Uninstall the release
helm uninstall patchmon -n patchmon

# Clean up PVCs (this deletes all data)
kubectl delete pvc -n patchmon -l app.kubernetes.io/instance=patchmon
```

---

### Advanced Configuration

#### Custom image registry (air-gapped)

```yaml
global:
  imageRegistry: "registry.example.com"
```

This changes every image pull to use the specified registry:

- `registry.example.com/postgres:18-alpine`
- `registry.example.com/redis:8-alpine`
- `registry.example.com/patchmon/patchmon-server:2.2.0`

#### Number of server replicas

Run one server replica, and leave `server.autoscaling.enabled` at `false`. With several replicas, background jobs and agent commands are coordinated through Redis, but live patch output and SSH terminals in Proxy mode work only when the browser and the agent reach the same replica. Session affinity at the Ingress cannot guarantee that, because it steers the browser and not the agent. Patch results are still recorded.

#### Using an external database

Disable the built-in database and name the external PostgreSQL instance:

```yaml
database:
  enabled: false
  host: "external-db.example.com"
  port: 5432
  auth:
    database: "patchmon"
    username: "patchmon"
    existingSecret: "patchmon-secrets"
    existingSecretPasswordKey: "postgres-password"
```

The key must hold the password of that database user. Use a password of letters and digits only: the chart puts it into a connection URL as it is, where characters such as `@`, `/` or `#` break the address.

#### OIDC / SSO integration

```yaml
server:
  existingSecret: "patchmon-secrets"
  oidc:
    enabled: true
    issuerUrl: "https://auth.example.com/realms/master"
    clientId: "patchmon"
    existingSecret: "patchmon-secrets"
    existingSecretClientSecretKey: "oidc-client-secret"
    scopes: "openid profile email groups"
    buttonText: "Login with SSO"
    autoCreateUsers: true
    syncRoles: true
    groups:
      admin: "patchmon-admins"
```

Store the client secret in the Secret named in `server.existingSecret`, under the key `oidc-client-secret`. The chart builds the callback address from `serverProtocol`, `serverHost` and `serverPort` under `server.env`.

---

### Deploying with plain manifests {#deploying-with-plain-manifests}

If you deploy through Argo CD or Flux, or you would rather own every object yourself, you can skip Helm entirely. The manifests below are a complete, working stack: PostgreSQL, Redis, the PatchMon server, a Service, and an Ingress.

They are written for k3s with [Longhorn](https://longhorn.io/) storage and the built-in Traefik Ingress controller, because that is a common self-hosted combination, but they work on any cluster once you change `storageClassName` and `ingressClassName` to suit.

> **Read the volume note before you deploy.** The single most common mistake when writing PostgreSQL manifests by hand costs you your database on the first redeploy. It is explained in [The PostgreSQL data directory](#the-postgresql-data-directory) below, and the manifests here already account for it.

#### 1. Create the namespace and secrets

```bash
kubectl create namespace patchmon

kubectl create secret generic patchmon-secrets \
  --namespace patchmon \
  --from-literal=JWT_SECRET="$(openssl rand -hex 64)" \
  --from-literal=SESSION_SECRET="$(openssl rand -hex 64)" \
  --from-literal=AI_ENCRYPTION_KEY="$(openssl rand -hex 64)" \
  --from-literal=POSTGRES_PASSWORD="$(openssl rand -hex 32)" \
  --from-literal=REDIS_PASSWORD="$(openssl rand -hex 32)"
```

If you keep your manifests in Git, do not commit these in plain text. Use [Sealed Secrets](https://github.com/bitnami-labs/sealed-secrets), [SOPS](https://github.com/getsops/sops), or the [External Secrets Operator](https://external-secrets.io/) instead. The keys above are consumed as environment variables, so keep the names exactly as written.

#### 2. Apply the manifests

Save this as `patchmon.yaml`, change `patchmon.example.com` to your own hostname in both the ConfigMap and the Ingress, and apply it.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: patchmon-config
  namespace: patchmon
data:
  # Must match exactly the URL your users open PatchMon on.
  CORS_ORIGIN: "https://patchmon.example.com"
  POSTGRES_HOST: "patchmon-db"
  POSTGRES_USER: "patchmon_user"
  POSTGRES_DB: "patchmon_db"
  REDIS_HOST: "patchmon-redis"
  REDIS_PORT: "6379"
  REDIS_DB: "0"
  PORT: "3000"
  # Required when running behind an Ingress controller.
  TRUST_PROXY: "true"
  TZ: "UTC"
---
# ------------------------------------------------------------------ PostgreSQL
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: patchmon-db-data
  namespace: patchmon
  annotations:
    # Keeps Argo CD from ever pruning or deleting the database volume.
    argocd.argoproj.io/sync-options: Prune=false,Delete=false
spec:
  accessModes: [ReadWriteOnce]
  storageClassName: longhorn
  resources:
    requests:
      storage: 8Gi
---
apiVersion: v1
kind: Service
metadata:
  name: patchmon-db
  namespace: patchmon
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: patchmon-db
  ports:
    - name: postgres
      port: 5432
      targetPort: postgres
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: patchmon-db
  namespace: patchmon
  annotations:
    argocd.argoproj.io/sync-wave: "0"
spec:
  replicas: 1
  # Never run two PostgreSQL pods against one ReadWriteOnce volume.
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: patchmon-db
  template:
    metadata:
      labels:
        app.kubernetes.io/name: patchmon-db
    spec:
      containers:
        - name: postgres
          image: postgres:17-alpine
          ports:
            - name: postgres
              containerPort: 5432
          env:
            - name: POSTGRES_USER
              valueFrom:
                configMapKeyRef:
                  name: patchmon-config
                  key: POSTGRES_USER
            - name: POSTGRES_DB
              valueFrom:
                configMapKeyRef:
                  name: patchmon-config
                  key: POSTGRES_DB
            - name: POSTGRES_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: patchmon-secrets
                  key: POSTGRES_PASSWORD
            # Do not change these two settings without reading
            # "The PostgreSQL data directory" below.
            - name: PGDATA
              value: /var/lib/postgresql/data/pgdata
          volumeMounts:
            - name: db-data
              mountPath: /var/lib/postgresql/data
          readinessProbe:
            exec:
              command:
                - sh
                - -c
                - pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" -h localhost
            initialDelaySeconds: 10
            periodSeconds: 10
          resources:
            requests:
              cpu: 100m
              memory: 128Mi
            limits:
              memory: 512Mi
      volumes:
        - name: db-data
          persistentVolumeClaim:
            claimName: patchmon-db-data
---
# ----------------------------------------------------------------------- Redis
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: patchmon-redis-data
  namespace: patchmon
  annotations:
    argocd.argoproj.io/sync-options: Prune=false,Delete=false
spec:
  accessModes: [ReadWriteOnce]
  storageClassName: longhorn
  resources:
    requests:
      storage: 1Gi
---
apiVersion: v1
kind: Service
metadata:
  name: patchmon-redis
  namespace: patchmon
spec:
  selector:
    app.kubernetes.io/name: patchmon-redis
  ports:
    - name: redis
      port: 6379
      targetPort: 6379
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: patchmon-redis
  namespace: patchmon
  annotations:
    argocd.argoproj.io/sync-wave: "0"
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: patchmon-redis
  template:
    metadata:
      labels:
        app.kubernetes.io/name: patchmon-redis
    spec:
      containers:
        - name: redis
          image: redis:7-alpine
          command: ["sh", "-c", "redis-server --requirepass \"$REDIS_PASSWORD\""]
          env:
            - name: REDIS_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: patchmon-secrets
                  key: REDIS_PASSWORD
          ports:
            - name: redis
              containerPort: 6379
          volumeMounts:
            - name: data
              mountPath: /data
          readinessProbe:
            exec:
              command:
                - sh
                - -c
                - redis-cli --no-auth-warning -a "$REDIS_PASSWORD" ping
            periodSeconds: 10
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              memory: 256Mi
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: patchmon-redis-data
---
# ---------------------------------------------------------------------- Server
apiVersion: apps/v1
kind: Deployment
metadata:
  name: patchmon-server
  namespace: patchmon
  annotations:
    argocd.argoproj.io/sync-wave: "1"
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: patchmon-server
  template:
    metadata:
      labels:
        app.kubernetes.io/name: patchmon-server
    spec:
      # Stable identity for the agent presence registry. Keep this, and give
      # each server process a distinct value if several share one Redis.
      hostname: patchmon-server
      containers:
        - name: server
          image: ghcr.io/patchmon/patchmon-server:latest
          ports:
            - name: http
              containerPort: 3000
          envFrom:
            - configMapRef:
                name: patchmon-config
            - secretRef:
                name: patchmon-secrets
          env:
            # $(VAR) resolves against the envFrom entries above, so this
            # assembles the URL from the ConfigMap and Secret values.
            - name: DATABASE_URL
              value: "postgresql://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):5432/$(POSTGRES_DB)"
          startupProbe:
            tcpSocket:
              port: http
            # The first start applies the schema migrations.
            failureThreshold: 40
            periodSeconds: 10
          livenessProbe:
            tcpSocket:
              port: http
            periodSeconds: 30
          readinessProbe:
            tcpSocket:
              port: http
            periodSeconds: 15
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
            limits:
              memory: 1Gi
---
apiVersion: v1
kind: Service
metadata:
  name: patchmon-server
  namespace: patchmon
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: patchmon-server
  ports:
    - name: http
      port: 3000
      targetPort: http
---
# --------------------------------------------------------------------- Ingress
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: patchmon
  namespace: patchmon
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt-prod
spec:
  ingressClassName: traefik
  rules:
    - host: patchmon.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: patchmon-server
                port:
                  name: http
  tls:
    - hosts:
        - patchmon.example.com
      secretName: patchmon-tls
```

```bash
kubectl apply -f patchmon.yaml
kubectl get pods -n patchmon -w
```

The server pod may restart once or twice on a brand new cluster while it waits for PostgreSQL and cluster DNS to come up. That is expected and it recovers on its own. Watch the migrations apply:

```bash
kubectl logs -n patchmon deploy/patchmon-server -f
```

Then open your hostname and complete the [first-time admin setup](#first-time-admin-setup).

#### The PostgreSQL data directory {#the-postgresql-data-directory}

This is the detail worth getting right, and it is the reason a hand-written PostgreSQL manifest can appear to work perfectly and still lose its data on the next deploy.

The `postgres` image stores its data in `PGDATA`, which defaults to `/var/lib/postgresql/data`. The obvious instinct is to mount your volume at the parent, `/var/lib/postgresql`, and let the data directory sit inside it. **That does not work.** The image declares `VOLUME /var/lib/postgresql/data`, and containerd honours image volumes by mounting a scratch directory over that exact path. Your persistent volume ends up underneath it, and `PGDATA` lands in the scratch directory instead:

```
/var/lib/postgresql       <- your PersistentVolumeClaim
/var/lib/postgresql/data  <- a per-container scratch directory, mounted on top
```

That scratch directory is keyed by container ID. It is created empty and destroyed with the container, so every redeploy, and every container restart from a failed probe or an out-of-memory kill, hands PostgreSQL an empty `PGDATA`. `initdb` runs again and you get a brand new empty database, while your persistent volume holds nothing but an empty `data` directory.

Mounting the volume at `/var/lib/postgresql/data` fixes that, but introduces a second problem on block storage such as Longhorn or Ceph. A freshly formatted ext4 volume already contains a `lost+found` directory, and `initdb` refuses to use a directory that is not empty:

```
initdb: error: directory "/var/lib/postgresql/data" exists but is not empty
initdb: detail: It contains a lost+found directory, perhaps due to it being a mount point.
initdb: hint: Using a mount point directly as the data directory is not recommended.
```

So mount the volume at `/var/lib/postgresql/data` **and** point `PGDATA` at a subdirectory of it, exactly as the manifests above do:

```yaml
env:
  - name: PGDATA
    value: /var/lib/postgresql/data/pgdata
volumeMounts:
  - name: db-data
    mountPath: /var/lib/postgresql/data
```

Redis needs no equivalent treatment. Its image declares `VOLUME /data` and the manifest mounts at `/data` exactly, so the explicit mount takes precedence.

To confirm your own deployment is correct, check that only one filesystem is mounted under the data directory:

```bash
kubectl exec -n patchmon deploy/patchmon-db -- grep postgresql /proc/mounts
```

One line means the volume is mounted correctly. Two lines means a scratch directory is sitting on top of your data, and the database will not survive a redeploy.

#### Notes for Argo CD

- **Sync waves.** The database and Redis carry `argocd.argoproj.io/sync-wave: "0"` and the server carries `"1"`, so the data services settle before the server starts. Without this the server crash-loops a few times on the first sync before recovering.
- **Protect the volumes.** Both PVCs carry `argocd.argoproj.io/sync-options: Prune=false,Delete=false`, so removing the manifest from Git, or deleting the Argo CD Application, does not take the database with it.
- **Never sync a PVC with Replace.** `Replace=true`, and the "Replace" option on a manual sync, delete and recreate the object. On a StorageClass with the default `Delete` reclaim policy, that destroys the volume and its data.

#### Ingress controllers other than Traefik

Traefik proxies WebSockets without extra configuration, so the Ingress above needs no annotations. On NGINX Ingress you must raise the timeouts, or agent connections, SSH terminals, and live patch streams will drop about every 30 seconds:

```yaml
metadata:
  annotations:
    nginx.ingress.kubernetes.io/proxy-read-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "86400"
    nginx.ingress.kubernetes.io/proxy-body-size: "0"
```

See [Reverse proxy examples](#reverse-proxy-examples) for the full list of WebSocket endpoints to verify.

---

### Troubleshooting

#### Check pod status

```bash
kubectl get pods -n patchmon
kubectl describe pod <pod-name> -n patchmon
kubectl logs <pod-name> -n patchmon
```

#### Check init container logs (waiting for DB or Redis)

```bash
kubectl logs <pod-name> -n patchmon -c wait-for-database
kubectl logs <pod-name> -n patchmon -c wait-for-redis
```

#### Check migration logs

Migrations run inside the server pod on startup. Follow the startup logs:

```bash
kubectl logs -n patchmon deploy/patchmon-server --since=5m | grep migrate
```

You should see lines like `[migrate] running migrations from embedded binary` and, for each set of migrations, either a line ending `applied successfully (version N)` (for example `[migrate] core applied successfully (version N)`, where `N` is a number) or one ending `already up to date`.

#### Health check

The server exposes a liveness probe at `/health`:

```bash
kubectl exec -n patchmon -it deploy/patchmon-server -- wget -qO- http://localhost:3000/health
```

Response is `healthy` (plain text) or a JSON structure when the `Accept: application/json` header is set.

The host name of the request must be `localhost`, `127.0.0.1` or listed in `CORS_ORIGIN`. A check by pod or node IP address gets 403 `host_mismatch`, and that is what a plain `httpGet` probe sends. In an `httpGet` probe, set the `Host` header to `localhost`, or use a `tcpSocket` probe as the manifests in this chapter do.

#### Common issues

| Symptom | Likely cause | Fix |
|---------|-------------|-----|
| Pods stuck in `Init` state | Database or Redis not yet running | `kubectl describe sts -n patchmon` |
| PVC stuck in `Pending` | No matching StorageClass | Run `kubectl get sc` and set `global.storageClass` |
| `ImagePullBackOff` | Registry credentials missing | Check `imagePullSecrets` and image path |
| Ingress returns 404 / 502 | Ingress misconfigured or points at wrong port | All traffic should go to `server:3000` |
| WebSocket connections drop every ~30s | Ingress default read timeout too short | Set `proxy-read-timeout: "86400"` |
| `secret ... not found` | Required Secret not created before install | Create the Secret or set `secret.create: true` |
| Database is empty again after every redeploy, and the setup wizard reappears | Hand-written manifests mounting the volume at `/var/lib/postgresql` instead of at `PGDATA` | See [The PostgreSQL data directory](#the-postgresql-data-directory) |
| `initdb: error: directory ... exists but is not empty` | Volume mounted straight at `PGDATA` on block storage, which contains `lost+found` | Set `PGDATA` to a subdirectory of the mount. See [The PostgreSQL data directory](#the-postgresql-data-directory) |
| CORS errors in browser | `CORS_ORIGIN` doesn't match the URL users see | Set it to the exact URL from the Ingress host. If the chart exposes more than one Ingress host, comma-separate them with no spaces, e.g. `https://patchmon.example.com,https://patchmon.internal.lan` |

---

### Support

- Chart issues: [github.com/RuTHlessBEat200/PatchMon-helm/issues](https://github.com/RuTHlessBEat200/PatchMon-helm/issues)
- Application issues: [github.com/PatchMon/PatchMon](https://github.com/PatchMon/PatchMon)
- Community: [Discord](https://patchmon.net/discord)

---

### See also

- [Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker): the officially supported deployment method
- [Deploying with plain manifests](#deploying-with-plain-manifests): the full YAML stack for k3s, Argo CD, and Flux
- [Reverse proxy examples](#reverse-proxy-examples): Nginx, Caddy, Traefik snippets
- [PatchMon Environment Variables Reference](#patchmon-environment-variables-reference): every variable the server reads
- [First-time admin setup](#first-time-admin-setup): what to do once the pod is running

---

## Chapter 3: Reverse Proxy Examples {#reverse-proxy-examples}

### Overview

PatchMon 2.0 runs as a single Docker container that listens on **port 3000** inside the container. The REST API, the embedded React frontend, and all WebSocket endpoints are all served from that one port. In front of it you put a reverse proxy for TLS termination, HTTP/2, and a stable public hostname.

This page has ready-to-use snippets for the most common self-hosted reverse proxies:

- [Nginx](#nginx)
- [Caddy](#caddy)
- [Traefik](#traefik)
- [Nginx Proxy Manager](#nginx-proxy-manager)

All snippets assume the PatchMon container is reachable at `http://patchmon:3000` (Docker service name) or `http://<host>:3000` (bare-metal / VM). Substitute as appropriate.

---

### What Your Proxy Must Do

Every PatchMon reverse proxy, regardless of flavour, must handle four things correctly:

1. **Terminate TLS** on the public hostname (`patchmon.example.com`) and forward to the server on plain HTTP.
2. **Upgrade WebSocket connections.** PatchMon uses long-lived WebSockets for:
   - Agent control channel: `/api/v1/agents/ws`
   - Browser SSH terminal: `/api/v1/ssh-terminal/{hostId}`
   - Live patch-run log stream: `/api/v1/patching/runs/{id}/stream`
3. **Forward the original protocol** via `X-Forwarded-Proto: https`. The server reads this header to know the connection is secure, for cookies, HSTS and SSO. The address agents connect to comes from **Settings → Server URL**, not from this header.
4. **Use a long read timeout (86400 seconds / 24 hours).** The agent control channel is an idle-tolerant connection that sends pings every 30 seconds; most proxies default to a 60-second idle timeout and will drop the connection before the agent can detect the disconnect.

#### Real client IP: which proxies PatchMon trusts

PatchMon uses the client IP for rate limiting, login lockout and audit logs. With `TRUST_PROXY=true` (the default) it reads `X-Forwarded-For`, but only when the connection comes from a proxy it trusts:

- **`TRUSTED_PROXY_RANGES` empty (default):** the header is trusted from loopback (`127.0.0.0/8`, `::1`), private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`), link-local and CGNAT (`100.64.0.0/10`, which includes Tailscale addresses) peers. This covers Nginx Proxy Manager, Traefik or Caddy in Docker, and a proxy on the same host or LAN, with no configuration.
- **`TRUSTED_PROXY_RANGES` set:** the header is trusted only from peers in that list. The built-in private ranges no longer apply, so list your own reverse proxy's address as well as any proxies in front of it.

A client that connects to PatchMon directly from any other address cannot change its IP by sending its own `X-Forwarded-For`; PatchMon uses the connecting address and logs a warning, once for each such address (up to 10): `ignoring X-Forwarded-For from an untrusted peer`.

> **When the default is not enough:** with `TRUSTED_PROXY_RANGES` empty, anything that reaches PatchMon from a private address is trusted to send `X-Forwarded-For`. Some setups make every client look private, so a client could still set its own IP: rootless Podman (slirp4netns or pasta), Docker's userland proxy for IPv6 published ports, Kubernetes Services that SNAT traffic, and users on the same LAN reaching PatchMon's port directly without going through the proxy. In those setups, set `TRUSTED_PROXY_RANGES` to your reverse proxy's exact address (for example `172.18.0.5/32`), or only publish PatchMon's port to the proxy.

**Proxy on a public IP, or a CDN connecting directly to PatchMon.** If the proxy that connects to PatchMon has a public address (for example Cloudflare or another CDN pointing straight at your server's port, or a proxy on a different public host), its header is ignored until you list it. Set `TRUSTED_PROXY_RANGES` to that proxy's addresses, for example your CDN's published IP ranges. If you see the warning above naming your proxy's address, this is the fix.

**Chained proxies (CDN in front of Nginx Proxy Manager).** List every hop, including Nginx Proxy Manager's own address on the Docker network, for example `TRUSTED_PROXY_RANGES=172.16.0.0/12,<your CDN's ranges>`. PatchMon then walks past the trusted hops to the original client.

`X-Forwarded-Proto` handling is not affected by these settings. See the [Environment Variables Reference](#patchmon-environment-variables-reference) for `TRUST_PROXY` and `TRUSTED_PROXY_RANGES`.

#### Calendar feed URLs in proxy access logs

Calendar subscription URLs (`/api/v1/calendar-feed/<id>/<secret>.ics`) carry their secret in the path, because Google Calendar, Outlook and Apple Calendar cannot send a login cookie or header. PatchMon redacts these paths from its own logs, but your reverse proxy's access log (for example Nginx Proxy Manager's per-host logs, or a CDN's request logs) will record the full URL. Treat those logs as sensitive, or exclude `/api/v1/calendar-feed/` from access logging if your proxy allows it.

If a feed URL may have been exposed, the owner can open the calendar's subscription settings and choose **Regenerate**: the old URL stops working at once and the calendar app needs the new one. An administrator can turn off calendar subscriptions for everyone in **Settings**, which makes every feed URL stop working immediately without deleting the feeds.

---

### WebSocket endpoints to verify

When you first wire up a proxy, test these three endpoints from a browser or agent and confirm they stay connected. All three require the same upgrade-and-long-timeout treatment:

| Endpoint | Used by | Auth |
|---|---|---|
| `/api/v1/agents/ws` | PatchMon agent | `X-API-ID` + `X-API-KEY` headers |
| `/api/v1/ssh-terminal/{hostId}` | Browser SSH terminal | Short-lived ticket in `?ticket=...` |
| `/api/v1/patching/runs/{id}/stream` | Patch-run live log UI | JWT cookie / bearer |

If your agents show as "connecting" and then drop every few minutes, the read timeout is almost certainly too short.

---

### Nginx

A minimal production block for a single PatchMon instance behind Nginx with TLS from Let's Encrypt:

```nginx
# /etc/nginx/sites-available/patchmon.conf
#
# Put the WebSocket upgrade map in the http block (e.g. nginx.conf) or at the
# top of this file inside any 'http' context you manage.

map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    listen [::]:80;
    server_name patchmon.example.com;

    # Redirect everything to HTTPS
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name patchmon.example.com;

    ssl_certificate     /etc/letsencrypt/live/patchmon.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/patchmon.example.com/privkey.pem;

    # Modern TLS profile; adjust to taste
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_prefer_server_ciphers off;

    # Allow large agent reports (packages, Docker inventory, compliance scan
    # results) through the proxy. The server also enforces its own limits: see
    # JSON_BODY_LIMIT, AGENT_UPDATE_BODY_LIMIT and COMPLIANCE_BODY_LIMIT.
    client_max_body_size 40m;

    location / {
        proxy_pass http://127.0.0.1:3000;

        # Required for WebSockets (agent WS, SSH terminal, patch stream)
        proxy_http_version 1.1;
        proxy_set_header Upgrade    $http_upgrade;
        proxy_set_header Connection $connection_upgrade;

        # Preserve original host + client info
        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host  $host;

        # Long-lived WebSockets: 24h idle timeout so agent connections
        # aren't dropped by the proxy. PatchMon sends its own keepalive pings.
        proxy_read_timeout  86400s;
        proxy_send_timeout  86400s;
        proxy_connect_timeout 60s;

        # Do not buffer Server-Sent Events or streaming responses
        proxy_buffering off;
        proxy_cache     off;
    }
}
```

Enable and reload:

```bash
sudo ln -s /etc/nginx/sites-available/patchmon.conf /etc/nginx/sites-enabled/
sudo nginx -t
sudo systemctl reload nginx
```

> **Port other than 80 or 443:** if users reach PatchMon on another port, such as `https://patchmon.example.com:8443`, write `$http_host` instead of `$host` in the `Host` and `X-Forwarded-Host` lines. `$host` drops the port, and every request is then refused with `cors_mismatch`.

> **Tip:** If PatchMon is on a different host from Nginx, replace `127.0.0.1:3000` with the container's reachable address. Put the PatchMon container and Nginx on the same Docker network and use the service name for the cleanest setup.

---

### Caddy

Caddy handles TLS certificates, HTTP/2, and WebSocket upgrades automatically. The entire `Caddyfile` is usually four lines:

```caddy
# /etc/caddy/Caddyfile

patchmon.example.com {
    reverse_proxy 127.0.0.1:3000 {
        # 24h timeout for long-lived agent WebSockets.
        # PatchMon sends its own pings; this just keeps Caddy from dropping
        # an otherwise-healthy idle connection.
        transport http {
            read_timeout 86400s
            write_timeout 86400s
        }
    }
}
```

That's the full configuration. Caddy:

- Fetches and renews the TLS certificate from Let's Encrypt automatically.
- Sets `X-Forwarded-Proto` and `X-Forwarded-For` by default.
- Upgrades WebSocket connections transparently.

Reload:

```bash
sudo systemctl reload caddy
```

#### Docker Compose snippet

If you run Caddy in Docker alongside PatchMon:

```yaml
services:
  caddy:
    image: caddy:2-alpine
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
      - caddy_config:/config
    networks:
      - patchmon-internal

volumes:
  caddy_data:
  caddy_config:
```

And point the Caddyfile at the compose service name:

```caddy
patchmon.example.com {
    reverse_proxy server:3000 {
        transport http {
            read_timeout 86400s
            write_timeout 86400s
        }
    }
}
```

---

### Traefik

Traefik works well with Docker Compose because it discovers services via container labels.

#### docker-compose.override.yml

Save this as `docker-compose.override.yml` next to PatchMon's own `docker-compose.yml`. Docker Compose reads both files, so the `server`, `database` and `redis` services stay as they are:

```yaml
services:
  traefik:
    image: traefik:v3
    restart: unless-stopped
    command:
      - "--api.dashboard=false"
      - "--providers.docker=true"
      - "--providers.docker.exposedbydefault=false"
      - "--entrypoints.web.address=:80"
      - "--entrypoints.websecure.address=:443"
      # Redirect http -> https
      - "--entrypoints.web.http.redirections.entrypoint.to=websecure"
      - "--entrypoints.web.http.redirections.entrypoint.scheme=https"
      # Let's Encrypt
      - "--certificatesresolvers.le.acme.tlschallenge=true"
      - "--certificatesresolvers.le.acme.email=admin@example.com"
      - "--certificatesresolvers.le.acme.storage=/letsencrypt/acme.json"
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./letsencrypt:/letsencrypt
      - /var/run/docker.sock:/var/run/docker.sock:ro
    networks:
      - patchmon-internal

  server:
    labels:
      - "traefik.enable=true"
      - "traefik.http.routers.patchmon.rule=Host(`patchmon.example.com`)"
      - "traefik.http.routers.patchmon.entrypoints=websecure"
      - "traefik.http.routers.patchmon.tls.certresolver=le"
      - "traefik.http.services.patchmon.loadbalancer.server.port=3000"
```

Set `CORS_ORIGIN=https://patchmon.example.com` in `.env`, then run `docker compose up -d`. The last label is the port inside the container, so change it if you set `PORT`.

The stock compose file also publishes port 3000 on the host. Block that port in your firewall, or, with a current Docker Compose, add `ports: !reset []` under `server:` in the override file so that only Traefik is reachable. `docker compose config` shows whether your version understands it.

Traefik passes WebSockets through without extra settings.

Traefik automatically:

- Terminates TLS at the `websecure` entry point.
- Forwards `X-Forwarded-Proto`, `X-Forwarded-For`, and `X-Forwarded-Host`.
- Upgrades WebSocket connections when the client sends `Upgrade: websocket`.

---

### Nginx Proxy Manager

[Nginx Proxy Manager](https://nginxproxymanager.com/) (NPM) is a popular self-hosted web UI for managing Nginx reverse-proxy entries. It handles most of PatchMon's needs in two toggles, but the default read timeout is too short for long-lived agent WebSockets.

#### Step-by-step

1. In NPM, create a new **Proxy Host** pointing at the PatchMon container (scheme `http`, hostname `patchmon` or the host IP, port `3000`).
2. On the **Details** tab, enable:
   - **Block Common Exploits**
   - **Websockets Support**
3. Attach your SSL certificate on the **SSL** tab and enable **Force SSL** and **HTTP/2 Support**.
4. On the **Advanced** tab, paste the following snippet to extend the read timeout for agent WebSockets and for live patch log streaming:

```nginx
# PatchMon: extend read timeout for long-lived WebSockets
# (agent control channel, SSH terminal, patch stream)
proxy_read_timeout  86400s;
proxy_send_timeout  86400s;
proxy_buffering     off;
proxy_request_buffering off;

# Ensure X-Forwarded-Proto is set correctly for HTTPS detection inside the app.
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-Host  $host;
```

   If users reach PatchMon on a port other than 80 or 443, write `$http_host` instead of `$host` in the last line. `$host` drops the port, and every request is then refused with `cors_mismatch`.

5. Save. Test the URL in a browser and, once the UI loads, enrol an agent and watch it stay online in the **Hosts** page for longer than a few minutes. That is the real test.

> **Tip:** If you use Cloudflare or any other intermediate proxy, it must also be configured for WebSocket pass-through. Cloudflare has WebSockets enabled by default; other CDNs may need an explicit opt-in.

---

### Verifying Your Setup

Once the proxy is live, check the web interface and the three WebSocket endpoints in turn.

#### 1. Browser UI loads over HTTPS

Open `https://patchmon.example.com`. You should see the PatchMon login page served with a valid certificate and no mixed-content warnings.

#### 2. Agent control channel

Enrol one agent using the install command from **Hosts → Add Host → Install**. Within a few seconds the host should appear in the hosts list with a green **online** WebSocket indicator. Leave it running for at least 10 minutes; if it disconnects in that window, your proxy's read timeout is too short.

Check the agent's log on that host:

```bash
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

You want to see `WebSocket connected` and no repeated reconnect loops.

#### 3. Live patch streaming

Trigger a dry-run patch on any host from the UI. The output pane should stream stdout/stderr as the command runs. If it hangs with no output and then prints everything at once at the end, the proxy is buffering. Re-check `proxy_buffering off` (Nginx, NPM) or `proxy_request_buffering off` (NPM).

#### 4. SSH terminal

Open **Hosts → <a host> → Terminal**. The terminal should connect and echo keystrokes in real time. If the terminal connects and then hangs after 30–60 seconds, the issue is again the read timeout.

---

### Common Pitfalls

| Symptom | Likely cause | Fix |
|---|---|---|
| Agents reconnect every ~60 seconds | Proxy read timeout too short | Set to `86400s` |
| Live patch output arrives all at once | Proxy buffering enabled | `proxy_buffering off` |
| The install command or the agent uses `http://` instead of `https://` | The saved server URL says HTTP | Set the protocol to HTTPS in **Settings → Server URL** |
| Browser console: "CORS policy" errors | `CORS_ORIGIN` does not match the URL in the address bar | Set `CORS_ORIGIN=https://patchmon.example.com` exactly. To allow more than one origin, comma-separate with no spaces, e.g. `CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan` |
| Login works but nothing loads | API requests going to a different origin | Send all traffic (API + SPA) to the same hostname/port |
| Sudden 413 Request Entity Too Large | Proxy body limit smaller than agent report or compliance scan result | `client_max_body_size 40m;` (Nginx) or equivalent |
| AI assistant cannot connect; `/mcp` or `/.well-known/oauth-authorization-server` returns the PatchMon web page, or a JSON 404 | Web page: `MCP_ENABLED` is not `true`, or the MCP configuration is invalid (check the server log). JSON 404: **Allow AI assistants** is off in Settings. In either case, also check that the proxy forwards those paths | See [Enabling AI assistant access (MCP)](#enabling-ai-assistant-access-mcp) |

---

### See Also

- [Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker): the upstream compose file this page sits in front of
- [PatchMon Environment Variables Reference](#patchmon-environment-variables-reference): details on `CORS_ORIGIN`, `TRUST_PROXY`, `ENABLE_HSTS`

---

## Chapter 4: First-Time Admin Setup {#first-time-admin-setup}

### Overview

The first time you open a fresh PatchMon install in a browser, you see the **first-time setup wizard** instead of the login page. The wizard creates your superadmin account, optionally sets up multi-factor authentication, confirms the URL agents will use to connect back to the server, offers a licence choice on self-hosted installs, and redirects you to the dashboard.

The wizard only runs while no admin user exists in the database. Once the superadmin account is created, the wizard disappears forever and the login page takes over.

> **PatchMon Cloud:** a new Cloud instance has no setup wizard. The person who signed up for it opens the instance and clicks **Continue with your PatchMon account**, which makes them its first superadmin. See [Signing in with your PatchMon account](#signing-in-with-your-patchmon-account).

This page walks through every step so you know what to expect.

#### Prerequisites

Before starting the wizard, PatchMon must already be running. You should be able to open `http://localhost:3000` (or your configured URL) in a browser and see the wizard's welcome screen. If you don't, check:

- [Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker): for Docker deployments
- [Installing PatchMon on Kubernetes](#installing-patchmon-on-kubernetes-helm): for Kubernetes deployments, with Helm or plain manifests
- [Reverse proxy examples](#reverse-proxy-examples): if you're behind Nginx, Caddy, Traefik, or NPM

---

### Wizard Steps at a Glance

The wizard has up to six steps. Some are skipped depending on your deployment mode:

| Step | Name | Always shown? |
|---|---|---|
| 1 | Create Admin Account | Yes |
| 2 | Multi-Factor Authentication | Yes |
| 3 | Confirm Server URL | Only shown on self-hosted |
| 4 | Stay Updated (newsletter opt-in) | Hidden when newsletter is disabled |
| 5 | Get in Touch (community links) | Yes |
| 6 | Activate (licence choice, skippable) | Only shown on a self-hosted install without a licence |

Self-hosted installs without a licence see all six steps. PatchMon Cloud users skip steps 3 and 6 (the server URL is set for you) and may see fewer of the others depending on branding.

---

### Step 1: Create Admin Account

The first screen collects the superadmin's name, username, email, and password.

#### Fields

| Field | Rules |
|---|---|
| **First name** | Required |
| **Last name** | Required |
| **Username** | Required, at least 2 characters, and no `@` (use the Email field for an email address). Used to log in. |
| **Email** | Required, valid email format |
| **Password** | Must satisfy the active password policy (see below) |
| **Confirm password** | Must match the password |

#### Password policy

The password policy is pulled live from the server (`GET /api/v1/settings/login-settings`). Defaults require:

- At least 8 characters
- One uppercase letter
- One lowercase letter
- One number
- One special character

A strength meter and per-rule checklist underneath the password field show which rules are satisfied as you type.

> **Tip:** If you want a weaker or stronger policy before first login, set the `PASSWORD_*` variables in your `.env` before running `docker compose up -d`. See the [Environment Variables Reference](#patchmon-environment-variables-reference) for the full list.

#### What happens when you click Next

The form is validated client-side first, then the server checks that first-time setup has not already run on this install. Setup runs once. Afterwards the endpoint returns `Admin users already exist. This endpoint is only for first-time setup.` If you see that message, an account has already been created on this install: log in with it, or ask whoever created it.

The admin user is created with role **`superadmin`**, which has every permission in the system. You can demote later or create narrower roles from **Settings → Users → Roles** once you're logged in.

Keep at least one `superadmin`: only a `superadmin` can make someone an `admin`, and only a `superadmin` can use the **Admin** preset when creating a role. An `admin` can create roles and assign them only with permissions the `admin` role itself holds. See the admin guide's roles chapter for the full rules.

In **Settings → Users**, and through the matching user-management API calls, PatchMon refuses to let you deactivate your own account. It also refuses to deactivate, demote or delete an active `superadmin` when no other active `superadmin` would remain, or an active `admin` when that would leave no active `admin` or `superadmin`.

With `OIDC_SYNC_ROLES=true`, SSO sign-in sets each user's role from their identity provider groups, under the same checks. If `OIDC_SUPERADMIN_GROUP` is not set, SSO sign-in never demotes an existing `superadmin`; if it is set, a `superadmin` who is no longer in that group is demoted at their next SSO sign-in, unless they are the last active `superadmin`. When a sign-in would demote the last active `superadmin`, or the last active `admin` when there is no active `superadmin`, the user still signs in, keeps their current role, and PatchMon logs the warning `oidc role sync kept the stored role`, writes an `oidc_role_sync_refused` audit record and raises the `oidc_role_sync_refused` notification event, so an alert route for **SSO role change refused** tells you about it. To remove the last `superadmin` from the identity provider's superadmin group, first add another user to that group and have them sign in; for the last `admin`, do the same with the admin group. Then remove the first user from the group. Keep at least one `superadmin` who signs in with a local password rather than through SSO.

#### Recovering administrator access {#recovering-administrator-access}

If every administrator account has been lost (for example, all are deactivated, or nobody knows a superadmin password), recover access from the database. If an `admin` or `superadmin` can still sign in with SSO, you do not need this: set a password in **My Profile** instead (see [Password Login When the SSO Provider Is Unreachable](#sso-provider-unreachable-password-login)). The commands below use the stock Docker Compose service name and credentials; adjust them for your deployment.

1. Open a `psql` session on the PatchMon database:

   ```bash
   docker compose exec database psql -v ON_ERROR_STOP=1 -U patchmon_user -d patchmon_db
   ```

2. Pick an existing account to restore (`alice` below), then promote and reactivate it, turn off its two-factor authentication, so a lost authenticator does not keep you out, and make PatchMon forget the devices it remembered:

   ```sql
   UPDATE users SET role = 'superadmin', is_active = true, updated_at = CURRENT_TIMESTAMP WHERE username = 'alice';
   UPDATE users SET tfa_enabled = false, tfa_secret = NULL, tfa_backup_codes = NULL, updated_at = CURRENT_TIMESTAMP WHERE username = 'alice';
   UPDATE user_trusted_devices SET is_revoked = true WHERE user_id = (SELECT id FROM users WHERE username = 'alice');
   ```

   Type `\q` to leave `psql`. An SSO-only account needs nothing more: it can now sign in through your identity provider. If the provider is down as well, continue with step 3, and if **Disable local auth** is on, see [Re-enable Local Login When OIDC is Broken](#workaround-re-enable-local-login-when-oidc-is-broken).

3. If nobody knows that account's password, set a new one. The password is read without being shown and handed to `psql` through an environment variable, so it never appears on a command line or in shell history. It needs `psql` 15 or later for `\getenv` (the stock image ships 17) and the `pgcrypto` extension, which needs a database role allowed to create extensions (the stock Compose user is):

   ```bash
   printf 'New password: '; stty -echo; read -r NEW_PASSWORD; stty echo; echo; export NEW_PASSWORD
   docker compose exec -T -e NEW_PASSWORD database psql -v ON_ERROR_STOP=1 -U patchmon_user -d patchmon_db <<'SQL'
   CREATE EXTENSION IF NOT EXISTS pgcrypto;
   \getenv new_password NEW_PASSWORD
   UPDATE users SET password_hash = crypt(:'new_password', gen_salt('bf', 12)), updated_at = CURRENT_TIMESTAMP WHERE username = 'alice';
   SQL
   unset NEW_PASSWORD
   ```

   This works in bash, zsh and sh. Check that `psql` prints `UPDATE 1`; `UPDATE 0` means the username did not match. If the `UPDATE` fails with an error, PostgreSQL may log the statement including the password, so set a different password once you are signed in.

4. Sign in as that user, change the password from your profile, set up two-factor authentication again, and review **Settings → Users** for accounts you do not recognise.

---

### Step 2: Multi-Factor Authentication

After the admin account details are entered, the wizard offers to set up TOTP-based multi-factor authentication (MFA). You have two choices:

- **Setup MFA now**: the admin account is created immediately and the TFA setup UI appears in-line. You scan a QR code, confirm with a 6-digit code, then receive one-time backup codes to save somewhere safe.
- **Skip (I'll do it later)**: the wizard moves on and the admin account is created at the end, with MFA disabled. You can enable it any time afterwards from **Settings → My Profile → Multi-factor**.

#### The "Setup MFA now" flow

Clicking **Setup MFA now** does three things:

1. Creates the admin account immediately (rather than at the end of the wizard).
2. Logs you in automatically (session cookies are set).
3. Shows a QR code from the standard TOTP setup endpoint (`GET /api/v1/tfa/setup`).

Follow the in-page instructions:

1. **Scan the QR code** with an authenticator app (Google Authenticator, Authy, 1Password, Bitwarden, Proton Authenticator, etc.). Most standards-compliant TOTP apps work.
2. **Enter the 6-digit code** the app shows you.
3. **Save the backup codes.** PatchMon issues a set of one-time backup codes when MFA verification succeeds. Download them as a text file and store them somewhere that is **not** your authenticator app (a password manager is ideal). Each code can be used exactly once if you lose your authenticator; once you run out, you'll need to reset MFA by signing in with another admin account.
4. Click **Continue** to return to the wizard.

> **Important:** The backup codes are displayed **once only**. If you close the tab before copying them, click **Regenerate Codes** under **Backup Codes** on your profile page to get a new set.

#### Why MFA is recommended

The admin account has full control over your entire fleet: it can trigger patch runs, read every host's inventory, and manage all users. If the admin password is compromised, MFA is the remaining barrier between an attacker and your infrastructure. Enable it on every production deployment.

---

### Step 3: Confirm Server URL

This step only appears in self-hosted deployments. On PatchMon Cloud, the server URL is set for you and this step is skipped.

#### What the "server URL" means

This is the URL **agents** will use to connect back to the PatchMon server (not the URL users open in their browser, although it is usually the same). It is stored in the database and baked into every agent install command the UI generates. Change it later and every new agent will use the new value; existing agents keep using whatever URL they were installed with until you rerun their install script.

#### Fields

| Field | Description |
|---|---|
| **Protocol** | `HTTP` or `HTTPS`. Use `HTTPS` in any non-lab deployment. |
| **Host** | The DNS name or IP agents reach, e.g. `patchmon.example.com`. |
| **Port** | Public port. Usually `443` for HTTPS, `80` for HTTP, or `3000` for direct-to-container setups without a reverse proxy. |

The wizard pre-fills these by calling `GET /api/v1/settings/current-url`, which reflects the URL in the browser's address bar. If you opened the wizard at `https://patchmon.example.com`, those values are already correct.

#### Self-signed SSL toggle

The toggle **"Will you be using a self-signed SSL certificate?"** controls whether the install command the UI generates passes `-k` to `curl`. Enable it **only** if your TLS certificate is not trusted by the system CA bundle on the target hosts, for example a private-CA internal certificate.

> **Warning:** `skip_ssl_verify` disables TLS verification in the agent as well, which exposes agents to man-in-the-middle attacks on the enrolment network path. The preferred fix is to install your CA into the host's trust store (`/usr/local/share/ca-certificates/` on Debian/Ubuntu, `/etc/pki/ca-trust/source/anchors/` on RHEL/Fedora). Only enable the toggle in lab or air-gapped deployments.

You can change all of these values later from **Settings → Server URL**.

---

### Step 4: Stay Updated (optional)

The newsletter opt-in step offers to sign you up for PatchMon's security and product update newsletter. Toggle it on to subscribe with the name and email from step 1, or leave it off to skip.

No tracking happens. The only network call is a single subscribe request to the upstream marketing endpoint when you click through, and only when the toggle is on. Your email is never sent anywhere without your explicit opt-in.

This step is hidden if the server's login-settings response includes `show_newsletter: false` (for example, on self-hosted installs that have disabled marketing).

---

### Step 5: Get in Touch

This screen lists community and support links: Discord, GitHub, documentation, the feature roadmap, and bug reporting. Feature requests go to the feedback portal; bugs go to GitHub Issues. On a self-hosted install without a licence, click **Continue**: PatchMon creates your account and saves the settings, then shows the last step, **Activate**. A self-hosted install that already has a licence also shows **Continue**, and then goes straight to the dashboard. On PatchMon Cloud this is the last step; click **Access Dashboard** to finish setup.

#### What happens when you finish

1. If you didn't choose "Setup MFA now" earlier, the admin account is created now via `POST /api/v1/auth/setup-admin`.
2. The server URL settings are saved via `PATCH /api/v1/settings` (self-hosted only).
3. If you opted in to the newsletter, one subscribe call goes out.
4. Cookies are set for your admin session. On PatchMon Cloud you're redirected to `/` (the dashboard); on a self-hosted install the wizard moves on to **Activate**.

### Step 6: Activate

The last step on a self-hosted install that has no licence, shown after your admin account exists and you're signed in. Nothing here is required: every choice, and **Skip**, finishes setup. The plans show as three cards side by side, or one under another on a narrow screen.

The step shows the same plans as the Licence page under **Choose a plan**, as cards (Community, Community Registered and PRO, with what each includes), with one action per card:

| Action | What it does |
|---|---|
| **Continue as Community** | Unlimited hosts and every core feature. Takes you to the dashboard. You can manage your licence at any time in **Settings › Licence**. |
| **Register free** | Community Registered: unlocks CVE scanning and the macOS agent on 25 hosts for free. Patching stays free on unlimited hosts. Opens the PatchMon client portal, the same as **Register free** on the Licence page. |
| **See prices** | PRO: prices, buying and PRO trials, in the client portal. PatchMon itself shows no prices. |

If this server can't reach the licence service, PatchMon says so before **Register free** or **See prices** opens the portal, and tells you which address to allow for the licence and which for CVE scanning. When you come back from the portal and the licence installs, PatchMon takes you to the dashboard. If it can't be installed, you stay on the Licence page, which says why and offers **Try again**. If the licence can't be read when this step opens, the wizard goes straight to the dashboard.

The first-time wizard is complete. The next time you open PatchMon, you'll see the normal login page.

---

### Errors You Might See

#### "Admin users already exist"

The server already has at least one admin account. The wizard only runs while the database is empty. Log in with the existing admin credentials instead.

#### "Password does not meet the password policy"

One or more of the password rules isn't satisfied. Re-read the checklist under the password field. Every box that isn't ticked is a failing rule.

#### "Setting up PatchMon" stuck on a step

If the setup spinner sits on "Creating admin account..." or "Saving server URL..." for more than 10 seconds, something is wrong between the browser and the server. A red error bar appears with two buttons:

- **Retry**: retries the same call. Useful for transient network hiccups.
- **Skip and continue**: if the admin account was created successfully but the URL save failed, this takes you to the dashboard anyway. You can finish the URL configuration from **Settings → Server URL**.

Check the server logs in parallel:

```bash
docker compose logs -f server
```

#### Browser says "CORS policy" after clicking Next

Your `CORS_ORIGIN` doesn't match the URL in your browser's address bar. Fix it in `.env`, run `docker compose up -d server`, and reload the page. If users access PatchMon from more than one URL, comma-separate the values with no spaces, e.g. `CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan`. See [Environment Variables Reference: `CORS_ORIGIN`](#2-server-configuration).

---

### What to Do Next

With the wizard complete, the usual next steps are:

1. **Enrol your first host.** Go to **Hosts → Add Host**, pick the target OS, and copy the generated one-line install command to run on the server.
2. **Confirm the agent reports in.** Within a minute, the host should appear on the Hosts page with a green "online" indicator. If it doesn't, see [Managing the PatchMon Agent](#managing-the-patchmon-agent).
3. **Review your settings.** The Settings in the web UI page walks through every settings area, including where to configure OIDC SSO, branding, notifications, and alerts.
4. **Secure the deployment.** Enable HTTPS via a reverse proxy ([Reverse proxy examples](#reverse-proxy-examples)), set `ENABLE_HSTS=true`, set `TRUST_PROXY=true`, and consider enabling OIDC SSO or `OIDC_DISABLE_LOCAL_AUTH` for production.

---

### See Also

- [Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker)
- Settings in the web UI
- [PatchMon Environment Variables Reference](#patchmon-environment-variables-reference)
- [Reverse proxy examples](#reverse-proxy-examples)

---

## Chapter 5: PatchMon Environment Variables Reference {#patchmon-environment-variables-reference}

**Applies to: PatchMon 2.0+ (Go server)**

This chapter lists the environment variables for a self-hosted PatchMon server. Configure these in your `.env` file, which Docker reads and passes into the `server` container via `env_file:`.

Variables are loaded from `.env` in the working directory by default. To use a different file, set the `ENV_FILE` variable to the path you want the server to read at startup.

### How values are resolved

PatchMon resolves configuration in this order, highest to lowest priority:

1. **Environment variable** (set in `.env` or in your container/Pod spec)
2. **Database value** (set in the web UI; only for the values you can edit in **Settings → Environment**)
3. **Built-in default**

This means: if a variable is set in `.env`, editing it in **Settings → Environment** has no effect until you remove the env value. For such a value the **Source** column shows `.env` and the **Action** column says **Set in .env**.

After any change in `.env`, run `docker compose up -d server`. `docker compose restart` keeps the old values.

---

### Table of Contents

1. [Required Variables](#1-required-variables)
2. [Server Configuration](#2-server-configuration)
3. [Database Connection Pool](#3-database-connection-pool)
4. [Authentication and Sessions](#4-authentication-and-sessions)
5. [Redis Configuration](#5-redis-configuration)
6. [Rate Limiting](#6-rate-limiting)
7. [Password Policy](#7-password-policy)
8. [Logging and Profiling](#8-logging-and-profiling)
9. [OIDC / SSO](#9-oidc--sso)
10. [Compliance / SSG](#10-compliance--ssg)
11. [Remote Access](#11-remote-access)
12. [Body Limits](#12-body-limits)
13. [Timezone](#13-timezone)
14. [Encryption Keys](#14-encryption-keys)
15. [Agent Binary Overrides](#15-agent-binary-overrides)
16. [Telemetry](#16-telemetry)
17. [File Loading](#17-file-loading)
18. [Licensing (PatchMon PRO)](#18-licensing-patchmon-pro)
19. [AI Assistant Access (MCP)](#19-ai-assistant-access-mcp)

---

### 1. Required Variables

The server will refuse to start if either of these is missing or empty.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `DATABASE_URL` | _(none)_ | **Yes** | PostgreSQL connection string. |
| `JWT_SECRET` | _(none)_ | **Yes** | Secret key used to sign JWT tokens. Must be a strong, randomly generated value. |

Generate the secret first with `openssl rand -hex 64`, then paste the value it prints into `.env`. Commands are not run inside `.env`.

**Examples:**

```bash
DATABASE_URL="postgresql://patchmon_user:strongpassword@localhost:5432/patchmon_db"
JWT_SECRET=<paste the generated value>
```

> Keep `JWT_SECRET` stable across restarts. Changing it invalidates all active sessions and forces every user to log in again.

> If the database password contains characters with a special meaning in URLs (`@`, `:`, `/`, `?`, `#`, `%`, spaces), percent-encode them in `DATABASE_URL`: for example `p@ss/word` becomes `p%40ss%2Fword`. PatchMon still accepts an unescaped `@` in the password, but the other characters must be encoded. Passwords generated by `setup-env.sh` contain only hex characters and need no encoding.

---

### 2. Server Configuration

General HTTP server and network settings.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PORT` | `3000` | No | TCP port the server listens on. In the Docker Compose stack the published port mapping follows this value, so you only need to update `CORS_ORIGIN` to match. |
| `APP_ENV` | `production` | No | Runtime environment. Accepted values: `production`, `development`. `NODE_ENV` is also read as a backward-compatibility alias; `APP_ENV` takes precedence when both are set. |
| `CORS_ORIGIN` | `http://localhost:3000` | No | Browser origin(s) allowed to use PatchMon. Each entry is the URL users type in their browser (protocol, hostname and port; no path). Separate multiple origins with commas, e.g. `https://patchmon.example.com,https://patchmon.internal.lan`. Spaces around commas, a trailing slash and upper-case letters are tolerated. Agents and the install script are checked too, so the hostname in your Server URL must also appear here. |
| `ENABLE_HSTS` | `false` | No | When `true`, the server adds an `HTTP Strict Transport Security` header to responses. Enable this only when PatchMon is served over HTTPS. |
| `TRUST_PROXY` | `true` | No | When `true`, the server trusts `X-Forwarded-For` / `X-Forwarded-Proto` and related headers from a reverse proxy (Traefik, Caddy, nginx, NPM, etc.). Required for accurate client IP detection, correct rate limiting, and OIDC's HTTPS check when TLS is terminated at the proxy. Default is `true` because the officially supported deployment is Docker behind a reverse proxy; set to `false` explicitly only if PatchMon is exposed directly to the internet without a proxy. |
| `TRUSTED_PROXY_RANGES` | (empty) | No | Comma-separated CIDRs or bare IPs of the reverse proxies in front of PatchMon, for example `10.0.0.0/8,172.16.0.0/12`. Used together with `TRUST_PROXY` to work out the real client IP from `X-Forwarded-For`, which drives rate limiting, login lockout, and audit logging. `X-Forwarded-For` is only read from a trusted peer: with this list empty, any loopback, private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`), link-local or CGNAT (`100.64.0.0/10`) address; with it set, only the addresses listed, so include your own reverse proxy. A client connecting to PatchMon directly therefore cannot forge its own IP. Leave it empty when there is a single reverse proxy on the same host or private network, which is the usual setup: PatchMon then uses the address your proxy appended to the header, which a client cannot forge. Set it when your reverse proxy reaches PatchMon from a public IP address (PatchMon logs a warning naming that address when it ignores the header), or when proxies are chained (for example Cloudflare in front of Nginx Proxy Manager), listing the intermediate hops so the original client IP is resolved rather than your CDN's egress address. Configured via environment only, and shown read-only in the settings UI, because widening it would allow clients to spoof their own IP. |

| `GOMEMLIMIT` | `256MiB` in the image | No | The size the server tries to keep its memory under. It is not a hard limit. If you raise it, for example to `512MiB`, keep it below the container's memory limit. |

**Production example:**

```bash
PORT=3000
APP_ENV=production
CORS_ORIGIN=https://patchmon.example.com
ENABLE_HSTS=true
TRUST_PROXY=true
```

> Set `CORS_ORIGIN` to the full URL your users type in their browser. A mismatch here is the most common cause of CORS errors after a fresh deployment. If PatchMon is accessed from multiple URLs (e.g. an external domain and an internal LAN address), list them comma-separated with no spaces: `CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan`.

---

### 3. Database Connection Pool

These variables control how the server connects to PostgreSQL. The defaults suit most deployments. Adjust them if you monitor a large number of hosts.

All timeout values are in seconds unless otherwise noted.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PM_DB_CONN_MAX_ATTEMPTS` | `30` | No | How many times the server tries to connect to the database, and then to Redis, at startup before giving up. The database wait runs before migrations, so a server started before PostgreSQL is ready (for example after a host reboot) waits instead of exiting. Connection refused, DNS lookup failures, timeouts, "the database system is starting up" and "too many clients" are retried; a wrong password, a missing database, a certificate error or a Redis authentication or permission error stops the server at once. |
| `PM_DB_CONN_WAIT_INTERVAL` | `2` | No | Seconds to wait between startup connection attempts, for both the database and Redis. |
| `DB_CONNECTION_LIMIT` | `30` | No | Maximum number of concurrent database connections in the pool. |
| `DB_CONNECT_TIMEOUT` | `10` | No | Seconds to wait when establishing a new individual connection to PostgreSQL. Also the limit for each startup connection attempt to the database and to Redis, so the startup wait can last up to `PM_DB_CONN_MAX_ATTEMPTS` × (`DB_CONNECT_TIMEOUT` + `PM_DB_CONN_WAIT_INTERVAL`) seconds when the address drops packets. |
| `DB_TRANSACTION_LONG_TIMEOUT` | `60000` | No | Milliseconds allowed for long-running operations (for example, bulk package imports or compliance scans). Increase this if those operations are timing out. Set it in `.env`: the server does not use the value entered in **Settings → Environment**. |

**Sizing guidance:**

The default of 30 suits up to about 50 hosts. Above that, the server logs `database connection pool may be undersized for current host count` at startup with a recommended value, about 1.5 connections per host. Postgres allows 100 connections by default, so raise `max_connections` in Postgres before you set a limit near or above that.

Background jobs share this limit with the pages and the agents. The server runs up to 20 jobs at once: 10 for work that must start on time, such as patch runs, reboots, policy schedules and host status, and 10 for slower work, such as compliance, scheduled reports, notifications and CVE scans. Each job uses one connection most of the time, so on a busy server keep the limit well above 20.

---

### 4. Authentication and Sessions

Settings for JWT tokens, browser sessions, account lockout, two-factor authentication, and user roles.

#### JWT and Tokens

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `JWT_SECRET` | _(none)_ | **Yes** | See [Required Variables](#1-required-variables). |
| `JWT_EXPIRES_IN` | `1h` | No | How long an access token is valid. A whole number followed by `m`, `h` or `d`: `30m`, `1h`, `2h`, `1d`. Any other value (`60`, `90s`, `1 h`) is rejected when saved in Settings, and from the environment it falls back to `1h` with a warning in the server log. The web interface renews the token automatically in the background, so a short value is not visible to signed-in users; it only controls how quickly a stolen token becomes useless. |
| `AUTH_BROWSER_SESSION_COOKIES` | `false` | No | When set to `true`, the `token` and `refresh_token` cookies are issued without a `Max-Age` attribute, making them session cookies that are cleared when the browser is closed rather than persisting across browser restarts. |

#### Account Lockout

Lockout is applied per combination of client IP address and the username that was typed, after repeated failed login attempts. Usernames that do not exist are counted too, so a lockout can be reached for a name that was never an account. That is deliberate: it means the point at which a lockout starts no longer reveals which usernames are real.

Because the counter is per username, a lockout does not stop an attacker who tries a different username each time. The protection against that is the auth rate limit (`AUTH_RATE_LIMIT_MAX` and `AUTH_RATE_LIMIT_WINDOW_MS`), which is applied per client IP address across all sign-in attempts.

Usernames are matched case-insensitively, and the lockout counter follows the same rule, so `admin` and `Admin` are one account with one shared allowance rather than two. The name is counted as typed, so a username and its email address are counted separately.

An attempt is counted before its password is checked and given back if the password could not be checked. Requests sent at the same time therefore share one allowance, and an attempt whose connection is dropped while the password is being checked still counts. When as many checks are running as there are attempts left, further requests are answered `429` straight away. A right password clears the count. Confirming an SSO sign-in with a password uses the same allowance.

The password that confirms an action while signed in (changing your password, linking Discord, generating new backup codes, turning off two-factor authentication, resetting another user's two-factor authentication) has its own allowance, with the same limit and duration, counted per user. Using it up does not stop that user from signing in. A right password clears it, and so does an administrator who resets the user's password; ending sessions or signing in again does not. An account without a password confirms new backup codes with a two-factor code; wrong codes there have an allowance of their own as well, with the limits of `MAX_TFA_ATTEMPTS`.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `MAX_LOGIN_ATTEMPTS` | `5` | No | Number of consecutive failed attempts against one username, from one client IP address, before further attempts on that combination are refused. |
| `LOCKOUT_DURATION_MINUTES` | `15` | No | How long (in minutes) that combination stays locked after exceeding `MAX_LOGIN_ATTEMPTS`. |

Every rejected sign-in is written to the server log at `warn` level, so it is visible at the default `LOG_LEVEL` without switching to `debug`. See [Failed Login Attempts in the Log](#failed-login-attempts-in-the-log).

#### Session Inactivity

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `SESSION_INACTIVITY_TIMEOUT_MINUTES` | `30` | No | Minutes without user activity before a session is invalidated and the browser returns to the login screen. Set to `0` to disable the inactivity timeout entirely. |

"Activity" means someone actually using the interface: clicking, typing, scrolling, moving the
pointer, or switching back to the tab. Pages that refresh data on a timer do not count, so a
browser left open on an unattended machine still times out.

The timer is enforced by the server and evaluated when the next request arrives, so a session that
has been idle past the limit ends at the next click or background refresh rather than at the exact
second the limit passes. Signing out, or an administrator revoking the session, ends it immediately
either way.

This setting is independent of `JWT_EXPIRES_IN`. Access tokens are renewed in the background for as
long as the session stays active, so a value larger than `JWT_EXPIRES_IN` works as expected.

#### Two-Factor Authentication (TFA)

These settings apply only to users who have TFA enabled on their accounts.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `MAX_TFA_ATTEMPTS` | `5` | No | Number of consecutive failed TFA code entries before the account is temporarily locked. |
| `TFA_LOCKOUT_DURATION_MINUTES` | `30` | No | How long (in minutes) a TFA lockout lasts. |
| `TFA_REMEMBER_ME_EXPIRES_IN` | `30d` | No | How long a "remember this device" TFA exemption is valid. Accepts duration strings such as `7d`, `30d`, `90d`. |

#### User Defaults

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `DEFAULT_USER_ROLE` | `user` | No | Has no effect on an installed server: the role chosen as **Default role for new users** in **Settings → Users** is used. Change it there. |

---

### 5. Redis Configuration

Redis is used for background job queues (asynq), rate limits, bootstrap tokens, and login and TFA lockout state. A running Redis instance is required.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `REDIS_HOST` | `localhost` | No | Hostname or IP address of the Redis server. |
| `REDIS_PORT` | `6379` | No | Port the Redis server listens on. |
| `REDIS_PASSWORD` | _(none)_ | No | Redis authentication password. Strongly recommended in any non-local deployment. |
| `REDIS_USER` | _(none)_ | No | Redis username for ACL-based authentication (Redis 6.0+). Leave empty to use password-only authentication. |
| `REDIS_DB` | `0` | No | Redis logical database number (0–15). Change this if you share a Redis instance with other applications. |
| `REDIS_TLS` | `false` | No | When `true`, the server connects to Redis over TLS. |
| `REDIS_TLS_VERIFY` | `true` | No | When set to `false`, the server skips Redis TLS certificate verification. Only use this in testing against self-signed certificates. |
| `REDIS_TLS_CA` | _(none)_ | No | Path to a custom CA certificate file for verifying the Redis TLS connection. Only used when `REDIS_TLS=true`. |
| `REDIS_CONNECT_TIMEOUT_MS` | `60000` | No | Milliseconds to wait when establishing a new connection to Redis before timing out. |
| `REDIS_COMMAND_TIMEOUT_MS` | `60000` | No | Milliseconds to wait for a Redis command to complete before timing out. |
| `POD_ID` | The container's host name | No | Name under which this server records its agent connections in Redis. If several PatchMon servers share one Redis, give each a different value. |

**Required Redis permissions when using ACLs:**

If you set `REDIS_USER` and restrict that user with an ACL command allowlist, the user must be able to run server-side Lua scripts. Rate limiting evaluates a small script so that a counter and its expiry are set together, which stops a dropped expiry stranding a client on HTTP 429 indefinitely.

Grant at least:

```
ACL SETUSER patchmon on >yourpassword ~* &* +@all -@admin
```

The server also needs connection, publish/subscribe and transaction commands. If `PING` is refused, the server does not start. Without `EVAL` and `EVALSHA`, rate limiting fails. Sign-in and password endpoints deliberately fail closed when the rate limiter is unavailable, so the visible symptom is `503 Service temporarily unavailable` on login rather than a rate limiting warning. If you see that after tightening an ACL, check these permissions first.

Redis users with no ACL restrictions, and deployments using `REDIS_PASSWORD` alone, need no change.

**Generating a secure Redis password:**

```bash
openssl rand -hex 32
```

---

### 6. Rate Limiting

Rate limits protect the API from abuse. Limits are applied per IP address, split across four endpoint categories. All window values are in milliseconds.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `RATE_LIMIT_WINDOW_MS` | `900000` | No | Time window for the general API rate limit (default: 15 minutes). |
| `RATE_LIMIT_MAX` | `5000` | No | Maximum requests per window for general API endpoints (dashboards, hosts, packages, settings). |
| `AUTH_RATE_LIMIT_WINDOW_MS` | `600000` | No | Time window for authentication endpoints (login, token refresh) (default: 10 minutes). |
| `AUTH_RATE_LIMIT_MAX` | `500` | No | Maximum requests per window for authentication endpoints. |
| `AGENT_RATE_LIMIT_WINDOW_MS` | `60000` | No | Time window for agent check-in, reporting and auto-enrolment endpoints (default: 1 minute). |
| `AGENT_RATE_LIMIT_MAX` | `1000` | No | Maximum requests per window for agent endpoints. Increase this if you have a large number of agents checking in frequently. |
| `PASSWORD_RATE_LIMIT_WINDOW_MS` | `900000` | No | Time window for changing a password, linking Discord, turning off two-factor authentication and generating new backup codes (default: 15 minutes). |
| `PASSWORD_RATE_LIMIT_MAX` | `5` | No | Maximum attempts at these per window and client IP address, all counted together. Kept deliberately low to limit brute-force attacks on password reset flows. |

Credentials of the Integration API have fixed limits for each credential, which these variables do not change: 3,000 `GET` requests a minute, of which 60 large ones, and 60 other requests a minute. Failed sign-ins are limited to 60 in 5 minutes for one key from one address, and to 300 from one address. Without Redis, requests of these credentials that change something are answered with `503`, and reads go on. See [Rate Limits](https://patchmon.net/docs/patchmon-api-integrations-guide#integration-api-rate-limits) in the API & Integrations Guide.

The AI assistant sign-in endpoints have their own limit, `MCP_OAUTH_RATE_LIMIT_WINDOW_MS` and `MCP_OAUTH_RATE_LIMIT_MAX`, listed under [AI Assistant Access (MCP)](#19-ai-assistant-access-mcp).

**Quick reference: window conversions**

| Milliseconds | Human-readable |
|---|---|
| `60000` | 1 minute |
| `600000` | 10 minutes |
| `900000` | 15 minutes |

---

### 7. Password Policy

Rules applied when a user sets or changes a local account password. These do not apply to OIDC users, who authenticate against their identity provider.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PASSWORD_MIN_LENGTH` | `8` | No | Minimum number of characters required in a password. |
| `PASSWORD_REQUIRE_UPPERCASE` | `true` | No | Require at least one uppercase letter. Set to `false` to disable. |
| `PASSWORD_REQUIRE_LOWERCASE` | `true` | No | Require at least one lowercase letter. Set to `false` to disable. |
| `PASSWORD_REQUIRE_NUMBER` | `true` | No | Require at least one numeric digit. Set to `false` to disable. |
| `PASSWORD_REQUIRE_SPECIAL` | `true` | No | Require at least one special character (e.g. `!`, `@`, `#`). Set to `false` to disable. |

> All four complexity options default to `true`. To disable a rule you must explicitly set it to `false`: omitting the variable leaves the rule enabled.

---

### 8. Logging and Profiling

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `ENABLE_LOGGING` | `true` | No | Structured application logging to stdout. **Setting this to `false` silences the server completely.** Not reduced logging: none at all, which leaves every instruction in this guide that asks you to check the server logs with nothing to show. Changed in 2.0.3; it previously defaulted to `false`. An explicit `false`, in either `.env` or **Settings > Environment**, is still honoured. |
| `LOG_LEVEL` | `info` | No | Minimum log level to output. Accepted values: `debug`, `info`, `warn`, `error`. Must be one of these exact strings. The server will fail to start if an invalid value is provided. |
| `ENABLE_PPROF` | `false` | No | When `true`, serves Go pprof profiling endpoints on a separate loopback-only listener (see `PPROF_PORT`). For diagnostics only. Do not enable in production unless actively investigating a performance issue. |
| `PPROF_PORT` | `6060` | No | Port for the profiling listener when `ENABLE_PPROF=true`. Binds to `127.0.0.1` only, so nothing needs opening in a firewall or reverse proxy. |
| `MEMSTATS_INTERVAL_SEC` | `60` | No | How often (in seconds) the server logs Go runtime memory statistics when profiling is active. Only relevant when `ENABLE_PPROF=true`. |

**Log level guide:**

| Level | When to use |
|---|---|
| `debug` | Active troubleshooting: very verbose, includes internal operations |
| `info` | Normal production operation |
| `warn` | Quieter production operation; only non-critical issues and errors |
| `error` | Minimal output; critical errors only |

#### Failed Login Attempts in the Log

Every rejected sign-in produces exactly one `warn` line, so it appears at the default `LOG_LEVEL` and at `warn`. A successful sign-in produces one `info` line.

```json
{"time":"2026-08-13T18:22:41Z","level":"WARN","msg":"login failed","reason":"user_not_found","username":"hackerman","ip":"203.0.113.9","user_agent":"curl/8.7.1"}
```

`username` and `user_agent` are whatever the client sent, truncated, and are recorded exactly as received. `username` is omitted when the client sent none. `ip` is the client address resolved through `TRUST_PROXY` and `TRUSTED_PROXY_RANGES`, so get those right or every attempt will appear to come from your reverse proxy.

`"locked": true` is added when that particular attempt is the one that triggered the lockout. The `reason` still describes what was actually wrong, so counting a reason across your logs stays accurate.

The `reason` field distinguishes the failure:

| Reason | Meaning |
|---|---|
| `user_not_found` | No account matches the username or email that was typed |
| `invalid_password` | The account exists and the password was wrong |
| `account_disabled` | The correct password was given for a deactivated account. A wrong password for a deactivated account is logged as `invalid_password` |
| `no_password_set` | The account has no local password, typically SSO-only |
| `locked_out` | Refused on arrival because a lockout from earlier attempts is still in force, or because the attempts being checked at that moment are all that were left |
| `busy` | Too many sign-ins were already being checked; the attempt waited about 5 seconds for a slot and was answered `503 Too many sign-in attempts, try again shortly`. It does not count towards the lockout |
| `missing_credentials` | The request omitted the username or the password |
| `username_too_long` | The submitted username exceeded 254 characters and was rejected before any lookup |
| `malformed_request` | The request body was not valid JSON |
| `local_auth_disabled` | A password sign-in or two-factor step was attempted while password sign-in is disabled, or the two-factor step of a Discord sign-in was attempted while the SSO provider is unreachable |
| `invalid_tfa_code` | The password, Discord or client portal sign-in was accepted but the two-factor code was wrong |
| `own_password_invalid` | A signed-in user confirmed an action, such as changing their password or linking Discord, with a wrong password |
| `tfa_locked_out` | Refused on arrival because a two-factor lockout from earlier wrong codes is still in force |
| `tfa_token_malformed` | The submitted two-factor code was not six alphanumeric characters |
| `tfa_ticket_invalid` | The two-factor step was reached without a valid, unexpired ticket from the password, Discord or client portal step |
| `tfa_user_ineligible` | The ticket resolved to an account that is inactive or has no two-factor enrolled |
| `tfa_ticket_outdated` | The account changed (for example its password) between the first step and the two-factor code, so the sign-in must start again |
| `sign_in_changed` | The account changed while a correct sign-in was being completed, so no session was created |
| `sso_fallback_not_superadmin` | A password sign-in while the SSO provider is unreachable, by an account that is not a `superadmin` |
| `sso_fallback_tfa_required` | The same, by a `superadmin` without two-factor authentication |
| `sso_link_invalid_password`, `sso_link_invalid_tfa_code`, `sso_link_locked_out`, `sso_link_tfa_locked_out`, `sso_link_account_disabled` | Connecting an SSO sign-in to an existing account was refused, for the reason in the name |
| `sso_link_sub_taken` | The SSO identity is already connected to another PatchMon account |
| `discord_link_invalid_tfa_code` | A wrong two-factor code while linking Discord |


The client never sees these reasons. An unknown username, an SSO-only account, a wrong password and a deactivated account all return the same `Invalid credentials` message and are designed to take about the same time to answer, so the response does not reveal which accounts exist. PatchMon upgrades the stored hash of an older password automatically at the next successful sign-in. Only a caller who supplies the correct password for a deactivated account is told `Account is disabled`.

A failed lookup caused by the database being unreachable is **not** reported as `user_not_found`. It is logged separately at `error` level as `auth login lookup failed`, and it does not consume a lockout attempt, so a database problem cannot lock out the people retrying a correct password.

To watch sign-in activity on a Docker install:

```bash
docker compose logs -f server | grep -E '"msg":"login (failed|succeeded)"'
```

That grep assumes JSON output, which is what a production install emits. Setting `APP_ENV=development` switches the logger to plain text, where the same lines read `msg="login failed"`.

Nothing is logged when `ENABLE_LOGGING=false`, and these lines are suppressed if `LOG_LEVEL` is set to `error`.

---

### 9. OIDC / SSO

OpenID Connect configuration for Single Sign-On. When `OIDC_ENABLED=true`, the four marked variables below become required and the server will refuse to start without them.

#### Core Settings

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OIDC_ENABLED` | `false` | No | Set to `true` to activate OIDC authentication. |
| `OIDC_ISSUER_URL` | _(none)_ | If OIDC enabled | The issuer URL of your identity provider (e.g. `https://auth.example.com`). The server fetches the OIDC discovery document from this URL. |
| `OIDC_CLIENT_ID` | _(none)_ | If OIDC enabled | The client ID registered in your identity provider. |
| `OIDC_CLIENT_SECRET` | _(none)_ | If OIDC enabled | The client secret from your identity provider. |
| `OIDC_REDIRECT_URI` | _(none)_ | If OIDC enabled | The callback URL registered in your identity provider. Must be: `https://your-patchmon-url/api/v1/auth/oidc/callback` |
| `OIDC_SCOPES` | `openid email profile groups` | No | Space-separated list of OAuth scopes to request. The `groups` scope is required for group-to-role mapping to work. Changing the scopes in **Settings → OIDC / SSO** needs the **Manage Superusers** permission. |
| `OIDC_ENFORCE_HTTPS` | `true` | No | When `true` (the default) and `APP_ENV` is `production`, SSO sign-in is refused with 403 `HTTPS required for authentication` unless the browser reached PatchMon over HTTPS. Behind a proxy this needs `X-Forwarded-Proto: https` and `TRUST_PROXY=true`. The issuer URL itself is not checked. Set to `false` only for local development. |
| `OIDC_TRUST_UNVERIFIED_EMAIL` | `false` | No | When `true`, PatchMon links and creates accounts even if the identity provider does not confirm the email address is verified. This reduces account-takeover protection, so only enable it if your provider cannot assert verification. See [The verified email requirement](#the-verified-email-requirement). Also settable in **Settings > OIDC**, but only when OIDC itself is configured in the UI rather than through environment variables. |

#### User Provisioning

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OIDC_AUTO_CREATE_USERS` | `false` | No | When `true`, a PatchMon account is automatically created the first time an OIDC user logs in. When `false`, an administrator must create the account first. |
| `OIDC_DEFAULT_ROLE` | `user` | No | Role assigned to automatically created OIDC users when no group mapping matches. Accepted values: `superadmin`, `admin`, `host_manager`, `user`, `readonly`. |
| `OIDC_DISABLE_LOCAL_AUTH` | `false` | No | When `true`, local username/password authentication is disabled. Only OIDC login is accepted. Useful when enforcing SSO organisation-wide. The server refuses password sign-in, the two-factor step and self-service signup with `403`. The **Disable local auth** toggle in **Settings → OIDC / SSO** is enforced the same way when OIDC is configured in the UI. |

#### Login Page

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OIDC_BUTTON_TEXT` | `Login with SSO` | No | Text displayed on the SSO login button on the PatchMon login page. |
| `OIDC_POST_LOGOUT_URI` | Derived from `FRONTEND_URL`, then `CORS_ORIGIN` | No | URL the user is redirected to after logging out of the identity provider. Defaults to the login page of your PatchMon instance. |

#### Session

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OIDC_SESSION_TTL` | `600` | No | Lifetime in seconds of the temporary OIDC session state stored during the OAuth flow. Increase this only if users on very slow networks experience session-expired errors mid-login. |

#### Group-to-Role Mapping

Map groups from your identity provider directly to PatchMon roles. Set `OIDC_SYNC_ROLES=true` to keep role assignments in sync with group membership on every login.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OIDC_SYNC_ROLES` | `false` | No | When `true`, the user's PatchMon role is updated on every login to match their current IdP group membership. When `false`, roles are managed locally in PatchMon and OIDC login does not change them. |
| `OIDC_ADMIN_GROUP` | _(none)_ | No | Name of the IdP group whose members are granted the `admin` role. |
| `OIDC_SUPERADMIN_GROUP` | _(none)_ | No | Name of the IdP group whose members are granted the `superadmin` role. |
| `OIDC_HOST_MANAGER_GROUP` | _(none)_ | No | Name of the IdP group whose members are granted the `host_manager` role. |
| `OIDC_READONLY_GROUP` | _(none)_ | No | Name of the IdP group whose members are granted the `readonly` role. |
| `OIDC_USER_GROUP` | _(none)_ | No | Name of the IdP group whose members are granted the standard `user` role. |

> **Who can change SSO trust settings in the UI:** in **Settings → OIDC / SSO** (and with **Load from .env**), turning SSO on or off, or changing the issuer URL, client ID, client secret, redirect URI, the scopes, **Disable local authentication**, **Superadmin password login if SSO is down**, **Auto-create users**, **Trust unverified email**, **Sync roles**, the default role or any role mapping row, needs the `can_manage_superusers` permission, which by default only `superadmin` holds. Whoever controls these settings controls who can sign in as whom, so `can_manage_settings` alone is not enough. On top of that, a role mapping or default role can only be set to a role the editor is allowed to grant: only a `superadmin` can choose `admin` or `superadmin`. The button text and **Enforce HTTPS** stay editable with `can_manage_settings`, and the environment variables themselves are not affected. The role rule also applies to **Default role for new users** in **Settings → Users**.

**Clearing a role mapping row.** Empty the field in the Role Mapping table and click **Apply**. It needs the same permission as setting it. With **Sync roles** on, this is what happens at the next SSO sign-in:

- **Superadmin group:** people who are `superadmin` now keep that role, even if they leave the group at your identity provider, because SSO no longer manages it. Change their role in **Settings → Users** if they should not keep it: the change applies at once, and their next SSO sign-in then sets their role from their groups, or to the default role if no group matches. Group members who are not `superadmin` yet no longer become one: they get the role of their next matching group, or the default role.
- **Any other group:** its members get the role of their next matching group, or the default role. The last active administrator keeps their role.

**Example: Authentik**

```bash
OIDC_ENABLED=true
OIDC_ISSUER_URL=https://authentik.example.com/application/o/patchmon/
OIDC_CLIENT_ID=patchmon
OIDC_CLIENT_SECRET=your-client-secret
OIDC_REDIRECT_URI=https://patchmon.example.com/api/v1/auth/oidc/callback
OIDC_SCOPES=openid email profile groups
OIDC_AUTO_CREATE_USERS=true
OIDC_DEFAULT_ROLE=user
OIDC_BUTTON_TEXT=Login with Authentik
OIDC_SYNC_ROLES=true
OIDC_ADMIN_GROUP=PatchMon Admins
OIDC_USER_GROUP=PatchMon Users
```

**Example: Keycloak**

```bash
OIDC_ENABLED=true
OIDC_ISSUER_URL=https://keycloak.example.com/realms/your-realm
OIDC_CLIENT_ID=patchmon
OIDC_CLIENT_SECRET=your-client-secret
OIDC_REDIRECT_URI=https://patchmon.example.com/api/v1/auth/oidc/callback
OIDC_SCOPES=openid email profile groups
OIDC_AUTO_CREATE_USERS=true
OIDC_DEFAULT_ROLE=user
OIDC_BUTTON_TEXT=Login with Keycloak
```

#### Client Portal Sign-in (PatchMon Cloud)

These three variables let PatchMon Cloud instances accept **Continue with your PatchMon account** sign-ins from the PatchMon client portal. They have no effect on a self-hosted server: leave them unset. If any one of them is set, all three must be set and valid, or the server will not start. They exclude `OIDC_DISABLE_LOCAL_AUTH=true`: with both, the server does not start either. They are read from the environment only, at startup. See [Signing in with your PatchMon account](#signing-in-with-your-patchmon-account).

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PORTAL_HANDOFF_PUBLIC_KEYS` | _(none)_ | No | The client portal's public signing keys, as `keyid=key`, comma-separated. Each key is the base64 encoding of a 32-byte Ed25519 public key. List two while a key is being replaced. |
| `PORTAL_HANDOFF_ISSUER` | _(none)_ | No | The issuer name the client portal puts in every sign-in it signs. Must match exactly. |
| `PORTAL_HANDOFF_URL` | _(none)_ | No | The client portal address PatchMon sends the browser to. Must be an `https` URL with no user name, password or `#` fragment, and must not already contain `ctx` or `state` query parameters, which PatchMon adds. Its address also sets where the portal buttons on **Settings > Licence**, **Billing** and **Support** point; without it, they open https://portal.patchmon.net. |

---

### 10. Compliance / SSG

Settings for SCAP Security Guide content used by the compliance scanning feature.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `SSG_CONTENT_DIR` | `./ssg-content` | No | Path to the directory holding SCAP Security Guide datastream files (`ssg-*-ds.xml`), which agents download from. The official image already contains this content at `/app/ssg-content` and sets this variable for you, so leave it alone unless you are deliberately supplying your own content. If you do supply your own, put the `ssg-*-ds.xml` datastreams in the directory and the server works out which SCAP Security Guide release they belong to by reading them, so no separate version file is needed. This relies on the datastreams declaring a release in the form `0.1.81`, which official ComplianceAsCode releases do. If you build your own content, or use a vendor build whose release is labelled some other way, add a `.ssg-version` file to the directory containing just that version string. The **OpenSCAP content** line on the Compliance page tells you if the release could not be determined, and until it is resolved, hosts cannot update their content. Hosts fetch content by release: the server sends content only to hosts that report an older release than its own, and a host skips the download when it already has that release, so replacing a datastream in this directory without changing the release does not reach hosts that already synced that release. **Do not mount an empty volume at this path.** Doing so hides the bundled content and leaves every host in your fleet unable to update its compliance content. |

---

### Outbound Connections

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `OUTBOUND_BLOCK_PRIVATE_ADDRESSES` | `false` | No | Set to `true` to refuse connections from the PatchMon server to private, carrier-grade NAT and other non-public addresses when the destination comes from settings or host data: webhooks, ntfy, email, OIDC providers and the Web SSH Terminal in Direct mode. The address is checked when the connection opens, after DNS. Leave it off if your mail server, chat server, identity provider or hosts are on a private network. Proxy mode terminals are not affected. An outbound HTTP proxy (`HTTPS_PROXY`) on a private address is refused too. With a proxy set, PatchMon checks each destination before the request, but the proxy looks the name up again and makes the connection, so block private addresses on the proxy as well. Loopback, link-local and cloud metadata addresses are always refused for webhooks, ntfy and email, except that a mail relay on the PatchMon server itself is allowed on ports 25, 465, 587 and 2525 while this setting is off. OIDC providers and Direct mode SSH may use loopback, but not link-local or cloud metadata addresses. Read from the environment only, at startup. A value that is not true or false counts as `true`. |

---

### 11. Remote Access

Configuration for the in-browser SSH terminal.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PATCHMON_SSH_KNOWN_HOSTS` | _(working directory)_ | No | Path to the PatchMon-managed SSH `known_hosts` file used to verify host keys for the Web SSH Terminal in Direct mode. Host keys are pinned on first use, by host ID and port, and a changed key is then rejected. Pins saved by address in an earlier release are carried over once after the upgrade; their old lines stay in the file. When empty, the file lives under the server's working directory (or the OS temp directory), which is not on a persistent volume in the stock image, so pinned keys reset on container recreation. Point this at a path on a mounted volume to keep pinned keys across upgrades. |

---

### Patching

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PATCH_RUN_STALL_TIMEOUT_MIN` | `30` | No | Minutes a patch run can stay in `running` state with no progress from the agent before the periodic cleanup (every 10 minutes) marks it as `timed_out`. Agents from 2.2.0 report every two minutes while a run is working, so this only catches runs whose agent has stopped reporting; the agent itself fails a run whose package manager prints nothing for 30 minutes, or that lasts 6 hours. Minimum `5`; values below 5 are clamped at startup with a warning. Also editable via Settings → Environment in the web UI; the env var still wins if set. Changes made in the UI take effect on the next cleanup sweep without a restart. The same sweep also times out runs that were never dispatched within 24 hours of becoming due, or within 72 hours for a run that waits for others in its batch. These windows are fixed. |
| `REBOOTS_ENABLED` | `true` | No | Set to `false` (or `0`, `no`, `off`) to stop PatchMon sending any reboot: manual and bulk reboots, reboots after a patch run and reboots from host policies. It can only block: `false` here wins over `true` in Settings > Environment, and `false` there wins over `true` here. A reboot already sent to an agent is not recalled. Takes effect without a restart. |

### Reporting

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `AGENT_REPORTS_RETENTION_DAYS` | `30` | No | Days to retain Agent Activity rows (every ping, full report, partial report, Docker upload, and compliance scan submission writes one row). The daily cleanup sweep at 02:00 deletes anything older. Range `7`..`365`; values outside the range are clamped at startup with a warning. Also editable via Settings → Environment in the web UI; the env var still wins if set. Changes made in the UI take effect on the next cleanup sweep without a restart. |

---

### 12. Body Limits

Maximum sizes for request bodies accepted by the API. Increase these only if you encounter HTTP 413 errors caused by legitimate large payloads.

Accepted suffixes: `b`, `kb`, `mb`, `gb`. Examples: `10mb`, `512kb`.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `JSON_BODY_LIMIT` | `5mb` | No | Maximum size of JSON request bodies for standard API endpoints (user management, settings, host actions, etc.). |
| `AGENT_UPDATE_BODY_LIMIT` | `5mb` | No | Maximum size of request bodies on agent check-in and package reporting endpoints. Increase this if agents managing a very large number of packages hit the limit. |
| `COMPLIANCE_BODY_LIMIT` | `20mb` | No | Maximum size of request bodies on the compliance scan result endpoint. OpenSCAP results are large: a 900-rule profile can produce well over 10 MB, and a single submission may carry both an OpenSCAP and a Docker Bench scan. |
| `AGENT_PING_BODY_LIMIT` | `64kb` | No | Maximum size of agent ping bodies. An unsuffixed value is read as KB here, so `16` means 16 KB. Kubernetes nodes need the headroom: every CSI volume is mounted twice with long paths, so a node with a dozen persistent volumes can exceed 8 KB. |

> **Suffixes:** `b`, `kb` and `mb` are accepted. `gb` parses but every `gb` value exceeds the 32 MB ceiling and is reduced to it, so there is no reason to use it.

---

### 13. Timezone

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `TZ` | `UTC` | No | IANA timezone name used for timestamps in server logs and scheduled operations. If `TZ` is not set, the server also checks `TIMEZONE` before falling back to `UTC`. All timestamps stored in the database remain in UTC regardless of this setting. |

**Common values:**

```bash
TZ=UTC                    # Recommended for servers
TZ=Europe/London
TZ=Europe/Paris
TZ=America/New_York
TZ=America/Chicago
TZ=America/Los_Angeles
TZ=Asia/Tokyo
```

---

### 14. Encryption Keys

PatchMon encrypts sensitive values at rest: AI provider credentials, bootstrap enrolment tokens, OIDC and Discord client secrets, notification destination secrets. The encryption key is resolved from the first non-empty value in this list:

1. `AI_ENCRYPTION_KEY`
2. `SESSION_SECRET`
3. Derived from `DATABASE_URL` (fallback; **not recommended for production**)

If you rotate this value, every encrypted secret in the database becomes unreadable. Set it once at install time and treat it with the same care as `JWT_SECRET`.

Secrets are only ever stored encrypted. The server does not start without a key, and if encryption fails, saving a secret setting fails and nothing is written.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `AI_ENCRYPTION_KEY` | _(none)_ | Recommended | 32+ byte random secret used to encrypt AI provider keys, bootstrap tokens, OIDC and Discord client secrets, and notification destination credentials. Configure via `.env` only (not editable from the Settings UI). |
| `SESSION_SECRET` | _(none)_ | No | Fallback encryption key used if `AI_ENCRYPTION_KEY` is not set. Exists for backward compatibility with early 1.x installs; prefer `AI_ENCRYPTION_KEY` for new deployments. |

**Generating a secure value:**

```bash
openssl rand -hex 32
```

> If neither `AI_ENCRYPTION_KEY` nor `SESSION_SECRET` is set, the server derives an encryption key from `DATABASE_URL`. This works but means your encryption key is only as strong as your database connection string. Any change to the DB host, port, or password rotates the encryption key and invalidates every encrypted value. Always set `AI_ENCRYPTION_KEY` explicitly in production.

> The server logs a `weak encryption key` warning at start-up, to standard error as well as the log, when `AI_ENCRYPTION_KEY` is set to only spaces or is shorter than 32 characters, when the key comes from a `SESSION_SECRET` shorter than 32 characters, or when it is derived from `DATABASE_URL`. An empty `AI_ENCRYPTION_KEY=` counts as unset. The server keeps using the key, so secrets already stored with it stay readable. Changing the key makes those secrets unreadable, so re-enter them after you replace it.

> If the key changes, stored SSO client secrets can no longer be read, so PatchMon treats SSO as not configured and password sign-in works again, even with **Disable local auth** on. See [SSO stops working after the encryption key changes](#sso-after-encryption-key-change) to restore it.

---

### 15. Agent Binary Overrides

Advanced deployments that want to replace the bundled agent binaries (for example, to ship a custom build or host binaries on a different volume) can override the directory the server takes them from. Normally you should leave these unset. The image already contains all supported agent binaries.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `AGENT_BINARIES_DIR` | _(none)_ | No | Absolute path to a directory containing replacement agent binaries (e.g. `patchmon-agent-linux-amd64`). Takes precedence over `AGENTS_DIR` when both are set. |
| `AGENTS_DIR` | `/app/agents` in the image | No | Directory the agent binaries are served from. Install and remove scripts in this directory replace the built-in ones. |

When both are empty, the server uses a folder named `agents` in its working directory. Agents from 2.2.0 install an update only with a valid PatchMon release signature (`<binary>.sig` next to the binary, or the one the published server carries for the agents of its own release), so a custom build cannot be delivered as an automatic update.

---

### 16. Telemetry

PatchMon can send usage heartbeats (server version, number of hosts and a random instance ID) to the upstream metrics endpoint once a day. This is on by default; switch it off in **Settings → Metrics**. See Metrics and telemetry for what is sent.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `METRICS_API_URL` | _(none)_ | No | Override the upstream metrics endpoint. Leave empty to send to the default PatchMon telemetry service. Set to an internal URL to collect telemetry privately. This is a base address: the server adds `/metrics/submit` to it. |

---

### 17. File Loading

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `ENV_FILE` | `.env` | No | Path to the `.env` file the server reads at startup. If the file does not exist at the given path, startup continues silently and only actual process environment variables are used. |
| `FRONTEND_URL` | _(none)_ | No | Optional alias used by OIDC when computing `OIDC_POST_LOGOUT_URI`. If set and `OIDC_POST_LOGOUT_URI` is not set, the post-logout redirect defaults to `<FRONTEND_URL>/login`. Otherwise the server falls back to `<CORS_ORIGIN>/login`. Most deployments can ignore this; set `CORS_ORIGIN` correctly and it's not needed. |

---

### 18. Licensing (PatchMon PRO)

**Applies to: PatchMon PRO 2.2.0+**

Without a licence, PatchMon runs as **Community**: every core feature (monitoring, patching, compliance, Docker, the SSH terminal, alerts, custom roles, branding and the rest) with no host limit. A licence adds the PRO modules it includes: the macOS agent and CVE scanning. You manage the licence in **Settings → Licence**; see the Admin Guide, *Settings in the Web UI*, *Licence*.

These variables are read from the environment only. They are not shown or editable in **Settings → Environment**, and a change takes effect after `docker compose up -d server`.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `PATCHMON_LICENSE_SERVER_URL` | `https://license.verify.patchmon.cloud` | No | Base URL of the PatchMon licence service, used for online activation, renewal, release and trials. It must be an `https://` URL; any other value turns online licensing off, and the Licence page then says that the address can't be used. |
| `PATCHMON_LICENSE_ONLINE` | _(on)_ | No | Set to `off` (any other value leaves it on) to stop the server contacting the licence service. Online activation, renewal and trials are then unavailable. An offline licence file keeps working. |
| `PATCHMON_LICENSE_FILE` | _(none)_ | No | Path to an offline licence file (`.pmlic`) inside the container. The server loads it at startup and checks it every 15 minutes, loading it again when the file's modification time changes. The file must be at most 16 KiB. While this is set, the licence cannot be changed from **Settings → Licence**. A file that does not hold a licence this server accepts is ignored with a warning in the server log. |
| `PATCHMON_LICENSE_UPGRADE_URL` | _(none)_ | No | Link returned as `upgrade_url` in the HTTP 402 response when a request needs a module the licence does not include, or when a PatchMon Cloud plan does not include connecting your own identity provider. The read-only hosts banner links to it when set. |
| `PATCHMON_LICENSE_READ_ONLY_REMOVAL` | _(off)_ | No | Set to `on` (any other value leaves it off) to delete hosts that have stayed read-only for the removal period. This deletes the host and all its data and cannot be undone. Each removal is logged at warning level and written to the audit log as `license.read_only_host_removed`. |
| `PATCHMON_LICENSE_READ_ONLY_REMOVAL_DAYS` | `30` | No | Days a host stays read-only before it is removed, 1 to 3650. Used only while removal is on. |
| `PATCHMON_LICENSE_READ_ONLY_WARNING_DAYS` | `7` | No | Days before removal at which the warning date reported to the licence service falls, 0 up to the removal period. PatchMon itself sends no warning email. |
| `PATCHMON_FLEET_JOIN` | _(none)_ | No | One-time join code (`pmjoin1_...`) from your IT provider. The server uses it once, after it starts, to join the provider's fleet. It does nothing on a server that is in a fleet already or has used the code, and is ignored when `REGISTRY_DATABASE_URL` is set. See [Joining your IT provider's fleet](#fleet-join-code). |

#### Hosts over the limit

A self-hosted install has no host limit: a licence, trial or paid, never refuses hosts or makes them read-only, whatever host number it carries. Only PRO module limits can refuse anything: the shared allowance of hosts including Macs (a host counts once if it is a Mac, CVE-scanned, or both) refuses new Macs and skips CVE scanning for extra hosts once used, and never touches other hosts. Read-only hosts apply to PatchMon Cloud only: when a Cloud plan's host limit is lower than the number of working hosts, the most recently enrolled hosts above the limit become read-only. They stay visible with their last data, but the server accepts nothing from their agents and runs nothing on them, and they return to service when the limit is raised or working hosts are deleted. See the Admin Guide, *Licence*, *Read-only hosts*. Hosts left read-only on a self-hosted install by an earlier version return to service at the next check.

A refused agent is answered with HTTP 402, a `Retry-After` header and `retry_after_seconds` in the body (6 hours), and from this release the agent waits that long before it contacts the server again. Repeat calls inside an hour are answered from Redis without reading the database.

Removal runs with the licence check every 15 minutes. Each online licence renewal reports the number of read-only hosts to the licence service and, while removal is on, the dates of the first warning and the first removal.

#### Online or offline

- **Online.** In **Settings → Licence**, click **Apply licence**, enter your licence key (`PMK1-...`) on the **Licence key** tab and click **Activate**. The server needs outbound HTTPS to the licence service (`license.verify.patchmon.cloud`, port 443, unless you changed `PATCHMON_LICENSE_SERVER_URL`), and renews the licence in the background. If the server can't reach it, PatchMon says so before it sends you to the portal; see *Getting a licence from the portal* in the Admin Guide, under *Licence*. Removing the licence from the page releases it so you can activate the same key on another server.
- **Offline.** In **Settings → Licence → Apply licence → Offline file**, click **Download licence request**, upload that file in the PatchMon portal or send it to us, and upload the signed licence file (`.pmlic`) you get back. The server checks the file itself and never contacts the licence service to renew it. The file lasts up to 12 months; to renew, send a new request and upload the new file, before or after the old one ends. The steps are in the Admin Guide, *Licence*, *Offline licence files*. Set `PATCHMON_LICENSE_ONLINE=off` as well if the server must never try to reach the licence service. An offline file covers the licence only: CVE scanning also needs outbound HTTPS to the CVE service (`api.cve.ms`, port 443, unless you changed `CVEAPI_URL`) and an API key.

A licence is either online or offline. Moving a licence to offline files ends its online activation, and its licence key stops working; moving it back to online gives it a new key.

The request file names this server's **install ID** and includes the PatchMon version and usage counts (hosts active in the last 30 days, total hosts, active users, active hosts per platform, and macOS agents). The install ID is created once, when the database is first migrated to 2.2.0, and cannot be changed. An offline licence file is issued for that install ID and refused by any other server, so a restored backup of the same database keeps its licence, while a fresh database needs a new licence file. The install fingerprint sent with each activation and renewal also includes the Postgres cluster identifier, so restoring the database into a new Postgres cluster changes the fingerprint while the install ID stays the same.

Licence dates are checked against this server's clock. A licence is accepted from 5 minutes before its start time, so a clock that is a little slow does not get in the way. When the clock is slower than that, activating a licence and **Refresh licence now** fail with a message that the server's clock is wrong: correct the clock, then try again. A claim code works only once, so after such a failure correct the clock, go back to the PatchMon portal and choose **Connect my server** again. Renewals in the background try again by themselves; the Licence page gives the reason once the licence has not renewed for more than 7 days.

PatchMon also remembers the latest time it has seen. When the clock is more than 48 hours behind that, PRO modules turn read-only. If the clock is wrong, correct it. If it is right, because it ran too far ahead earlier, a newly issued licence sets this right: with an online licence, choose **Refresh licence now**; with an offline licence, send us a new licence request and install the new file.

#### Supplying the licence file from the environment

You can manage the licence as configuration instead of through the UI. Mount the licence file into the container and point `PATCHMON_LICENSE_FILE` at it:

```yaml
services:
  server:
    environment:
      PATCHMON_LICENSE_FILE: /run/patchmon/licence.pmlic
    volumes:
      - ./licence.pmlic:/run/patchmon/licence.pmlic:ro
```

The file must be an offline licence. To replace the licence, replace the file; the server picks it up within 15 minutes. If the new file has expired or this server does not accept it, the server keeps the licence it has and writes the reason to its log: check there when **Settings → Licence** still shows the old end date.

#### Joining your IT provider's fleet {#fleet-join-code}

If an IT provider looks after your PatchMon server, they can give you a join code. Each code works once, for one server, and runs out after 7 days (24 hours if your provider set it to confirm by itself). If a code is refused, the server never tries it again: ask your provider for a new one. Your server must be able to reach the provider's PatchMon over HTTPS. You do not need a licence to join. A workspace on PatchMon Cloud cannot join a fleet.

**Whoever controls `.env` agrees to the join.** With a code in `.env` the server does not ask again.

**What is shared**

Your server sends a summary to the provider about every 5 minutes. The provider cannot sign in to your server through the fleet or change anything on it.

| The provider gets | The provider does not get |
|---|---|
| The server's address and IP address | Host names |
| Its installation ID and PatchMon version | Package names |
| The state of its licence, and whose licence it is | User accounts |
| How many hosts it has, in total and in the last 30 days | |
| How many hosts have updates waiting | |
| How many hosts have security updates waiting, and how many different packages these are | |
| If the provider gives you a licence: why it could not be installed | |
| Totals per client with their names, only if you switch on **Share totals per client**. The switch is there only if your server has clients of its own | |

**Settings → Licence** lists what this server shares, under **What is shared**. You need the **Manage licence** permission to see it, and to join or leave.

**One server**

- **New server:** the setup script asks for the code and saves it in `.env`. If you set up by hand, add `PATCHMON_FLEET_JOIN=pmjoin1_...` to `.env` before the first start.
- **Running server, in the web interface:**
  1. Go to **Settings → Licence** and click **Join a fleet**.
  2. Paste the code and click **Look up**.
  3. Check the address. It must be your provider's. Anyone can use any name.
  4. Read what is shared, then click **Join this fleet**.
- **Running server, with `.env`:** add the line to `.env` and run `docker compose up -d`; `docker compose restart` does not read `.env` again.

A used code can stay in `.env`. It does nothing. Remove a code that was never used: if the server leaves its fleet, it tries that code.

**Many servers, with Ansible or a similar tool**

Ask your provider for one code per server. Before you install, create the folder `/opt/patchmon` on each server and write `/opt/patchmon/.env`, owned by root with mode `600`:

```env
CORS_ORIGIN=https://patchmon.client.example
PATCHMON_FLEET_JOIN=pmjoin1_...
```

Write it only if it does not exist yet: the setup script adds the secrets to this file, and a second run of your tool must not remove them. Then run `setup-docker.sh` as root and without a terminal, or it waits for answers. Ansible opens a terminal unless pipelining is on, so switch it on for that task:

```yaml
- name: Write .env once
  ansible.builtin.template:
    src: patchmon.env.j2
    dest: /opt/patchmon/.env
    owner: root
    mode: "600"
    force: false

- name: Install PatchMon
  ansible.builtin.command:
    cmd: bash /root/setup-docker.sh
    creates: /opt/patchmon/docker-compose.yml
  vars:
    ansible_pipelining: true
```

The script keeps the two lines, adds the other settings and generates the secrets. Do not put the code in a command or in Ansible's `environment:`, because other users on the server can see it there in the process list.

If the install stops half-way, for example because an image could not be downloaded, `docker-compose.yml` is already there. Ansible then skips the task the next time and reports success although PatchMon is not running. To finish such an install, run `docker compose up -d` in `/opt/patchmon`. It is a good idea to end your playbook with a check that PatchMon answers.

**Compose files from before 2.2.0**

An older `docker-compose.yml` also passes the code to the database and Redis containers. `setup-docker.sh --update` does not change that file. To stop it, add this to both the `database` and the `redis` service before you put a code in `.env`:

```yaml
    environment:
      PATCHMON_FLEET_JOIN: ""
```

> **Moving the server to a new machine:** stop the old server first (`docker compose stop server`), then copy the database and `.env`, and do not start the old one again. The server cannot read its fleet membership without the keys in `.env`. If two servers report as one, or the new one starts from a backup older than the last report, the provider's server pauses it until the provider resumes it.

> **Never use Leave fleet on a copy of your server,** for example one you started from a backup for a test. PatchMon does not always notice a copy, and what you do there can end the membership of the real server. Keep such a copy away from the network.

**What changes on a server that has joined**

While the server has no working licence of its own, PatchMon sends people to the provider instead of offering plans:

| Place | What it shows |
|---|---|
| **Settings → Licence** | **Managed by** and the provider's name, and that people should ask the provider about PRO features. No plans, no **Register free**, no **Buy PRO** |
| **Billing** and **Support** | The same badge, and that people should ask the provider |
| The menu | **Managed** next to **Licence** |
| A page that needs a PRO module | That people should ask the provider |

Everybody who signs in on the server sees the provider's name, except external users (people of a client who see only their own hosts). If the provider's server sends no name, its address is shown.

**Apply licence** stays. With a working licence of your own, also the free Community Registered one or a trial, you see the normal pages again. The same goes for a paid licence of your own that has ended, because you can still renew it.

**Leaving the fleet**

Go to **Settings → Licence** and click **Leave fleet**. This works also when the provider's server cannot be reached. Your hosts and data stay, and the normal pages come back at once. To join again you need a new code.

**If your licence comes from the provider,** PRO features stop straight away when you leave, unless you apply your own licence first.

If you leave within about a day after you moved the server or restored it from a backup, the provider may not be told. Ask them to remove your server from their fleet. A licence from the provider then stays until you choose **Remove licence**.

#### CVE scanning

The CVE scanning module (`pmvas`) sends each host's package and software inventory to the PatchMon CVE service to find known vulnerabilities. Results are stored in your database and reused: a package version is looked up again after 24 hours at the earliest, and CVE details after 7 days. With an online licence that includes CVE scanning the server authenticates with the licence itself and needs no extra configuration. A server with an offline licence needs an API key. Either way the server must be able to reach the CVE service: on an air-gapped network, scans are collected but cannot be matched.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `CVEAPI_URL` | `https://api.cve.ms` | No | Base URL of the CVE service. Leave the default unless PatchMon support gave you another address. |
| `CVEAPI_API_KEY` | _(none)_ | Only without an online licence | API key for the CVE service, used when the licence is an offline licence. Without a key or an online licence, scans are collected but cannot be matched, and the scan history says so. |

CVE live updates are coming soon: our CVE service does not offer them yet, and the Licence page shows **Coming soon** until it answers this server. With a licence that includes them, the server also polls `CVEAPI_URL` for changes to the CVEs it has seen: every 15 minutes plus up to 5 minutes of random delay, never more than once a minute, following the service's `Retry-After`. It stops polling when the service says the licence has no live updates, until the licence changes, and backs off for a day when the service has no change feed. Live updates use the licence document, so they need an online licence and an `https://` `CVEAPI_URL`; an API key does not enable them. There is nothing to configure.

The server needs outbound HTTPS to `CVEAPI_URL` (by default `api.cve.ms`, port 443). This is a second address, next to the licence service. Agents send their inventory to the PatchMon server only, never to the CVE service. The inventory contains package names and versions, running unmanaged programs, listening ports, firewall state, local account names with derived states (for example "empty password" or "never logged in") and web server virtual hosts with certificate expiry dates. It never contains password hashes, keys or file contents.

### 19. AI Assistant Access (MCP)

PatchMon can let AI assistants that speak the Model Context Protocol (MCP), such as Claude and Claude Code, read host and package inventory, patch runs and how hosts are patched on behalf of a signed-in user and, if you allow it, install selected updates. The server provides the MCP endpoint at `/mcp` and its own OAuth sign-in for it; no AI model runs inside PatchMon. Connecting clients and the list of tools are covered in the API & Integrations Guide, *Connecting AI Assistants (MCP)*; the settings page and connection management are in the Admin Guide, *AI Assistant Access (MCP)*.

AI assistant access is included in every edition of PatchMon, with no licence needed. It is off by default: set the variables below, then turn it on for the instance in **Settings → AI assistants (MCP)**.

These variables are read from the environment only. They are not shown or editable in **Settings → Environment**, and a change takes effect after `docker compose up -d server`.

| Variable | Default | Required | Description |
|----------|---------|----------|-------------|
| `MCP_ENABLED` | _(off)_ | No | Set to `true` (exactly) to serve the MCP and OAuth endpoints. With any other value the MCP routes are not registered at all, and those paths are answered by the web app as normal. Turning this on does not let anyone connect yet: an administrator must also switch access on in **Settings → AI assistants (MCP)**. |
| `MCP_ISSUER_URL` | _(none)_ | When `MCP_ENABLED=true` | The public origin users reach PatchMon on, for example `https://patchmon.example.com`. It must be `https://`, with no path and no trailing slash. `http://` is accepted only for `localhost`, `127.0.0.1` and `::1`, for local testing. It must match the address in the browser exactly, because the consent page checks the `Origin` of its form against it. |
| `MCP_SECRET` | _(none)_ | When `MCP_ENABLED=true` | Secret used to sign MCP access and refresh tokens. At least 32 bytes. Use a new random value, separate from `JWT_SECRET`, for example `openssl rand -hex 32`. Changing it invalidates every MCP token, so every connected assistant must be approved again. |
| `MCP_CLIENTS` | `[]` | No | JSON array of clients you register in the environment, for clients that cannot identify themselves with a client metadata document. Each entry needs `client_id`, `client_name` and at least one `redirect_uris` value. IDs must be unique and must not start with `https://`. Redirect URIs must be `https://`, or `http://` on a loopback address, with no query string, fragment or credentials. Clients set here do not raise the **MCP client added** alert. Clients can also be registered in the web UI, so most installs leave this unset. |
| `MCP_CIMD_TRUSTED_PREFIXES` | `https://claude.ai/oauth/claude-code-client-metadata,https://claude.ai/oauth/mcp-oauth-client-metadata` | No | Comma-separated `https://` client metadata document URLs that PatchMon trusts, so a client identified by one registers itself the first time it connects. An entry ending in `/` is a prefix and covers every URL that starts with it; any other entry must equal the client ID exactly. The default trusts only Claude's two client documents, so another URL such as `https://claude.ai/oauth/anything-else` is not fetched. Each entry needs a lower-case host name with no port, user name, query or fragment. Prefix matching is plain text, so `https://claude.ai/oauth/` would not cover `https://evil.claude.ai/` or `https://claude.ai/other/`. Set it to an empty value (`MCP_CIMD_TRUSTED_PREFIXES=`) to accept no metadata documents; then only clients registered in the environment or the web UI can connect. |
| `MCP_OAUTH_RATE_LIMIT_WINDOW_MS` | `600000` | No | Time window for the rate limit on `/oauth/authorize`, `/oauth/token` and `/oauth/revoke` (default: 10 minutes). The `/.well-known/oauth-*` discovery documents use the general API limit (`RATE_LIMIT_*`) instead. This bucket is separate from the login limit (`AUTH_RATE_LIMIT_*`), so AI assistant sign-ins and token refreshes do not use up users' login allowance. |
| `MCP_OAUTH_RATE_LIMIT_MAX` | `3000` | No | Maximum requests per client IP address per window on those endpoints, counted for the three endpoints together, per instance. Users who reach PatchMon from one address (for example behind a shared NAT or proxy) share one allowance, so raise it if many of them connect assistants. `0` turns the limit off. If Redis is unavailable these endpoints answer 503 rather than run unlimited. |

If any MCP value is invalid, the server still starts, logs `MCP configuration invalid; endpoints disabled` with the reason, and does not register the MCP routes, so the web app answers those paths. Secrets are not written to the log.

Generate the secret first with `openssl rand -hex 32`, then paste the value it prints into `.env`. Commands are not run inside `.env`.

```bash
MCP_ENABLED=true
MCP_ISSUER_URL=https://patchmon.example.com
MCP_SECRET=<paste the generated value>
```

#### Enabling AI assistant access (MCP) {#enabling-ai-assistant-access-mcp}

1. **Set the environment variables** above and run `docker compose up -d server`. Check the server log for `MCP configuration invalid`. Until step 2 is done, the MCP endpoints answer with a JSON 404.
2. **Turn it on in the web UI.** Sign in as a user with `can_manage_settings` and open **Settings → AI assistants (MCP)**. The page appears in the Integrations section of the Settings menu only when `MCP_ENABLED=true` and the configuration is valid. It has two switches, both off on a new install:
   - **Allow AI assistants**: lets users connect assistants. While it is off, every MCP and OAuth endpoint returns 404 and existing connections stop working; they are not deleted, and they work again when you switch it back on.
   - **Allow patching from AI assistants**: lets connected assistants install selected updates for users whose role already allows patching. While it is off, assistants can only read.
3. **Copy the MCP URL** shown on the same page (`https://patchmon.example.com/mcp`) and give it to your users. The Admin Guide covers the rest of the page.

**Turning it off.** Switching **Allow AI assistants** off is immediate and keeps connections for later. Setting `MCP_ENABLED` to anything but `true` and running `docker compose up -d server` removes the routes altogether, also without deleting connections; with the same `MCP_SECRET`, connections that have not expired work again when you turn it back on. To make sure no existing token can ever work again, revoke the connections first or change `MCP_SECRET`.

**Reverse proxy.** The endpoints live on the same hostname as the web UI, outside `/api/v1`. A proxy that forwards every path to PatchMon, as in the [Reverse Proxy Examples](#reverse-proxy-examples), needs no change. If your proxy forwards only selected paths, also forward:

- `/mcp`
- `/oauth/authorize`, `/oauth/token` and `/oauth/revoke`
- `/.well-known/oauth-authorization-server`, `/.well-known/oauth-protected-resource` and `/.well-known/oauth-protected-resource/mcp`

None of these are WebSockets. Pass the `Authorization` and `Origin` headers through unchanged, and serve the paths on the same origin as `MCP_ISSUER_URL`.

**Trusted metadata documents.** When a client identifies itself with an `https://` client ID, PatchMon fetches that URL to read the client's name and redirect URIs, but only if it equals one of the exact URLs in `MCP_CIMD_TRUSTED_PREFIXES` or starts with one of its prefixes. The approval page shows users that URL. The fetch uses HTTPS, refuses private and loopback addresses, gives up after 5 seconds and reads at most 32 KiB. The document must describe a public client (no client secret). PatchMon caches it for between 5 minutes and 24 hours, following the response's `Cache-Control`. When the cached copy expires PatchMon fetches it again:

- **The document now describes a confidential client** (its `client_secret` is a non-empty string, or its `token_endpoint_auth_method` is `client_secret_basic`, `client_secret_post` or `client_secret_jwt`): PatchMon revokes every connection to that client and records **Client metadata became invalid** in the audit log.
- **The document breaks another rule** (a redirect URI PatchMon refuses, such as a custom scheme or one with a query string; a missing or invalid name; no `authorization_code` grant; any other `token_endpoint_auth_method` than `none`, such as `private_key_jwt` or an empty value; an empty or `null` `client_secret`): new connections for that client are refused and existing ones are kept. The audit log records **Client metadata rejected** with the reason, at most once a day per client.
- **The URL answers 404 or 410:** new connections for that client are refused until the document is back. Existing connections are not revoked.
- **Any other failure** (a 403, a redirect, an HTML page, a JSON response that is not this client's document because its `client_id` is different or missing, a 5xx, a timeout or a network error): PatchMon keeps using the cached copy, for at most 7 days past its expiry. After that, new connections for that client are refused until a fetch succeeds; existing connections are kept.

When a document cannot be fetched, the server log has `MCP client metadata fetch failed` with the full error, and the audit log records **Client metadata could not be fetched** with the kind of failure (for example `DNS lookup failed`). Each of these audit entries, this one, **Client metadata rejected** and, when there was no connection to revoke, **Client metadata became invalid**, is written at most once a day per client and 20 times a day in total for one instance; the server log has every failure. The browser page, the web UI and the audit log never hold the full error.

A document fetched successfully is reused by the server for its cache lifetime. A failed fetch is remembered for 5 minutes before PatchMon tries again. The server makes at most 30 metadata fetches a minute in total, and at most 10 a minute for one instance. The server needs direct outbound HTTPS (port 443) to the hosts in your prefixes; it does not use an outbound proxy for this. Without it, for example on a server with no internet access, register each client in the web UI or in `MCP_CLIENTS` instead: PatchMon fetches nothing for a registered client. The web UI form fills in the values for common applications and then shows the command or settings users need. Prefer exact URLs. Add a prefix only if you trust whoever controls every URL under it to name the applications your users approve.

---

### Complete Minimal Configuration

The smallest valid `.env` for a production deployment:

```bash
# Required
DATABASE_URL="postgresql://patchmon_user:strongpassword@database:5432/patchmon_db"
JWT_SECRET="paste-output-of-openssl-rand-hex-64-here"

# Encryption (strongly recommended in production)
AI_ENCRYPTION_KEY="paste-output-of-openssl-rand-hex-32-here"

# Server
PORT=3000
APP_ENV=production
CORS_ORIGIN=https://patchmon.example.com
ENABLE_HSTS=true
TRUST_PROXY=true

# Redis
REDIS_HOST=redis
REDIS_PORT=6379
REDIS_PASSWORD="paste-output-of-openssl-rand-hex-32-here"

# Logging
ENABLE_LOGGING=true
LOG_LEVEL=info

# Timezone
TZ=UTC
```

Everything else defaults to a sensible production value and does not need to be set unless you want to change the behaviour described in this document.

> The `setup-env.sh` script shipped with the Docker compose generates a valid `.env` with all five secrets (`POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`, `SESSION_SECRET` and `AI_ENCRYPTION_KEY`). See [Installing PatchMon Server on Docker](#installing-patchmon-server-on-docker). For day-to-day changes to rate limits, logging, password policy, timezone, and similar runtime-tunable values, prefer the Settings UI. See Settings in the web UI.

---

### Troubleshooting

**Server fails to start with "DATABASE_URL is required" or "JWT_SECRET is required"**
These two variables have no default. Verify they are present in your `.env` file and that the file is being loaded (check the `ENV_FILE` variable if you use a custom path).

**CORS errors in the browser**
`CORS_ORIGIN` must exactly match the URL in your browser's address bar, including the protocol (`http` vs `https`) and port. A common mistake is setting it to `https://patchmon.example.com` while accessing the site on `http://`. If you access PatchMon from multiple URLs, list all of them comma-separated with no spaces (e.g. `CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan`).

**Rate limit errors (HTTP 429)**
Increase the relevant `*_RATE_LIMIT_MAX` value for the endpoint category hitting the limit. For large agent fleets, `AGENT_RATE_LIMIT_MAX` is the most common one to raise.

**The server log says the database connection pool may be undersized**
Increase `DB_CONNECTION_LIMIT` to the recommended value in that line. Check your PostgreSQL `max_connections` setting to ensure the total across all PatchMon instances does not exceed it.

**OIDC login fails immediately after enabling**
Verify that `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, and `OIDC_REDIRECT_URI` are all set. The server validates these on startup and will not start if any are missing when `OIDC_ENABLED=true`. Also confirm that `OIDC_REDIRECT_URI` is registered as an allowed callback URL in your identity provider.

**Sessions lost after server restart**
Verify `JWT_SECRET` has not changed. Rotating this value invalidates all existing tokens.

---

*PatchMon 2.0+ (Go server)*

---

## Chapter 6: Setting Up OIDC SSO {#setting-up-oidc-sso}

### Overview

PatchMon supports OpenID Connect (OIDC) authentication, allowing users to log in via an external Identity Provider (IdP) instead of, or in addition to, local username/password credentials.

#### Supported Providers

Any OIDC-compliant provider works, including:

- Authentik
- Keycloak
- Okta
- Azure AD (Entra ID)
- Google Workspace

#### What You Get

- **SSO login** via a configurable button on the login page
- **Automatic user provisioning** on first login (no need to create accounts manually)
- **Group-based role mapping** so your IdP controls who is an admin, user, or readonly viewer
- **Optional:** disable local password login entirely and enforce SSO for all users

---

### Prerequisites

- PatchMon already installed and running
- An OIDC-compatible Identity Provider with an OAuth2/OIDC application configured
- HTTPS in production (OIDC routes enforce HTTPS when `OIDC_ENFORCE_HTTPS=true`, which is the default)

> **PatchMon Cloud:** connecting your own identity provider depends on your plan. See [SSO on PatchMon Cloud](#sso-on-patchmon-cloud). On a self-hosted server SSO is always available.

---

### Step 1 - Create an OIDC Application in Your IdP

Create a new OAuth2 / OIDC application in your Identity Provider with the following settings:

| Setting | Value |
|---------|-------|
| **Application type** | Web application / Confidential client |
| **Redirect URI** | `https://patchmon.example.com/api/v1/auth/oidc/callback` |
| **Scopes** | `openid`, `email`, `profile`, `groups` |
| **Grant type** | Authorization Code |
| **Token endpoint auth** | Client Secret (Basic) |
| **ID token signing** | An asymmetric algorithm: `RS256` (or `RS384`, `RS512`, `ES256`, `ES384`, `ES512`, `PS256`, `PS384`, `PS512`, `EdDSA`) |

After creating the application, note the **Client ID** and **Client Secret** as you'll need both.

> **Important: PatchMon cannot accept HS256-signed ID tokens.** PatchMon validates ID tokens against the public keys published at your IdP's JWKS endpoint, so the token must be signed asymmetrically with a certificate or key pair. Symmetric HMAC signing (`HS256`, `HS384`, `HS512`), where the client secret doubles as the signing key, is rejected. Most identity providers use `RS256` by default, but Authentik does not unless you tell it to. See the Authentik note below.

> **Tip:** If you plan to use group-based role mapping, ensure your IdP includes the `groups` claim in the ID token. In Authentik, this is enabled by default. In Keycloak, you may need to add a "Group Membership" mapper to the client scope.

#### Provider-Specific Notes

**Authentik:**
- Create an OAuth2/OIDC Provider, then create an Application linked to it
- **Set a Signing Key on the provider.** This is required and is the single most common cause of a failed Authentik setup. Open the provider, expand **Advanced protocol settings**, and set **Signing Key** to a certificate, for example the built-in `authentik Self-signed Certificate`. If **Signing Key** is left empty, Authentik signs ID tokens symmetrically with the client secret using `HS256`, which PatchMon rejects. Every login then fails with a generic "Authentication failed" message on the login page
- **Replace the default `email` scope mapping.** Authentik's stock mapping always reports the address as unverified, which PatchMon rejects from 2.1.0 onwards. See [The verified email requirement](#the-verified-email-requirement)
- Issuer URL format: `https://auth.example.com/application/o/patchmon/`
- Groups are included via the `groups` or `ak_groups` claim (both are supported)

**Keycloak:**
- Create a Client with Access Type `confidential`
- Issuer URL format: `https://keycloak.example.com/realms/your-realm`
- Add a "Group Membership" protocol mapper to include groups in the token

**Okta / Azure AD:**
- Create an OIDC Web Application
- Ensure groups are included in the ID token claims
- **Entra ID only:** it does not send `email_verified`, which PatchMon requires from 2.1.0 onwards for account linking and auto-creation. Add the `xms_edov` optional claim instead. See [The verified email requirement](#the-verified-email-requirement)

---

### Step 2 - Configure PatchMon

Add the following environment variables to your `.env` file (for Docker deployments) or your server environment.

#### Required Variables

```bash
OIDC_ENABLED=true
OIDC_ISSUER_URL=https://auth.example.com/application/o/patchmon/
OIDC_CLIENT_ID=your-client-id
OIDC_CLIENT_SECRET=your-client-secret
OIDC_REDIRECT_URI=https://patchmon.example.com/api/v1/auth/oidc/callback
```

| Variable | Description |
|----------|-------------|
| `OIDC_ENABLED` | Set to `true` to enable OIDC |
| `OIDC_ISSUER_URL` | Your IdP's issuer URL (a trailing `/.well-known/openid-configuration` is removed automatically) |
| `OIDC_CLIENT_ID` | Client ID from your IdP application |
| `OIDC_CLIENT_SECRET` | Client secret from your IdP application |
| `OIDC_REDIRECT_URI` | Must match exactly what you configured in your IdP |

#### Optional Variables

```bash
OIDC_SCOPES=openid email profile groups
OIDC_AUTO_CREATE_USERS=false
OIDC_DEFAULT_ROLE=user
OIDC_DISABLE_LOCAL_AUTH=false
OIDC_BUTTON_TEXT=Login with SSO
OIDC_SESSION_TTL=600
OIDC_POST_LOGOUT_URI=https://patchmon.example.com/login
OIDC_ENFORCE_HTTPS=true
OIDC_SYNC_ROLES=false
```

| Variable | Default | Description |
|----------|---------|-------------|
| `OIDC_SCOPES` | `openid email profile groups` | Space-separated scopes to request. Include `groups` for role mapping |
| `OIDC_AUTO_CREATE_USERS` | `false` | When `true`, automatically creates a PatchMon account on first OIDC login. When `false`, the user must already exist in PatchMon (matched by email) |
| `OIDC_DEFAULT_ROLE` | `user` | Role assigned when a user doesn't match any group mapping |
| `OIDC_DISABLE_LOCAL_AUTH` | `false` | When `true`, hides the username/password fields, only shows the SSO button, and the server refuses password sign-in |
| `OIDC_BUTTON_TEXT` | `Login with SSO` | Label shown on the SSO login button |
| `OIDC_SESSION_TTL` | `600` | Seconds the OIDC login state is valid. If the user takes longer than this at the IdP, the session expires and they must try again |
| `OIDC_POST_LOGOUT_URI` | `<CORS_ORIGIN>/login` | Where to redirect after a logout. Defaults to the PatchMon login page |
| `OIDC_ENFORCE_HTTPS` | `true` | When `true` and `APP_ENV` is `production`, SSO sign-in is refused unless the browser reached PatchMon over HTTPS. Set to `false` only for local development |
| `OIDC_TRUST_UNVERIFIED_EMAIL` | `false` | When `true`, waives the verified-email requirement for account linking and auto-creation. Reduces account-takeover protection |
| `OIDC_SYNC_ROLES` | `false` | When `true`, the user's role is updated on every login based on current group membership. When `false`, roles are managed locally in PatchMon and OIDC login does not change them |

> **Note on `APP_ENV`:** PatchMon reads `APP_ENV` to determine the runtime environment (e.g. `production`). `NODE_ENV` is accepted as a backward-compatibility alias but `APP_ENV` is preferred.

---

### Step 3 - Group-Based Role Mapping (Optional)

Map your IdP groups to PatchMon roles so that role assignments stay in sync with your directory. Group matching is **case-insensitive**.

#### Role Hierarchy

PatchMon checks group membership in this order (highest priority first):

| PatchMon Role | Required IdP Group(s) | Description |
|---------------|----------------------|-------------|
| **Super Admin** | Member of `OIDC_SUPERADMIN_GROUP` | Full access including managing other superadmins |
| **Admin** | Member of `OIDC_ADMIN_GROUP` | Full access |
| **Host Manager** | Member of `OIDC_HOST_MANAGER_GROUP` | Manage hosts and groups |
| **Readonly** | Member of `OIDC_READONLY_GROUP` | View-only access |
| **User** | Member of `OIDC_USER_GROUP` | Standard access with data export |
| *Default* | None of the above | Gets `OIDC_DEFAULT_ROLE` (defaults to `user`) |

> **Priority:** If a user is in multiple groups, the highest-priority role wins. The priority order from highest to lowest is: Super Admin > Admin > Host Manager > Readonly > User.

#### Environment Variables

```bash
OIDC_ADMIN_GROUP=PatchMon Admins
OIDC_USER_GROUP=PatchMon Users
OIDC_SUPERADMIN_GROUP=PatchMon SuperAdmins
OIDC_HOST_MANAGER_GROUP=PatchMon Host Managers
OIDC_READONLY_GROUP=PatchMon Readonly
OIDC_SYNC_ROLES=true
```

| Variable | Description |
|----------|-------------|
| `OIDC_ADMIN_GROUP` | IdP group name that maps to Admin role |
| `OIDC_USER_GROUP` | IdP group name that maps to User role |
| `OIDC_SUPERADMIN_GROUP` | IdP group name that maps to Super Admin |
| `OIDC_HOST_MANAGER_GROUP` | IdP group name that maps to Host Manager role |
| `OIDC_READONLY_GROUP` | IdP group name that maps to Readonly role |
| `OIDC_SYNC_ROLES` | When `true`, the user's role is updated on every login based on current group membership. When `false` (default), roles are managed locally in PatchMon and OIDC login does not change them |

You only need to define the groups you intend to use. Any variables left unset are simply ignored.

---

### Step 4 - Apply the Configuration

After updating your `.env` file, apply it so the server picks up your OIDC configuration. With Docker, use `up -d`: `docker compose restart` keeps the old values.

```bash
# Docker
docker compose up -d server

# Proxmox community script (LXC)
sudo systemctl restart patchmon-server
```

This check needs `ENABLE_LOGGING=true`, which is the default from 2.0.3. If you have set `ENABLE_LOGGING=false`, or you are on 2.0.2 or earlier where `false` was the default, the server writes no logs at all and the commands below return nothing regardless of whether OIDC loaded. Keep `LOG_LEVEL` at `info` or lower too, since the confirmation line is logged at info level.

```bash
# Docker
docker compose logs server | grep -i oidc

# Proxmox community script (LXC)
sudo journalctl -u patchmon-server | grep -i oidc
```

You should see a line confirming SSO is enabled, containing the message `OIDC SSO enabled; provider discovery is deferred to the first login attempt` along with the issuer and client ID that were loaded.

**PatchMon does not contact your identity provider at startup.** Provider discovery (the request to `.well-known/openid-configuration`) is deliberately deferred until the first login attempt, so a temporarily unreachable IdP cannot stop the server from booting. This line therefore confirms only that your four required variables were read and that the SSO button will appear. It does not prove your IdP is reachable or that your provider is configured correctly. The first login attempt is what tests that, and any failure is logged at that point.

The surrounding format depends on `APP_ENV`. In production, which is the default, logs are JSON:

```json
{"time":"2026-08-12T20:34:34.526Z","level":"INFO","msg":"OIDC SSO enabled; provider discovery is deferred to the first login attempt","version":"2.0.3","port":3000,"issuer":"https://auth.example.com/application/o/patchmon/","client_id":"patchmon","source":"environment variables"}
```

With `APP_ENV` set to anything else, the same record is printed as plain text:

```
time=2026-08-12T20:34:34.526Z level=INFO msg="OIDC SSO enabled; provider discovery is deferred to the first login attempt" version=2.0.3 port=3000 issuer=https://auth.example.com/application/o/patchmon/ client_id=patchmon source="environment variables"
```

The `source` field tells you which configuration won: `environment variables` or `database settings`. If you edited SSO settings in the web UI but see `environment variables`, your `.env` is overriding them.

If you see `OIDC is enabled but missing required config: ...`, one or more of the four required variables is empty. If you see `OIDC is partially configured via env vars but SSO is disabled`, you have set some but not all of them.

> **Note:** Releases before 2.0.3 logged nothing at all on a successful OIDC configuration. If you are on 2.0.2 or older, an empty `grep -i oidc` is expected and does not mean OIDC failed to load. Check whether the SSO button appears on the login page instead.

---

### Step 5 - Test the Login

1. Open PatchMon in your browser
2. You should see a **"Login with SSO"** button (or your custom `OIDC_BUTTON_TEXT`)
3. Click it and you'll be redirected to your IdP
4. Authenticate with your IdP credentials
5. You'll be redirected back to PatchMon and logged in

If `OIDC_AUTO_CREATE_USERS` is `true`, a PatchMon account is created automatically using your email address. The username is taken from the `preferred_username` claim (e.g. `jdoe`). If your IdP does not send one, it is derived from the email prefix instead (e.g. `john.doe@example.com` becomes `john.doe`). The username is only set when the account is created; renaming it later is done in **Settings → Users**.

---

### First-Time Setup (No Users Exist Yet)

When PatchMon has no users in the database, it displays a setup wizard. You have two options:

#### Option A - Use the Setup Wizard (Recommended)

Complete the setup wizard to create your first admin account. This account is created as a **Super Admin** with full access. You can then enable OIDC from Settings afterwards.

#### Option B - Log In via OIDC Directly

If you've pre-configured OIDC via environment variables before first boot:

1. Set `OIDC_AUTO_CREATE_USERS=true`
2. The setup wizard still appears. Do not fill it in. Open `https://patchmon.example.com/api/v1/auth/oidc/login` with your own address: it takes you to your IdP
3. The **first user** to log in via OIDC on an install with no accounts at all is automatically promoted to **Super Admin**, regardless of group mapping
4. Subsequent OIDC users get roles based on group mapping or the default role as normal
5. Check **Settings → Server URL** before you add hosts, because the wizard did not set it

> **Note:** You do not need to configure group mapping for the first user. The auto-promotion happens only while PatchMon has no user accounts of any kind; once one exists, every later OIDC user gets their role from group mapping or the default role.

---

### What Syncs from Your IdP

On every OIDC login, PatchMon automatically syncs the following from your Identity Provider:

- **Avatar / profile picture:** synced if the `picture` claim is present
- **First name and last name:** from `given_name` and `family_name` claims
- **Email:** used for matching and account linking

The following is **only synced when `OIDC_SYNC_ROLES=true`:**

- **Role:** based on group membership. When sync is off, roles are managed locally in PatchMon and OIDC login does not change them. You can use OIDC for authentication while still managing roles manually.
- When a sign-in changes the user's role, any web SSH terminal they already have open is closed.

#### Account Linking {#account-linking}

If a local PatchMon user already exists with the same email as the OIDC user, and the IdP marks that email as verified, PatchMon links the accounts. See [The verified email requirement](#the-verified-email-requirement) below, which applies to new accounts too, not only to linking.

How the link is made depends on whether the account can already sign in on its own:

- **The account has no password and no two-factor authentication** (for example one that was created by SSO and later unlinked): PatchMon links it straight away and signs the user in.
- **The account has a PatchMon password or two-factor authentication**: the first SSO sign-in does not link it automatically. PatchMon shows a **Connect your SSO sign-in** page that names the account and its email address and asks for the account's PatchMon password once, plus the authenticator code if the account uses two-factor authentication. When they are correct, PatchMon links the SSO identity, applies role sync if it is on, and signs the user in. From then on SSO signs them straight in.
- **The account signs in with Discord and has no password and no two-factor authentication**, or **is connected to a client portal sign-in** (see [Signing in with Your PatchMon Account](#signing-in-with-your-patchmon-account)): the SSO sign-in is refused with "Unable to sign in with this account". Such an account belongs to that sign-in and is never linked by email. To move a Discord-only user to SSO, set a PatchMon password for them first; they then confirm it once on the **Connect your SSO sign-in** page.
- **A superadmin unlinked the account's client portal sign-in less than 24 hours ago**, and the account has no password and no two-factor authentication: the SSO sign-in is refused until those 24 hours have passed, because that window is kept for the user's next client portal sign-in.

The confirmation page works when **Disable local auth** is on, because the password only proves the account is theirs alongside the SSO sign-in; it does not allow password sign-in. Wrong passwords count towards the normal sign-in lockout (`MAX_LOGIN_ATTEMPTS`, `LOCKOUT_DURATION_MINUTES`) and wrong codes towards the two-factor lockout. The page expires 10 minutes after the SSO sign-in; after that the user signs in with SSO again. Until the link is made, PatchMon does not change the account's role, name or avatar, and it does not create a second account with the same email. The audit log records each parked sign-in (`oidc_link_pending`), each wrong password or code (`oidc_link_refused`) and each confirmed link (`oidc_link_confirmed`), and wrong passwords and lockouts raise the same failed-login and account-locked notifications as the sign-in page. Repeated `oidc_link_pending` entries for an account whose owner never confirms can mean someone else has set that account's email to the SSO user's address: check the account before resetting its password.

When you move existing local users to SSO, tell them to expect this page once and to have their PatchMon password ready. A user who no longer knows it needs an admin to reset it first (**Settings > Users > Reset password**).

#### The Verified Email Requirement {#the-verified-email-requirement}

*Applies from PatchMon 2.1.0.*

When PatchMon cannot recognise you by a subject it has already stored, the email address is the only thing deciding who you are. Trusting an unverified one would let anyone who can set their own email address at your IdP sign in as an existing PatchMon user. So in that situation PatchMon requires the IdP to state that the address is verified, by sending an `email_verified` claim set to `true`.

This applies in two cases:

- **Linking to an existing local account** by matching email.
- **Creating a new account** on first login when `OIDC_AUTO_CREATE_USERS=true`.

It does not apply once an account is linked. After a successful first login PatchMon stores the IdP's subject identifier, matches on that from then on, and the email claim stops being the deciding factor.

**If the claim is missing, PatchMon treats it as not verified.** Several identity providers do not send it by default, and two common ones need configuration:

##### Authentik

Authentik's stock `authentik default OAuth Mapping: OpenID 'email'` scope mapping returns `email_verified: False` unconditionally, because Authentik does not track per-user email verification. Every login therefore fails until you replace that mapping:

1. Sign in to Authentik as an administrator.
2. Go to **Customisation** > **Property Mappings**.
3. Select **Create**, then choose **Scope Mapping**.
4. Fill it in as follows:
   - **Name:** `authentik main OAuth Mapping: OpenID verified 'email'`
   - **Scope name:** `email`
   - **Description:** `Verified Email address`
   - **Expression:**

     ```python
     return {
         "email": request.user.email,
         "email_verified": True
     }
     ```

5. Select **Create**.
6. Open the OAuth2 provider you configured for PatchMon and select **Edit**.
7. Expand **Advanced protocol settings** and scroll to **Scopes**.
8. Remove `authentik default OAuth Mapping: OpenID 'email'`.
9. Add the mapping you created in step 4.
10. Sign in to PatchMon again.

By making this change you are asserting that the email addresses in your Authentik directory are trustworthy. That is a reasonable statement for a directory you control and populate yourself. It is not reasonable if users can self-register with an arbitrary address.

##### Microsoft Entra ID

Entra ID does not send `email_verified` at all, and there is no way to make it. Adding `email` as an optional claim does not help, because that supplies the address and not the verification signal.

Instead, **from PatchMon 2.1.2, add the `xms_edov` optional claim.** This is Microsoft's own "Email Domain Owner Verified" signal, introduced in response to nOAuth, which is the same account-takeover-by-email-spoofing attack this requirement exists to prevent. PatchMon reads it when `email_verified` is absent, so no security setting has to be relaxed.

1. In the Microsoft Entra admin centre, open your app registration.
2. Go to **Manage** > **Token configuration** > **Add optional claim**.
3. Select token type **ID**, then add `xms_edov`. If the portal marks it unrecognised, add it by editing the manifest instead: find the `optionalClaims` object and add `xms_edov` to the `idToken` array.
4. Sign in to PatchMon again.

If you cannot add the claim, use the opt-in below.

##### If your provider cannot assert verification at all

*Available from PatchMon 2.1.2.*

Some directories genuinely have no notion of a verified email address. For those, set **Trust unverified email** in **Settings > OIDC**, or `OIDC_TRUST_UNVERIFIED_EMAIL=true` in the environment. It is off by default.

> **Set it in the same place you configured OIDC itself.** PatchMon takes its whole OIDC configuration from one source or the other, never a mix: if any of `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URI` or `OIDC_SCOPES` is set in the environment, or `OIDC_ENABLED=true`, every OIDC setting comes from the environment and the values in **Settings > OIDC** are ignored. So if you configured OIDC through environment variables, the toggle in the UI will appear to save but have no effect, and you must set `OIDC_TRUST_UNVERIFIED_EMAIL=true` instead. If you configured OIDC in the UI, setting only `OIDC_TRUST_UNVERIFIED_EMAIL` in the environment does nothing, and you must use the toggle. This applies to every OIDC setting, not just this one.

Be clear about what this does. With it on, anyone who can set their own email address at your identity provider can sign in as an existing PatchMon user with that address. It is only reasonable when you control who can change addresses in your directory. Every login it permits is recorded in the server log at warn level, so a relaxed deployment stays visible:

```
oidc accepting unverified email: trust_unverified_email is enabled
```

Prefer a real fix where one exists: the Authentik scope mapping above, or `xms_edov` for Entra.

##### Other providers

Keycloak, Okta and Google Workspace all send `email_verified` correctly with their default configuration and need no change.

To check what your IdP actually sends, decode the ID token at [jwt.io](https://jwt.io) after a login attempt, or read the rejection in the server log (see [Troubleshooting](#oidc-troubleshooting)).

---

### Disabling Local Authentication

To enforce SSO for all users, set:

```bash
OIDC_DISABLE_LOCAL_AUTH=true
```

This hides the username/password fields on the login page and only shows the SSO button. The server also refuses password sign-in, the two-factor step and self-service signup, and Discord sign-in is turned off: the Discord button disappears, and a Discord login that was already in progress is refused before any account is created. Local authentication is only actually disabled while OIDC is enabled and fully configured (issuer URL, client ID, client secret and redirect URI all set). This safety check prevents you from being locked out if OIDC is misconfigured. The same setting is the **Disable local auth** toggle in **Settings → OIDC / SSO**.

> **Important:** Ensure at least one OIDC user has admin access before enabling this, or you may lose the ability to manage PatchMon.

> **Existing sessions are not ended.** Turning this on blocks new password sign-ins only. Anyone already signed in with a password stays signed in until their session ends: after `SESSION_INACTIVITY_TIMEOUT_MINUTES` of inactivity, or when the refresh token expires (7 days, or 30 days if they ticked "Remember me"). To force everyone through SSO straight away, deactivate and reactivate the affected users, or change their role and back, which revokes their sessions.

#### Password Login When the SSO Provider Is Unreachable {#sso-provider-unreachable-password-login}

With local authentication disabled, an outage at your identity provider means nobody can sign in, because the SSO configuration is still complete. If you want your superadmins to keep a way in during an outage, turn on **Superadmin password login if SSO is down** in **Settings → OIDC / SSO**.

- It is **off by default** and has no effect unless **Disable local auth** is on.
- It is a database setting only, changed on that page. There is no environment variable for it.
- Only **superadmin** accounts can use it, and only with **two-factor authentication**. A superadmin who has not set up two-factor authentication is refused with a message saying so; the attempt counts towards the account lockout and raises a `sso_fallback_refused` notification event. Every other account is refused with the usual `Invalid credentials` message, and the attempt counts towards the account lockout.
- The second factor is always asked for on this path, even on a device that was remembered earlier, and "Remember me" is ignored.
- Self-service signup and Discord sign-in stay closed.

**Prepare before an outage.** An `admin` or `superadmin` who signs in only with SSO can set a PatchMon password in **My Profile > Set a Password**, within 15 minutes of signing in. Removing them at your identity provider does not end that password, so also deactivate them in **Settings > Users**. With **Disable local auth** off, that password signs in whether or not the provider is up. With it on, the account also needs two-factor authentication in PatchMon, which an account linked to SSO cannot turn on. In that case keep a second `superadmin` that is not linked to SSO, with a password and two-factor authentication of its own, and test it before you need it.

**What counts as unreachable.** PatchMon fetches your provider's discovery document (`<issuer>/.well-known/openid-configuration`) with a 3 second timeout. The provider is treated as unreachable only if that request fails at the network level (DNS failure, connection refused, timeout, TLS error) or the provider answers with an HTTP 5xx error. Any other answer, including a 404 from a mistyped issuer URL, means the provider is up, and password login stays disabled. A provider that rejects a user, wrong credentials and a misconfigured client never count.

One failed check is not treated as an outage: it takes two failed checks in a row, about 5 seconds apart, so a single network blip does not open password login. A healthy result is cached for 30 seconds and an outage for 10, so a burst of sign-in attempts causes at most one request to your provider per window, and repeated logins cannot be used to probe it. After an outage, password login closes again within about 10 seconds of the provider coming back. Saving the OIDC settings clears the cached result. While the provider is unreachable, the login page shows the username and password fields again, with a notice that only superadmins with two-factor authentication can sign in.

Every sign-in completed this way is recorded:

- a `warn` line in the server log, with the reason the provider was considered unreachable:

  ```
  password login allowed because the SSO provider is unreachable  audit_action=sso_fallback_login username=... reason="discovery request failed: ..."
  ```

- a `sso_fallback_login` notification event, which you can route to an alert channel like any other event (see the admin guide).
- a row in the `audit_logs` table with event `sso_fallback_login`. An account that gives the correct password but is refused by the fallback (not a superadmin, or a superadmin without two-factor authentication) is recorded there too, as a failed `sso_fallback_refused` row.

> **Trade-off:** anyone who can make your identity provider unreachable from the PatchMon server, for example by disrupting DNS or the network path between them, can bring password login back for superadmin accounts. They would still need a superadmin's password and second factor. Only turn this on if that risk is acceptable for your deployment, and route the `sso_fallback_login` event to a channel someone watches.

With the setting off, an outage still locks everyone out until the provider recovers. In that case use the database recovery step in [Re-enable Local Login When OIDC is Broken](#workaround-re-enable-local-login-when-oidc-is-broken).

---

### Complete Example Configuration

#### Authentik

```bash
# .env
APP_ENV=production
OIDC_ENABLED=true
OIDC_ISSUER_URL=https://authentik.example.com/application/o/patchmon/
OIDC_CLIENT_ID=patchmon
OIDC_CLIENT_SECRET=your-client-secret-here
OIDC_REDIRECT_URI=https://patchmon.example.com/api/v1/auth/oidc/callback
OIDC_SCOPES=openid email profile groups
OIDC_AUTO_CREATE_USERS=true
OIDC_DEFAULT_ROLE=user
OIDC_BUTTON_TEXT=Login with Authentik
OIDC_ADMIN_GROUP=PatchMon Admins
OIDC_USER_GROUP=PatchMon Users
OIDC_SYNC_ROLES=true
```

> **Reminder:** On the Authentik side, the provider's **Signing Key** (under **Advanced protocol settings**) must be set to a certificate. Leaving it empty makes Authentik sign ID tokens with `HS256`, which PatchMon rejects, and every login will fail with "Authentication failed".

#### Keycloak

```bash
# .env
APP_ENV=production
OIDC_ENABLED=true
OIDC_ISSUER_URL=https://keycloak.example.com/realms/your-realm
OIDC_CLIENT_ID=patchmon
OIDC_CLIENT_SECRET=your-client-secret-here
OIDC_REDIRECT_URI=https://patchmon.example.com/api/v1/auth/oidc/callback
OIDC_SCOPES=openid email profile groups
OIDC_AUTO_CREATE_USERS=true
OIDC_DEFAULT_ROLE=user
OIDC_BUTTON_TEXT=Login with Keycloak
OIDC_ADMIN_GROUP=PatchMon Admins
OIDC_USER_GROUP=PatchMon Users
OIDC_SYNC_ROLES=true
```

---

### Troubleshooting {#oidc-troubleshooting}

#### OIDC Not Initialising

**Logs show:** `OIDC is enabled but missing required config: ...`

All four required variables must be set: `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URI`. Check for typos or empty values. A related message, `OIDC is partially configured via env vars but SSO is disabled`, means some but not all of the four are set.

#### Login Fails with "no email in UserInfo or id_token"

**Logs show:** `oidc exchange failed` with `error: oidc: no email in UserInfo or id_token`, whilst the login page shows a generic "Authentication failed".

Fixed in 2.1.3. Two separate defects produced the same message. ADFS sends single-valued claims as a JSON array (`"email": ["user@example.com"]`) in the ID token, and PatchMon only accepted a plain string. Separately, any provider whose UserInfo endpoint returns no email caused that empty value to hide a perfectly good email in the ID token. PatchMon now accepts the array form in the ID token and treats an empty value as missing, so it falls through correctly.

If you are on 2.1.3 or later and still see this, your provider is genuinely not sending an email address. Check that the `email` scope is requested and that the claim is mapped on the provider side, then decode the ID token at [jwt.io](https://jwt.io) after a login attempt to confirm what arrives. PatchMon reads only the standard `email` claim; there is no claim mapping setting, and `upn` is not used as a substitute.

A related but distinct failure logs `oidc: fetch userinfo: oidc: failed to decode userinfo` instead. That means your provider returned an array (or another non-string type) for a field in its **UserInfo** response rather than in the ID token. That response is decoded before PatchMon sees it, so the array handling above does not apply. Have the provider return plain strings from `/userinfo`, or map the claim into the ID token instead.

#### No OIDC Lines in the Startup Logs

On a healthy configuration, PatchMon 2.0.3 and later logs `OIDC SSO enabled; provider discovery is deferred to the first login attempt` at startup. It does **not** contact your identity provider at startup, so there are never any discovery or connection messages to look for.

An empty `grep -i oidc` has four possible causes, and only the last one is a problem with your SSO configuration:

- **Logging is off.** `ENABLE_LOGGING` defaults to `true` from 2.0.3, but an explicit `false` in `.env` or **Settings > Environment** is still honoured, and it was the default on earlier releases. With logging disabled the server writes nothing at all, so this check tells you nothing
- **`LOG_LEVEL` is above `info`.** The confirmation line is logged at info level, so `warn` or `error` hides it
- **You are on 2.0.2 or older.** A correct configuration logged nothing at all on those releases
- **Your configuration did not resolve.** Check for `missing required config` or `partially configured` in the same output

If logging is off and you would rather not turn it on, check whether the SSO button appears on the login page instead. That is driven by the same resolved configuration.

You may also see a second OIDC line warning that role sync cannot grant superadmin. That is unrelated to whether SSO loaded and is covered under Step 3.

#### SSO Button Not Appearing

The button appears when all four required variables resolve to non-empty values (from environment variables, or from Settings in the web UI). Because PatchMon does not contact your IdP until someone actually logs in, an unreachable or misconfigured IdP does **not** hide the button. If the button is missing, the problem is in your configuration values rather than your IdP:

- One of the four required variables is empty or misspelled. Check the startup logs for `missing required config` or `partially configured`
- `OIDC_ENABLED` is not `true` and no OIDC settings have been saved in the web UI
- The client secret was saved in the web UI but cannot be decrypted, which is logged as `OIDC client secret could not be decrypted; treating OIDC as unconfigured`. This usually means your encryption key changed. Re-enter and save the secret

#### "Authentication Failed" After Redirect

This is the generic error for any failure during the token exchange, after your IdP has sent the user back to PatchMon. **Check the server logs for the line beginning `oidc exchange failed`, which contains the specific reason.** Common causes:

- **Your IdP is signing ID tokens with HS256.** The log contains `unexpected signature algorithm "HS256"`. PatchMon only accepts asymmetrically signed tokens. In Authentik, open the OAuth2/OIDC provider, expand **Advanced protocol settings**, and set **Signing Key** to a certificate such as `authentik Self-signed Certificate`. An empty Signing Key is what causes this
- The **Redirect URI** in your IdP does not match `OIDC_REDIRECT_URI` exactly (including trailing slashes)
- Cookies are being blocked (OIDC uses httpOnly cookies for session state)
- Your IdP does not support PKCE (PatchMon uses the S256 code challenge)
- **The log says `oidc: UserInfo response has no sub claim` or `UserInfo sub does not match id_token sub`.** OpenID Connect requires the IdP's UserInfo endpoint to return the same `sub` as the ID token. PatchMon has always refused a login where the two differ, and from 2.1.4 it also refuses one where the UserInfo `sub` is missing. Check the IdP's UserInfo mapping
- **The log says `oidc: provider response exceeds size limit`.** A response from the IdP (discovery document, signing keys, token or UserInfo) was larger than 2 MiB. Usually an oversized groups claim or a proxy returning an error page in place of the IdP. Trim the claims the IdP sends

#### "Unable to sign in with this account" After a Successful IdP Login

You signed in at your IdP, it sent you back, and PatchMon refused you. The token exchange worked, so this is not the error above. **Check the server logs**, where one of these lines gives the reason:

| Log line | Meaning | Fix |
|----------|---------|-----|
| `oidc login rejected: unverified email claim` | Your IdP sent neither `email_verified` nor `xms_edov`. From 2.1.0 PatchMon requires one of these when it has to identify you by email. Affects Authentik and Microsoft Entra ID out of the box | [The verified email requirement](#the-verified-email-requirement) |
| `oidc accepting unverified email: trust_unverified_email is enabled` | Not an error. Records that a login was allowed through with an unverified address because the opt-in is on | Expected if you enabled it deliberately. If not, turn it off in **Settings > OIDC** |
| `oidc user not found and auto-create disabled` | No PatchMon account matches, and `OIDC_AUTO_CREATE_USERS` is off | Create the user in PatchMon first, or set `OIDC_AUTO_CREATE_USERS=true` |
| `oidc login rejected: account is linked to a different issuer` | The account is linked to the same subject at a different identity provider (issuer). Expected after you point PatchMon at a new IdP | [Account linked to a different subject](#account-linked-to-a-different-subject) |
| `oidc login rejected: account is linked to a different subject` | The PatchMon account with this email is already bound to another identity at the IdP. The line shows the incoming `sub` and the stored `linked_sub` | [Account linked to a different subject](#account-linked-to-a-different-subject) |

A deactivated account is a different case and shows **"Account disabled"** rather than this message, logged as `oidc login inactive user`.

If your logs show nothing at all, raise `LOG_LEVEL` to `debug` and try again.

#### Account Linked to a Different Subject

The first time someone signs in with SSO, PatchMon stores the IdP's subject identifier (`sub`) and the issuer it came from against their account, and from then on recognises them by that pair. A subject identifier is only unique within one issuer, so the same `sub` from a different issuer is treated as a different person. If a later login arrives with the same verified email but a different `sub`, PatchMon refuses it rather than hand the account to a new identity. That is deliberate: an email address that has been reassigned at the IdP must not inherit someone else's PatchMon account.

The `sub` changes, and this refusal appears, when:

- The user was deleted and re-created at the IdP. PocketID, for example, uses its internal user ID as the `sub`, so a re-created user gets a new one
- The IdP was reinstalled or restored without its user database
- The account was first linked through a different IdP, and you have since switched provider
- You pointed PatchMon at a different IdP, or a different realm or application on the same IdP. From 2.1.4 every user already linked through the old issuer is refused until you unlink them, even if the new IdP sends the same `sub`. This is deliberate: otherwise whoever controls the new IdP could sign in as any linked user, including a superadmin

Accounts linked before 2.1.4 recorded only the IdP's hostname. On each user's next successful login PatchMon checks the hostname against the current issuer and, if it matches, records the full issuer from then on.

**Changing your IdP's own URL counts as a new issuer.** The issuer is the exact URL your IdP reports, so moving from `http` to `https`, changing the port or hostname, or upgrading Keycloak to a version without the `/auth` prefix refuses every linked user, even though it is the same IdP with the same users. In that case, rebind the links to the new URL rather than unlinking anyone. Find the stored value, then replace it (stock Docker Compose shown):

```bash
docker compose exec database psql -U patchmon_user -d patchmon_db -c "SELECT DISTINCT oidc_provider FROM users;"
docker compose exec database psql -U patchmon_user -d patchmon_db \
  -c "UPDATE users SET oidc_provider='<new>' WHERE oidc_provider='<old>';"
```

Use the issuer your IdP now reports for `<new>`: the `issuer` value in its `/.well-known/openid-configuration`, without a trailing slash. A rebind is safer than an unlink, because each user must still present the same `sub` as before; an unlinked account is instead claimed by whoever next signs in with its email address. Only rebind when the IdP really is the same one at a new address.

If the new identity is a different IdP, or the user was re-created, and you are sure it is the same person, unlink the old one:

1. Sign in as an admin, go to **Settings > Users** and click **Edit** on the user
2. Under **SSO identity**, click **Unlink SSO identity** and confirm
3. Ask the user to sign in with SSO again within 24 hours. The unlink grants a one-time allowance: the first verified SSO sign-in with the account's email in that time links the account to the new identity without asking for its PatchMon password, keeping its role and settings (audited as `oidc_relink_allowance_used`). The allowance needs an email the IdP has verified (even with `OIDC_TRUST_UNVERIFIED_EMAIL` on), applies only while the account's email is the one it had at the unlink, and only if PatchMon has recorded, at an SSO sign-in on 2.2.0 or later, that the IdP verified that email, and is removed if the account is deactivated. After 24 hours, or without a matching verified email, an account with a PatchMon password or two-factor authentication goes through the **Connect your SSO sign-in** page instead (see [Account Linking](#account-linking)). The unlink itself signs the user out of every session, revokes their MCP connections and closes their SSH terminals

You can only unlink users whose role is strictly below yours (your role holds every permission theirs grants, and at least one more), and never your own account. A superadmin can unlink anyone except themselves. The rule is stricter than for other user changes because, where SSO is the only way to sign in, unlinking an account and changing its email address hands it to whoever owns the new address.

The re-link normally requires the IdP to assert a verified email, as described in [The verified email requirement](#the-verified-email-requirement). **If you have turned on `OIDC_TRUST_UNVERIFIED_EMAIL`, that check is skipped:** an unlinked account goes to the first identity at your IdP that claims its email address, verified or not. Ask the user to sign in straight after you unlink, and check the server log shows them re-linked. While that setting is on, PatchMon refuses to unlink a superadmin; turn it off first.

**If the locked-out account is the only superadmin**, and nobody can sign in to reach **Settings > Users**, clear the link from the database instead. With the stock Docker Compose stack:

```bash
docker compose exec database psql -U patchmon_user -d patchmon_db \
  -c "UPDATE users SET oidc_sub = NULL, oidc_provider = NULL WHERE LOWER(email) = LOWER('admin@example.com');"
```

Replace the address with the account's email, check that it reports `UPDATE 1`, then sign in with SSO again straight away. If `OIDC_TRUST_UNVERIFIED_EMAIL` is on, turn it off before running this, for the reason above.

#### SSO stops working after the encryption key changes {#sso-after-encryption-key-change}

PatchMon stores the OIDC client secret encrypted with the server's encryption key (see [Encryption Keys](#14-encryption-keys)). If that key changes, the stored secret can no longer be read. This happens, for example, when `AI_ENCRYPTION_KEY` is replaced, or when the key is derived from `DATABASE_URL` and the database password, host or port changes. PatchMon then treats SSO as not configured:

- the SSO button disappears
- the server logs `OIDC client secret could not be decrypted, so SSO is treated as unconfigured and password sign-in is allowed even if local auth is disabled`
- **Settings → OIDC / SSO** shows the client secret as **Not set**
- password sign-in is allowed again, even with **Disable local auth** on

Restore SSO in one of these ways:

1. **Put the previous key back.** If you still have the old value, set `AI_ENCRYPTION_KEY` back to it (or `SESSION_SECRET`, or `DATABASE_URL` if the key was derived from it) in `.env` and run `docker compose up -d server`. SSO works again straight away.
2. **Re-enter the client secret.** Sign in with your password as a superadmin, or as a user whose role has both the **Manage Settings** and **Manage Superusers** permissions. In **Settings → OIDC / SSO**, enter the client secret from your identity provider in **Client Secret** and select **Save**. SSO is available again immediately. If **Disable local auth** is on, password sign-in stops at the same moment, so keep that browser session open and check SSO sign-in in a private window before you sign out. If SSO sign-in fails, correct the secret from the session that is still open, or follow [Re-enable Local Login When OIDC is Broken](#workaround-re-enable-local-login-when-oidc-is-broken).
3. **If no such account has a password**, for example because your superadmins have only ever signed in with SSO, set a password for one of them from the database as described in step 3 of [Recovering administrator access](#recovering-administrator-access). Sign in with that password, then follow step 2. Once SSO works again with **Disable local auth** on, that password no longer signs in on its own.

After a key change, also re-enter the AI provider key, the Discord client secret and any notification destination secrets, because they were encrypted with the old key too.

If the licence was activated online with a licence key, re-enter that key as well: in **Settings → Licence**, select **Apply licence**, open the **Licence key** tab, enter the key and select **Activate**. Until you do, the licence keeps working until its current licence document expires, but it cannot renew online, and **Refresh licence now** reports that the stored licence key cannot be read. An uploaded licence file is not affected.

#### "Failed to reach the OIDC provider" When Clicking the SSO Button

You get this immediately on clicking the SSO button, before your IdP's login page ever appears. The browser shows it as a bare JSON response rather than a styled error page, and the logs show `oidc auth url failed`.

PatchMon fetches your IdP's discovery document (`.well-known/openid-configuration`) on the first login attempt rather than at startup, so problems reaching or validating that document surface at this point:

- PatchMon cannot reach the IdP from inside the container (DNS, firewall, or network policy)
- `OIDC_ISSUER_URL` is wrong. Use the issuer URL, not the discovery document URL. If you do paste the full URL ending in `/.well-known/openid-configuration`, PatchMon removes that suffix before discovery
- The issuer URL in the discovery document does not match `OIDC_ISSUER_URL`. For Authentik, the trailing slash matters
- The IdP's TLS certificate is not trusted by the PatchMon container. The log ends in `x509: certificate signed by unknown authority`. See the next section

#### IdP Certificate Signed by an Internal CA

If your identity provider's certificate is issued by a private or internal certificate authority, the PatchMon server does not trust it, and the first login attempt fails with `Failed to reach the OIDC provider`. The log line reads:

```text
oidc auth url failed ... tls: failed to verify certificate: x509: certificate signed by unknown authority
```

PatchMon has no option to skip certificate verification for OIDC. Make the server trust your CA instead.

**Docker.** Mount your CA certificate (PEM format) into the `server` container and point `SSL_CERT_FILE` at it:

```yaml
services:
  server:
    environment:
      SSL_CERT_FILE: /etc/patchmon/internal-ca.pem
    volumes:
      - ./internal-ca.pem:/etc/patchmon/internal-ca.pem:ro
```

Then recreate the container with `docker compose up -d`. The server reads the file the first time it opens a TLS connection, so run `docker compose restart server` whenever you replace it. If you have several CA certificates, either concatenate them into one PEM file or mount them into a directory and set `SSL_CERT_DIR` to that directory instead. The server runs as a non-root user (UID 65532), so the certificate file must be world-readable (`chmod 644 internal-ca.pem`). If it is not, PatchMon ignores it and logs the same `unknown authority` error.

On the stock PatchMon image the system CA bundle in `/etc/ssl/certs` is still loaded alongside your file, so public certificates (for example your notification destinations) keep working. Do **not** mount your CA over `/etc/ssl/certs/ca-certificates.crt`: that replaces the public bundle, and every outbound connection to a publicly signed service will then fail with the same `unknown authority` error.

**Native or LXC installs.** Add the CA to the operating system's trust store (on Debian and Ubuntu, copy it to `/usr/local/share/ca-certificates/` with a `.crt` extension and run `update-ca-certificates`), then restart the PatchMon service.

#### "Session Expired" Error

The OIDC login state has a configurable window (default 600 seconds via `OIDC_SESSION_TTL`). If the user takes longer than this at the IdP, the session expires. Simply try logging in again, or increase `OIDC_SESSION_TTL` if this is happening frequently.

#### User Gets Wrong Role

- Check that the `groups` scope is included in `OIDC_SCOPES`
- Verify your IdP is including groups in the ID token (not just the access token)
- If the logs show `oidc no groups in token`, your IdP sent no groups at all. Configure it to include the groups claim. In Authentik this means adding a Scope Mapping that emits `groups`
- Group matching is case-insensitive, so `patchmon admins` matches `PatchMon Admins`

#### SSO on PatchMon Cloud {#sso-on-patchmon-cloud}

On PatchMon Cloud, connecting your own identity provider depends on your plan. On a self-hosted server it is always available and none of this applies.

When your Cloud plan does not include it, **Settings → OIDC / SSO** shows the notice "Single sign-on with your own identity provider is not included in your plan" and the settings on the page are disabled. The server enforces the rule as well: a request that would leave SSO switched on with a different provider, client ID, client secret, redirect URI, role mapping or sign-in policy is refused with HTTP 402 and the code `custom_sso_not_in_plan`. Loading settings from `.env` follows the same rule.

What still works on such a plan:

- **Signing in.** If SSO was already set up, your users keep signing in with it exactly as before.
- **Switching SSO off.** You can switch it off at any time. You cannot switch it back on, or point it at a different provider, until your plan includes it.
- **Discord sign-in** is separate and is not affected.

To change your plan, open **Settings > Billing** and choose **Change plan** (**Add packs** on Cloud Free, **Choose a plan** during a trial), or ask the person who manages billing for your account.

#### Signing in with Your PatchMon Account (PatchMon Cloud) {#signing-in-with-your-patchmon-account}

PatchMon Cloud instances also offer **Continue with your PatchMon account** on the sign-in page, which signs people in with their PatchMon client portal account. It is separate from your own identity provider: it does not use the OIDC settings, is available whatever your plan, and does not stop OIDC sign-in from working. It does follow **Disable local auth**: while that is on, the button is hidden and such sign-ins are refused, so OIDC stays the only way in.

Only people who already have an active user in the instance can use it, matched by email address the first time; it never creates users, apart from making the person who signed up for the instance its first superadmin. Two-factor authentication is still asked for. A superadmin can turn it off for the instance with the **Continue with your PatchMon account** switch in the **PatchMon account sign-in** panel of **Settings → OIDC / SSO**. Full details, including what users see the first time, are in the admin guide under Users, Roles, and RBAC: Signing in with your PatchMon account.

#### OIDC Banners / Restrictions Appearing When They Shouldn't

If you see "OIDC Authentication Enabled" banners on the Users or Roles settings pages, or the "Add User" / "Add Role" buttons are missing, `OIDC_SYNC_ROLES` is enabled. These restrictions only apply when role sync is active. If you want to use OIDC for login but manage roles locally, set `OIDC_SYNC_ROLES=false` (or leave it unset; it defaults to `false`).

#### Debug Logging

For detailed OIDC troubleshooting, enable debug logging:

```bash
LOG_LEVEL=debug
```

Run `docker compose up -d server` to apply it, then check the server logs:

```bash
# Docker
docker compose logs -f server | grep -i oidc

# Proxmox community script (LXC)
sudo journalctl -u patchmon-server -f | grep -i oidc
```

---

### Security Notes

- **HTTPS is enforced** for OIDC login and callback routes when `OIDC_ENFORCE_HTTPS=true` and `APP_ENV=production` (both are the defaults). `NODE_ENV` is also accepted as a backward-compatibility alias
- **PKCE (S256)** is used for all authorization code exchanges
- **Tokens are stored in httpOnly cookies**, not localStorage, to prevent XSS attacks
- **Client secrets** should never be committed to version control
- **Account linking** only occurs when the IdP reports the email as verified
- **Role sync** can be disabled (`OIDC_SYNC_ROLES=false`, which is the default) if you prefer to manage roles manually in PatchMon after first login

---

## Chapter 7: Setting Up Azure Entra ID SSO {#setting-up-azure-entra-id-sso}

This is a step-by-step guide for configuring **Microsoft Azure Entra ID** (formerly Azure Active Directory) as the Single Sign-On provider for PatchMon using the **Settings UI**. No `.env` editing is required.


---

### What You'll End Up With

- Users sign in to PatchMon with their Microsoft work account.
- PatchMon accounts are created automatically on first login.
- PatchMon roles (Super Admin / Admin / Host Manager / User / Readonly) are driven by Entra ID **security groups**.
- Optionally, local username/password login is disabled, so SSO is the only way in.

Everything is configured through **Settings → OIDC / SSO** in the PatchMon web interface.

---

### Before You Begin

You'll need:

| Item | Notes |
|------|-------|
| A running PatchMon instance | Reachable at a fixed URL, e.g. `https://patchmon.example.com` |
| HTTPS on your PatchMon URL | Entra ID **will not** accept plain `http://` redirect URIs (except `http://localhost`) |
| An existing admin account in PatchMon | So you can sign in and open Settings. If you don't have one, complete the normal setup wizard first |
| On PatchMon Cloud, a plan that includes your own identity provider | See [SSO on PatchMon Cloud](#sso-on-patchmon-cloud). Does not apply to self-hosted servers |
| Access to the Microsoft Entra admin center | `https://entra.microsoft.com`. You need **Application Administrator** or **Global Administrator** role on the tenant |

Open two browser tabs side-by-side:

- **Tab 1:** PatchMon → sign in as admin → **Settings → OIDC / SSO**
- **Tab 2:** [https://entra.microsoft.com](https://entra.microsoft.com)

You will collect **six values** in Tab 2 and paste them into Tab 1:

1. Tenant ID
2. Application (client) ID
3. Client secret (the **Value**, not the Secret ID)
4. Admin group Object ID
5. User group Object ID
6. (Optional) any additional role group Object IDs

---

### Part A: Configure Entra ID (Tab 2)

#### Step 1: Get the Callback URL from PatchMon First

Before you start in Entra, grab the callback URL PatchMon will use. You'll paste it into Entra.

1. In Tab 1, go to **Settings → OIDC / SSO**.
2. Scroll down to the **OAuth2 Configuration** section.
3. Look at the **Callback URL** field. It will say something like:
   ```
   https://patchmon.example.com/api/v1/auth/oidc/callback
   ```
4. Copy it. You'll need this in the next step.

> **Note:** This field is read-only and is derived from the PatchMon server URL setting. If it looks wrong (e.g. `http://localhost:3000` when you're running in production), fix it in **Settings → Server URL** first.

---

#### Step 2: Register an Application in Entra ID

1. In Tab 2, open **Identity → Applications → App registrations**.
2. Click **+ New registration**.
3. Fill in the form:
   - **Name:** `PatchMon` (purely cosmetic, shown on the consent screen)
   - **Supported account types:** choose **Accounts in this organizational directory only (Single tenant)** for most deployments. Only pick multi-tenant if you explicitly want users from other Entra tenants to sign in.
   - **Redirect URI:**
     - Platform: **Web**
     - URL: paste the callback URL you copied in Step 1
4. Click **Register**.

You'll land on the app's **Overview** page. Copy these two values into a scratch note:

- **Application (client) ID**
- **Directory (tenant) ID**

---

#### Step 3: Create a Client Secret

1. In the left menu, open **Certificates & secrets**.
2. Under **Client secrets**, click **+ New client secret**.
3. Description: `PatchMon`. Expiry: pick a duration that fits your rotation policy (up to 24 months).
4. Click **Add**.
5. **Copy the `Value` column immediately.** This is the only time Entra will show it.

> **Do not** copy the `Secret ID`. That is a metadata GUID, not the secret. You want the `Value` column.

Save this value in your scratch note as **Client Secret**.

---

#### Step 4: Configure Token Claims (Add Groups)

PatchMon maps Entra ID groups to PatchMon roles, so Entra must include group information in the ID token.

1. In the left menu, open **Token configuration**.
2. Click **+ Add groups claim**.
3. Tick **Security groups**. Leave the other checkboxes unticked unless you specifically use Directory roles or Distribution lists.
4. Expand each of the three sections (**ID**, **Access**, **SAML**) and make sure **Group ID** is selected. This is the default. **Do not change it to sAMAccountName** for cloud-only Entra groups (sAMAccountName only works for groups synced from on-prem AD).
5. Click **Add**.

> **What PatchMon receives:** With this configuration, Entra ID sends groups as an array of GUIDs (the group Object IDs) in the `groups` claim of the ID token. You will paste those GUIDs (not group names) into PatchMon's Role Mapping table.

##### Required: add the verified email claim

1. Still on **Token configuration**, click **+ Add optional claim**.
2. Token type: **ID**.
3. Tick `email`, `family_name`, `given_name`, `preferred_username` and `xms_edov`. If `xms_edov` is not offered, add it in the app manifest: find the `optionalClaims` object and add `xms_edov` to its `idToken` array.
4. Click **Add**. If prompted to enable the Microsoft Graph `email` permission, accept.

Without `xms_edov`, PatchMon refuses the first sign-in of every user with "Unable to sign in with this account". See [The Verified Email Requirement](#the-verified-email-requirement).

---

#### Step 5: API Permissions

1. Open **API permissions** in the left menu.
2. You should already see `User.Read` listed under **Microsoft Graph**. That's enough. If it's missing, click **+ Add a permission → Microsoft Graph → Delegated permissions** and add `User.Read`, `openid`, `profile`, `email`.
3. Click **Grant admin consent for <your tenant>** at the top and confirm. Without admin consent, users will be prompted to consent individually on first login.

---

#### Step 6: Create Security Groups for Role Mapping

Decide which PatchMon roles you'll use. At minimum you probably want **Admin** and **User**. You can add more later.

For **each** role:

1. In Entra, go to **Identity → Groups → All groups**.
2. Click **+ New group**.
3. Fill in:
   - **Group type:** `Security`
   - **Group name:** e.g. `PatchMon Admins` (the name is for humans; PatchMon matches on Object ID)
   - **Membership type:** `Assigned` (simplest)
4. Add the users who should hold that role as **Members**.
5. Click **Create**.
6. After creation, open the group and **copy its Object ID** (a GUID like `11111111-2222-3333-4444-555555555555`) into your scratch note.

Repeat for each role you want to use.

#### Mapping table

| PatchMon role | Entra group (example) | Where you'll paste the Object ID |
|---------------|----------------------|----------------------------------|
| Super Admin | `PatchMon SuperAdmins` | Role Mapping table → `superadmin` row |
| Admin | `PatchMon Admins` | Role Mapping table → `admin` row |
| Host Manager | `PatchMon Host Managers` | Role Mapping table → `host_manager` row |
| User | `PatchMon Users` | Role Mapping table → `user` row |
| Readonly | `PatchMon Readonly` | Role Mapping table → `readonly` row |

> You only need to fill in the rows you use. Empty rows are ignored. Users who match none of the groups get the **Default (fallback)** role.

---

### Part B: Configure PatchMon (Tab 1)

Go back to Tab 1: **Settings → OIDC / SSO**.

#### Step 7: Fill in the OAuth2 Configuration Section

Scroll to the **OAuth2 Configuration** panel and fill in the fields using the values from your scratch note:

| Field in PatchMon | What to put in it |
|-------------------|-------------------|
| **Issuer URL** | `https://login.microsoftonline.com/<TENANT_ID>/v2.0`. Replace `<TENANT_ID>` with the Directory (tenant) ID from Step 2. The `/v2.0` suffix is required. |
| **Client ID** | The Application (client) ID from Step 2 |
| **Client Secret** | Paste the client secret Value from Step 3. Do not click **Save** next to it: that reloads the form and clears the fields you have not applied yet. **Apply** saves the secret with the rest, and the badge then changes from "Not set" to "Set" |
| **Callback URL** | Read-only, already populated. This is the URL you registered in Entra in Step 2 |
| **Redirect URI (optional override)** | Leave empty. Only use this if your PatchMon is behind a reverse proxy that presents a different public URL |
| **Scopes** | Change the default `openid email profile groups` to **`openid email profile User.Read`**: remove the trailing `groups` and add `User.Read`. Entra rejects `groups` as an unknown scope. `User.Read` is required if you want PatchMon to fetch the user's Entra profile photo |
| **Button Text** | `Sign in with Microsoft` (or anything you like) |

Click **Apply** at the bottom of the panel. You should see a toast saying **"OIDC settings saved"**.

> **Why no `groups` scope for Entra?** Other IdPs (Authentik, Keycloak) use a `groups` scope to request group claims. Entra does not. It uses the app's **Token configuration** instead (which you configured in Step 4). Including `groups` in the Scopes field will cause Entra to reject the authorisation request with an "invalid scope" error.
>
> **Why add `User.Read`?** PatchMon uses `User.Read` to call Microsoft Graph and fetch the signed-in user's profile photo. Without it, SSO still works, but Entra profile pictures cannot be imported.

---

#### Step 8: Configure the Toggles

At the top of the OIDC / SSO page there's a **Configuration** panel with seven toggles. Recommended settings for Entra ID:

| Toggle | Recommended | Why |
|--------|-------------|-----|
| **Enable OIDC / SSO** | **Leave OFF for now.** You'll turn it on in Step 10 after everything else is set | Flipping it on too early will expose a broken SSO button on the login page |
| **Enforce HTTPS** | **ON** | Entra will not work over plain HTTP anyway |
| **Sync roles from IdP** | **ON** | Required if you want Entra security groups to drive PatchMon roles |
| **Disable local auth** | **OFF** (for now) | Leave this off until you've confirmed SSO works. You can enable it later |
| **Superadmin password login if SSO is down** | **OFF** | Has no effect until **Disable local auth** is on. See [Password Login When the SSO Provider Is Unreachable](#sso-provider-unreachable-password-login) |
| **Auto-create users** | **ON** | Creates PatchMon accounts automatically on first login so you don't have to pre-provision users |
| **Trust unverified email** | **OFF** | Not needed once Entra sends `xms_edov` (Step 4) |

No Save button is needed for the toggles at the top (except **Enable OIDC / SSO**, which saves immediately). The other six are applied when you click **Apply** in the OAuth2 Configuration panel.

---

#### Step 9: Fill in the Role Mapping Table

1. Scroll to **Role Mapping** and click the header to expand it.
2. You'll see a table with a **Default (fallback)** row and one row per PatchMon role.
3. For each role you created an Entra group for, paste the group's **Object ID** (from Step 6) into the **OIDC Mapped Role (IdP Group Name)** column.

| PatchMon Role | Paste here |
|---------------|------------|
| Default (fallback) | Leave as `user`, or change to `readonly` if you want unmatched users to have no write access |
| superadmin | Entra Object ID of `PatchMon SuperAdmins` (or leave blank if you don't want anyone promoted to superadmin via SSO) |
| admin | Entra Object ID of `PatchMon Admins` |
| host manager | Entra Object ID of `PatchMon Host Managers` |
| user | Entra Object ID of `PatchMon Users` |
| readonly | Entra Object ID of `PatchMon Readonly` |

4. Scroll back up to the **OAuth2 Configuration** panel and click **Apply** to save the role mapping. (The role mapping fields are saved together with the OAuth2 fields by the Apply button.)

> **Important:** The label reads "IdP Group Name" but for Entra ID you must paste the group's **Object ID (GUID)**, not the display name. Entra sends GUIDs in the token, not names.

> **Amber warning:** If Sync Roles is on but the Superadmin row is empty, you'll see an amber warning. That is expected: it means no one will be promoted to superadmin via SSO. Existing local superadmins will keep their role. If that's what you want, ignore the warning.

---

#### Step 10: Turn On OIDC and Test

1. At the top of the page, flip **Enable OIDC / SSO** to **ON**. It saves immediately.
2. Open PatchMon in a **private/incognito browser window** (so you're not using your existing session).
3. You should see a **Sign in with Microsoft** button on the login page (or whatever text you set).
4. Click it. You'll be redirected to `login.microsoftonline.com`.
5. Sign in with an Entra account that's a member of one of your PatchMon groups.
6. You'll be redirected back and logged in.

**First-login behaviour:**

- A PatchMon account is created automatically. The username comes from `preferred_username` (only the part before any `@`), or from the email prefix if that claim is not sent (e.g. `alice@contoso.com` becomes `alice`).
- The role is determined by group membership; if no group matches, the **Default (fallback)** role is used.
- If **PatchMon has no user accounts yet**, the very first OIDC user is automatically promoted to **Super Admin** regardless of groups, so you cannot lock yourself out.

---

### Optional: Enforce SSO Only (Disable Password Login)

Once you've confirmed at least one OIDC user has Admin or Super Admin:

1. Go back to **Settings → OIDC / SSO**.
2. Turn **Disable local auth** to **ON**.
3. Click **Apply** at the bottom of the OAuth2 Configuration panel.

The login page will now only show the **Sign in with Microsoft** button. Local username/password fields are hidden.

The server enforces this too: password sign-in, the two-factor step and self-service signup are refused with `403 Local authentication is disabled. Please use SSO.`

> **Safety:** PatchMon only enforces this flag while OIDC is **also** enabled and fully configured (issuer URL, client ID, client secret and redirect URI all set). If any of those is missing, or the stored client secret cannot be decrypted, password login comes back automatically. An outage at your identity provider does **not** re-enable password login, because the configuration is still complete, unless you also turn on **Superadmin password login if SSO is down** (see [Password Login When the SSO Provider Is Unreachable](#sso-provider-unreachable-password-login)). If an outage locks you out, see [Re-enable Local Login When OIDC is Broken](#workaround-re-enable-local-login-when-oidc-is-broken).

---

### Troubleshooting

#### "Unable to sign in with this account"

Entra signed the user in, and PatchMon refused them. The most common cause is that the ID token carries no `xms_edov` claim: the server log then shows `oidc login rejected: unverified email claim`. Add the claim as described in [Step 4](#step-4-configure-token-claims-add-groups), then sign in again. For the other causes, see ["Unable to sign in with this account" After a Successful IdP Login](#unable-to-sign-in-with-this-account-after-a-successful-idp-login).

#### "OIDC is configured via .env" amber banner at the top

You'll see this if OIDC environment variables were set in `.env` before the UI was used. Click **Load from .env** to import those values into the database, then remove the `OIDC_*` lines from `.env` and run `docker compose up -d server`. From then on, everything is managed from the UI.

#### The "Sign in with Microsoft" button doesn't appear on the login page

The button shows when OIDC is enabled and all four required values are present. PatchMon does not contact Entra until someone actually clicks the button, so an egress firewall blocking `login.microsoftonline.com` will **not** hide it. Most common causes:

- **Client Secret is empty or wrong:** the label will say "Not set". Re-enter it and click **Save** next to the secret field.
- **Issuer URL, Client ID or Redirect URI is empty.** Any one of the four being blank disables SSO.

If the button appears but login fails, the problem is Entra connectivity or configuration instead. A blocked `login.microsoftonline.com` gives "Failed to reach the OIDC provider" on clicking the button, and a wrong issuer URL (it must end in `/v2.0`, so check the tenant GUID for typos) gives the same.

Check the server logs; search for `oidc`. This needs `ENABLE_LOGGING=true`, which is the default from 2.0.3:

```bash
# Docker
docker compose logs server | grep -i oidc

# Proxmox community script (LXC)
sudo journalctl -u patchmon-server | grep -i oidc
```

#### `AADSTS50011: Reply URL does not match`

The redirect URI in Entra does not match the callback URL PatchMon is sending. Go to the Entra app's **Authentication** page and verify:

- Protocol is `https://`
- Host and port exactly match PatchMon's public URL
- Path is `/api/v1/auth/oidc/callback` with **no** trailing slash
- There are no hidden whitespace characters (paste into a plain editor to check)

If you're behind a reverse proxy and PatchMon is generating the wrong callback URL, fix it in **Settings → Server URL** first. Do not use the "Redirect URI (optional override)" field unless you really know the proxy is presenting a different public URL.

#### `AADSTS70011: The provided value for scope ... is not valid`

Your Scopes field includes `groups`. Entra rejects unknown scopes. Change the Scopes field to:

```
openid email profile User.Read
```

Click **Apply**.

#### `AADSTS700016: Application with identifier ... was not found`

The **Client ID** field doesn't match the Application (client) ID in Entra. Copy it again from the app's **Overview** page and click **Apply**.

#### `AADSTS7000215: Invalid client secret provided`

The secret is wrong, was rotated, or has expired. Create a new one in Entra (**Certificates & secrets**), paste the new Value into the Client Secret field, and click **Save** next to the field.

#### Logged in but got the wrong role (or default role)

1. Make sure **Sync roles from IdP** toggle is ON.
2. Confirm you pasted the Entra group **Object ID (GUID)**, not the display name, into the Role Mapping table.
3. Check whether Entra sent any groups:

   ```bash
   docker compose logs server | grep -i "no groups in token"
   ```

4. If that prints `oidc no groups in token`, revisit Step 4 and make sure the groups claim was added under Token configuration with **Security groups** → **Group ID**.

#### Logged in but no profile photo appears

1. Make sure the **Scopes** field includes `User.Read`.
2. Confirm the Entra app has **Microsoft Graph → Delegated permission → User.Read** and that **admin consent** was granted.
3. Check whether the user actually has a profile photo set in Microsoft 365 / Entra.
4. Sign out and sign back in after changing scopes or permissions so PatchMon gets a fresh access token.
5. PatchMon waits up to 3 seconds for Microsoft Graph to return the photo. If Graph is slower, sign-in carries on without it and the user keeps the photo PatchMon already has; the next sign-in tries again.

#### "Too many groups": user belongs to more than 200 groups

If a user is a member of 200+ groups in Entra, the token switches to a `_claim_names` overage indicator and omits the `groups` array. PatchMon does not currently follow the overage pointer.

**Workaround:** In Entra's **Token configuration → Edit groups claim**, select **Groups assigned to the application**. This limits the claim to groups explicitly assigned to the PatchMon app, which almost always keeps the total well under 200.

#### "Session Expired" after clicking the SSO button

The state cookie has a 10-minute TTL by default. If users take too long on the Microsoft login page (MFA, password reset), it expires. They just need to click the SSO button again and complete the login faster. If this happens often, the TTL is configurable via `OIDC_SESSION_TTL` in `.env` (it is not in the UI).

---

### Quick Reference: Where Each Value Comes From

| PatchMon UI field | Where to find it in Entra |
|-------------------|---------------------------|
| **Issuer URL** | `https://login.microsoftonline.com/<Directory (tenant) ID>/v2.0`. Tenant ID is on the Entra app's **Overview** page |
| **Client ID** | Entra app **Overview** → **Application (client) ID** |
| **Client Secret** | Entra app → **Certificates & secrets** → client secret **Value** (shown once, at creation time) |
| **Callback URL** | Already filled in by PatchMon. Copy it **to** Entra, not from it |
| **Scopes** | `openid email profile User.Read` (no `groups`) |
| **Role Mapping → each row** | Entra → **Groups → All groups → <group> → Overview → Object ID** |

---

## Chapter 8: Installing the PatchMon Agent {#installing-the-patchmon-agent}

### Overview

The PatchMon agent is enrolled through the web UI's **Add Host** wizard. The wizard provisions a host record in the database and builds a ready-to-paste one-liner. Running that command on the target host downloads the platform-specific agent binary over an authenticated HTTPS channel, writes config and credentials, registers a system service, and opens a persistent WebSocket connection back to the server.

This page covers the UI-driven install flow end to end. For everything that happens after the first check-in (CLI commands, service management, logs, updates), see [Managing the PatchMon Agent](#managing-the-patchmon-agent). For bulk enrolment on container hosts, see Proxmox LXC Auto-Enrolment Guide. To deploy the Windows agent to devices managed by Microsoft Intune, see the Intune chapter of the **API & Integrations Guide**.

#### How it Works

1. The web UI calls `POST /api/v1/hosts` (admin-authenticated) to create a host row and returns a plaintext `api_id` / `api_key` pair. This is the only time the plaintext key is ever exposed.
2. The wizard builds an install URL (`GET /api/v1/hosts/install?os=<linux|freebsd|windows|darwin>`) and pre-shares the credentials via `X-API-ID` / `X-API-KEY` headers.
3. The server responds with an OS-specific install script. A short-lived **bootstrap token** (5-minute TTL, single-use) is embedded at the top of the script so the host can exchange it for its permanent `api_id` / `api_key` via `POST /api/v1/hosts/bootstrap/exchange`. The Windows command hands the credentials to the script itself, so its script carries no token.
4. The installer auto-detects architecture (via `uname -m` or `PROCESSOR_ARCHITECTURE`), downloads the matching agent binary from `GET /api/v1/hosts/agent/download`, writes `/etc/patchmon/config.yml` and `/etc/patchmon/credentials.yml` (or the Windows equivalents), and starts the service.
5. On first `serve`, the agent opens a WebSocket to `/api/v1/agents/ws` and sends an initial report. The wizard polls `/api/v1/ws/status/{apiId}` every 2 seconds and moves through four states: **Waiting for connection → Connected → Receiving initial report → Done**. It then redirects you to the host detail page.

#### Prerequisites

Before you enrol a host, make sure:

- You can log into PatchMon as a user with the `can_manage_hosts` permission (admin, superadmin, or a custom role with that permission).
- The target host can reach the PatchMon server over HTTPS (TCP/443 or whatever port your reverse proxy exposes).
- The target host's clock is correct. The Linux and FreeBSD installer shows the date and time, and asks you to confirm them only when it runs in an interactive terminal. On Windows and macOS, check the clock yourself. TLS and signed tokens will both fail silently if the clock drifts more than a few minutes.
- On Linux / FreeBSD you have `root` access (or `sudo`). On Windows you have an elevated PowerShell (Run as Administrator). On macOS you have an administrator account.

macOS has its own install methods. See [Installing on macOS](#installing-on-macos).

### Step-by-Step Walkthrough

#### Step 1: Open the Add Host Wizard

Navigate to **Inventory → Hosts** in the web UI and click **Add Host**. A four-step wizard appears:

| Step | Label | What you do |
|------|-------|-------------|
| 1 | Choose OS | Pick Linux, Proxmox, FreeBSD, Windows or macOS |
| 2 | Host details | Friendly name, host groups, optional integrations |
| 3 | Copy command | Copy the generated install one-liner (on macOS, choose one of three install methods) |
| 4 | Connection | Wait for the agent to check in |

#### Step 2: Choose the Operating System

Pick the OS of the target host. This determines which installer the server serves and which binary is downloaded.

| OS | Installer | Binary format |
|----|-----------|----------------|
| **Linux** | POSIX shell script (`patchmon_install.sh`) | `patchmon-agent-linux-<arch>` |
| **Proxmox** | The Linux script, run as root without `sudo` | `patchmon-agent-linux-<arch>` |
| **FreeBSD** | POSIX shell script (same as Linux, with `os=freebsd` query parameter) | `patchmon-agent-freebsd-<arch>` |
| **Windows** | PowerShell script (`patchmon_install_windows.ps1`) | `patchmon-agent-windows-<arch>.exe` |
| **macOS** | POSIX shell script (same as Linux, with `os=darwin`), or the `PatchMonAgent.pkg` installer package | `patchmon-agent-darwin-<arch>` (the package carries a universal binary) |

The **architecture is auto-detected at install time**: you do not pick it in the UI. The installer maps `uname -m` (or `PROCESSOR_ARCHITECTURE` on Windows) onto one of `amd64`, `arm64`, `arm`, or `386` and downloads the matching binary.

> **Windows 32-bit (x86) is not supported.** The installer aborts with a clear error. All Microsoft-supported Windows versions as of 2026 are 64-bit only.

#### Step 3: Host Details

Fill in the form:

| Field | Required | Notes |
|-------|:--------:|-------|
| **Friendly Name** | Yes | Free-form label shown in the UI (e.g. `web-01.prod`). Does not have to match the real hostname; the real hostname is learned from the agent's first report. |
| **Host Groups** | No | Tick one or more groups to pre-tag the host. Groups can be changed later. |
| **Docker integration** | No | Enables Docker container/volume/image reporting. Can be toggled later from the host detail page. |
| **Compliance integration** | No | Enables the OpenSCAP compliance scanner. Can be toggled later. |

Click **Next**. The UI calls `POST /api/v1/hosts` to create the host record and receives a plaintext `api_id` and `api_key` back. These are only rendered into the copy-paste command on the next step. They are **never stored or shown again** in the UI. If you lose the command before running it, regenerate credentials from the host detail page (see [Managing the PatchMon Agent](#managing-the-patchmon-agent)).

#### Step 4: Copy the Install Command

The wizard now shows a one-liner tailored to the OS you picked. Examples:

**Linux one-liner:**

```bash
curl -s "https://patchmon.example.com/api/v1/hosts/install" \
  -H "X-API-ID: patchmon_a1b2c3d4" \
  -H "X-API-KEY: <64-char-key>" | sudo env PATCHMON_ALLOW_REBOOT=1 sh
```

**FreeBSD one-liner** (note: no `sudo`; FreeBSD installs run as root directly; use `su -` first if you are not root):

```sh
curl -s "https://patchmon.example.com/api/v1/hosts/install?os=freebsd" \
  -H "X-API-ID: patchmon_a1b2c3d4" \
  -H "X-API-KEY: <64-char-key>" | env PATCHMON_ALLOW_REBOOT=1 sh
```

`PATCHMON_ALLOW_REBOOT=1` lets PatchMon reboot the host. Turn **Allow reboot** off in the wizard and the command has `0` instead. **Allow Docker socket** adds `PATCHMON_ALLOW_DOCKER=1`.

**Windows one-liner** (elevated PowerShell, single line):

```powershell
$ok = $false; $d = "$env:ProgramFiles\PatchMon-setup-$([guid]::NewGuid())"; try { New-Item -ItemType Directory -Path $d -ErrorAction Stop | Out-Null; $global:LASTEXITCODE = 1; & "$env:SystemRoot\System32\icacls.exe" $d /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null; if ($LASTEXITCODE -ne 0) { throw "Could not restrict access to $d" }; $env:PATCHMON_API_ID = "patchmon_a1b2c3d4"; $env:PATCHMON_API_KEY = "<64-char-key>"; Invoke-WebRequest -Uri "https://patchmon.example.com/api/v1/hosts/install?os=windows" -Headers @{"X-API-ID"=$env:PATCHMON_API_ID; "X-API-KEY"=$env:PATCHMON_API_KEY; "X-PatchMon-Credentials"="env"} -UseBasicParsing -OutFile "$d\patchmon-install.ps1" -ErrorAction Stop; Unblock-File -LiteralPath "$d\patchmon-install.ps1"; try { Set-ExecutionPolicy -Scope Process -ExecutionPolicy RemoteSigned -Force } catch { }; & "$d\patchmon-install.ps1"; $ok = $? } finally { $env:PATCHMON_API_KEY = $null; if (Test-Path -LiteralPath $d) { Remove-Item -LiteralPath $d -Recurse -Force } }; if (-not $ok) { throw "The PatchMon install did not finish." }
```

The command keeps the script in a new folder under `C:\Program Files` that only SYSTEM and Administrators can open, and deletes the folder afterwards. It works the same from an administrator's PowerShell and from an RMM tool that runs commands as SYSTEM. If the install does not finish, or the PatchMon service does not start within about 30 seconds, the command ends with an error: a window you pasted it into stays open, and `powershell.exe` returns a non-zero exit code, both with `-Command` and with `-File` for a command saved as a script. The removal commands under **Settings → Agent Updates** do the same.

**Keys in PowerShell's logs.** PowerShell can write the text of commands to the event log `Microsoft-Windows-PowerShell/Operational` (event 4104), and every user who can sign in to the machine can read that log. By itself it records only commands that hold certain words, such as names of programming functions. The command that PatchMon shows you holds none of the words on PowerShell's published list, and splits one that occurs in your server's address. So copy the command from PatchMon rather than filling in your address and key on this page. These settings and tools can still put the key in a log, and nothing in the command can prevent it:

- **Script block logging**, switched on by policy, records the text of every command.
- **Module logging**, switched on by policy, can record the whole command with each step, also when it runs from a file.
- **Transcription**, switched on by policy, records what is pasted into a window. Transcripts can go to a shared folder.
- **`powershell.exe -Command "..."`**, as some RMM tools run it: PowerShell notes its own command line in its logs. The same goes for **`-EncodedCommand`**, whose text anyone can decode.

So with an RMM tool, save the command as a script and run it with `powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File "<path>\patchmon.ps1"`. The script holds the key too: keep it in a folder that only administrators can open, and delete it after the install.

If one of the points above applies and other people use the machine, treat the key as known to them and [renew it](#renewing-the-key-of-a-windows-host) after the install.

To enrol many machines, use an auto-enrolment token with an **Expiration Date** on the last day of the rollout and a **Max Hosts Per Day** no higher than you need, and delete the token when you are done. Until then, whoever has its key and secret can add hosts. See *Auto-Enrolment API Documentation* and *Deploying the Windows Agent with Microsoft Intune* in the API & Integrations Guide.

Click **Copy command**. The wizard then moves on to **Connection**, its last step.

##### Windows Options

On the Windows step, two optional tick-boxes are shown:

| Option | When to use |
|--------|-------------|
| **Self-signed certificate (SSL bypass)** | Your PatchMon server uses a private/internal CA that Windows does not trust. The emitted command sets `[Net.ServicePointManager]::ServerCertificateValidationCallback = { $true }` before calling the server. |
| **Use curl instead of Invoke-WebRequest** | Some hardened / older Windows hosts fail with `Invoke-WebRequest` due to TLS 1.0/1.1 negotiation or chunked-transfer issues. Ticking this box uses `curl.exe` (shipped with Windows 10 1803+ and Server 2019+) instead. |

If your server is using a commercially signed TLS certificate (Let's Encrypt, commercial CA), leave both unticked.

##### Renewing the Key of a Windows Host {#renewing-the-key-of-a-windows-host}

These steps give a host that already reports a new API ID and key. The old ones are refused as soon as you have done step 1, so do all four in one go.

1. On the host's page, choose **Actions > API keys**, then **Regenerate** on the **Quick Install** tab. Copy the new values from the **API Credentials** tab before you close the window: the key is not shown again.
2. On the machine, open a **Command Prompt** as administrator. Do not use PowerShell, because it can write the command to a log.
3. Set the new values and restart the agent:

   ```
   "C:\Program Files\PatchMon\patchmon-agent.exe" config set-api <API_ID> <API_KEY> <SERVER_URL>
   net stop PatchMonAgent
   net start PatchMonAgent
   ```

4. Check in PatchMon that the host is connected again.

##### The `--force` Flag (Linux only)

The Linux installer supports a `--force` flag that bypasses broken `apt` packages during dependency installation. The wizard does not surface this by default. If `apt-get update` or `apt-get install curl` fails on the target host, re-run the install command with `--force` appended after `sh`:

```bash
curl -s "https://patchmon.example.com/api/v1/hosts/install?force=true" \
  -H "X-API-ID: ..." -H "X-API-KEY: ..." | sudo env PATCHMON_ALLOW_REBOOT=1 sh -s -- --force
```

Keep the `PATCHMON_ALLOW_...` values from your own command. If it has `PATCHMON_ALLOW_REBOOT=0` and you leave that out, PatchMon may reboot the host.

#### Step 5: Run the Command on the Target Host

Paste the command into a terminal on the target host.

**Linux / FreeBSD:** Run as `root` or with `sudo`. The installer refuses to run otherwise.

**Windows:** Right-click PowerShell → **Run as Administrator**, then paste.

The installer will:

1. On Linux and FreeBSD, show the system date and time (it asks you to confirm them in an interactive terminal, and carries on when piped).
2. On Linux and FreeBSD, detect the package manager (`apt`, `dnf`, `yum`, `zypper`, `pacman`, `apk`, or `pkg`) and install `curl` if missing.
3. Exchange the bootstrap token for the real `api_id` / `api_key` via `POST /api/v1/hosts/bootstrap/exchange`. On Windows the command passes them to the script directly, without a token.
4. Create `/etc/patchmon/` (Linux/FreeBSD) or `C:\ProgramData\PatchMon\` (Windows) with `config.yml` and `credentials.yml`, both with `0600` / Administrator-only permissions.
5. Download the matching agent binary from `GET /api/v1/hosts/agent/download?arch=<arch>&os=<os>`. If the download fails, the installer restores the previous binary and exits with an error.
6. Run `patchmon-agent ping` to confirm credentials work.
7. Register the service:
   - **systemd** on most Linux distros: `/etc/systemd/system/patchmon-agent.service`
   - **OpenRC** on Alpine: `/etc/init.d/patchmon-agent`
   - **rc.d** on FreeBSD: `/usr/local/etc/rc.d/patchmon_agent`
   - **Crontab fallback** if no init system is detected
   - **Windows Service Control Manager** on Windows: service name `PatchMonAgent`, startup type Automatic
8. Start the service, which opens the WebSocket and sends the initial system report.

On a clean host with a working network, the whole process takes 10–30 seconds.

> **Proxmox VE, Backup Server and Mail Gateway:** choose **Proxmox** in the Add Host wizard and run the command as root. See "Proxmox patching" in the Admin Guide.

> **Univention Corporate Server:** choose **Linux** in the Add Host wizard. The Linux install command works on UCS 5.0 and 5.2. See "Univention Corporate Server patching" in the Admin Guide.

> **openSUSE and SLES:** hosts report inventory and can be patched with agent 2.1.4 or later. Older agents install and start, but every report fails with `unsupported package manager: unknown` and the host stays on "Waiting for initial system report". Update the agent to fix it. See "openSUSE and SLES patching" in the Admin Guide.

#### Step 6: Watch the "Waiting for Connection" Screen

The wizard now shows the connection progress. It polls `/api/v1/ws/status/{apiId}` every 2 seconds and transitions through four states:

| State | Meaning |
|-------|---------|
| **Waiting for connection** | No WebSocket has been opened yet. The installer is still running on the host, or the host cannot reach the server. |
| **Connected** | The agent has opened a WebSocket but has not yet sent a report. The initial report runs in the background right after `serve` starts. |
| **Receiving initial report** | The agent sent a report and the server is processing it (OS type, hostname, IP, architecture, packages). |
| **Done** | Enrolment is complete. After a brief "Done" state the wizard redirects you to **Hosts → <friendly name>**. |

If you close the wizard before reaching **Done**, the enrolment still completes in the background. The host appears in the **Hosts** list with status "Pending" until the first report lands, then flips to "Active".

### Installing on macOS {#installing-on-macos}

The macOS agent is a PatchMon PRO module. Without a licence that includes it, the server refuses macOS enrolment, the macOS agent and installer package downloads, and patch runs on Macs with HTTP 402. See [Licensing (PatchMon PRO)](#18-licensing-patchmon-pro).

#### Requirements

| Requirement | Detail |
|---|---|
| macOS version | macOS 13 Ventura or later |
| Hardware | Apple silicon (tested). Intel Macs are built for but untested |
| Account | An administrator account on the Mac (the install asks for its password) |
| Homebrew | Optional. Without it the agent reports Apple software updates only |

When you pick **macOS** in the Add Host wizard, step 3 shows three install methods side by side instead of a single command. The wizard starts watching for the agent straight away, so it moves on by itself once the agent connects, whichever method you use.

#### Method 1: Installer package and enrolment code

Best for a single Mac where someone is sitting at it.

1. In the wizard's **Installer package** section, click **Download installer (PatchMonAgent.pkg)**. The same package is available from **Settings → Agent Version** when the server has macOS binaries.
2. Open `PatchMonAgent.pkg` on the Mac and follow the Installer. It installs the agent and the **PatchMon Agent** menu bar app, starts the agent service, and opens the app. Until the Mac is enrolled, the service waits and retries in the background.
3. Back in PatchMon, click **Get enrolment code**. The code is valid for **5 minutes** and the wizard shows a countdown. Click **Regenerate** for a fresh one.
4. Enrol the Mac:
   - If the PatchMon page is open on the Mac itself, click **Open in PatchMon Agent**. The app opens with the code filled in.
   - Otherwise click **Copy code**, then click the PatchMon icon in the Mac's menu bar, choose **Enrol this Mac…**, and paste it.

   Check the server address the enrolment window shows before you continue. A code opened from a link never replaces a code you have already pasted. The window warns that the code came from a link and names its server, **Enrol** is not the default button (pressing Return does not enrol), and if the code turns off certificate checking you must tick a box acknowledging that first.
5. The app asks for an administrator password, enrols the Mac, and restarts the agent. The wizard moves on when the agent connects.

If **Install Homebrew** was ticked when you generated the code, the enrolment window says "Homebrew will be installed if it is missing." The agent starts the installation within 30 minutes of enrolling. An administrator must be logged in at the Mac; if not, the agent tries again every 6 hours. After a failed installation it waits at least 24 hours, or at least an hour when GitHub's rate limit was the reason.

An enrolment code can only be generated while the host's plaintext API key is on screen: straight after the host is created, or after **Regenerate** on the host's page (**Actions > API keys**, then **Quick Install**). Each code carries the server URL, a single-use bootstrap token, your **Ignore SSL self-signed** setting, and whether to install Homebrew. It does not contain the API key.

If the server has no installer package, the download fails with "The macOS installer package is not available on this server yet". Use the Terminal method instead.

#### Method 2: Terminal one-liner

Run the command from the wizard's **Terminal** section on the Mac. It asks for your administrator password:

```bash
curl -s "https://patchmon.example.com/api/v1/hosts/install?os=darwin" \
  -H "X-API-ID: patchmon_a1b2c3d4" \
  -H "X-API-KEY: <64-char-key>" | sudo env PATCHMON_ALLOW_REBOOT=1 sh
```

The script:

1. Creates `/usr/local/libexec/patchmon` owned by `root:wheel`. It refuses to install if any directory on that path is a symlink or is writable by group or others.
2. Exits early if an agent is already configured and `patchmon-agent ping` succeeds.
3. Downloads the agent binary for the Mac's architecture (`arm64` or `amd64`) and checks that it runs.
4. Enrols with a bootstrap token embedded in the script. The command is valid for **5 minutes**; if enrolment fails, copy a fresh command from PatchMon and run it again.
5. Installs and starts the LaunchDaemon (`patchmon-agent service install`).
6. Creates a convenience symlink at `/usr/local/bin/patchmon-agent`, but only when `/usr/local/bin` is owned by root and not writable by group or others. On Macs where Homebrew owns `/usr/local/bin` (typical on Intel) there is no symlink; use the full path.
7. Installs the **PatchMon Agent** menu bar app when the server has `PatchMonAgent.pkg`. It downloads the package and installs it only if `pkgutil --check-signature` shows a notarised Developer ID Installer signature from the same Apple team that signed the agent binary, and Gatekeeper (`spctl -a -t install`) accepts it. The package replaces the agent binary with its universal build, restarts the service and opens the app for the logged-in user; the enrolment from step 4 is kept, so the app shows the Mac as enrolled. When there is no package, or any check fails, the script keeps the agent it installed, prints why the app was not installed, and finishes successfully. You can install `PatchMonAgent.pkg` later to add the app.

The `--force` flag does not apply to this method.

The direct host auto-enrolment command from **Settings → API integrations** also works on macOS when run with `sudo`.

#### Method 3: Fleet or MDM deployment

For many Macs, use an auto-enrolment token and a configuration profile:

1. In **Settings → API integrations → Auto-enrolment (direct)**, create a token (or use an existing one) and download its **macOS profile**. See the Admin Guide for where the button is and why the token secret is needed.
2. Deploy the profile (`.mobileconfig`) to the Macs through your MDM (Jamf, Intune, Kandji and similar).
3. Deploy `PatchMonAgent.pkg` through the same MDM, or install it silently on each Mac:

   ```bash
   sudo installer -pkg PatchMonAgent.pkg -target /
   ```

The profile carries two payloads:

| Payload | Content |
|---|---|
| Managed preferences for `net.patchmon.agent` | `ServerURL`, `AutoEnrollKey`, `AutoEnrollSecret`, `SkipSSLVerify`, plus `EnrolmentLocked` when the profile was downloaded with **Lock enrolment** ticked (see [Enrolment lock](#macos-enrolment-lock)) |
| Managed login items (`com.apple.servicemanagement`) | A rule for the label `net.patchmon.agent`, so macOS approves the agent's background service without asking the user |

The agent service enrols the Mac itself from the managed preferences at `/Library/Managed Preferences/net.patchmon.agent.plist`; the package's install script does not enrol. If the package arrives before the profile, the service enrols as soon as the preferences appear: it checks every 30 seconds at first, backing off to every 5 minutes. Enrolment progress is in `/Library/Logs/PatchMon/agent.log`.

Only **direct host** auto-enrolment tokens can produce a macOS profile.

**The profile contains the auto-enrolment token secret, and any local user on a managed Mac can read it** from the managed preferences. Treat the profile as a credential. The worst case is rogue host enrolments, up to the token's limits, until you disable or delete the token; existing hosts cannot be taken over with it. Use a dedicated token for macOS, and set **max hosts per day**, an **expiry** and **allowed IP ranges** on it.

#### The "Background Items Added" notification

When the LaunchDaemon is installed, macOS shows a **Background Items Added** notification naming PatchMon. This is expected: the agent runs as a system LaunchDaemon. The item appears in **System Settings → General → Login Items** under **Allow in the Background**; the plist associates it with the PatchMon Agent app (`AssociatedBundleIdentifiers`). If a user switches it off, macOS stops running the agent.

A profile deployed through MDM pre-approves the item through its managed login items payload, so users are not prompted and cannot switch it off.

#### The PatchMon Agent menu bar app

The app installed by the package shows the agent's state in the menu bar (**Connected**, **Connecting…**, **Can't connect to the server**, **Agent not responding**, **Not enrolled**, **Agent not running** or **Agent not installed**), with the server, hostname, agent version, time of the last report, outdated and security update counts, whether a reboot is required, and the last error. It reads this from `/Library/Application Support/PatchMon/status.json`, which the agent writes and which never contains credentials.

When the server stops answering, the app says **Can't connect to the server** within about a minute, with the time the connection was lost and the reason, for example that the server is not accepting connections, or that it rejected the agent's credentials. The agent keeps trying and reconnects by itself. **Agent not responding** means that the agent service has stopped updating its status for more than a minute; choose **Restart Agent**.

From the menu you can enrol the Mac, open PatchMon in the browser, open the agent log in Console, restart the agent (administrator password required), and turn **Launch at Login** on or off. Quitting the app does not stop the agent.

**Enrol this Mac…** is greyed out, with "Install PatchMonAgent.pkg first", when the agent is not installed. On an enrolled Mac the item reads **Re-enrol…**: the window names the server the Mac is enrolled with, and you must tick **Replace the current enrolment with** the new server before you can continue. Re-enrolling replaces the Mac's credentials (it runs `enroll --force`).

The menu also shows a line each for Docker (container count, image updates and the runtime, for example OrbStack), App Store apps (app count, updates, and "auto-update off" when App Store automatic updates are off) and compliance (the last mSCP baseline scanned, its score and warning count, and when it ran), once the agent has something to report for them. **Open App Store Updates…** appears when App Store updates are waiting. While PatchMon installs Homebrew the menu shows **Setting up Homebrew…**. If that fails it shows **Homebrew install failed**, and **Details…** gives the reason. When the Mac's enrolment is locked by a profile, the menu shows **Enrolment managed by your organisation**.

#### Enrolment lock {#macos-enrolment-lock}

A configuration profile can lock the Mac's enrolment so that a local administrator cannot move the Mac to another PatchMon server or remove the agent with PatchMon's own tools. Tick **Lock enrolment** when you download the profile (see the Admin Guide, *macOS configuration profiles*). The profile then carries `EnrolmentLocked` set to `true` in the `net.patchmon.agent` managed preferences.

While the lock is in place:

| Action | Result |
|---|---|
| `patchmon-agent enroll` on an enrolled Mac | Allowed only with `--force` and with the server named in the profile's `ServerURL`; any other server is refused. If the profile names no server, always refused |
| `patchmon-agent enroll` on a Mac that is not enrolled yet | Allowed only with the server named in the profile's `ServerURL`; any other server is refused |
| **Re-enrol…** / **Enrol this Mac…** in the menu bar app | Allowed only with the server named in the profile's `ServerURL`; any other server is refused |
| `patchmon-agent service uninstall` | Refused |
| The Terminal install command from the PatchMon UI | Refused, unless it comes from the server named in the profile's `ServerURL` |
| The PatchMon remove script on macOS | Refused |

Each refusal prints: "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it." `patchmon-agent service status` reports the lock as `"enrolment_locked": true`.

The agent only honours the lock when `/Library/Managed Preferences/net.patchmon.agent.plist` is a regular file owned by root and not writable by group or others, which is how macOS installs MDM-managed preferences. A file that fails those checks is ignored, with a warning in the agent log, rather than obeyed.

**To lift the lock**, remove the PatchMon profile from the Mac through your MDM, or redeploy a profile downloaded with **Lock enrolment** unticked. The managed preferences go with the profile, and the commands above work again.

**What the lock does not do.** It stops PatchMon's supported tools, not a determined administrator. Anyone with root on the Mac can still stop the LaunchDaemon with `launchctl` or delete the agent's files by hand. Treat the lock as protection against casual or accidental changes, and rely on the [re-enrolment alert](#macos-reenrolment-alert) and the **Host agent down** alert to tell you when a managed Mac drops off.

#### Re-enrolment alert {#macos-reenrolment-alert}

When an enrolled Mac is re-enrolled (`enroll --force`, or **Re-enrol…** in the menu bar app), the agent tells the server it is leaving before it writes the new credentials. It sends the notice with its current credentials to `POST /api/v1/hosts/reenrolment-notice` on the current server, and the server raises a **Host re-enrolled** alert for the host. The alert says which server the Mac was re-enrolled to (scheme and host name only) and by whom: the user who ran `sudo`, otherwise the user logged in at the Mac's screen. It is **Warning** severity when the Mac moved to a different server and **Informational** when it re-enrolled with the same server.

The notice is best effort. If the current server cannot be reached within 10 seconds, re-enrolment still goes ahead, and `enroll` prints "notice: could not notify the current PatchMon server of this re-enrolment" with the reason. First enrolments send no notice.

The alert type is `host_reenrolled`. It is on by default and routed to Internal Alerts; add a rule in **Reporting → Event Rules** to send it to other channels (see the Admin Guide, *Alerts Overview*).

#### macOS file locations

| Path | Purpose |
|---|---|
| `/usr/local/libexec/patchmon/patchmon-agent` | Agent binary, `root:wheel` `0755` |
| `/usr/local/bin/patchmon-agent` | Optional symlink to the binary (Terminal method only, see above) |
| `/etc/patchmon/config.yml` | Agent configuration (root only, `0600`) |
| `/etc/patchmon/credentials.yml` | API credentials (root only, `0600`) |
| `/Library/LaunchDaemons/net.patchmon.agent.plist` | LaunchDaemon, label `net.patchmon.agent` |
| `/Library/Logs/PatchMon/agent.log` | Agent log, rotated by the agent |
| `/Library/Logs/PatchMon/launchd.log` | Standard output and error captured by launchd |
| `/Library/Logs/PatchMon/install.log` | Installer package log (root only) |
| `/Library/Application Support/PatchMon/status.json` | Agent status for the menu bar app, world-readable, no secrets |
| `/etc/patchmon/mscp_last_scan.json` | Summary of the last mSCP compliance scan, for the menu bar app (root only, `0600`) |
| `/etc/patchmon/appstore_lookup.json` | 24-hour cache of App Store version lookups |
| `/Applications/PatchMon Agent.app` | Menu bar app (installer package only) |

#### macOS limitations {#macos-limitations}

- **Homebrew formulae and casks** are reported and patchable. Homebrew must be at `/opt/homebrew` or `/usr/local`. The agent runs `brew` as the user who owns the Homebrew prefix, never as root, with Homebrew's auto-update turned off, and refuses a prefix owned by root. It runs `brew update` itself at most every 6 hours. Homebrew taps are reported as repositories.
- **Casks that install through a macOS installer package** (a `pkg` or `installer` step) are report-only, because the prefix owner cannot give them the administrator rights they ask for. Pinned formulae and casks are skipped.
- **Apple software updates** come from `softwareupdate`. Updates that install without a reboot (for example Safari or Command Line Tools) are patchable. **macOS updates that need a reboot are report-only**: install them from System Settings or your MDM. An Apple update is flagged as a security update when its title or label contains "security"; Homebrew packages are never flagged as security updates.
- **Mac App Store apps** are collected and checked for updates. Updating them needs the PatchMon Agent package, which includes `mas`, and an administrator logged in at the Mac and signed in to the App Store. See [Mac App Store apps](#macos-app-store).
- **Compliance scanning** uses NIST mSCP, not OpenSCAP, and is report-only. Docker Bench is not available on macOS. See [Compliance on macOS](#macos-compliance).
- **Docker** is supported with Docker Desktop, OrbStack, Colima and Rancher Desktop. See [Docker on macOS](#macos-docker).
- **Remote terminal** needs Remote Login turned on and the SSH proxy enabled by hand. See [Remote terminal on macOS](#macos-terminal).
- **Formula and cask with the same name.** When a cask's token matches an installed formula, the cask is reported as `<token> (cask)` so the two stay separate.
- **Reboot required** is set when a macOS or security release was installed after the Mac last started (read from `/Library/Receipts/InstallHistory.plist`), or when a downloaded update in `/Library/Updates` is waiting for a reboot. An update that is only available, not yet downloaded, does not set it, and neither do the routine XProtect, MRT and Gatekeeper data updates.

#### Compliance on macOS {#macos-compliance}

On a Mac the compliance integration runs the **NIST macOS Security Compliance Project (mSCP)** benchmarks instead of OpenSCAP. Turn it on the same way as on Linux: the **Compliance** toggle in the Add Host wizard, or **Host Detail → Integrations → Compliance**, where the scanner is listed as **macOS benchmark (NIST mSCP)**. On a Mac that toggle is the host's OS benchmark scanner (the same `compliance_openscap_enabled` flag that selects OpenSCAP on Linux).

**Content.** The mSCP rules are built into the macOS agent, one bundle per macOS version, so nothing is installed or downloaded and the host needs no **Install Scanner** step. The server refuses scanner installs and SSG content upgrades for macOS hosts. Each Mac shows the mSCP release it uses as **mSCP content** on its Compliance details. New mSCP content arrives with agent updates.

| macOS | mSCP release in the agent |
|---|---|
| 13 Ventura | `ventura_rev6` |
| 14 Sonoma | `sonoma_rev5` |
| 15 Sequoia | `sequoia_rev4` |
| 26 Tahoe | `tahoe_rev3` |
| 27 | `release_27.0` |

On a macOS version without a bundle the scanner reports itself unavailable ("macOS *x* is not supported by the bundled mSCP content").

The content is adapted from mSCP (https://github.com/usnistgov/macos_security) under the Creative Commons Attribution 4.0 licence. Only the fields the agent needs are kept; mSCP's discussion text is removed.

**Baselines.** Each mSCP baseline appears as a scan profile:

| Profile ID | Shown as |
|---|---|
| `cis_lvl1` | CIS Level 1 (via NIST mSCP mapping) |
| `cis_lvl2` | CIS Level 2 (via NIST mSCP mapping) |
| `800-53r5_low` | NIST 800-53r5 Low |
| `800-53r5_moderate` | NIST 800-53r5 Moderate |
| `800-53r5_high` | NIST 800-53r5 High |
| `800-171` | NIST 800-171 |
| `cmmc_lvl1` | CMMC Level 1 |
| `cmmc_lvl2` | CMMC Level 2 |
| `disa_stig` | DISA STIG |

A scan with no profile chosen, including a scheduled scan, runs `cis_lvl1`. **The CIS profiles are derived from mSCP's mapping of its rules to the CIS Benchmarks. They are not a CIS-certified assessment**, and PatchMon is not a CIS-certified product. Each rule's CIS, NIST 800-53r5 and DISA STIG references are shown in its description.

**How a scan runs.** The agent runs each rule's mSCP check itself, as root, with `/bin/zsh --no-rcs`, four rules at a time, and compares the output with the expected result. A check that takes longer than 30 seconds is stopped and reported as an error. The whole scan has the same 25-minute limit as other scans.

| Status | Meaning |
|---|---|
| Pass | The check returned the expected result |
| Fail | The check did not return the expected result |
| Warn | "On, but not enforced by a configuration profile". The strict mSCP check expects the setting to be enforced by a configuration profile and failed, but the setting is on (for example the firewall, Gatekeeper, FileVault, automatic updates or the screen saver password). The Mac is configured correctly today, but a user could turn the setting off |
| Not applicable | The rule is for the other CPU architecture (Apple silicon or Intel), or it is a per-user rule and nobody is logged in at the Mac's screen ("Per-user rule: no user is logged in at the console") |
| Skip | mSCP has no automated check for the rule (supplemental, manual, permanent, inherent or not-applicable rules) |
| Error | The check could not run, or timed out |

The score is passes divided by the rules that were evaluated (everything except Not applicable and Skip), so Warn and Error results lower it. Per-user rules are evaluated for whoever is logged in at the screen when the scan runs, so a scan of an unattended Mac at the login window marks them Not applicable; scan while a user is logged in for full coverage.

**Report-only.** mSCP results cannot be remediated from PatchMon in this release. Per-rule remediation is refused with "Remediation is not supported for macOS in this release", and **Enable Remediation** on a scan is ignored for Macs: the scan runs without it. Apply fixes with a configuration profile from your MDM, or on the Mac itself; each failed rule carries mSCP's fix text.

**Full Disk Access.** Running as root does not get past macOS privacy protection. A check that reads a file macOS protects may fail or error even though the setting is correct. If you see that, grant the agent binary (`/usr/local/libexec/patchmon/patchmon-agent`) Full Disk Access, in **System Settings → Privacy & Security → Full Disk Access** or with a Privacy Preferences Policy Control payload from your MDM. PatchMon's own profile does not include one.

Docker Bench does not run on macOS. On a Mac the Docker Bench toggle is hidden and a Docker Bench scan is refused with "docker-bench scanner is not supported on macOS", even when Docker is running.

#### Docker on macOS {#macos-docker}

The Docker integration works on a Mac with Docker Desktop, OrbStack, Colima or Rancher Desktop. The agent runs as root and these runtimes put their socket in a user's home folder, so it looks for the Docker API in this order and uses the first one that answers:

1. `DOCKER_HOST`, if it is set in the agent's environment.
2. `/var/run/docker.sock`. Docker Desktop and OrbStack can create it as a link to their own socket.
3. In the home folder of the user logged in at the screen, then every other user's home folder under `/Users`:
   - `~/.docker/run/docker.sock` (Docker Desktop)
   - `~/.orbstack/run/docker.sock` (OrbStack)
   - `~/.colima/default/docker.sock`, then other Colima profiles (`~/.colima/<profile>/docker.sock`)
   - `~/.rd/docker.sock` (Rancher Desktop)

Most of these runtimes only run while their user is logged in, so Docker data stops when they quit. The menu bar app shows which runtime the agent found.

**Registry credentials.** For the image update check the agent reads `~/.docker/config.json` of the user logged in at the screen (or the first home folder found, when nobody is), unless `DOCKER_CONFIG` is set in the agent's environment. Logins stored in that file are used. Credential helpers (`credsStore` and `credHelpers`, which Docker Desktop sets to the macOS keychain) **cannot be used by the root agent**, because root cannot read the user's keychain. Registries that rely on them are checked anonymously, so private images may show **Unknown**. Nothing fails because of it.

Docker Bench is not available on macOS (see above).

#### Mac App Store apps {#macos-app-store}

The agent lists installed Mac App Store apps (found through Spotlight, or by looking for App Store receipts in `/Applications` when Spotlight is off) and reports them as packages with the source `app-store`. PatchMon marks them with an **App Store** badge. If an App Store app has the same name as a Homebrew package or Apple update, it is listed as `<name> (App Store)`.

**Update lookup.** To find updates the agent asks Apple's public App Store lookup service (`itunes.apple.com`) for the current version of each app, at most once every 24 hours, caching the answers in `/etc/patchmon/appstore_lookup.json`. The request contains only the apps' numeric App Store IDs and a two-letter storefront country (taken from the logged-in user's region setting, falling back to `gb` and then `us`). No Apple Account, host name or other device detail is sent. An app is marked as needing an update only when Apple lists a newer Mac version; if the newer version needs a later macOS than the host runs, or Apple's answer may describe the iOS version, the app is listed with the newer version and a note instead, and is not counted as outdated. The host needs outbound HTTPS to `itunes.apple.com`.

The lookup is on by default. To turn it off, add this to `/etc/patchmon/config.yml` and restart the agent with `sudo launchctl kickstart -k system/net.patchmon.agent`:

```yaml
app_store:
  lookup_enabled: false
```

With the lookup off, nothing is sent to Apple, and App Store apps are still listed with their installed version but never shown as outdated. See [`app_store`](#macos-app-store-lookup-app_store) in the configuration reference.

**Automatic updates.** The agent reads the Mac's App Store automatic update setting and shows "auto-update off" in the menu bar app when it is off. It is not sent to PatchMon.

**Updating App Store apps.** `PatchMonAgent.pkg` installs its own copy of `mas` (the open-source command-line App Store client, MIT licence) at `/usr/local/libexec/patchmon/mas`, built from a pinned upstream release and signed with PatchMon's Developer ID; its licence is at `/usr/local/libexec/patchmon/mas-LICENSE` and PatchMon's changes to it are in `/usr/local/libexec/patchmon/mas-patchmon.patch`. `mas` only installs or updates apps when it runs as root, so before every update the agent checks that this file and every directory above it are owned by root, are not symlinks and cannot be written by anyone else (including through an access control list), and that the code signature is PatchMon's. It never runs a `mas` installed by Homebrew. PatchMon's build leaves out the `mas` fallback to Apple's `installer`; when the App Store needs that fallback, the update fails and you update that app in the App Store. The agent runs `mas update <app ID>` in the session of the user logged in at the screen, without root's group memberships, only when that user is an administrator signed in to the App Store, and checks the installed version afterwards. `mas` keeps a real user ID of root while it works, so App Store updates are not run for standard users.

When App Store updates cannot run (an install without the package, nobody or a standard user logged in, or a `mas` that fails the checks), the run prints one line saying why and reports each App Store app as skipped, not failed. Update those apps in the App Store app or through your MDM. A dry run lists the App Store apps it would update only when App Store updates can run on that Mac; otherwise it prints the same skip lines.

**App Store updates without root.** Setting `macos_mas_drop_root: true` in `/etc/patchmon/policy.yaml` (owned by root, not writable by group or others) makes the agent run `mas` entirely as the logged-in administrator, with no root privileges at all. With it on, `macos_appstore_install: true` in the same file lets the agent install, as root, App Store updates that macOS will not let `mas` install, after checking that Apple signed the package and the app for the Mac App Store. When the agent's service is installed on a Mac with no `policy.yaml` (by `PatchMonAgent.pkg`, the install script, or `sudo patchmon-agent service install`), a file with both set to `true` is written; an existing `policy.yaml` is never changed, and Macs whose agent only updates itself keep both off until an administrator adds them. The Admin Guide section *App Store apps* describes the checks, the prompt shown when the app is open, and the messages.

**Install path check.** `patchmon-agent service install` (which the package runs) refuses to install the service when `/usr/local/libexec/patchmon/patchmon-agent`, or any directory above it, is not owned by root, is a symlink, can be written by a group or others, or has an access control list that grants access, and names the path. A running agent checks the same path with every check-in, logs a warning when it starts, and the host page shows "Agent installation is not secure" until the path is fixed. The installer never changes ownership under `/usr/local`; fix the named path and run the install again.

Agent self-updates replace only the agent binary, so the bundled `mas` changes only when you install a newer `PatchMonAgent.pkg`.

The **Install Homebrew** option (`InstallMacTools`, `patchmon-agent config set-mac-tools`) installs Homebrew only. Agents before this release also installed `mas` with Homebrew; that copy is no longer used and can be removed with `brew uninstall mas`.

#### Remote terminal on macOS {#macos-terminal}

The web SSH terminal works on a Mac in both modes. The Mac needs SSH turned on, and proxy mode also needs the agent's SSH proxy:

1. Turn on **Remote Login** in **System Settings → General → Sharing**.
2. For proxy mode, set `ssh-proxy-enabled: true` under `integrations:` in `/etc/patchmon/config.yml` (see [SSH Proxy](#ssh-proxy-ssh-proxy-enabled)), then restart the agent:

   ```bash
   sudo launchctl kickstart -k system/net.patchmon.agent
   ```

3. Sign in with your macOS user name. The root account is disabled on macOS, so the terminal does not suggest `root` as the user name for a Mac.

### What Gets Installed

| Path (Linux / FreeBSD) | Path (Windows) | Purpose |
|---|---|---|
| `/usr/local/bin/patchmon-agent` | `C:\Program Files\PatchMon\patchmon-agent.exe` | Agent binary |
| `/etc/patchmon/config.yml` | `C:\ProgramData\PatchMon\config.yml` | Agent configuration |
| `/etc/patchmon/credentials.yml` | `C:\ProgramData\PatchMon\credentials.yml` | API credentials (`api_id`, `api_key`) |
| `/etc/patchmon/logs/patchmon-agent.log` | `C:\ProgramData\PatchMon\patchmon-agent.log` | Rolling log file |
| `/etc/patchmon/policy.yaml` *(Linux)* | | Host policy for the privileged helper |
| `/etc/systemd/system/patchmon-agent.service` *(systemd)* | | systemd unit |
| `/etc/systemd/system/patchmon-helper.socket`, `patchmon-helper.service` *(systemd)* | | Privileged helper units |
| `/etc/init.d/patchmon-agent` *(OpenRC)* | | OpenRC init script |
| `/etc/init.d/patchmon-helper` *(OpenRC)* | | Privileged helper init script |
| `/usr/local/etc/rc.d/patchmon_agent` *(FreeBSD)* | | FreeBSD rc.d script |
| | Windows Service `PatchMonAgent` | Service Control Manager entry |

For macOS paths, see [macOS file locations](#installing-on-macos).

From PatchMon 2.1.4 the generated `config.yml` also records the host's identity. The install command carries the ID of the host record you created, and the installer writes it as `host_id`. The installer's connectivity check (`patchmon-agent ping`) then stamps `config_version` before the service is started, so a fresh install has both keys from the start. See [`host_id`](#host_id) and [`config_version`](#config_version).

For the full reference of every `config.yml` parameter, see [Agent Configuration Reference (config.yml)](#agent-config-yml-reference).

### Troubleshooting First Check-in

If the "Waiting for connection" screen never moves past its initial state, work through the checks below in order.

#### 1. Host cannot reach the server

From the target host:

```bash
curl -v https://patchmon.example.com/health
# expected: HTTP/1.1 200 and body "healthy"
```

If this fails:

- **DNS**: `nslookup patchmon.example.com` or `dig patchmon.example.com`. Fix `/etc/resolv.conf` or update your internal DNS.
- **Routing / firewall**: `traceroute patchmon.example.com` and check outbound TCP/443 is allowed. Corporate firewalls frequently block egress to new hostnames.
- **Proxy**: if the host is behind an outbound HTTP proxy, set `HTTPS_PROXY` and `HTTP_PROXY` in the environment before pasting the install command. That covers the installer only: the systemd unit it writes does not pass the shell's environment on to the agent, so also give the service the same variables with a drop-in, as shown under [Cannot reach server: firewall](#cannot-reach-server-firewall).

#### 2. Certificate validation fails

Symptoms: `curl: (60) SSL certificate problem` on Linux, or `Could not establish trust relationship for the SSL/TLS secure channel` on Windows.

- **Preferred fix**: install your CA into the host's system trust store:
  - Debian/Ubuntu: copy the CA into `/usr/local/share/ca-certificates/` and run `update-ca-certificates`.
  - RHEL/Rocky/Fedora: copy the CA into `/etc/pki/ca-trust/source/anchors/` and run `update-ca-trust`.
  - Alpine: `apk add ca-certificates`, then copy and `update-ca-certificates`.
  - Windows: import the CA into **Local Computer → Trusted Root Certification Authorities** via `certlm.msc`.
- **Quick bypass (lab only)**: in the PatchMon web UI, go to **Settings → Server URL**, turn on **Ignore SSL Self-Signed Certificates** and save. The server will then serve install scripts with `curl -sk` and inject `skip_ssl_verify: true` into the generated `config.yml`. On Windows, tick **Self-signed certificate (SSL bypass)** on Step 3 of the wizard before copying the command.

> Do not use `skip_ssl_verify` in production. It disables TLS verification entirely and exposes the agent to man-in-the-middle attacks. See the [Agent Configuration Reference](#agent-config-yml-reference) for more on `skip_ssl_verify`.

#### 3. "CORS error" in the browser, or the install script reports a rejected URL

The wizard itself calls `/api/v1/hosts/install` and `/api/v1/ws/status/{apiId}` from your browser. If either fails with a CORS error, your server's `CORS_ORIGIN` env var does not match the URL you are accessing PatchMon with.

The install script and agent are checked the same way, so a Server URL whose hostname is not in `CORS_ORIGIN` is rejected. The install script then stops with:

```
ERROR: The PatchMon server rejected the URL this host used (host_mismatch). The hostname in Settings > Server URL must be listed in CORS_ORIGIN.
Server response: {"code":"host_mismatch","error":"Host not allowed. ..."}
```

The code is `cors_mismatch` instead when PatchMon sits behind a reverse proxy. On Windows the same message is shown by the PowerShell installer. Either change **Settings → Server URL** to a URL whose hostname is already in `CORS_ORIGIN`, or add that URL to `CORS_ORIGIN`. The web UI warns you when the two do not match.

Fix: set `CORS_ORIGIN` in the server `.env` to the **exact origin** (protocol + host + port) the browser uses. For example:

```
CORS_ORIGIN=https://patchmon.example.com
```

If users reach PatchMon from more than one URL (e.g. an external domain and an internal LAN address), comma-separate the values:

```
CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan
```

Then run `docker compose up -d server`; `docker compose restart` keeps the old value. See [Server Troubleshooting](#server-troubleshooting) for the full CORS section.

#### 4. Outbound port 443 blocked

Many cloud and enterprise networks allow port 80 but block 443 to arbitrary hosts. Test with:

```bash
# TCP reachability
nc -vz patchmon.example.com 443
# or
timeout 5 bash -c "</dev/tcp/patchmon.example.com/443" && echo "open" || echo "blocked"
```

If blocked, allowlist outbound TCP/443 to your PatchMon server on the egress firewall.

#### 5. Bootstrap token expired

This applies to Linux, FreeBSD and macOS; the Windows command uses no token. Each time the install command runs, it downloads a script that carries a new bootstrap token. The token is valid for **5 minutes** and works **once**. If you save the script and run it later, or run the same copy twice, you will see:

```
ERROR: Failed to fetch credentials. Bootstrap token may have expired.
Please request a new installation script.
```

The script prints the server's response between those two lines, which tells an expired token apart from any other rejection. If the script instead says the server rejected the URL this host used, the token is fine: see section 3 above. To get a new token, run the install command again. The command itself does not expire: it works until you regenerate the host's credentials, so treat it as a secret.

#### 6. Installer aborts on clock skew

If the host's clock is more than a few minutes off UTC, TLS handshakes will fail. On Linux:

```bash
sudo timedatectl set-ntp true
sudo timedatectl set-timezone Europe/London
```

On Windows (elevated PowerShell):

```powershell
w32tm /resync
Set-TimeZone -Name "GMT Standard Time"
```

Then re-run the install command.

#### 7. Agent installed but stays "Pending"

The binary installed and the service started, but the host never flips to "Active" in the UI. Run on the target host:

```bash
sudo patchmon-agent diagnostics
sudo patchmon-agent ping
sudo systemctl status patchmon-agent        # or: rc-service patchmon-agent status
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

For the detailed checks, see [Managing the PatchMon Agent: Common Troubleshooting](#common-troubleshooting) and [Agent Troubleshooting](#agent-troubleshooting).

#### 8. Reverse proxy drops the WebSocket

If the "Connected" state never appears but HTTP requests work fine, your reverse proxy is not forwarding the `Upgrade: websocket` handshake. The agent opens its WebSocket against `/api/v1/agents/ws`. See [Server Troubleshooting: Agent cannot connect over WebSocket](#server-troubleshooting) for Nginx / Traefik / Caddy config snippets.

### Re-running the Installer on an Already-Enrolled Host

On Linux, FreeBSD and macOS, if you paste the install command on a host that is already enrolled and healthy, the installer will:

1. Detect existing `config.yml`, `credentials.yml`, and binary.
2. Run `patchmon-agent ping`.
3. Exit early with `Agent is already configured and ping successful` and leave the agent and its configuration untouched.

On Linux it installs again when the agent's service has not run for 15 seconds, or when you pass `PATCHMON_RUN_AS_ROOT=1` on a host whose agent runs as `patchmon`.

To force a full reinstall:

```bash
sudo rm -f /etc/patchmon/config.yml /etc/patchmon/credentials.yml
# then paste the install command again
```

`policy.yaml` stays, but the **Add Host** command writes its `PATCHMON_ALLOW_REBOOT` value into it. If you set `allow_reboot: false` by hand, change that value to `0` in the command first, or use the command from the host's own page, which leaves the setting alone.

Or regenerate credentials from the UI first (this rotates the API key, and the next installer run will pick up the new one).

A reinstall with the install command from the host's own page writes that host's `host_id` again, so the host keeps its record in PatchMon. Do not run one host's install command on a different machine: both machines would report as the same host.

**On Windows the installer always installs again**, also on a healthy host. It stops the service, replaces the agent, writes the server URL and credentials from the command, sets `skip_ssl_verify` to the server's setting and creates the service again. Your other settings in `config.yml` and a `policy.yaml` stay only when the installer keeps the data folder. It moves the folder aside when an installer older than 2.2.0 made it or when the PatchMon service is not on the machine, so save a `policy.yaml` first: see [Windows hosts with a `policy.yaml`](#windows-policy-file).

### Next Steps

- [Managing the PatchMon Agent](#managing-the-patchmon-agent): CLI commands, service control, logs, updates, removal.
- [Agent Configuration Reference (config.yml)](#agent-config-yml-reference): every config parameter, with defaults.
- Proxmox LXC Auto-Enrolment Guide: bulk-enrol containers via the auto-enrolment token API.
- [Uninstalling the PatchMon Agent](#uninstalling-the-patchmon-agent): remove the agent from a host.
- [Agent Troubleshooting](#agent-troubleshooting): quick decision tree for common symptoms.

---

## Chapter 9: Managing the PatchMon Agent {#managing-the-patchmon-agent}

### Overview

The PatchMon agent is a compiled Go binary (`patchmon-agent`) that runs as a persistent service on monitored hosts. It maintains a WebSocket connection to the PatchMon server for real-time communication, sends periodic package and system reports, collects integration data (Docker, compliance), and supports remote commands such as SSH proxy sessions.

This guide covers everything you need to manage the agent after installation: CLI commands, service management, log access, troubleshooting, updates, and removal.

#### Key Facts: Linux / FreeBSD

| Property | Value |
|----------|-------|
| **Binary location** | `/usr/local/bin/patchmon-agent` |
| **Configuration directory** | `/etc/patchmon/` |
| **Config file** | `/etc/patchmon/config.yml` |
| **Credentials file** | `/etc/patchmon/credentials.yml` |
| **Log file** | `/etc/patchmon/logs/patchmon-agent.log` |
| **Service name** | `patchmon-agent` (systemd or OpenRC) |
| **Runs as** | `patchmon` on Linux with systemd or OpenRC, with a root helper for privileged work (see [Agent privilege separation](#agent-privilege-separation)). `root` on FreeBSD, on crontab installs, and when `run_as_root: true` is set |
| **Primary mode** | `patchmon-agent serve` (long-lived service) |

#### Key Facts: Windows

| Property | Value |
|----------|-------|
| **Binary location** | `C:\Program Files\PatchMon\patchmon-agent.exe` |
| **Configuration directory** | `C:\ProgramData\PatchMon\` |
| **Config file** | `C:\ProgramData\PatchMon\config.yml` |
| **Credentials file** | `C:\ProgramData\PatchMon\credentials.yml` |
| **Log file** | `C:\ProgramData\PatchMon\patchmon-agent.log` |
| **Service name** | `PatchMonAgent` (Windows Service Control Manager) |
| **Runs as** | `LocalSystem` |
| **Primary mode** | `patchmon-agent serve` (long-lived service) |
| **Architectures** | amd64, arm64 (Surface Pro X / Copilot+ PCs). 32-bit Windows is not supported. |

> **Data directory permissions (Windows).** The installer locks `C:\ProgramData\PatchMon\` and everything in it to `SYSTEM` and the local `Administrators` group, with inheritance disabled, so `config.yml` and `credentials.yml` cannot be read by other local users. The service re-applies this lock on every start.
>
> **Upgrading an older agent.** The first start of the new agent applies this lock. If other people can sign in to the machine, also run the install command again, which re-applies the directory and file permissions, and [renew the host's key](#renewing-the-key-of-a-windows-host). **If the host has a `policy.yaml`, save it first and follow [Windows hosts with a `policy.yaml`](#windows-policy-file):** the installer can move an older data folder aside without bringing `policy.yaml` or your own changes in `config.yml` back, and without that file the host is patched and may be rebooted.

#### Key Facts: macOS

| Property | Value |
|----------|-------|
| **Binary location** | `/usr/local/libexec/patchmon/patchmon-agent` |
| **Configuration directory** | `/etc/patchmon/` |
| **Config file** | `/etc/patchmon/config.yml` |
| **Credentials file** | `/etc/patchmon/credentials.yml` |
| **Log file** | `/Library/Logs/PatchMon/agent.log` |
| **Service** | LaunchDaemon `net.patchmon.agent` (`/Library/LaunchDaemons/net.patchmon.agent.plist`) |
| **Runs as** | `root` (Homebrew commands run as the Homebrew prefix owner) |
| **Primary mode** | `patchmon-agent serve` (long-lived service) |
| **Architectures** | arm64 (Apple silicon, tested), amd64 (Intel, untested). macOS 13 or later |

The binary is not on the `PATH` unless the Terminal installer created the `/usr/local/bin/patchmon-agent` symlink, so the macOS examples in this chapter use the full path. See [Installing on macOS](#installing-on-macos).

### Agent Privilege Separation (Linux) {#agent-privilege-separation}

On Linux hosts where the agent is a systemd or OpenRC service, the agent runs as an unprivileged system user, `patchmon`. Everything that needs root goes through a small root helper, `patchmon-helper`, over a local socket. FreeBSD, macOS, Windows and crontab installs keep running the agent as root.

**What runs where**

| Runs as `patchmon` (the agent) | Runs as `root` (the helper) |
|---|---|
| WebSocket and HTTP connection to the server | Patch runs and dry runs (`apt-get`, `dnf`, `yum`, `zypper`, `apk`, `pacman`) |
| Package, repository, hardware, network and system inventory | Package cache refreshes before an inventory report |
| Docker monitoring (through the `docker` group, when allowed) | OpenSCAP install, scans, remediation and content updates; Docker Bench |
| SSH terminal | Installing a signed agent update and restarting the agent service |
| Reading and writing `config.yml`, `credentials.yml` and logs | Reading the hardware machine ID (`product_uuid`) |

The helper never accepts a command line. The agent sends a typed request (for example "patch these named packages with apt"), and the helper checks it against the host policy and builds the command itself. Every request and its result is logged.

**How a host is converted**

- **Fresh install:** the install script runs `patchmon-agent harden` before it starts the service.
- **Upgrade:** when an agent that runs as root updates itself to a version with privilege separation, the new agent converts the host on its first start and restarts as `patchmon`. Nothing needs to be done by hand. It only converts when its own service manager started it: systemd, or OpenRC's `supervise-daemon`. On systemd older than 232, such as Amazon Linux 2 and CentOS 7, the agent recognises its service from the `patchmon-agent.service` control group. Running `patchmon-agent serve` by hand from a shell never converts the host. On those older systemd versions the agent's service gets a weaker sandbox: systemd cannot make the whole file system read-only, so `/usr`, `/boot` and `/etc` (apart from `/etc/patchmon`) are read-only but the rest, including `/var`, stays writable by the `patchmon` user's normal permissions, and several of the kernel and namespace restrictions are not available.
- **Re-running:** `sudo patchmon-agent harden` is safe to run again. If any step fails, the agent service is left running as root and the reason is printed and written to the agent log.
- **Check before the switch:** before it changes the agent's service, `harden` starts a short check service, `patchmon-agent-check`, with the same user, sandbox and drop-in files (`patchmon-agent.service.d/`). A drop-in that replaces `ExecStart`, for example with a wrapper, must end in `patchmon-agent serve`; `harden` refuses any other command because it cannot check it. If the check service cannot start, for example because a drop-in runs a command that needs root, nothing changes: the agent keeps running as it did before, the reason is in the agent log, and the check is repeated when the agent next starts.
- **Hosts that cannot set up the sandbox:** some hosts do not let a service set up its own mounts, for example a privileged LXC container with nesting turned off. The agent then still runs as `patchmon` with the helper, without extra capabilities, but without the eight systemd options that need such mounts: the read-only file system with its list of writable folders (`ProtectSystem`, `ReadWritePaths`), read-only home folders (`ProtectHome`), a `/tmp` of its own (`PrivateTmp`), and the protection of kernel settings, kernel modules, the kernel log and control groups (`ProtectKernelTunables`, `ProtectKernelModules`, `ProtectKernelLogs`, `ProtectControlGroups`). The agent log says so at the conversion, and `sudo patchmon-agent harden --status` and `patchmon-agent diagnostics` show which sandbox the service has. Once the host allows it, for example after you turn nesting on and restart the container, run `sudo patchmon-agent harden` to get the full sandbox. If you turn nesting off later, or move the container to a host without it, the agent's service no longer starts (`status=226/NAMESPACE`). It cannot repair that itself: see **The agent's service does not start in a container** under Troubleshooting below.
- **Re-installing:** on a host that is already converted, the install script keeps the `patchmon` service. If `harden` fails there, the script stops with an error instead of switching the agent back to root.

**Root commands on a converted host**

Once a host is converted, `patchmon-agent serve`, `update-agent` and `check-version` refuse to run as root, so a root copy of the agent cannot run beside the service or replace its binary. Manage the agent with `systemctl restart patchmon-agent` or `rc-service patchmon-agent restart`. `harden`, `ping`, `report` and `diagnostics` still work as root and log to the terminal.

**File layout**

| Path | Owner | Mode | Purpose |
|---|---|---|---|
| `/usr/local/bin/patchmon-agent` | `root:root` | `0755` | Agent binary. The agent cannot change it |
| `/etc/patchmon/` | `root:patchmon` | `1770` | Configuration directory. The sticky bit stops the agent deleting or replacing root's files |
| `/etc/patchmon/config.yml`, `credentials.yml` | `patchmon:patchmon` | `0600` | Agent configuration and API credentials |
| `/etc/patchmon/logs/` | `patchmon:patchmon` | `0750` | Agent log files |
| `/etc/patchmon/policy.yaml` | `root:root` | `0644` | Host policy (below) |
| `/etc/patchmon/machine-id` | `root:patchmon` | `0640` | Machine ID recorded at conversion, used if the helper cannot be reached |
| `/etc/patchmon/.privsep` | `root:root` | `0644` | Marks a converted host, with the agent version that converted it |
| `/var/lib/patchmon/` | `patchmon:patchmon` | `0700` | Agent state, including `update/` where updates are staged |
| `/var/cache/patchmon/apk-secdb/` | `patchmon:patchmon` | `0755` | Alpine security database cache |
| `/usr/local/share/patchmon/ssg/` | `root:root` | `0755` | SCAP content the PatchMon server supplied, kept apart from the distribution's content |
| `/run/patchmon/helper.sock` | `root:patchmon` | `0660` | Helper socket |
| `/etc/systemd/system/patchmon-helper.socket`, `patchmon-helper.service` | `root:root` | `0644` | Helper units (systemd starts the helper on demand) |
| `/etc/init.d/patchmon-helper` | `root:root` | `0755` | Helper init script (OpenRC) |

**Host policy: `/etc/patchmon/policy.yaml`**

Only root can change this file. The helper reads it on every request, so changes apply straight away, except `allow_docker_socket`: see its row below.

```yaml
mode: full                  # full | security-only | report-only
run_as_root: false          # true keeps the agent running as root
allow_compliance: true      # OpenSCAP install, scans and content updates; Docker Bench
allow_remediation: true     # OpenSCAP remediation
allow_vuln_inventory: true  # CVE scanning inventory (PatchMon PRO)
allow_docker_socket: false  # add patchmon to the docker group
allow_remote_scap_fetch: false  # let OpenSCAP fetch remote resources during a scan
allow_reboot: true          # let PatchMon reboot this host
allow_package_cleanup: true # let policy runs remove unused packages and clean the package cache
allow_package_purge: false  # let that removal also delete configuration files
allow_hooks: false          # reserved, not used
hooks_remote_managed: false # reserved, not used
allow_guest_inventory: true # Proxmox VE nodes: send PatchMon the list of guests
allow_guest_snapshots: false # Proxmox VE nodes: let PatchMon take and delete its own guest snapshots
guest_snapshot_max_used_percent: 85 # no snapshot when the storage is this full
revocation_url: ""              # optional HTTPS URL for signing key revocations
```

| Key | Default | Effect |
|---|---|---|
| `mode` | `full` | `full` allows everything the `allow_*` keys permit. `security-only` limits patch runs to security updates on `dnf` and `yum` and refuses real patch runs on other package managers; remediation, OpenSCAP installs and Docker socket access are refused unless their `allow_*` key is written in the file as `true`. `report-only` refuses every request that would change the host, including patch runs, cache refreshes, remediation and installs; inventory, dry runs and scans without remediation still work, and so do signed agent updates and agent restarts. Where the agent runs as root, the inventory itself refreshes the package lists on `dnf`, `yum`, `zypper` and FreeBSD, in this mode too; nothing is installed. The mode applies to every agent when this file exists, including agents that run as root and Windows, macOS and FreeBSD agents |
| `run_as_root` | `false` | `true` skips conversion, so the agent keeps running as root |
| `allow_compliance` | `true` | Allows OpenSCAP and Docker Bench work, and security baseline scans on Windows. It applies to every agent when this file exists, including agents that run as root and Windows, macOS and FreeBSD agents; with no file those agents carry on as before. In `security-only` mode, OpenSCAP installs, content updates and Docker Bench need it written explicitly. Docker Bench runs a third-party image, `jauderho/docker-bench-security`, in a container with the Docker socket, which is equivalent to root. This key alone decides about it: the container gets the socket even when `allow_docker_socket` is `false` |
| `allow_vuln_inventory` | `true` | Allows the helper to collect the CVE scanning inventory as root (installed packages, running programs, listening ports, firewall state, local account states, web server virtual hosts). It changes nothing on the host. In `security-only` and `report-only` mode it must be written as `true` to collect; set it to `false` to stop collection on this host. An agent that runs as root applies the same rule |
| `allow_remediation` | `true` | Allows OpenSCAP remediation with trusted content (see [Signed SCAP content](#agent-privilege-separation)). Like `allow_compliance`, it applies to every agent when this file exists |
| `allow_docker_socket` | `false` | Lets the privileged helper add `patchmon` to the `docker` group so the Docker integration can read the Docker socket. Membership of that group is equivalent to root. PatchMon never writes `true` itself: use the command below, or install with `PATCHMON_ALLOW_DOCKER=1`. A host converted to run as `patchmon` by an earlier release with the Docker integration on already has `true` in this file and keeps Docker. A host converted from now on has `false` written, so its Docker status shows that it is blocked until you set it. It does not cover Docker Bench, whose container gets the socket whenever `allow_compliance` allows it. It only matters where the agent runs as `patchmon`: an agent that runs as root (`run_as_root`, macOS, FreeBSD, Windows) reads the socket itself. When the Docker integration is on and this key refuses access, the host's Docker status in PatchMon says it is blocked by `policy.yaml`, with the fix. The agent checks again within a minute of `policy.yaml` changing, so there is no need to restart it. Setting it back to `false` removes `patchmon` from the `docker` group within a minute; the agent then restarts itself to drop the group, waiting for any patch run, reboot or agent update in progress to finish first |
| `allow_remote_scap_fetch` | `false` | Lets OpenSCAP fetch remote resources that the content references during a scan. Off by default, so a scan uses only local content. It applies to every agent when this file exists, including agents that run as root |
| `macos_mas_drop_root` | `false` | macOS only. Runs App Store updates through `mas` entirely as the logged-in user, with no root |
| `macos_appstore_install` | `false` | macOS only, and only with `macos_mas_drop_root: true`. Lets the agent install App Store updates that macOS refuses to let `mas` install; see the Admin Guide's App Store apps section |
| `allow_reboot` | `true` | Lets PatchMon reboot the host, from the Reboot action or after a patch run whose reboot setting asks for it. It is `true` in `full` mode even when the key is not in the file, which includes every host installed before this key existed: set `allow_reboot: false` to stop PatchMon rebooting a host. In `security-only` mode it must be written in the file as `true`; `report-only` always refuses it. When it is `false`, the host's Reboot action is disabled and explains why |
| `allow_package_cleanup` | `true` | Lets a host policy's run options tidy up after a successful patch run: `autoremove` removes packages that were installed only as dependencies and that nothing needs any more, and `clean_cache` empties the downloaded package cache. It is `true` in `full` mode even when the key is not in the file; in `security-only` mode it must be written as `true`; `report-only` always refuses it. A refused option is skipped with a line in the run output and the patch run goes ahead. It applies to agents that run as root when this file exists |
| `allow_package_purge` | `false` | Lets the `purge` run option also delete the configuration files of the packages `autoremove` removes (apt, and pacman's `-Rns`). Because it deletes configuration, it is off unless written as `true` in this file, in every mode, and it also needs `allow_package_cleanup`. Without it, `autoremove` still runs and keeps the files |
| `allow_hooks` | `false` | Reserved. Nothing uses it |
| `hooks_remote_managed` | `false` | Reserved. Nothing uses it |
| `allow_guest_inventory` | `true` | Proxmox VE nodes only. Lets the agent send PatchMon the list of virtual machines and containers on the node. It is `true` in `full` mode even when the key is not in the file, which includes every node whose agent was installed before this key existed. In `security-only` and `report-only` mode it must be written as `true`. See [Guest list of a Proxmox VE node](#agent-privilege-separation) |
| `allow_guest_snapshots` | `false` | Proxmox VE nodes only. Lets PatchMon check guests on this node, read the one-time value that verifies a link, and take and delete its own snapshots. It never rolls a guest back. It must be written as `true` in every mode, and `report-only` refuses it even then. When it is off, PatchMon cannot delete the snapshots it already took either. See "Snapshot before Patching" in the Admin Guide |
| `guest_snapshot_max_used_percent` | `85` | Proxmox VE nodes only. No snapshot is taken when the storage is this full or fuller. A whole number from 50 to 95; with any other value the whole file is treated as `report-only`. For LVM-thin it applies to data and metadata |
| `revocation_url` | empty | An `https://` URL the helper checks, at most once every 6 hours, for a signed list of key revocations and endorsements (see [Signing key revocation](#agent-privilege-separation)). Empty turns this off; there is no default URL |

If the file is missing, these defaults apply, and a file written by an older installer that lacks the newer keys gets their defaults. On macOS, installing the agent's service (by `PatchMonAgent.pkg`, the install script, or `sudo patchmon-agent service install`) on a Mac with no `policy.yaml` writes one containing only `macos_mas_drop_root: true` and `macos_appstore_install: true` (root:wheel, `0644`), so a new Mac install has both on and every other key at the default above; an existing file is never changed. The agent reports the effective values to PatchMon on every check-in, so the host page shows what the host allows. PatchMon cannot change any of these keys; you change them by editing the file on the host. These keys, except `allow_docker_socket`, also apply to hosts whose agent runs as root (FreeBSD, macOS, `run_as_root`), where the agent checks the same file itself. On Windows the file is `%ProgramData%\PatchMon\policy.yaml`, and PatchMon reboots the host with `shutdown /r /t <delay>`. Cancelling a pending reboot from PatchMon on Windows runs `shutdown /a`, which cancels any shutdown pending on the host, including one started outside PatchMon.

To set these keys at install time, pass `PATCHMON_ALLOW_REBOOT`, `PATCHMON_ALLOW_PACKAGE_CLEANUP`, `PATCHMON_ALLOW_PACKAGE_PURGE`, `PATCHMON_ALLOW_HOOKS`, `PATCHMON_HOOKS_REMOTE_MANAGED` or `PATCHMON_ALLOW_DOCKER` as `0` or `1` to the install script, for example `curl -s <install URL> | sudo PATCHMON_ALLOW_REBOOT=0 sh`. The script writes the value into `policy.yaml`, creating it when needed, and leaves keys you did not pass alone. Any other value stops the install. The script reads them on Linux, FreeBSD and macOS. The **Add Host** wizard's install command always passes `PATCHMON_ALLOW_REBOOT` (`1` or `0`). On a host whose agent is running and connecting, running the command again changes nothing, not even with `--force`: to allow or block reboots there, edit `policy.yaml` as root. Only when the installer installs again, for example because the agent's service had stopped, does this command overwrite an `allow_reboot` set by hand. The command on the host's own page does not pass the flag. If a key you pass is written in a form the script cannot change safely, such as a one-line flow mapping (`{allow_reboot: true}`), the install stops and names the line; edit it by hand and run the script again. It also stops, before it has changed anything, when `policy.yaml` is a symlink, does not belong to root, can be written to by group or others, or has a second hard link in a folder others can write to: check its settings, replace it with the command in step 9 of [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0), and run the script again.

On a host where the agent runs as root (FreeBSD, macOS, and Linux with `run_as_root`), passing any of these flags creates `policy.yaml` if it does not exist yet, and the keys that apply to every agent when the file exists then take effect with their defaults: `allow_compliance` and `allow_remediation` stay allowed, `allow_remote_scap_fetch` is off, and the package cleanup rules apply. Without a file those agents enforce none of them. `allow_docker_socket` only governs the privileged helper, so it changes nothing for an agent that runs as root.

`PATCHMON_ALLOW_DOCKER=1` writes `allow_docker_socket: true`, which permits Docker on the host: where the agent runs as `patchmon`, it adds itself to the `docker` group when it starts. It does not turn the Docker integration on. Do that for the host in PatchMon; the agent starts collecting Docker data without a restart.

To allow Docker on a host that is already installed, run:

```bash
sudo sh -c 'cd /etc/patchmon && [ -n "$(find . -prune -type d -user 0 \( ! -perm -020 ! -perm -002 -o -perm -1000 \))" ] || { echo "Nothing was changed: other accounts can replace files in /etc/patchmon, or it does not exist." >&2; exit 1; }; if [ -e policy.yaml ] || [ -L policy.yaml ]; then old=policy.yaml; [ -n "$(find policy.yaml -prune -type f -user 0 -links 1 ! -perm -020 ! -perm -002)" ] || { echo "Nothing was changed: /etc/patchmon/policy.yaml is not a plain file that only root can write." >&2; exit 1; }; else old=/dev/null; fi && d=$(mktemp -d .policy.XXXXXX) && sed "/^allow_docker_socket:/d" "$old" > "$d/policy.yaml" && printf "\nallow_docker_socket: true\n" >> "$d/policy.yaml" && chmod 0644 "$d/policy.yaml" && mv "$d/policy.yaml" policy.yaml && rmdir "$d"'
```

Within a minute the agent sees the change, the helper adds `patchmon` to the `docker` group, and the agent restarts itself to pick up the group. If the Docker integration is not on for the host yet, turn it on in PatchMon.

The command keeps the other settings in the file, and you can run it twice. If the file is not a plain file that only root can write, it changes nothing and says so. Then check the settings in the file, replace it with the command in step 9 of [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0), and run this one again. If it says that other accounts can replace files in the folder, run `sudo chown root /etc/patchmon && sudo chmod o-w,+t /etc/patchmon`. A file or link that somebody put there stays, so replace the file with the command in step 9 of [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0), check its settings, and run this command again. It expects one setting per line, as PatchMon writes them: edit a file in another form, such as `{allow_reboot: true}`, by hand. Do the same if it has `---` below the first setting, or line ends other than the usual Linux ones, for example from Windows. After editing the file by hand, check it with `sudo cat /etc/patchmon/policy.yaml`: no setting may appear twice.

A file that is not owned by root, can be written by anyone else, is a symlink, or does not parse is treated as `report-only`. So is a file with a second hard link, but only when somebody other than root can write to `/etc/patchmon` or a folder above it. `harden` will not convert the host until the file is fixed. On Windows the same goes for a file that anyone other than SYSTEM and Administrators can open, and for a data directory an older installer created. Patch runs on such a host end as failed, with a message that names the file, the reason and the fix.

**Guest list of a Proxmox VE node**

With server and agent 2.2.0 or later, the agent on a Proxmox VE node sends PatchMon the list of guests on that node, when it connects and every 15 minutes. PatchMon uses it to show which hypervisor a host runs on. For each guest it sends the ID, name, type, state, hardware UUID, MAC addresses and the ID Proxmox gives the guest internally. It does not send disks, notes, tags, IP addresses or other settings, and it leaves templates out.

**The list is on by default, and everyone who can view hosts in PatchMon sees the names of all guests on the node**, including guests that have no PatchMon agent. To turn it off, set this as root in `/etc/patchmon/policy.yaml` on the node:

```yaml
allow_guest_inventory: false
```

PatchMon deletes the stored list at the agent's next report, within 15 minutes. The node still sends its name, its Proxmox version, whether it is in a cluster, the cluster's name and a fingerprint of the cluster's CA certificate.

If the cluster has no quorum, or any part of the list cannot be read, the agent sends nothing. PatchMon keeps the last list for 7 days and then deletes it. The agent's log then has a warning that starts with `guest inventory: not sent`.

One node can have 10,000 MAC addresses, and all nodes together 20,000 guests with 100,000 MAC addresses. When there is no room, guests that PatchMon already has stay, and new ones wait. The node's **Guests** tab says how many were left out, and the server's log has a warning.

**Keeping the agent running as root**

- Before installing, pass `PATCHMON_RUN_AS_ROOT=1` to the install script, for example `curl -s <install URL> | sudo PATCHMON_RUN_AS_ROOT=1 sh`. The script writes `run_as_root: true` to `policy.yaml`.
- Before upgrading an existing host, create `/etc/patchmon/policy.yaml` owned by root with `run_as_root: true`.

Setting `run_as_root: true` on a host that is already converted does not change it back. To return a converted host to a root agent, re-run its install command with `PATCHMON_RUN_AS_ROOT=1`, for example `curl -s <install URL> | sudo PATCHMON_RUN_AS_ROOT=1 sh`. This works with the per-host install command and the auto-enrolment command, and also on a host whose agent is working: the script reinstalls the agent with the host's existing credentials, sets `run_as_root: true`, hands `/etc/patchmon` and the agent's state back to root, and stops and disables the `patchmon-helper` service (and on systemd its socket). The signing key state in `/var/lib/patchmon-helper` is kept, so revocations stay in force. The previous `config.yml` and `credentials.yml` are kept as `.backup.<timestamp>` files in `/etc/patchmon`; a fresh `config.yml` is written, so copy across any settings you had changed in it. The Proxmox auto-enrolment script skips containers that are already enrolled, so run the install command inside the container instead.

If the service manager starts the agent as root on a converted host (for example because the unit file was replaced), the agent converts the host back. If that conversion fails, the agent logs the reason and exits with status 78 rather than running as root, and keeps refusing on every later start until the cause is fixed. systemd does not restart it (`RestartPreventExitStatus=78`); on OpenRC, `supervise-daemon` stops after `respawn_max=5` attempts within `respawn_period=60` seconds. Fix the cause shown in the service log (`journalctl -u patchmon-agent` on systemd) and restart the service with `sudo systemctl restart patchmon-agent` or `sudo rc-service patchmon-agent restart`.

Conversion also checks the user systemd actually runs the agent as. A drop-in under `/etc/systemd/system/patchmon-agent.service.d/` that sets `User=root`, or that gives an `ExecStart=` (or any other `Exec` line) a `+`, `!` or `!!` prefix, which runs that command as root, stops the conversion and leaves the previous unit in place. Remove that drop-in, or set `run_as_root: true` if the agent should run as root.

**Signed updates**

The agent only installs updates that carry a valid release signature, on Linux, FreeBSD, Windows and macOS, whether it runs as `patchmon` or as root. A macOS agent also checks Apple's code signature on the download, as before. The PatchMon server serves the signature with each agent binary: `<binary>.sig` next to it, or, when that file is missing or belongs to another binary, the one built into the published server for the agents of its own release. When the server offers no signature, the agent does not download the update at all and logs this once for that version. Otherwise the agent checks the signature against the release keys built into it, and the binary's SHA-256, operating system and architecture, before it writes the download to disk or runs it. The helper then checks all of that again, refuses a version older than the one running, and checks that the new binary reports the signed version before it replaces the old one. An agent running as root makes the same checks itself, against the revocations and endorsements it has stored, and refuses an update whose binary does not report the signed version. An older PatchMon server that sends no signatures cannot update these agents: they keep their current version and log why once per version, so upgrade the server first. Signatures are bound to the PatchMon edition, so a signature made for another edition is never accepted. Builds from `main` and pull request previews are signed with two further keys, one each, that release agents never trust; a `main` build does not trust preview signatures either. A test image therefore cannot update a production agent. An update without a valid signature is refused, and the agent keeps running its current version.

**Signed SCAP content**

On a converted host, the helper only scans or remediates with SCAP content it can trust:

- content the PatchMon server supplied, which must carry a valid signature made with the same release keys. The helper installs it into `/usr/local/share/patchmon/ssg/`, records its SHA-256 in a file only root can read, and checks that hash again before every use; or
- content a distribution package installed and that the package manager reports as unmodified (`dpkg --verify` or `rpm -V`).

Anything else, such as datastreams an older agent running as root copied into `/usr/share/xml/scap/ssg/content/`, is refused. The agent then fetches signed content from the server and tries again. A server image built without signed content cannot update converted hosts' SCAP content, so their scans report that the content is not trusted.

An agent that runs as root checks new content from the server in the same way before it puts it in place: the signature, the file name, the version, that it is not older than what is installed, and the checksum. It installs the content into `/usr/local/share/patchmon/ssg/` and uses it before the distribution's own. If a check fails, or the server sends no signature, the update is reported as failed and nothing on the host changes. Unlike a converted host, it still scans and remediates with content that was on the host before.

**How releases are signed**

The release signing key is never stored on GitHub or in CI. A release is prepared as a draft GitHub release with its notes, and its tag is pushed. A maintainer then runs the release signing tool on their own machine. The tool is installed from reviewed source and checks itself against a recorded fingerprint before it runs, and it never runs code from the release being signed: it only compiles it. It checks that the tag points at the expected commit on `main`, builds every Linux, FreeBSD, Windows and macOS agent with the Go version the source names, and checks that the release keys built into that commit are exactly the ones the maintainer has recorded. It refuses any agent that contains a development, edge or preview key. It downloads the SCAP content version pinned in the repository, checks it against both ComplianceAsCode's published checksum and the pinned checksum, refuses the download if it contains links, and signs the agents and datastreams.

The image build verifies every signature against the release keys and stops if any is missing or invalid. It pushes the image without version tags, using a registry credential held in a protected GitHub environment. Before the release is published, the tool checks that the release's files are exactly the expected set and that the agents, signatures and checksums match what it built. Only then are the image's version tags added and the release published. Every agent on the release page, macOS included, has its `.sig` file beside it. macOS agents are built and code signed with PatchMon's Apple Developer ID on GitHub; the release tool rebuilds them from the same source and signs them only when, apart from Apple's code signature and the recorded size of the read-only segment that holds it, they are byte for byte its own build, and when that code signature names PatchMon's Apple team, uses the hardened runtime and grants no entitlements.

The release repository restricts who can create or change release tags, and the image push needs a maintainer's approval.

**Signing key revocation**

Agents trust the release keys built into them. An offline root key, kept on an encrypted drive and never on a build machine, can sign a short list that endorses a new release key or revokes one. The PatchMon server ships the latest list in its image and passes it to agents; the privileged helper checks it against the root keys built into the agent and keeps what it accepts in `/var/lib/patchmon-helper/`, which only root can read. An agent that runs as root checks and keeps the list itself: in the same directory on Linux, in `/etc/patchmon/keys/` on FreeBSD and macOS, and in `C:\ProgramData\PatchMon\keys\` on Windows, which only SYSTEM and Administrators can open. On Windows the agent only uses a `keys` folder it created itself; any other is moved aside or deleted, and the agent starts again from the list built into it. The installer treats `C:\ProgramData\PatchMon` the same way: on a first install, or if the folder is a link, is not owned by SYSTEM or Administrators, or was created by an installer older than this release, it moves the existing folder aside to `C:\ProgramData\PatchMon.untrusted-<id>` and creates a new one. Nothing is copied from the old folder: the configuration and the credentials are written from the install command, and the agent picks up its integration and schedule settings from the server when it starts. For that case, run the install command from PatchMon; if the installer has no credentials to write, it stops without changing anything. On an upgrade, anything inside the folder that SYSTEM or Administrators do not own is moved aside rather than taken over. The installer stops the PatchMon Agent service before it does any of this; if it reports that it could not move or create the folder, a process (possibly another local account's) is holding or recreating it: end that process and run the installer again. Uninstalling removes the service, so installing again counts as a first install: the previous configuration and key state are moved aside, the configuration is written again from the install command, and the agent starts from the list built into it until the server sends the next one. The next install deletes that copy if only SYSTEM and Administrators can change it, but keeps it while it holds a `policy.yaml` and the host has none; anything else it lists for you to check and delete. A list older than the one already accepted is refused, and a revoked key stays revoked: anything signed with it, an agent update or SCAP content, is refused at any version. The server only passes the list on and cannot create or alter one.

Each list carries everything in the lists before it, so a host that only ever receives the latest one still gets every revocation. Each agent release also has the list that was current when it was built compiled in, so a newly installed host, or one whose key state was reset, starts with every revocation made before that release, and an older list cannot be replayed to it. Lists for release agents and lists for test builds are signed separately and numbered separately, so one can never replace the other. Agents running a release build never trust a test-build key and refuse every test-build list. If the helper ever receives two different lists with the same number, it refuses the second and logs an error rather than ignoring it. When the installed agent's built-in list is newer than what the helper holds, the helper saves it, so installing an older agent release later keeps those revocations.

If you set `revocation_url` in `policy.yaml`, the helper also fetches the list from that HTTPS address, at most once every 6 hours. On systemd hosts the helper only runs while the agent needs it, so the check happens the next time it runs after 6 hours have passed. An agent that runs as root has no helper and does not fetch this address. A redirect to a non-HTTPS address is refused. If a fetch fails, the helper does not retry early: it tries again once the next 6 hours have passed. A host learns of a revocation only through the server, this address, or a newer agent release. A host that installed an update signed with a key before that key was revoked must be reinstalled with the install script.

If the helper reports that its key state cannot be trusted, it refuses agent updates and SCAP content until that is fixed. As root, either make `/var/lib/patchmon-helper` owned by root with mode `0700` and `keys.state` owned by root with mode `0600`, or delete `keys.state`, then restart the helper (`sudo systemctl restart patchmon-helper.socket`, or `sudo rc-service patchmon-helper restart` on OpenRC). After deleting it, the revocations built into the installed agent apply straight away, and the next list the server sends restores anything newer. If the error says the list built into the agent differs from the one this host already accepted with the same number, either install a newer agent release or delete `keys.state` as above. Where the agent runs as root, the same error refuses its updates: fix the directory for that operating system the same way and restart the agent service. On Windows the agent replaces a `keys` folder it did not create by itself, so this error there means it could not check or replace the folder, or that `keys.state` is not owned by SYSTEM or Administrators or grants access to anyone else. Delete `C:\ProgramData\PatchMon\keys\keys.state` as an administrator and restart the PatchMon Agent service. If the agent service does not start and its log says the data directory is untrusted, `C:\ProgramData\PatchMon` is a link or is owned by another account: run the installer again, which moves it aside and creates a new one. If the log warns that the data directory has no integrity label, the folder was created by an older installer; the agent keeps running, and running the install command again rebuilds it. If the host has a `policy.yaml`, save it first: see [Windows hosts with a `policy.yaml`](#windows-policy-file). Uninstalling with `-RemoveConfig` deletes `C:\ProgramData\PatchMon` only where SYSTEM and Administrators alone can change it, removes links without following them, and lists anything it left for you to check and delete. It keeps any folder inside that another account can change, with everything in it; a file another account owns inside a folder it deletes is deleted with that folder. Anything inside `C:\ProgramData\PatchMon` that an install moved aside because SYSTEM or Administrators do not own it is listed again by every later install until you delete it.

Removing the agent keeps `/var/lib/patchmon-helper`, so a reinstalled agent keeps the revocations it had already accepted. If the host itself was compromised, delete that directory before reinstalling: its contents can no longer be trusted, and the server's list restores them.

**Release key rotation**

The release public keys are built into the agent, and the root key can endorse new ones. To rotate:

1. Generate the new key pair on the signing machine and add its public key to the agent's list of production keys.
2. Sign a key list with the root key that endorses the new key, and ship it with the release that is signed with the new key. Agents that already run an older release accept the new key once their helper has the list.
3. Without that list, an agent cannot verify an update signed only with the new key. Update it by re-running the install script.

**Docker registry logins**

The agent running as `patchmon` cannot read `/root/.docker/config.json`. To check private registries, put a login file the `patchmon` user can read in a directory outside `/home` and `/root`, then set `DOCKER_CONFIG` for the agent with `sudo systemctl edit patchmon-agent` (add `Environment=DOCKER_CONFIG=<directory>` under `[Service]`). Otherwise those images report **Unknown**.

**Troubleshooting**

```bash
sudo patchmon-agent harden --status          # user, policy, marker, and who the agent runs as
journalctl -u patchmon-helper                # helper requests and results (systemd)
sudo tail -f /var/log/patchmon-helper.log    # helper requests and results (OpenRC)
systemctl status patchmon-helper.socket      # the socket systemd listens on
ls -l /run/patchmon/helper.sock              # should be srw-rw---- root patchmon
```

- **A patch run fails with "privileged helper unavailable":** on systemd run `sudo systemctl enable --now patchmon-helper.socket`; on OpenRC run `sudo rc-service patchmon-helper restart`.
- **A request is refused by host policy:** the message names the `policy.yaml` key or mode. Change the file as root; no restart is needed, except for `allow_docker_socket`.
- **Updates are refused:** the server has no `.sig` file for the binary, or the binary was not signed with a trusted release key. Check the agent log and, on a converted Linux host, the helper log.
- **A scan reports that the SCAP content is not trusted:** the server has no signed content for this host's datastream. Use a server image built with signed content, then trigger an SSG update from the host's Compliance tab.
- **The install script ends with "its service does not run":** it checks for up to 60 seconds that the agent's service keeps running, and prints the last log lines when it does not. Fix the cause and run the script again.
- **The install script starts an agent you had stopped:** a host counts as installed only when its agent service runs, so the install and enrolment scripts reinstall a host whose service has not run for 15 seconds. To keep an agent off, disable its service: `sudo systemctl disable --now patchmon-agent`, or on OpenRC `sudo rc-update del patchmon-agent default` and `sudo rc-service patchmon-agent stop`. Both enrolment scripts then leave the host alone and say so, as long as `patchmon-agent ping` works. If it fails, for example because the host was deleted in PatchMon, they enrol the host again and switch the agent on. The host's own install command switches the agent on again, so do not run it there. An agent that belongs to another PatchMon server is left alone as long as it can reach that server.
- **The agent's service does not start in a container (`status=226/NAMESPACE`):** the container does not let the service set up its sandbox, and an agent that never starts cannot repair itself. Run `sudo patchmon-agent harden` in the container if it has agent 2.2.0 or later (`patchmon-agent --version` shows it). Otherwise run PatchMon's enrolment script again: it reinstalls the agent with the credentials it already has. Both bring the agent back, with the smaller sandbox described above.
- **The agent still runs as root after an upgrade:** check the agent log for a `harden` message, fix the cause and run `sudo patchmon-agent harden`.

### Table of Contents

- [Agent Privilege Separation (Linux)](#agent-privilege-separation)
- [CLI Command Reference](#cli-command-reference)
- [Service Management](#service-management)
- [Viewing Logs](#viewing-logs)
- [Testing and Diagnostics](#testing-and-diagnostics)
- [Manual Reporting](#manual-reporting)
- [Configuration Management](#configuration-management)
- [Agent Updates](#agent-updates)
- [Agent Removal](#agent-removal)
- [Common Troubleshooting](#common-troubleshooting)
- [Architecture and Supported Platforms](#architecture-and-supported-platforms)

### CLI Command Reference

All commands must be run with elevated privileges:

- **Linux / FreeBSD**: run as `root` or with `sudo`. The agent refuses to run as any other user, except the `patchmon` user it runs as on a converted Linux host.
- **Windows**: run from an elevated PowerShell or `cmd` prompt (Run as Administrator). The agent requires Administrator rights to read installed-package inventory and manage its own service.

#### Quick Reference

```
patchmon-agent [command] [flags]
```

| Command | Description | Requires Root |
|---------|-------------|:---:|
| `serve` | Run the agent as a long-lived service (primary mode) | Yes, but refused as root where the agent runs as `patchmon` |
| `report` | Collect and send a one-off system/package report | Yes |
| `report --json` | Output the report payload as JSON to stdout (does not send) | Yes |
| `ping` | Test connectivity and validate API credentials | Yes |
| `diagnostics` | Show comprehensive system and agent diagnostics | Yes |
| `config show` | Display current configuration and credential status | Yes |
| `config set-api` | Configure API credentials and server URL | Yes |
| `config sync-host-id` | Replace `host_id` in `config.yml` with the server's value (2.1.4+) | Yes |
| `check-version` | Check if an agent update is available | Yes, but refused as root where the agent runs as `patchmon` |
| `update-agent` | Download and install the latest agent version | Yes, but refused as root where the agent runs as `patchmon` |
| `harden` | Run the agent as the `patchmon` user with a root helper (Linux with systemd or OpenRC only). `--no-restart` leaves the agent's service running as it is until you restart it. See [Agent privilege separation](#agent-privilege-separation) | Yes |
| `harden --status` | Show what is in place and change nothing | Yes |
| `vuln-scan` | Collect the inventory for CVE scanning and send it to the server (PatchMon PRO, Linux and macOS) | Yes |
| `vuln-scan --print` | Print that inventory as JSON instead of sending it | Yes |
| `enroll` | Enrol this Mac and write `config.yml` and `credentials.yml` (macOS only). While [enrolment is locked](#macos-enrolment-lock), only the server named in the profile is accepted | Yes |
| `service install` / `service uninstall` | Install and start, or stop and remove, the launchd service (macOS only). `service uninstall` is refused while enrolment is locked | Yes |
| `service status` | Print the launchd service state as JSON, including `enrolment_locked` (macOS only) | No |
| `licences` | Print the licences of the agent and of the third-party software in it | No |
| `--version` | Print the agent version. A flag, not a subcommand | No |

On Linux with systemd or OpenRC the agent runs as the user `patchmon` by default. On such a host `serve`, `check-version` and `update-agent` stop with "this host runs the PatchMon agent as the patchmon user, so this command is refused as root". Restart the service instead of running `serve`, and use **Force Agent Version Upgrade** on the host page to update.

`enroll` reads secrets from standard input, never from arguments. It takes exactly one of `--bootstrap-token-stdin` (with `--url`), `--auto-enroll-key <key> --auto-enroll-secret-stdin` (with `--url`), `--enrollment-code-stdin` (a code from the PatchMon UI) or `--from-managed-prefs` (the MDM profile). It refuses to replace existing credentials unless you pass `--force`, and restarts the service afterwards unless you pass `--no-restart`. `--skip-ssl-verify` turns certificate checking off, `--install-mac-tools` lets the agent install Homebrew if it is missing, and `--friendly-name <name>` sets the host's name in PatchMon when you enrol with an auto-enrolment token or the MDM profile (default: the hostname). For example:

```bash
pbpaste | sudo /usr/local/libexec/patchmon/patchmon-agent enroll --enrollment-code-stdin
```

#### Global Flags

These flags can be used with any command:

| Flag | Default | Description |
|------|---------|-------------|
| `--config <path>` | `/etc/patchmon/config.yml` | Path to the configuration file |
| `--log-level <level>` | `info` | Override log level (`debug`, `info`, `warn`, `error`) |
| `--version` | | Print the agent version and exit |
| `--help` | | Show help for any command |

---

#### `serve`: Run as a Service

This is the primary operating mode. It is what the systemd/OpenRC service unit executes. When started, it:

1. Loads configuration and credentials from `/etc/patchmon/`
2. Sends a startup ping to the PatchMon server
3. Establishes a persistent WebSocket connection (real-time commands)
4. Sends an initial system report in the background
5. Starts periodic reporting on the configured interval (default: 60 minutes)
6. Syncs integration status and update interval from the server
7. Listens for server-initiated commands (report now, update, compliance scan, etc.)

You do not run `serve` yourself: the system service does. To see what the agent does in detail, raise its log level and watch its log file:

```bash
# Set log_level: "debug" in /etc/patchmon/config.yml, then:
sudo systemctl restart patchmon-agent        # OpenRC: sudo rc-service patchmon-agent restart
sudo tail -f /etc/patchmon/logs/patchmon-agent.log
# Set log_level back to "info" and restart when you are done
```

---

#### `report`: Send a One-Off Report

```bash
sudo patchmon-agent report
```

Collects system information, installed packages, repository data, hardware info, network details, and integration data (Docker containers, compliance scans), then sends everything to the PatchMon server.

After sending the report, the agent also:
- Checks for available agent updates and applies them if auto-update is enabled
- Collects and sends integration data (Docker, compliance) separately

**Output:**

The command logs its progress to the configured log file. To see output directly, run with `--log-level debug` or check the log file.

##### `report --json`: Output Report as JSON

```bash
sudo patchmon-agent report --json
```

Collects the same system and package data but **outputs the full JSON payload to stdout** instead of sending it to the server. Useful for:

- **Debugging**: see exactly what data the agent would send
- **Validation**: verify package detection is correct
- **Integration**: pipe JSON to other tools for analysis

**Example: inspect the report payload:**

```bash
sudo patchmon-agent report --json | jq .
```

**Example: check which packages need updates:**

```bash
sudo patchmon-agent report --json | jq '[.packages[] | select(.needsUpdate == true)] | length'
```

**Example: save a snapshot for later comparison:**

```bash
sudo patchmon-agent report --json > /tmp/patchmon-report-$(date +%Y%m%d).json
```

> **Note:** The `--json` flag does **not** send data to the server and does **not** require valid API credentials. It only requires root access to read system package information.

---

#### `ping`: Test Connectivity

```bash
sudo patchmon-agent ping
```

Tests two things:
1. **Network connectivity**: can the agent reach the PatchMon server?
2. **API credentials**: are the `api_id` and `api_key` valid?

**Success output:**

```
✅ API credentials are valid
✅ Connectivity test successful
```

**Failure output example:**

```
Error: connectivity test failed: server returned 401
```

Use this command immediately after installation or whenever you suspect credential or network issues.

---

#### `diagnostics`: Full System Diagnostics

```bash
sudo patchmon-agent diagnostics
```

Displays a comprehensive diagnostic report covering:

| Section | Details |
|---------|---------|
| **System Information** | OS type/version, architecture, kernel version, hostname, machine ID |
| **Agent Information** | Agent version, config version, host ID, config file path, credentials file path, log file path, log level |
| **Configuration Status** | Whether config and credentials files exist (✅/❌) |
| **Host Policy** | The `policy.yaml` in use, its mode, and whether it allows patch runs. When it does not, or when the agent does not trust the file, the reason and the fix (agent 2.2.0 and later) |
| **Network Connectivity** | Server URL, TCP reachability test, API credential validation |
| **Recent Logs** | Last 10 log entries from the agent log file |

**Example output:**

```
PatchMon Agent Diagnostics v1.5.0

System Information:
  OS: ubuntu 22.04
  Architecture: amd64
  Kernel: 5.15.0-91-generic
  Hostname: webserver-01
  Machine ID: a1b2c3d4e5f6...

Agent Information:
  Version: 2.1.4
  Config Version: 2.1.4
  Host ID: 3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41
  Config File: /etc/patchmon/config.yml
  Credentials File: /etc/patchmon/credentials.yml
  Log File: /etc/patchmon/logs/patchmon-agent.log
  Log Level: info

Configuration Status:
  ✅ Config file exists
  ✅ Credentials file exists

Network Connectivity & API Credentials:
  Server URL: https://patchmon.example.com
  ✅ Server is reachable
  ✅ API is reachable and credentials are valid

Last 10 log entries:
  2026-02-12T10:30:00 level=info msg="Report sent successfully"
  ...
```

This is the best single command for troubleshooting agent issues.

---

#### `config show`: View Current Configuration

```bash
sudo patchmon-agent config show
```

Displays the current configuration values and credential status:

```
Configuration:
  Server: https://patchmon.example.com
  Agent Version: 2.1.4
  Config Version: 2.1.4
  Host ID: 3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41
  Config File: /etc/patchmon/config.yml
  Credentials File: /etc/patchmon/credentials.yml
  Log File: /etc/patchmon/logs/patchmon-agent.log
  Log Level: info

Docker Update Check:
  Enabled: true (requires integrations.docker)
  Interval: 6 hours

Package Upgrades:
  Method: Full upgrade (dist-upgrade), because this is a Proxmox VE host
  Detected on this host, not a setting

Credentials:
  API ID: patchmon_a1b2c3d4
  API Key: Set ✅
```

`Package Upgrades` appears on apt hosts other than Univention Corporate Server, from agent 2.2.0. Hosts that are not Proxmox show `Standard upgrade (upgrade --with-new-pkgs). Patch all never removes packages`.

> **Security:** The API key is never shown. The output only confirms whether it is set.

`Config Version` and `Host ID` show `(none)` when `config.yml` does not have them yet.

---

#### `config set-api`: Configure Credentials

```bash
sudo patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL> [--host-id <HOST_ID>]
```

Sets up the agent's API credentials and server URL. This command:

1. Validates the inputs (non-empty, valid URL format, and a valid host ID if `--host-id` is given)
2. Saves the server URL to `/etc/patchmon/config.yml`
3. Sets `host_id` in `config.yml` (see below)
4. Saves the credentials to `/etc/patchmon/credentials.yml` (with `600` permissions)
5. Runs an automatic connectivity test (`ping`), and records the server's host ID if `config.yml` has none

How `host_id` is handled (agent 2.1.4 and later):

| You run | Result |
|---------|--------|
| `set-api` with `--host-id <HOST_ID>` | `host_id` is set to that value |
| `set-api` with the same API ID as before | `host_id` is kept |
| `set-api` with a different API ID | `host_id` is cleared, then learned again from the server by the connectivity test |

Switching to another API ID is a deliberate change of identity, which is why the old `host_id` is not kept.

**Example:**

```bash
sudo patchmon-agent config set-api \
  patchmon_a1b2c3d4 \
  abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890 \
  https://patchmon.example.com
```

> **Note:** This command is primarily useful for manual installations or credential rotation. The standard install script sets credentials automatically.

---

#### `config sync-host-id`: Adopt the Server's Host ID

```bash
sudo patchmon-agent config sync-host-id
```

Asks the PatchMon server which host the current credentials belong to and writes that host ID to `config.yml` as `host_id`, replacing any different value already there. It prints the old and new values, or `host_id is already <id>` when nothing changed.

The agent never replaces a non-empty `host_id` on its own. Use this command to resolve a [Host ID mismatch](#host-id-mismatch) once you have confirmed the credentials on this machine are the right ones. It needs a PatchMon 2.1.4 or later server; an older server does not return a host ID, and the command exits with an error without changing anything.

---

#### `check-version`: Check for Updates

```bash
# Where the agent runs as root (FreeBSD, cron installs, run_as_root: true)
sudo patchmon-agent check-version
```

Queries the PatchMon server to see if a newer agent version is available.

**Output when up to date:**

```
Agent is up to date (version 1.5.0)
```

**Output when update is available:**

```
Agent update available!
  Current version: 1.4.0
  Latest version: 1.5.0

To update, run: patchmon-agent update-agent
```

**Output when auto-update is disabled on the server:**

```
Current version: 1.4.0
Latest version: 1.5.0
Status: Auto-update is disabled in server settings

To update manually, run: patchmon-agent update-agent
```

---

#### `update-agent`: Update to Latest Version

```bash
# Where the agent runs as root (FreeBSD, cron installs, run_as_root: true)
sudo patchmon-agent update-agent
```

Downloads the latest agent binary from the PatchMon server and performs an in-place update. The process:

1. Checks for recent updates (prevents update loops within 5 minutes)
2. Queries the server for the latest version
3. Downloads the new binary
4. **Verifies binary integrity** via SHA-256 hash comparison (mandatory)
5. Creates a timestamped backup of the current binary (e.g., `patchmon-agent.backup.20260212_143000`)
6. Writes the new binary to a temporary file and validates it
7. Atomically replaces the current binary
8. Cleans up old backups (keeps the last 3)
9. Restarts the service (systemd or OpenRC) via a helper script

When the agent runs as `patchmon`, steps 5 to 9 are done by the privileged helper, and the update must also carry a valid release signature. See [Agent privilege separation](#agent-privilege-separation).

**Security features:**
- Binary hash verification is **mandatory**: the agent refuses to update if the server does not provide a hash
- Hash mismatch (possible tampering) blocks the update
- `skip_ssl_verify` also applies to update downloads. The update still needs a valid release signature and a matching SHA-256
- Backup files use `0700` permissions (owner-only)

> **Note:** In normal operation, the agent auto-updates when the server signals a new version. You only need to run `update-agent` manually when auto-update is disabled or if you want to force an immediate update.

##### Windows: Agents Stuck on 2.0.2

On Windows the running `patchmon-agent.exe` is locked by the Service Control Manager, so it cannot be overwritten in place. Agents on 2.1.0 and later handle this by delegating the replacement and the service restart to a detached helper, and self-update works normally.

Agents on 2.0.2 and earlier do not have that helper. Because the agent performing the update is the old binary itself, it cannot upgrade itself and keeps failing with:

```
Error: failed to replace executable (permission denied): rename
C:\Program Files\PatchMon\patchmon-agent.exe.new ->
C:\Program Files\PatchMon\patchmon-agent.exe: Access is denied.
```

Upgrading a newer server does not clear this, because the fix lives in the agent binary that cannot be installed. Replace the binary once by hand and self-update works from then on:

```powershell
# 1. Stop the service
Stop-Service PatchMonAgent

# 2. Replace C:\Program Files\PatchMon\patchmon-agent.exe with the current
#    Windows agent (amd64 or arm64 to match the host), keeping the same filename

# 3. Start the service
Start-Service PatchMonAgent

# 4. Confirm the new version
& 'C:\Program Files\PatchMon\patchmon-agent.exe' --version
```

Configuration and credentials live in `C:\ProgramData\PatchMon\`, not alongside the binary, so the host keeps its identity and does not need re-enrolling.

---

#### `--version`: Print Version

```bash
patchmon-agent --version
```

Prints the agent version:

```
patchmon-agent version 2.0.2
```

There is no `version` subcommand. `patchmon-agent version` returns `Error: unknown command "version"`.

This does not require root access.

### Service Management

The PatchMon agent runs as a system service managed by **systemd** (most Linux distributions) or **OpenRC** (Alpine Linux). In environments where neither is available, a **crontab** fallback is used.

#### Systemd (Ubuntu, Debian, CentOS, RHEL, Rocky, Alma, Fedora, etc.)

##### Service File Location

```
/etc/systemd/system/patchmon-agent.service
```

##### Service File Contents

The installer creates this unit file automatically. On a converted host, `patchmon-agent harden` replaces it with a unit that runs the agent as `patchmon` with systemd sandboxing; see [Agent privilege separation](#agent-privilege-separation). The unit below is what a host keeps with `run_as_root: true`:

```ini
[Unit]
Description=PatchMon Agent Service
After=network.target
Wants=network.target

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/patchmon-agent serve
Restart=always
RestartSec=10
RestartPreventExitStatus=78
WorkingDirectory=/etc/patchmon

# Logging
StandardOutput=journal
StandardError=journal
SyslogIdentifier=patchmon-agent

[Install]
WantedBy=multi-user.target
```

**Key properties:**
- `Restart=always`: the service automatically restarts if it crashes or is killed
- `RestartSec=10`: waits 10 seconds before restarting (prevents rapid restart loops)
- `After=network.target`: ensures the network is up before starting
- The agent writes its messages to its own log file. The systemd journal shows only when the service starts and stops, and why it exited

##### Common systemd Commands

```bash
# Check if the agent is running
sudo systemctl status patchmon-agent

# Start the agent
sudo systemctl start patchmon-agent

# Stop the agent
sudo systemctl stop patchmon-agent

# Restart the agent (e.g., after config changes)
sudo systemctl restart patchmon-agent

# Enable auto-start on boot
sudo systemctl enable patchmon-agent

# Disable auto-start on boot
sudo systemctl disable patchmon-agent

# Check if enabled
sudo systemctl is-enabled patchmon-agent

# Check if active
sudo systemctl is-active patchmon-agent

# Reload systemd after editing the service file manually
sudo systemctl daemon-reload
```

Where the agent runs as root, do not stop or restart its service while a patch run is at work on the host: systemd then ends everything the agent has started, and a package can be left half installed. Restarts that PatchMon starts itself wait for the run.

##### Reading the Agent's Log

```bash
# Follow the log
sudo tail -f /etc/patchmon/logs/patchmon-agent.log

# Show the last 50 lines
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log

# Show only warnings and errors
sudo grep -E 'level=(warning|error|fatal)' /etc/patchmon/logs/patchmon-agent.log

# Service starts, stops and exit errors (systemd journal)
sudo journalctl -u patchmon-agent -n 50 --no-pager
```

---

#### OpenRC (Alpine Linux)

##### Service File Location

```
/etc/init.d/patchmon-agent
```

##### Service File Contents

On a converted host the script runs the agent as `command_user="patchmon:patchmon"` and needs the `patchmon-helper` service; see [Agent privilege separation](#agent-privilege-separation). A host with `run_as_root: true` keeps:

```sh
#!/sbin/openrc-run

name="patchmon-agent"
description="PatchMon Agent Service"
command="/usr/local/bin/patchmon-agent"
command_args="serve"
command_user="root"
pidfile="/var/run/patchmon-agent.pid"
supervisor=supervise-daemon
supervise_daemon_args="--chdir /etc/patchmon"
respawn_delay=10
respawn_max=5
respawn_period=60

depend() {
    need net
    after net
}
```

##### Common OpenRC Commands

```bash
# Check if the agent is running
sudo rc-service patchmon-agent status

# Start the agent
sudo rc-service patchmon-agent start

# Stop the agent
sudo rc-service patchmon-agent stop

# Restart the agent
sudo rc-service patchmon-agent restart

# Add to default runlevel (auto-start on boot)
sudo rc-update add patchmon-agent default

# Remove from default runlevel
sudo rc-update del patchmon-agent default

# List services in default runlevel
sudo rc-update show default
```

##### Reading Logs on Alpine/OpenRC

OpenRC does not have a journal. Logs are written only to the agent's log file:

```bash
# Follow logs in real-time
sudo tail -f /etc/patchmon/logs/patchmon-agent.log

# Show last 50 lines
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log

# Search logs for errors
sudo grep -i "error\|fail" /etc/patchmon/logs/patchmon-agent.log
```

---

#### Crontab Fallback (No Init System)

In minimal containers or environments without systemd or OpenRC, the installer sets up a crontab entry:

```cron
@reboot /usr/local/bin/patchmon-agent serve >/dev/null 2>&1
```

The agent is also started immediately in the background during installation.

Other entries in root's crontab stay as they are. If the entry cannot be added, for example because cron is not installed, the installer says that the agent will not start after a reboot. Install cron and run the installer again, or start the agent at boot another way.

##### Managing the Crontab Fallback

```bash
# Check for PatchMon crontab entries
sudo crontab -l | grep patchmon

# Stop the agent manually
sudo pkill -f 'patchmon-agent serve'

# Start the agent manually
sudo /usr/local/bin/patchmon-agent serve &

# Restart the agent
sudo pkill -f 'patchmon-agent serve' && sudo /usr/local/bin/patchmon-agent serve &
```

##### The Agent Stays Down After the Update to 2.2.0 {#agent-down-without-running-systemd}

This concerns hosts where `systemctl` is installed but systemd is not running, as in some containers. The 2.1.8 agent installs the new version, but cannot restart itself there. After the update the host stays offline in PatchMon until you start the agent once, as root:

```bash
nohup /usr/local/bin/patchmon-agent serve >/dev/null 2>&1 &
```

Later updates do not need this: from 2.2.0 on, the agent restarts itself on such hosts.

Then make sure that the agent also starts after a reboot. The 2.1.8 installer did not always add the `@reboot` entry shown above. This command, run as root, adds it if it is missing:

```bash
crontab -l 2>/dev/null | grep -q '^@reboot.*patchmon-agent serve' || (crontab -l 2>/dev/null; echo '@reboot /usr/local/bin/patchmon-agent serve >/dev/null 2>&1') | crontab -
```

The entry works only if cron is installed and running on the host. Check it with `crontab -l`.

In a container that keeps `/run` when it restarts, as Docker does by default, cron runs `@reboot` entries only the first time it starts. Start the agent from the container's own start command there.

---

#### macOS launchd {#macos-launchd}

On macOS the agent runs as a system LaunchDaemon with the label `net.patchmon.agent`. The installer writes the plist with `patchmon-agent service install`; do not edit it by hand, because the next `service install` rewrites it.

| Property | Value |
|---|---|
| Plist | `/Library/LaunchDaemons/net.patchmon.agent.plist` (`root:wheel`, `0644`) |
| Program | `/usr/local/libexec/patchmon/patchmon-agent serve` |
| `RunAtLoad` / `KeepAlive` | Both true: starts at boot and is restarted if it exits |
| `ThrottleInterval` | 10 seconds between restarts |
| Standard output and error | `/Library/Logs/PatchMon/launchd.log` |
| `AssociatedBundleIdentifiers` | `net.patchmon.agent.app`, the bundle **Login Items** associates the service with. An agent upgraded from an older version adds the key to a plist it wrote itself when the service starts; macOS reads it the next time the service is loaded, for example after a restart |

`service install` refuses to run if the binary or any directory above it is a symlink, is not owned by root, or is writable by group or others.

##### Common Commands

```bash
# Service state as JSON (installed, loaded, running, pid, last exit code, enrolment lock)
/usr/local/libexec/patchmon/patchmon-agent service status

# launchd's own view of the job
sudo launchctl print system/net.patchmon.agent

# Restart the agent
sudo launchctl kickstart -k system/net.patchmon.agent

# Stop and remove the service (the binary and config stay)
sudo /usr/local/libexec/patchmon/patchmon-agent service uninstall

# Install and start it again
sudo /usr/local/libexec/patchmon/patchmon-agent service install

# Tail the agent log
sudo tail -f /Library/Logs/PatchMon/agent.log
```

An agent that is not enrolled yet does not exit and respawn. It waits for credentials, enrolling from the MDM profile if one is present, and retries every 30 seconds at first, backing off to every 5 minutes.

On self-update the agent checks the new binary's code signature before it replaces the old one, then asks launchd to restart it. When the running agent is signed with an Apple Developer ID, the new binary must be signed by the same Apple team or the update is refused. An ad-hoc signed development build only requires a valid signature.

For the **Background Items Added** notification, see [Installing on macOS](#installing-on-macos).

---

#### Windows Service Manager

On Windows the agent runs as a native Windows Service managed by Service Control Manager (SCM). The installer registers it as `PatchMonAgent` with `StartupType=Automatic` so it starts with the OS.

A Windows update or app that goes past its own time limit can still be installing after the patch run has ended, and PatchMon then no longer holds back a reboot. Check the host before you restart it.

##### Service File Location

Windows has no service file equivalent to systemd. The service is stored in the SCM registry. Service metadata:

| Property | Value |
|---|---|
| Service name | `PatchMonAgent` |
| Display name | PatchMon Agent |
| Binary path | `"C:\Program Files\PatchMon\patchmon-agent.exe" serve` |
| Startup type | Automatic |
| Account | `LocalSystem` (default) |
| Config directory | `C:\ProgramData\PatchMon\` |
| Config file | `C:\ProgramData\PatchMon\config.yml` |
| Credentials file | `C:\ProgramData\PatchMon\credentials.yml` |
| Log file | `C:\ProgramData\PatchMon\patchmon-agent.log` |

The binary lives under `C:\Program Files\PatchMon\` and is added to the system `PATH`, so `patchmon-agent` works from any elevated PowerShell or `cmd` prompt without the full path.

##### Common Commands (run in elevated PowerShell)

```powershell
# Service status
Get-Service -Name PatchMonAgent

# Start / stop / restart
Start-Service   -Name PatchMonAgent
Stop-Service    -Name PatchMonAgent -Force
Restart-Service -Name PatchMonAgent

# Disable auto-start (still able to start manually)
Set-Service -Name PatchMonAgent -StartupType Manual

# Re-enable auto-start
Set-Service -Name PatchMonAgent -StartupType Automatic

# Tail the log file
Get-Content 'C:\ProgramData\PatchMon\patchmon-agent.log' -Tail 50 -Wait

# Service events (Event Viewer)
Get-WinEvent -LogName System -MaxEvents 20 |
  Where-Object { $_.ProviderName -eq 'Service Control Manager' -and $_.Message -like '*PatchMonAgent*' }
```

The agent CLI itself is also available from any elevated prompt (since the install path is in `PATH`):

```powershell
# Test connectivity
patchmon-agent ping

# Force a one-off report
patchmon-agent report

# Print detailed diagnostics
patchmon-agent diagnostics

# Show current config
patchmon-agent config show
```

##### Troubleshooting on Windows

- **Service won't start.** Check the latest application-log entries: `Get-WinEvent -LogName Application -MaxEvents 20 | Where-Object ProviderName -like '*PatchMon*'`. Common causes: missing `credentials.yml`, stale `skip_ssl_verify` setting after a server cert change, firewall blocking outbound 443/WSS.
- **ARM64 device showing x64 in `Get-ComputerInfo`.** If you ran an older (pre-2.0.0) installer the amd64 binary may be installed and running under x64 emulation. Re-run the latest install script; it detects `PROCESSOR_ARCHITEW6432=ARM64` and swaps in the native `patchmon-agent-windows-arm64.exe`.
- **SmartScreen / Defender blocking the `.exe`.** The binary is unsigned as of v2.0.0, so real-time protection can quarantine it or hold it open while it scans. Use `Unblock-File 'C:\Program Files\PatchMon\patchmon-agent.exe'` or authorise it via Windows Security → Virus & threat protection → Allowed threats.
- **Install fails with `Program 'patchmon-agent.exe' failed to run: Access is denied`.** Same cause as the bullet above, hit during installation rather than afterwards. Since v2.1.1 the installer clears the download marker itself, waits up to 10 seconds for a scanner to release the freshly written binary, and then prints the recovery steps rather than a bare PowerShell stack. If it still fails, work through them in order:

  ```powershell
  # 1. Was it quarantined?
  Get-MpThreat | Select-Object -Last 5

  # 2. Clear the download marker
  Unblock-File 'C:\Program Files\PatchMon\patchmon-agent.exe'

  # 3. Still blocked? Exclude the install directory, then re-run the installer
  Add-MpPreference -ExclusionPath 'C:\Program Files\PatchMon'
  ```

  You can run the install command again. If the host has a `policy.yaml`, save it first, because the installer can move the old data folder aside without bringing that file back: see [Windows hosts with a `policy.yaml`](#windows-policy-file). On a machine managed by AppLocker or WDAC, an unsigned binary in `C:\Program Files\PatchMon` may be blocked by policy instead, which no exclusion will fix; check with `Get-AppLockerPolicy -Effective -Xml`.
- **`Access is denied` on `config.yml`, `credentials.yml` or `patchmon-agent.log` after re-running the installer.** Installers from 2.1.4 to 2.1.8 left files that already existed in `C:\ProgramData\PatchMon\` with no permissions at all when run over an existing agent, so the agent could not read its config or rotate its log. Re-run the current install command from PatchMon. A folder created by one of those installers has no integrity label, so the current installer moves it aside to `C:\ProgramData\PatchMon.untrusted-<id>` and writes the configuration and credentials again from the install command. It does not put back a `policy.yaml` or settings you changed by hand in `config.yml`. If the old folder holds a `policy.yaml`, the installer names it at the end and keeps that folder: without the file PatchMon may start patch runs and reboots on the host, so read the old file, copy it to `C:\ProgramData\PatchMon\policy.yaml` as administrator if it is right, and check **Host Policy** in `patchmon-agent diagnostics`. The installer stops before changing the data folder if the command carries no API credentials. Only a folder created by the current installer is kept, and then the installer gives those files back to SYSTEM and Administrators with full control. If the agent still cannot read its files after re-running the installer, repair them by hand from an elevated PowerShell:

  ```powershell
  "config.yml", "credentials.yml", "patchmon-agent.log" | ForEach-Object { icacls "C:\ProgramData\PatchMon\$_" /reset /C }
  Restart-Service PatchMonAgent
  ```
- **Install stops after `Installing agent to ...` with `An object at the specified path C:\Users\XXXXX~1.XXX does not exist`.** Windows PowerShell 5.1 cannot delete a file through an 8.3 short `TEMP` path when the profile folder name contains a dot, such as `C:\Users\j.smith`. The current installer does not use `TEMP`: it downloads the agent to a temporary folder inside `C:\Program Files\PatchMon` and deletes it afterwards. With an older installer, set `$env:TEMP` and `$env:TMP` to the long path (`(Get-Item $env:TEMP).FullName`) in the same session, then re-run it.
- **TLS errors against the PatchMon server.** Windows 10 pre-1903 defaults to TLS 1.0/1.1. The install command turns TLS 1.2 on only when **Self-signed certificate (SSL bypass)** is ticked. Otherwise, run `[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12` in the same PowerShell window first, then the install command. For older hosts, update the .NET Framework or set the registry keys documented by Microsoft in the `SchUseStrongCrypto` KB article.

### Viewing Logs

The agent writes its messages to a log file. What the service manager records besides that depends on the platform:

| Service Manager | Service Manager's Log | Log File |
|-----------------|:-------------------:|:--------:|
| **systemd** | `journalctl -u patchmon-agent`: service start, stop and exit errors only | `/etc/patchmon/logs/patchmon-agent.log` |
| **OpenRC** | None | `/etc/patchmon/logs/patchmon-agent.log` |
| **Crontab** | None | `/etc/patchmon/logs/patchmon-agent.log` |
| **Windows SCM** | Event Viewer (Application log, source `PatchMonAgent`) for service lifecycle events | `C:\ProgramData\PatchMon\patchmon-agent.log` |
| **macOS launchd** | `/Library/Logs/PatchMon/launchd.log` (standard output and error) | `/Library/Logs/PatchMon/agent.log` |

#### Log File Details: Linux / FreeBSD

| Property | Value |
|----------|-------|
| **Location** | `/etc/patchmon/logs/patchmon-agent.log` |
| **Max size** | 10 MB per file |
| **Max backups** | 5 rotated files |
| **Max age** | 14 days |
| **Compression** | Yes (old logs compressed automatically) |
| **Rotation** | Automatic (handled by the agent, not logrotate) |

#### Log File Details: Windows

| Property | Value |
|----------|-------|
| **Location** | `C:\ProgramData\PatchMon\patchmon-agent.log` |
| **Max size** | 10 MB per file |
| **Max backups** | 5 rotated files |
| **Max age** | 14 days |
| **Compression** | Yes (old logs compressed automatically) |
| **Rotation** | Automatic (handled by the agent) |
| **Tail live** | `Get-Content 'C:\ProgramData\PatchMon\patchmon-agent.log' -Tail 50 -Wait` |

The agent uses the [lumberjack](https://github.com/natefinch/lumberjack) library for built-in log rotation. You do not need to configure logrotate separately.

#### Log Levels

Set the log level in `/etc/patchmon/config.yml` or via the `--log-level` flag:

| Level | Description | Use Case |
|-------|-------------|----------|
| `debug` | Verbose: every operation, request/response bodies, package details | Active troubleshooting |
| `info` | Normal: key events, report summaries, connectivity status | Default / production |
| `warn` | Warnings: non-critical failures, retries, degraded operation | Noise reduction |
| `error` | Errors only: critical failures that need attention | Minimal logging |

**Get debug output for one report:**

```bash
sudo patchmon-agent report --log-level debug
```

**Change log level permanently:**

Edit `/etc/patchmon/config.yml`:

```yaml
log_level: "debug"
```

Then restart the service:

```bash
sudo systemctl restart patchmon-agent
# or
sudo rc-service patchmon-agent restart
```

On Windows, edit `C:\ProgramData\PatchMon\config.yml` and restart the service from an elevated PowerShell:

```powershell
Restart-Service -Name PatchMonAgent
```

#### Log Format

Logs use structured text format with timestamps:

```
2026-02-12T10:30:00 level=info msg="Detecting operating system..."
2026-02-12T10:30:00 level=info msg="Detected OS" osType=ubuntu osVersion=22.04
2026-02-12T10:30:01 level=info msg="Found packages" count=247
2026-02-12T10:30:02 level=info msg="Sending report to PatchMon server..."
2026-02-12T10:30:03 level=info msg="Report sent successfully"
2026-02-12T10:30:03 level=info msg="Processed packages" count=247
2026-02-12T10:30:08 level=info msg="Agent is up to date" version=1.5.0
```

### Testing and Diagnostics

#### Quick Health Check

Run these commands in order to verify the agent is working correctly:

```bash
# 1. Is the service running?
sudo systemctl status patchmon-agent     # systemd
# or
sudo rc-service patchmon-agent status    # OpenRC

# 2. Can the agent reach the server?
sudo patchmon-agent ping

# 3. Full diagnostics
sudo patchmon-agent diagnostics

# 4. What data would the agent send?
sudo patchmon-agent report --json | jq '.hostname, .osType, .osVersion, (.packages | length)'
```

#### Debugging a Problem

If the agent is not reporting data or appears offline:

```bash
# Step 1: Check service status
sudo systemctl status patchmon-agent

# Step 2: Check recent logs for errors
sudo tail -n 30 /etc/patchmon/logs/patchmon-agent.log

# Step 3: Run diagnostics for full picture
sudo patchmon-agent diagnostics

# Step 4: Test connectivity explicitly
sudo patchmon-agent ping

# Step 5: If needed, turn on debug logging
# Set log_level: "debug" in /etc/patchmon/config.yml, then:
sudo systemctl restart patchmon-agent
sudo tail -f /etc/patchmon/logs/patchmon-agent.log
# Set log_level back to "info" and restart when you are done
```

### Manual Reporting

While the agent sends reports automatically on its configured interval, you can trigger a report at any time:

```bash
# Send a report immediately
sudo patchmon-agent report
```

This is useful after:
- Making system changes (installing/removing packages)
- Verifying the agent can communicate after a network change
- Testing after reconfiguring the agent

The `report` command also triggers integration data collection (Docker, compliance) and checks for agent updates, identical to a scheduled report.

#### Inspecting Report Data

To see exactly what the agent collects without sending anything:

```bash
# Full JSON output
sudo patchmon-agent report --json

# Pretty-print with jq
sudo patchmon-agent report --json | jq .

# Just the package count and update summary
sudo patchmon-agent report --json | jq '{
  total_packages: (.packages | length),
  needs_update: [.packages[] | select(.needsUpdate)] | length,
  security_updates: [.packages[] | select(.isSecurityUpdate)] | length,
  hostname: .hostname,
  os: "\(.osType) \(.osVersion)"
}'
```

### Configuration Management

For comprehensive documentation on all configuration parameters, see the [Agent Configuration Reference (config.yml)](#agent-config-yml-reference).

#### Quick Configuration Tasks

**View current config:**

```bash
sudo patchmon-agent config show
```

**Set or change API credentials:**

```bash
sudo patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL>
```

**Replace `host_id` with the server's value:**

```bash
sudo patchmon-agent config sync-host-id
```

**Edit config file directly:**

```bash
sudo nano /etc/patchmon/config.yml
sudo systemctl restart patchmon-agent  # restart to apply changes
```

**When do changes require a restart?**

| Change | Restart Needed? |
|--------|:---:|
| `patchmon_server` | Yes |
| `log_level` | Yes |
| `skip_ssl_verify` | Yes |
| `update_interval` | No (synced from server via WebSocket) |
| `integrations.docker` | No (synced from server) |
| `integrations.compliance` | No (synced from server) |
| `integrations.ssh-proxy-enabled` | Yes (manual config only) |
| Credentials (`api_id` / `api_key`) | Yes |

### Agent Updates

#### How Auto-Update Works

The agent checks for updates in three ways:

1. **After a full report**: the agent queries the server for the latest version and updates automatically if one is available. A host whose inventory has not changed sends a full report at startup and then once every 24 check-ins (once a day at the default 60-minute interval); the check-ins in between are lightweight and do not check for updates.
2. **On reconnect**: when an agent's WebSocket connects, auto-update is on for the server and the host, and the agent is older than every binary the server bundles for its OS, the server sends it an `update_agent` command between 30 seconds and about 10 minutes later (spread per host so a fleet does not download at once). Upgrading the server restarts it, so connected agents are offered the new version within about 10 minutes. A host with a patch run in progress is skipped. Just before sending, the server compares the versions again and drops the offer if the agent has already updated or the server now bundles an older version, so a server downgrade never offers an older agent. An agent that received an update in the last 15 minutes is not offered another when it reconnects.
3. **Force update**: **Force Agent Version Upgrade** on the host detail page sends the same command immediately, regardless of the auto-update settings.

When an update is detected:
1. The new binary is downloaded from the PatchMon server
2. SHA-256 hash is verified against the server-provided hash (mandatory)
3. The current binary is backed up (last 3 backups are kept)
4. The new binary replaces the old one atomically
5. The service is restarted via a helper script

#### Manual Update

**Linux where the agent runs as the `patchmon` user** (the default on systemd and OpenRC): use **Force Agent Version Upgrade** on the host page. `check-version` and `update-agent` are refused as root there.

**FreeBSD, and Linux where the agent runs as root** (cron installs, `run_as_root: true`):

```bash
# Check what version is available
sudo patchmon-agent check-version

# Apply the update
sudo patchmon-agent update-agent
```

**Windows (elevated PowerShell):**

```powershell
patchmon-agent check-version
patchmon-agent update-agent
```

On Windows the `update-agent` flow stops the `PatchMonAgent` service, atomically replaces `C:\Program Files\PatchMon\patchmon-agent.exe` with the verified new binary (keeping the last 3 timestamped `.backup.*` files alongside), and restarts the service.

#### Update Safety Features

- **Hash verification**: refuses to install if the binary hash does not match
- **Update loop prevention**: blocks re-updates within 5 minutes of a previous update
- **Automatic backup**: creates a timestamped backup before replacing the binary
- **Rollback**: if the new binary fails validation, the update is aborted
- **Version verification**: checks that the downloaded binary reports the expected version

#### Backup Files

Update backups are stored alongside the binary.

**Linux / FreeBSD:**

```
/usr/local/bin/patchmon-agent                         # current binary
/usr/local/bin/patchmon-agent.backup.20260212_143000  # backup from update
/usr/local/bin/patchmon-agent.backup.20260210_090000  # older backup
/usr/local/bin/patchmon-agent.backup.20260201_120000  # oldest backup (3 kept)
```

**Windows:**

```
C:\Program Files\PatchMon\patchmon-agent.exe                         # current binary
C:\Program Files\PatchMon\patchmon-agent.exe.backup.20260212_143000  # backup from update
C:\Program Files\PatchMon\patchmon-agent.exe.backup.20260210_090000  # older backup
C:\Program Files\PatchMon\patchmon-agent.exe.backup.20260201_120000  # oldest backup (3 kept)
```

The agent automatically removes backups beyond the most recent 3.

### Agent Removal

There are two methods to remove the PatchMon agent from a host.

#### Method 1: Server-Provided Removal Script (Recommended)

**Linux / FreeBSD:**

```bash
curl -s https://patchmon.example.com/api/v1/hosts/remove | sudo sh
```

**Windows (run in elevated PowerShell):**

```powershell
$ProgressPreference = 'SilentlyContinue'
$ok = $false
$d = "$env:ProgramFiles\PatchMon-setup-$([guid]::NewGuid())"
New-Item -ItemType Directory -Path $d -ErrorAction Stop | Out-Null
try {
    Invoke-WebRequest "https://patchmon.example.com/api/v1/hosts/remove?os=windows" -UseBasicParsing -OutFile "$d\patchmon-remove.ps1" -ErrorAction Stop
    powershell.exe -ExecutionPolicy Bypass -File "$d\patchmon-remove.ps1"
    $ok = $?
} finally {
    Remove-Item -LiteralPath $d -Recurse -Force
}
if (-not $ok) { throw "The PatchMon removal did not finish." }
```

`-OutFile` writes the script to disk byte for byte. Piping the response through `iex` makes Windows PowerShell 5.1 decode it as text first, which is a common source of parser errors.

**macOS:** run the Linux / FreeBSD command above in Terminal. The script detects macOS and removes the LaunchDaemon, the binary, the menu bar app, the installer package receipts, `/etc/patchmon`, `/Library/Logs/PatchMon` and `/Library/Application Support/PatchMon`. It refuses to run while [enrolment is locked](#macos-enrolment-lock) by a profile. See [Uninstalling the PatchMon Agent](#uninstalling-the-patchmon-agent).

The Linux/FreeBSD script handles everything:
- Stops the service (systemd, OpenRC, or crontab)
- Removes the service file and reloads the daemon
- Kills any remaining agent processes
- Removes the agent binary and legacy scripts
- Removes configuration files and directories (`/etc/patchmon/`)
- Removes log files
- Cleans up crontab entries

The Windows script handles the equivalent on Windows:
- Stops the `PatchMonAgent` service
- Kills any residual `patchmon-agent.exe` processes
- Deletes the service via `sc.exe delete PatchMonAgent`
- Removes the agent from `C:\Program Files\PatchMon\`. It keeps `C:\ProgramData\PatchMon\`, which holds the API credentials and logs, unless you add `-RemoveAll -Force` after `patchmon-remove.ps1"` in the command
- Removes the install path from the system `PATH`

**Options:**

| Environment Variable | Default | Description |
|---------------------|---------|-------------|
| `SILENT` | not set | Set to `1` for minimal output |

The script also deletes the backups of the configuration and the binary. Copy `/etc/patchmon` first if you want to keep it.

```bash
# Silent removal (for automation)
curl -s https://patchmon.example.com/api/v1/hosts/remove | sudo SILENT=1 sh
```

#### Method 2: Manual Removal

If the server is unreachable, remove the agent by hand. The steps for each platform, including the privileged helper and the `patchmon` user on Linux, are under [Method 2: Manual Removal](#manual-removal) in the next chapter.

> **Important:** Removing the agent from the host does **not** remove the host entry from PatchMon. To fully decommission a host, also delete it from the PatchMon web UI (Hosts page).

### Common Troubleshooting

#### Agent Shows "Pending" in PatchMon

The host was created but the agent has not yet sent its first report.

```bash
# Check service is running
sudo systemctl status patchmon-agent

# Test connectivity
sudo patchmon-agent ping

# If ping fails, check the server URL
sudo patchmon-agent config show

# Force an immediate report
sudo patchmon-agent report
```

#### Agent's WS Pill is Red in PatchMon

The agent's WebSocket connection is down and has been disconnected for longer than the `host_down` threshold: the one in the host's policy or, where no policy sets it, the global one (default 30 seconds). Note: this pill alone does **not** mean the host is offline . Check the **Reporting** pill too. If Reporting is green, the host is alive and pushing reports, but the real-time control channel is unavailable.

```bash
# Check if the service is running
sudo systemctl is-active patchmon-agent

# If not running, check why it stopped
sudo journalctl -u patchmon-agent -n 50 --no-pager
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log

# Restart the service
sudo systemctl restart patchmon-agent
```

#### "Permission Denied" Errors

```bash
# All agent commands require root
sudo patchmon-agent <command>

# Verify file permissions
# config.yml and credentials.yml: -rw-------, owned by patchmon where the agent
# runs as that user (the default on Linux from 2.2.0), otherwise by root
ls -la /etc/patchmon/config.yml /etc/patchmon/credentials.yml
ls -la /usr/local/bin/patchmon-agent   # should be -rwxr-xr-x root
```

#### "Credentials File Not Found"

```bash
# Check if credentials exist
ls -la /etc/patchmon/credentials.yml

# If missing, reconfigure
sudo patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL>
```

#### "Connectivity Test Failed"

```bash
# Run full diagnostics
sudo patchmon-agent diagnostics

# Test network connectivity manually
curl -I https://patchmon.example.com

# Check DNS resolution
nslookup patchmon.example.com
# or
dig patchmon.example.com

# Check firewall rules
sudo iptables -L -n | grep -i drop
```

#### SSL Certificate Errors

```bash
# For self-signed certificates in non-production environments:
# Edit /etc/patchmon/config.yml
skip_ssl_verify: true

# Then restart
sudo systemctl restart patchmon-agent
```

> **Warning:** `skip_ssl_verify: true` disables TLS certificate verification entirely, exposing the agent to man-in-the-middle attacks. Only use in lab or air-gapped deployments. The preferred fix for self-signed or internal CA certificates is to install the CA into the host's system trust store (e.g. `/usr/local/share/ca-certificates/` + `update-ca-certificates` on Debian/Ubuntu, `/etc/pki/ca-trust/source/anchors/` + `update-ca-trust` on RHEL/Fedora) rather than disabling verification. You can also set `PATCHMON_SKIP_SSL_VERIFY=true` as an environment variable instead of editing `config.yml`.

#### Service Keeps Restarting

Check for crash loops:

```bash
# See restart count and recent failures
sudo systemctl status patchmon-agent

# Check logs around restart times
sudo journalctl -u patchmon-agent --since "30 minutes ago" --no-pager
sudo tail -n 100 /etc/patchmon/logs/patchmon-agent.log

# Common causes:
# - Invalid config.yml (syntax error)
# - Invalid credentials
# - Server unreachable (agent retries but logs errors)
```

#### Agent Not Auto-Updating

```bash
# Check current version
patchmon-agent --version

# See what the agent says about updates
sudo grep -i update /etc/patchmon/logs/patchmon-agent.log | tail -n 20
```

To update straight away, use **Force Agent Version Upgrade** on the host page. After an update the agent waits 5 minutes before it accepts the next one.

### Architecture and Supported Platforms

#### Supported Architectures: Linux

| Architecture | Binary Name | Common Devices |
|-------------|-------------|----------------|
| `amd64` | `patchmon-agent-linux-amd64` | Standard servers, VMs, most cloud instances |
| `arm64` | `patchmon-agent-linux-arm64` | ARM servers, Raspberry Pi 4+, AWS Graviton |
| `arm` (v6/v7) | `patchmon-agent-linux-arm` | Raspberry Pi 2/3, older ARM boards |
| `386` | `patchmon-agent-linux-386` | 32-bit x86 systems (legacy) |

#### Supported Architectures: FreeBSD

| Architecture | Binary Name | Common Devices |
|-------------|-------------|----------------|
| `amd64` | `patchmon-agent-freebsd-amd64` | Standard FreeBSD servers and jails |
| `arm64` | `patchmon-agent-freebsd-arm64` | ARM FreeBSD servers |

#### Supported Architectures: Windows

| Architecture | Binary Name | Common Devices |
|-------------|-------------|----------------|
| `amd64` | `patchmon-agent-windows-amd64.exe` | Standard Windows PCs and servers (Intel/AMD 64-bit) |
| `arm64` | `patchmon-agent-windows-arm64.exe` | Surface Pro X, Surface Pro 9/11 with Snapdragon, Surface Laptop 7, Windows Dev Kit 2023, Copilot+ PCs (Snapdragon X Elite/Plus. Lenovo, Dell, HP, Samsung, etc.) |

32-bit Windows (x86) is not supported. All Microsoft-supported Windows versions as of 2026 are 64-bit only. Windows 10 32-bit reached EOL on 14 October 2025, and Windows 11 has never had a 32-bit edition. The PowerShell installer aborts with a clear error on 32-bit hosts rather than installing an unusable binary.

The installer detects the OS architecture via `PROCESSOR_ARCHITECTURE` / `PROCESSOR_ARCHITEW6432` and downloads the matching binary automatically. ARM64 devices get a native ARM64 binary rather than the x64 emulation fallback.

#### Supported Architectures: macOS

| Architecture | Binary Name | Common Devices |
|-------------|-------------|----------------|
| `arm64` | `patchmon-agent-darwin-arm64` | Apple silicon Macs (M-series). Tested |
| `amd64` | `patchmon-agent-darwin-amd64` | Intel Macs. Built but untested |

The Terminal installer downloads the binary for the Mac's architecture. `PatchMonAgent.pkg` carries a universal binary covering both.

#### Supported Operating Systems: Linux

| Distribution | Init System | Package Manager | Notes |
|-------------|-------------|-----------------|-------|
| Ubuntu | systemd | apt | All LTS versions supported |
| Debian | systemd | apt | 10+ |
| CentOS | systemd | yum/dnf | 7+ |
| RHEL | systemd | yum/dnf | 7+ |
| Rocky Linux | systemd | dnf | All versions |
| AlmaLinux | systemd | dnf | All versions |
| Fedora | systemd | dnf | Recent versions |
| Alpine Linux | OpenRC | apk | 3.x+ |

#### Supported Operating Systems: Windows

| Version | Service Manager | Package Manager | Notes |
|---|---|---|---|
| Windows 10 (64-bit) | Service Control Manager (SCM) | Windows Update / winget | amd64. Windows 10 32-bit reached EOL on 14 October 2025 and is not supported. |
| Windows 11 | SCM | Windows Update / winget | amd64 and native ARM64 on Copilot+ PCs |
| Windows Server 2019 | SCM | Windows Update / winget | amd64. Application patching with winget needs agent 2.2.0 or later. |
| Windows Server 2022 | SCM | Windows Update / winget | amd64 |
| Windows Server 2025 | SCM | Windows Update / winget | amd64 and ARM64 |

The Windows agent reports installed applications (read from the Windows registry and enriched with update availability from winget) and Windows Updates (via the Windows Update Agent). From agent 2.1.4 it also installs them: Windows Updates through the Windows Update Agent, and applications through winget by their exact winget Id. Applications that winget does not recognise are reported but shown as not patchable. Chocolatey packages are not collected. Day-to-day use, including what Patch all includes and how reboots are handled, is covered under *Windows patching* in the Patching Overview chapter of the Admin Guide.

- **Agent version.** The server refuses Windows patch runs for hosts on an agent older than 2.1.4. Upgrade the agent before patching Windows hosts.
- **WSUS.** A host configured for WSUS needs no extra configuration. Windows Update only offers WSUS-approved updates, so PatchMon installs only those, and the host must be able to reach its WSUS server.
- **winget and the Visual C++ runtime.** winget is part of Microsoft's App Installer package, which Windows Server 2025 includes as standard. Hosts without it (often Windows Server 2019 and 2022, Server Core and LTSC) can patch Windows Updates but not applications. `winget.exe` needs the Visual C++ runtime, which Windows does not supply to it when it runs as Local System. The agent points winget at the Microsoft VCLibs framework package that App Installer already installs, so you do not need to install the Visual C++ Redistributable for patching to work.
- **Reboots.** PatchMon reboots a Windows host only when you ask it to (**Reboot after patching**, or a manual reboot). Otherwise a run that needs a reboot flags the host as needing one.

#### Supported Operating Systems: FreeBSD

| Version | Init System | Package Manager | Notes |
|---|---|---|---|
| FreeBSD 13.x | rc.d | pkg | amd64, arm64 |
| FreeBSD 14.x | rc.d | pkg | amd64, arm64 |

FreeBSD base-system updates are detected via `freebsd-update fetch`.

#### Supported Operating Systems: macOS

| Version | Service Manager | Package Manager | Notes |
|---|---|---|---|
| macOS 13 Ventura and later | launchd (LaunchDaemon) | Homebrew (formulae and casks), Apple `softwareupdate` | arm64 tested, amd64 untested |

macOS updates that need a reboot and installer-package casks are report-only, updating Mac App Store apps needs an administrator logged in at the Mac, and compliance scanning (NIST mSCP) is report-only. See [macOS limitations](#macos-limitations).

#### Resource Usage

The agent is lightweight:

| Resource | Typical Usage |
|----------|--------------|
| **Memory** | ~15-30 MB RSS |
| **CPU** | Near zero when idle; brief spikes during report collection |
| **Disk** | ~15 MB (binary) + logs |
| **Network** | WebSocket keepalive (~1 KB/min); report payloads vary by package count |

---

**See Also:**

- [Agent Configuration Reference (config.yml)](#agent-config-yml-reference): detailed documentation on every config parameter
- Proxmox LXC Auto-Enrolment Guide: bulk agent deployment on Proxmox
- Integration API Documentation: API endpoints used by the agent

---

## Chapter 10: Uninstalling the PatchMon Agent {#uninstalling-the-patchmon-agent}

### Overview

There are two sides to decommissioning a host in PatchMon:

1. **Remove the agent from the host**: stops the service, deletes the binary, config, credentials, logs, and service unit.
2. **Remove the host record from the PatchMon server**: deletes the row in the database, its API credentials, historical reports, and any group memberships.

You almost always want to do both. This page covers the script-driven removal, the manual fallback for each platform, and how to clean up the UI side.

The agent binary does **not** have a built-in `uninstall` subcommand. Removal is driven by a server-generated shell script (Linux/FreeBSD) or PowerShell script (Windows). The `Agent Removal` section in [Managing the PatchMon Agent](#agent-removal) contains the same commands in a more compact reference form: this page is the detailed walkthrough with manual fallbacks for when the script-driven approach is not viable.

#### What Gets Removed

The server-provided removal scripts delete what the installer wrote. On macOS that is everything. On Linux and FreeBSD the agent's state stays where it exists: `/var/lib/patchmon/` and `/var/cache/patchmon/`, which then belong to root, and on Linux `/var/lib/patchmon-helper/`, which holds the signing key revocations the host has accepted. Delete these folders by hand if you will not install the agent again. On Windows the configuration, credentials and logs stay unless you ask for them to be removed:

| Artefact (Linux / FreeBSD) | Artefact (Windows) |
|---|---|
| Running `patchmon-agent` processes (only the agent itself, not unrelated processes whose command line mentions it) | Running `patchmon-agent.exe` processes |
| systemd service + `/etc/systemd/system/patchmon-agent.service` | `PatchMonAgent` Windows Service |
| OpenRC service + `/etc/init.d/patchmon-agent` | - |
| FreeBSD rc.d script at `/usr/local/etc/rc.d/patchmon_agent`, the `patchmon_agent_enable` line in `/etc/rc.conf` and `/etc/rc.conf.local`, and `/var/run/patchmon_agent.pid` | - |
| Crontab entries containing `patchmon-agent` | - |
| Agent binary `/usr/local/bin/patchmon-agent` | `C:\Program Files\PatchMon\` |
| Privileged helper: systemd `patchmon-helper.socket` and `.service`, or OpenRC `/etc/init.d/patchmon-helper`, plus `/run/patchmon/` and `/var/log/patchmon-helper.log` | - |
| The `patchmon` user and group, when the installer created them | - |
| Configuration directory `/etc/patchmon/` (config, credentials, logs) | `C:\ProgramData\PatchMon\`, only with `-RemoveAll` or `-RemoveConfig` |
| Log file `/var/log/patchmon-agent.log` (legacy path, if present) | - |
| Backup files (`*.backup.*`) | Backup `.exe.backup.*` files |
| | Install path removed from system `PATH` |

On **macOS** the same shell script removes the `net.patchmon.agent` LaunchDaemon and its plist, running `patchmon-agent` processes, `/usr/local/libexec/patchmon/`, the `/usr/local/bin/patchmon-agent` symlink if it points at the agent, `/Applications/PatchMon Agent.app`, the `net.patchmon.agent.pkg` and `net.patchmon.agent.app.pkg` installer receipts, `/etc/patchmon/`, `/Library/Logs/PatchMon/` and `/Library/Application Support/PatchMon/`. A configuration profile deployed through MDM is not touched; remove it from your MDM.

The host record on the server is **not** removed by these scripts. Use the **Delete Host** button in the web UI (covered below).

### Method 1: Server-Provided Removal Script (Recommended)

The server exposes a public, unauthenticated endpoint that returns the removal script: `GET /api/v1/hosts/remove`. Pass `?os=windows` to get the PowerShell version.

#### Linux / FreeBSD / macOS

```bash
curl -s https://patchmon.example.com/api/v1/hosts/remove | sudo sh
```

The script is idempotent, running it twice is harmless. It prints a progress log and finishes with a "Removal Summary" block.

**Options (environment variables set before `sh`):**

| Variable | Default | Effect |
|----------|---------|--------|
| `SILENT` | unset | Set to `1` for minimal output (useful in automation / Ansible). |

The script also deletes the backups of the configuration and the binary. Copy `/etc/patchmon` first if you want to keep it.

```bash
# Silent removal (for Ansible / cron)
curl -s https://patchmon.example.com/api/v1/hosts/remove | sudo SILENT=1 sh
```

> If your PatchMon server uses a self-signed certificate and the target host does not trust it, add `-k` to the `curl` command: `curl -sk https://patchmon.example.com/api/v1/hosts/remove | sudo sh`. The commands under **Settings → Agent Updates** already have it when **Ignore SSL Self-Signed Certificates** is on in **Settings → Server URL**.

#### Windows (elevated PowerShell)

```powershell
$ProgressPreference = 'SilentlyContinue'
$ok = $false
$d = "$env:ProgramFiles\PatchMon-setup-$([guid]::NewGuid())"
New-Item -ItemType Directory -Path $d -ErrorAction Stop | Out-Null
try {
    Invoke-WebRequest "https://patchmon.example.com/api/v1/hosts/remove?os=windows" -UseBasicParsing -OutFile "$d\patchmon-remove.ps1" -ErrorAction Stop
    powershell.exe -ExecutionPolicy Bypass -File "$d\patchmon-remove.ps1"
    $ok = $?
} finally {
    Remove-Item -LiteralPath $d -Recurse -Force
}
if (-not $ok) { throw "The PatchMon removal did not finish." }
```

This command keeps `C:\ProgramData\PatchMon\`, which holds the host's API credentials and the logs. If you install the agent again later, the installer moves that folder aside and does not bring its `policy.yaml` back. Without that file the host is patched and may be rebooted, so save it before you install and put it back straight afterwards. To remove the folder as well, add `-RemoveAll -Force` after `patchmon-remove.ps1"`.

Or download first, inspect, then run:

```powershell
irm "https://patchmon.example.com/api/v1/hosts/remove?os=windows" -OutFile patchmon_remove.ps1
# inspect patchmon_remove.ps1
.\patchmon_remove.ps1 -RemoveAll -Force
```

**Script parameters:**

| Parameter | Default | Effect |
|-----------|---------|--------|
| `-RemoveConfig` | off | Remove `C:\ProgramData\PatchMon\` (config, credentials, logs). |
| `-RemoveLogs` | off | Remove log files. |
| `-RemoveAll` | off | Shortcut for `-RemoveConfig` + `-RemoveLogs`. |
| `-Force` | off | Has no effect. The script never asks for confirmation, with or without it. |
| `-InstallPath` | `C:\Program Files\PatchMon` | Override install location (rare). |
| `-ConfigPath` | `C:\ProgramData\PatchMon` | Override config location (rare). |

By default the Windows script removes the service and the binary but **keeps** config and logs. Pass `-RemoveAll` to wipe everything. The summary at the end says, for the service, binaries, PATH, configuration and logs, what actually happened: removed, not found, partly removed or left in place, naming what it could not delete and why. If any of these is still present, partly removed or left in place, the script ends with exit code `1`.

### Method 2: Manual Removal {#manual-removal}

Use the manual steps when:

- The PatchMon server is unreachable and you cannot pull the removal script.
- You are removing a legacy / corrupted install where the script is failing.
- You want to script removal yourself with a configuration management tool.

#### Linux: systemd

```bash
# 1. Stop and disable the service and the privileged helper
sudo systemctl stop patchmon-agent
sudo systemctl disable patchmon-agent
sudo systemctl disable --now patchmon-helper.socket patchmon-helper.service
sudo rm -f /etc/systemd/system/patchmon-agent.service /etc/systemd/system/patchmon-helper.socket /etc/systemd/system/patchmon-helper.service
sudo systemctl daemon-reload

# 2. Kill any stragglers
sudo pkill -f patchmon-agent

# 3. Remove binary and timestamped backups
sudo rm -f /usr/local/bin/patchmon-agent
sudo rm -f /usr/local/bin/patchmon-agent.backup.*

# 4. Remove config, credentials, logs, staged updates and the patchmon user
sudo rm -rf /etc/patchmon/ /var/lib/patchmon/update /run/patchmon
sudo userdel patchmon 2>/dev/null; sudo groupdel patchmon 2>/dev/null

# 5. Remove any stale crontab entries
sudo sh -c 'if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then crontab -l | grep -v "patchmon-agent" | crontab -; fi'

# 6. Verify
which patchmon-agent                            # should print nothing
systemctl status patchmon-agent 2>&1 | head -1  # should show "not found"
ls /etc/patchmon/ 2>/dev/null                   # should be absent
```

#### Linux: OpenRC (Alpine)

```sh
# 1. Stop, remove from runlevel, delete init scripts (agent and privileged helper)
sudo rc-service patchmon-agent stop
sudo rc-update del patchmon-agent default
sudo rm -f /etc/init.d/patchmon-agent
sudo rc-service patchmon-helper stop
sudo rc-update del patchmon-helper default
sudo rm -f /etc/init.d/patchmon-helper /var/log/patchmon-helper.log

# 2. Kill any stragglers
sudo pkill -f patchmon-agent

# 3. Remove binary, config and the patchmon user
sudo rm -f /usr/local/bin/patchmon-agent /usr/local/bin/patchmon-agent.backup.*
sudo rm -rf /etc/patchmon/ /var/lib/patchmon/update /run/patchmon
sudo deluser patchmon 2>/dev/null; sudo delgroup patchmon 2>/dev/null

# 4. Verify
rc-service patchmon-agent status 2>&1 | head -1
```

#### FreeBSD: rc.d

```sh
# 1. Stop the service
service patchmon_agent stop

# 2. Disable auto-start (remove the enable line from rc.conf and rc.conf.local)
sysrc -x patchmon_agent_enable 2>/dev/null || true
sed -i '' '/patchmon_agent_enable/d' /etc/rc.conf /etc/rc.conf.local 2>/dev/null || true

# 3. Remove the rc.d script
rm -f /usr/local/etc/rc.d/patchmon_agent

# 4. Kill any stragglers
pkill -f patchmon-agent || true
rm -f /var/run/patchmon_agent.pid

# 5. Remove binary, config, and backups
rm -f /usr/local/bin/patchmon-agent /usr/local/bin/patchmon-agent.backup.*
rm -rf /etc/patchmon/

# 6. Verify
service patchmon_agent status 2>&1 | head -1
```

> The FreeBSD rc.d script name uses an underscore (`patchmon_agent`), not a hyphen. This matches FreeBSD's rc convention. Do not be surprised by the inconsistency with Linux.

#### Crontab-Only Hosts (minimal containers)

On systems without systemd, OpenRC, or rc.d, the installer adds a `@reboot` crontab entry and starts the agent in the background. To remove:

```bash
# 1. Kill the running agent
sudo pkill -f 'patchmon-agent serve'

# 2. Strip the crontab entry
sudo sh -c 'if crontab -l 2>/dev/null | grep -q "patchmon-agent"; then crontab -l | grep -v "patchmon-agent" | crontab -; fi'

# 3. Remove binary and config
sudo rm -f /usr/local/bin/patchmon-agent /usr/local/bin/patchmon-agent.backup.*
sudo rm -rf /etc/patchmon/

# 4. Verify no processes remain
pgrep -f patchmon-agent
```

#### macOS

If the Mac's [enrolment is locked](#macos-enrolment-lock), remove the PatchMon profile through your MDM first: `service uninstall` and the remove script refuse to run while the lock is in place.

```bash
# 1. Stop and remove the LaunchDaemon
sudo /usr/local/libexec/patchmon/patchmon-agent service uninstall
sudo launchctl bootout system/net.patchmon.agent 2>/dev/null
sudo rm -f /Library/LaunchDaemons/net.patchmon.agent.plist

# 2. Quit and remove the menu bar app
sudo pkill -f "/Applications/PatchMon Agent.app/Contents/MacOS/"
sudo rm -rf "/Applications/PatchMon Agent.app"

# 3. Remove the binary and the symlink, if it points at the agent
[ "$(readlink /usr/local/bin/patchmon-agent)" = /usr/local/libexec/patchmon/patchmon-agent ] && sudo rm -f /usr/local/bin/patchmon-agent
sudo rm -rf /usr/local/libexec/patchmon

# 4. Remove config, credentials, logs and the status file
sudo rm -rf /etc/patchmon /Library/Logs/PatchMon "/Library/Application Support/PatchMon"

# 5. Forget the installer receipts
sudo pkgutil --forget net.patchmon.agent.pkg
sudo pkgutil --forget net.patchmon.agent.app.pkg

# 6. Verify
sudo launchctl print system/net.patchmon.agent   # should fail with "Could not find service"
```

#### Windows: elevated PowerShell

```powershell
# 1. Stop and delete the service
Stop-Service -Name PatchMonAgent -Force -ErrorAction SilentlyContinue
sc.exe delete PatchMonAgent

# 2. Kill any stragglers
Get-Process -Name patchmon-agent -ErrorAction SilentlyContinue | Stop-Process -Force

# 3. Remove binary and data directories
Remove-Item -Recurse -Force 'C:\Program Files\PatchMon'
Remove-Item -Recurse -Force 'C:\ProgramData\PatchMon'

# 4. Strip the install path from the system PATH
$installPath = 'C:\Program Files\PatchMon'
$currentPath = [Environment]::GetEnvironmentVariable('Path', [EnvironmentVariableTarget]::Machine)
$newPath = ($currentPath -split ';' | Where-Object { $_ -and $_ -ne $installPath }) -join ';'
[Environment]::SetEnvironmentVariable('Path', $newPath, [EnvironmentVariableTarget]::Machine)

# 5. Verify
Get-Service -Name PatchMonAgent -ErrorAction SilentlyContinue   # should print nothing
Test-Path 'C:\Program Files\PatchMon'                           # should be False
Test-Path 'C:\ProgramData\PatchMon'                             # should be False
```

### Step 3: Delete the Host Record from PatchMon

Removing the agent from the host does **not** delete the host record in PatchMon's database. The host will show as offline / stale. To fully decommission:

1. Log in as a user with `can_manage_hosts`.
2. Navigate to **Inventory → Hosts**.
3. Find the host (or multi-select several) and click **Delete Host** (single) or the **Delete** bulk action (multi).
4. Confirm in the modal. This removes:
   - The host row
   - Its API credentials (hashed `api_id` / `api_key`)
   - Its report history, package inventory, repository list, compliance scans, and Docker inventory
   - Its host-group memberships
5. If you intend to re-enrol the same machine later, it will come back as a brand new host with a new `api_id`.

> **Caveat for credential reuse.** The agent's `credentials.yml` contains the old API ID. If you removed the host record but left the binary installed, the agent will start logging `401 Unauthorized` every check-in because the server no longer knows that API ID. Always pair UI deletion with one of the removal methods above.

### Troubleshooting Removal

#### Script fails with "Permission denied"

You forgot `sudo`:

```bash
curl -s https://patchmon.example.com/api/v1/hosts/remove | sudo sh
```

On Windows, open PowerShell with **Run as Administrator**: a non-elevated shell will error with `This script must be run as Administrator`.

#### Service is still running after removal

On systemd:

```bash
sudo systemctl status patchmon-agent
sudo systemctl stop patchmon-agent
sudo systemctl disable patchmon-agent
sudo rm -f /etc/systemd/system/patchmon-agent.service
sudo systemctl daemon-reload
sudo pkill -9 -f patchmon-agent   # force-kill stragglers
```

On Windows, if `sc.exe delete PatchMonAgent` reports "The specified service has been marked for deletion" and the service is still listed, reboot once. SCM cannot purge a service while the binary's file handle is still open. Alternatively, close any Event Viewer / Services.msc windows and retry.

#### Config files still present after script ran

The Linux/FreeBSD script removes `/etc/patchmon/` unconditionally. The Windows script only removes `C:\ProgramData\PatchMon\` when `-RemoveConfig` (or `-RemoveAll`) is passed. Re-run the Windows script with `-RemoveAll -Force`.

#### Host still appears as "Connected" briefly after uninstall

The WebSocket status can take up to ~60 seconds to reflect the disconnect. If you delete the host record in the UI while the agent is still running, the agent will immediately see `401` on its next ping and the UI will update. The residual "Connected" display is cosmetic and self-corrects.

### See Also

- [Managing the PatchMon Agent](#managing-the-patchmon-agent): especially the "Agent Removal" section for a condensed reference.
- [Installing the PatchMon Agent](#installing-the-patchmon-agent): how to re-enrol a host after removal.
- [Agent Configuration Reference (config.yml)](#agent-config-yml-reference): what's in the config files that get deleted.
- [Agent Troubleshooting](#agent-troubleshooting): quick decision tree for agent-side problems.

---

## Chapter 11: Agent config.yml Reference {#agent-config-yml-reference}

### Overview

The PatchMon agent is configured through a YAML file. On Linux the default path is `/etc/patchmon/config.yml`. On Windows it is `C:\ProgramData\PatchMon\config.yml`. This file controls how the agent communicates with the PatchMon server, where logs are stored, which integrations are active, and other runtime behaviour. A separate credentials file stores the host's API authentication details (`/etc/patchmon/credentials.yml` on Linux, `C:\ProgramData\PatchMon\credentials.yml` on Windows).

On Linux, these files are set to `600` permissions (read/write by owner only) to protect sensitive information. They are owned by `patchmon` on a host where the agent runs as that user, and by root elsewhere. See [Agent privilege separation](#agent-privilege-separation).

#### File Locations

| File | Default Path | Purpose |
|------|-------------|---------|
| **Configuration** | Linux: `/etc/patchmon/config.yml`  Windows: `C:\ProgramData\PatchMon\config.yml` | Agent settings, server URL, integrations |
| **Credentials** | Linux: `/etc/patchmon/credentials.yml`  Windows: `C:\ProgramData\PatchMon\credentials.yml` | API ID and API Key for host authentication |
| **Log File** | Linux: `/etc/patchmon/logs/patchmon-agent.log`  Windows: `C:\ProgramData\PatchMon\patchmon-agent.log`  macOS: `/Library/Logs/PatchMon/agent.log` | Agent log output |
| **Crontab entry** | root's crontab | Starts the agent at boot, only on hosts without systemd, OpenRC or rc.d |
| **Host policy** | Linux: `/etc/patchmon/policy.yaml` | Root-owned policy for the privileged helper. The agent never writes it |
| **Machine ID** | Linux: `/etc/patchmon/machine-id` | Machine ID recorded when the host was converted |

#### Quoting Windows paths

YAML treats a backslash inside **double** quotes as the start of an escape sequence, so a double-quoted Windows path is either rejected or silently altered. `"C:\ProgramData\PatchMon\credentials.yml"` fails to parse, because `\c` is not a valid escape. `"C:\ProgramData\PatchMon\Notes"` is worse: it parses, but `\N` is a valid escape and becomes a control character, so the path you get is not the path you wrote.

Use single quotes, or no quotes at all, for any value containing a backslash:

```yaml
credentials_file: 'C:\ProgramData\PatchMon\credentials.yml'
log_file: C:\ProgramData\PatchMon\patchmon-agent.log
```

If `config.yml` cannot be parsed, the agent **service** refuses to start rather than falling back to its built-in defaults, and writes the parse error to the agent log. This is deliberate: an agent running on defaults has no server URL, so it reports nothing, and its first save would overwrite your file with those defaults. One-off commands such as `report` and `ping` still run, but they will fail against that empty server URL.

The same applies to a `config.yml` that is present but empty, which is what a write interrupted by a full disk or a power cut leaves behind.

To recover, repair the file, or run `patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL>` (`patchmon-agent.exe` on Windows) to write a fresh one. Note that this writes a complete new file, so any other settings the old one held are lost.

### Full Configuration Reference

Below is a complete `config.yml` with all available parameters, their defaults, and descriptions:

```yaml
# PatchMon Agent Configuration
# Location: /etc/patchmon/config.yml

# ─── Server Connection ───────────────────────────────────────────────
# The URL of the PatchMon server this agent reports to.
# Required. Must start with http:// or https://
patchmon_server: "https://patchmon.example.com"

# API version to use when communicating with the server.
# Default: "v1". Do not change unless instructed.
api_version: "v1"

# ─── Host Identity (agent 2.1.4 and later) ───────────────────────────
# ID of this host's record in PatchMon. Written by the installer, or
# learned from the server on the first successful ping. Do not copy it
# to another machine.
host_id: "3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41"

# Version of the config file layout. Written by the agent only; it
# equals the agent version once the agent has loaded this file.
config_version: "2.1.4"

# ─── File Paths ──────────────────────────────────────────────────────
# Path to the credentials file containing api_id and api_key.
# Default: "/etc/patchmon/credentials.yml"
credentials_file: "/etc/patchmon/credentials.yml"

# Path to the agent log file. Logs are rotated automatically
# (max 10 MB per file, 5 backups, 14-day retention, compressed).
# Default: "/etc/patchmon/logs/patchmon-agent.log"
log_file: "/etc/patchmon/logs/patchmon-agent.log"

# ─── Logging ─────────────────────────────────────────────────────────
# Log verbosity level.
# Options: "debug", "info", "warn", "error"
# Default: "info"
log_level: "info"

# ─── SSL / TLS ───────────────────────────────────────────────────────
# Skip SSL certificate verification when connecting to the server.
# Set to true only if using self-signed certificates.
# Default: false
skip_ssl_verify: false

# ─── Reporting Schedule ──────────────────────────────────────────────
# How often (in minutes) the agent sends a full report to the server.
# This value is synced from the server on startup. If the server has
# a different value, the agent updates config.yml automatically.
# Default: 60
update_interval: 60

# Report offset (in seconds). Automatically calculated from the host's
# api_id to stagger reporting across hosts and avoid thundering-herd.
# You should not need to set this manually. The agent calculates and
# persists it automatically.
# Default: 0 (auto-calculated on first run)
report_offset: 0

# ─── Package List Refresh ────────────────────────────────────────────
# When the agent refreshes the package manager's lists before a report.
# Options: "always", "if_stale", "never"
# Set in PatchMon under Settings → Agent Updates. A change there overwrites both values below.
# Default: "always"
package_cache_refresh_mode: "always"

# Age in minutes after which "if_stale" refreshes the lists.
# Default: 60
package_cache_refresh_max_age: 60

# ─── Integrations ────────────────────────────────────────────────────
# Integration toggles control optional agent features.
# Most integrations can be toggled from the PatchMon UI and the server
# will push the change to the agent via WebSocket. The agent then
# updates config.yml and restarts the relevant service.
#
# EXCEPTION: ssh-proxy-enabled CANNOT be pushed from the server.
# It must be manually set in this file (see below).
integrations:
  # Docker integration: monitors containers, images, volumes, networks.
  # Can be toggled from the PatchMon UI (host page → Integrations).
  # Default: false
  docker: false

  # Compliance integration: OpenSCAP and Docker Bench security scanning.
  #   enabled: false | "on-demand" | true. The installer writes false.
  #     false       - Disabled. No scans run.
  #     "on-demand"  - Scans only run when triggered from the PatchMon UI.
  #     true        - Enabled with automatic scheduled scans every report cycle.
  #   openscap_enabled: enable/disable OpenSCAP scanning (default: true)
  #   docker_bench_enabled: enable/disable Docker Bench scanning (default: false)
  # Can be toggled from the PatchMon UI.
  compliance:
    enabled: "on-demand"
    openscap_enabled: true
    docker_bench_enabled: false

  # SSH Proxy: allows browser-based SSH sessions through the agent.
  #     SECURITY: This setting can ONLY be enabled by manually editing
  #     this file. It cannot be pushed from the server to the agent.
  #     This is intentional. Enabling remote shell access should require
  #     deliberate action by someone with root access on the host.
  # Default: false
  ssh-proxy-enabled: false

# ─── Docker Image Update Check ───────────────────────────────────────
# Checks each image's registry for a newer image behind the same tag.
# Only runs when integrations.docker is true. Not pushed from the server.
docker_update_check:
  # Default: true
  enabled: true
  # Hours between automatic checks. Values below 1 use the default.
  # Default: 6
  interval_hours: 6

# ─── Alpine Security Database ────────────────────────────────────────
# Alpine hosts only. Flags security updates using secdb.alpinelinux.org.
# Not pushed from the server.
apk_secdb:
  # Default: true
  enabled: true

# ─── macOS App Store Lookup ──────────────────────────────────────────
# macOS hosts only. Checks App Store apps for updates with Apple's
# lookup service. Not pushed from the server.
app_store:
  # Default: true
  lookup_enabled: true

# ─── macOS Tools ─────────────────────────────────────────────────────
# macOS hosts only. Lets the agent install Homebrew when it is missing.
# Set with: patchmon-agent config set-mac-tools true|false
macos:
  # Default: false
  install_tools: false

# ─── Apt Download Retries ────────────────────────────────────────────
# apt-based hosts only. Set from Settings → Agent Updates.
apt:
  # Default: true
  disable_retries: true
```

### Parameters In Detail

#### `patchmon_server`

| | |
|---|---|
| **Type** | String (URL) |
| **Required** | Yes |
| **Default** | None (required) |
| **Example** | `https://patchmon.example.com` |

The full URL of the PatchMon server. Must include the protocol (`http://` or `https://`). Do not include a trailing slash or path.

#### `api_version`

| | |
|---|---|
| **Type** | String |
| **Required** | No |
| **Default** | `v1` |

The API version string appended to API calls. Leave as `v1` unless directed otherwise by PatchMon documentation or release notes.

#### `credentials_file`

| | |
|---|---|
| **Type** | String (file path) |
| **Required** | No |
| **Default** | `/etc/patchmon/credentials.yml` |

Path to the YAML file containing the host's `api_id` and `api_key`. The credentials file has this structure:

```yaml
api_id: "patchmon_abc123def456"
api_key: "your_api_key_here"
```

#### `log_file`

| | |
|---|---|
| **Type** | String (file path) |
| **Required** | No |
| **Default** | `/etc/patchmon/logs/patchmon-agent.log` (macOS: `/Library/Logs/PatchMon/agent.log`) |

Path to the agent's log file. The directory is created automatically if it does not exist. Logs are rotated using the following policy:

- **Max file size**: 10 MB
- **Max backups**: 5 rotated files
- **Max age**: 14 days
- **Compression**: Enabled (gzip)

#### `log_level`

| | |
|---|---|
| **Type** | String |
| **Required** | No |
| **Default** | `info` |
| **Options** | `debug`, `info`, `warn`, `error` |

Controls the verbosity of agent logging. Use `debug` for troubleshooting: it includes detailed execution flow and extra diagnostics. Enable it briefly and disable it again once you have the logs you need. Can also be overridden at runtime with the `--log-level` CLI flag.

#### `skip_ssl_verify`

| | |
|---|---|
| **Type** | Boolean |
| **Required** | No |
| **Default** | `false` |

When `true`, the agent skips TLS certificate verification when connecting to the PatchMon server. Use this only for internal or testing environments with self-signed certificates. **Not recommended for production.**

#### `update_interval`

| | |
|---|---|
| **Type** | Integer (minutes) |
| **Required** | No |
| **Default** | `60` |

How frequently the agent sends a full system report (installed packages, updates, etc.) to the server. This value is **synced from the server**: if you change the global or per-host reporting interval in the PatchMon UI, the agent will update this value in `config.yml` automatically on its next startup or when it receives a settings update via WebSocket.

If the value is `0` or negative, the agent falls back to the default of 60 minutes.

#### `report_offset`

| | |
|---|---|
| **Type** | Integer (seconds) |
| **Required** | No |
| **Default** | `0` (auto-calculated) |

A stagger offset calculated from the host's `api_id` and the current `update_interval`. This ensures agents across your fleet do not all report at the same moment (avoiding a thundering-herd problem on the server).

**You should not set this manually.** The agent calculates it on first run and saves it. If the `update_interval` changes, the offset is recalculated automatically.

#### `host_id`

| | |
|---|---|
| **Type** | String |
| **Required** | No |
| **Default** | None (omitted when empty) |
| **Written by** | Installer, or the agent (learned from the server) |
| **Example** | `3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41` |

The ID of this host's record in PatchMon, the same ID that appears in the host's URL in the web UI. Added in agent 2.1.4.

- **Installer**: the install command from a host's page writes that host's ID.
- **Agent**: when `host_id` is empty, the agent records the ID the server returns on its next successful ping or report. Agents upgraded from an earlier release fill it in this way on their first start.
- **Never overwritten automatically**: if `config.yml` already holds a different value, the agent keeps it, logs a warning once per run, and keeps reporting it, so PatchMon flags the host with a **Host ID mismatch**. Credentials still decide which host the data belongs to. To replace the value, run [`config sync-host-id`](#config-sync-host-id-adopt-the-servers-host-id) or `config set-api` with `--host-id`, or reinstall the agent.

Enrolment scripts read `host_id` when they are run again on a machine whose agent is broken, so they can repair the existing host instead of creating a second one. See the Auto-Enrolment chapter of the API and integrations guide.

Valid values are 1 to 64 letters, digits or hyphens. An invalid value is discarded when the agent first loads the file after upgrading to 2.1.4.

#### `config_version`

| | |
|---|---|
| **Type** | String |
| **Required** | No |
| **Default** | The running agent's version |
| **Written by** | Agent only |
| **Example** | `2.1.4` |

The version of the config file layout. Added in agent 2.1.4. Do not edit it; neither the installer nor the server writes it.

Every time the agent loads `config.yml` and finds a `config_version` different from its own version, it applies any config changes introduced in later releases, in order, and then sets `config_version` to its own version. This happens on upgrade (auto-update or `update-agent`), on downgrade, and on the first start of a fresh install. Each change is written so that running it twice does no harm, which is why a release candidate's config is processed again when the final release loads it.

The agent reports `config_version` to the server, and the host page shows it next to the agent version. See [Config version out of date](#config-version-out-of-date) if they differ.

#### `integrations`

A map of integration names to their enabled/disabled state. See the [Integrations](#integrations-1) section below for details on each.

### Integrations

#### Docker (`docker`)

| | |
|---|---|
| **Type** | Boolean |
| **Default** | `false` |
| **Server-pushable** | Yes |

When enabled, the agent monitors Docker containers, images, volumes, and networks on the host. It sends an inventory snapshot at check-in whenever the inventory has changed, and again within seconds of any container being created, started, stopped or removed. It also runs the image update check described under [Docker image update check](#docker-image-update-check-docker_update_check) below.

**Requirements:** Docker must be installed and the Docker socket must be accessible.

**Toggle from UI:** Go to a host's detail page, then Integrations tab, and toggle Docker on or off. The server pushes the change to the agent via WebSocket, the agent updates `config.yml`, and the service restarts automatically.

#### Compliance (`compliance`)

| | |
|---|---|
| **Type** | Boolean or String |
| **Default** | `"on-demand"` |
| **Server-pushable** | Yes |
| **Valid values** | `false`, `"on-demand"`, `true` |

Controls OpenSCAP and Docker Bench security compliance scanning.

| Value | Behaviour |
|-------|-----------|
| `false` | Compliance scanning is fully disabled. No scans run. |
| `"on-demand"` | Scans only run when manually triggered from the PatchMon UI. Tools are installed but no automatic scheduled scans occur. |
| `true` | Fully enabled. Scans run automatically on every report cycle in addition to being available on-demand. |

When first enabled, the agent automatically installs the required compliance tools (OpenSCAP, SSG content packages, Docker Bench image if Docker is also enabled).

On macOS the same setting controls NIST mSCP scanning. The mSCP content is built into the agent, so nothing is installed, and `openscap_enabled` turns mSCP on or off. See [Compliance on macOS](#macos-compliance).

On Windows Server the same setting controls scanning against Microsoft's Azure security baseline. The rules are built into the agent, so nothing is installed, and `openscap_enabled` turns the scan on or off.

#### SSH Proxy (`ssh-proxy-enabled`) {#ssh-proxy-ssh-proxy-enabled}

| | |
|---|---|
| **Type** | Boolean |
| **Default** | `false` |
| **Server-pushable** | No (manual edit required) |

Enables browser-based SSH terminal sessions proxied through the PatchMon agent. When a user opens the SSH terminal in the PatchMon UI, the server sends the SSH connection request to the agent via WebSocket, and the agent establishes a local SSH connection on behalf of the user. The agent connects only to its own machine: a loopback address, or an address on one of its network interfaces.

##### Why SSH Proxy Requires Manual Configuration

**This is a deliberate security design decision.** Enabling SSH proxy allows remote shell access to the host through the PatchMon agent. Unlike Docker or compliance integrations, this has direct security implications:

- It opens an SSH connection path through the agent.
- It could be exploited if a PatchMon server or user account were compromised.
- The host administrator should make an informed, deliberate choice to enable it.

For these reasons, `ssh-proxy-enabled` **cannot be toggled from the PatchMon UI or pushed from the server**. If the server attempts to initiate an SSH proxy session while this is disabled, the agent rejects the request and returns an error message explaining how to enable it.

##### How to Enable SSH Proxy

1. SSH into the host where the PatchMon agent is installed.
2. Open the config file:

```bash
sudo nano /etc/patchmon/config.yml
```

3. Find the `integrations` section and change `ssh-proxy-enabled` to `true`:

```yaml
integrations:
  docker: false
  compliance:
    enabled: "on-demand"
    openscap_enabled: true
    docker_bench_enabled: false
  ssh-proxy-enabled: true    # ← Change from false to true
```

4. Save the file and restart the agent:

```bash
# Systemd
sudo systemctl restart patchmon-agent.service

# OpenRC (Alpine)
sudo rc-service patchmon-agent restart

# macOS
sudo launchctl kickstart -k system/net.patchmon.agent
```

On a Mac, also turn on Remote Login. See [Remote terminal on macOS](#macos-terminal).

5. The SSH terminal feature is now available for this host in the PatchMon UI.

##### How to Disable SSH Proxy

Set `ssh-proxy-enabled` back to `false` in `config.yml` and restart the agent service. Existing SSH sessions will be terminated.

### Docker Image Update Check (`docker_update_check`) {#docker-image-update-check-docker_update_check}

Controls the Docker image update check. The check asks each image's registry which image its tag points at now and compares that with the image on the host, so PatchMon can show **Update available**, **Up to date** and the other statuses described in the Admin Guide (Docker Inventory Tour, Image Update Checks). It only requests the image digest: it never pulls an image, and the requests do not count towards Docker Hub pull rate limits. It does not look for newer version tags.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | Boolean | `true` | Runs the check whenever `integrations.docker` is `true`. Set to `false` to stop all checks on this host, including ones requested with **Check for updates** in the UI. |
| `interval_hours` | Integer (hours) | `6` | Time between automatic checks. The first check runs about 2 minutes after the agent service starts. A value below `1` falls back to `6`. |

These settings are **not server-pushable**: edit `config.yml` and restart the agent service to change them. The agent writes the block into `config.yml` with its current values whenever it saves its configuration, so it appears after an agent update even if you never added it.

#### Network access

The check runs from the host, not from the PatchMon server. Each host needs outbound HTTPS (TCP/443, or the registry's own port) to the registries its images come from, and to their login (token) service. For Docker Hub that is `registry-1.docker.io` and `auth.docker.io`. The agent honours the standard `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` environment variables.

A registry served over plain HTTP is only contacted if the Docker daemon on the host lists it under `insecure-registries`. For those registries the agent first tries HTTPS without certificate verification, then plain HTTP.

#### Registry credentials

Private registries use the logins already on the host. The agent reads `$DOCKER_CONFIG/config.json` when `DOCKER_CONFIG` is set in the agent's environment, otherwise the root user's `/root/.docker/config.json`. Where the agent runs as root, run `sudo docker login <registry>` on the host so the login lands in that file. Where it runs as `patchmon`, it cannot read `/root`, so set `DOCKER_CONFIG` as described in [Agent privilege separation](#agent-privilege-separation). Stored logins and identity tokens are supported, as are credential helpers configured with `credHelpers` or `credsStore` (the matching `docker-credential-<name>` program must be on the agent's `PATH`).

On Windows the agent runs as a system service, so it does not see a desktop user's `~/.docker/config.json`. Point it at the right file by setting `DOCKER_CONFIG` in the agent service's environment, otherwise private registries report **Unknown** because the registry rejected the request.

On macOS the agent reads the logged-in user's `~/.docker/config.json` instead of root's, but cannot use keychain credential helpers. See [Docker on macOS](#macos-docker).

Credentials are only sent to the registry they belong to, or to the login service that registry names. They are never written to the agent log and never sent to PatchMon. A registry with no login on the host is checked anonymously.

### Alpine Security Database (`apk_secdb`) {#alpine-security-database-apk_secdb}

Alpine's `apk` has no security metadata of its own, so on Alpine hosts the agent marks security updates using the Alpine security database. It reads the release branch (for example `v3.23` or `edge`) from the untagged lines in `/etc/apk/repositories`, downloads that branch's `main.json` and `community.json` from `https://secdb.alpinelinux.org/`, and marks an update as a security update when it moves the package past a version that fixed a published issue. Other operating systems ignore this block.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | Boolean | `true` | Set to `false` to stop the lookup. Updates on the host are then never marked as security updates. |

The files are cached in `/var/cache/patchmon/apk-secdb/` and fetched again at most every 6 hours. The cache is only used while that directory is owned by the user the agent runs as (`patchmon` on a converted host, otherwise root) and not writable by group or others. Each request times out after 20 seconds, follows redirects only over HTTPS to the same host, and accepts at most 8 MiB. If the database cannot be reached, the agent waits an hour before trying it again and meanwhile uses its last cached copy, or, with none, sends the report without security flags; the report itself never fails because of it. The agent logs a warning about it at most once every 6 hours. The host needs outbound HTTPS (TCP/443) to `secdb.alpinelinux.org`, and the agent honours the standard `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` environment variables.

Like `docker_update_check`, this block is **not server-pushable**: edit `config.yml` and restart the agent service to change it. The agent writes the block into `config.yml` with its current value whenever it saves its configuration.

### macOS App Store Lookup (`app_store`) {#macos-app-store-lookup-app_store}

On macOS hosts the agent checks installed Mac App Store apps for updates by asking Apple's lookup service (`itunes.apple.com`) for their current versions. Other operating systems ignore this block. What is sent, and how updates are decided, is described under [Mac App Store apps](#macos-app-store).

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `lookup_enabled` | Boolean | `true` | Set to `false` to stop the lookup. App Store apps are still listed, with their installed version, but never shown as outdated, and nothing is sent to Apple. |

This block is **not server-pushable**: edit `config.yml` and restart the agent with `sudo launchctl kickstart -k system/net.patchmon.agent`. On macOS the agent writes the block into `config.yml` with its current value whenever it saves its configuration.

### Apt Download Retries (`apt`) {#apt-download-retries-apt}

apt-based hosts (Debian, Ubuntu and derivatives) only, from agent 2.1.8. Other operating systems ignore this block.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `disable_retries` | Boolean | `true` | When `true`, PatchMon patch runs call `apt-get --with-new-pkgs upgrade` (`apt-get dist-upgrade` on Proxmox) and `apt-get --only-upgrade install` with `-o Acquire::Retries=0`. Set to `false` to restore apt's own retry behaviour. A missing key counts as `true`. |

With retries off, apt does not retry a failed or redirected download, which protects PatchMon patch runs against CVE-2026-109518. A transient mirror failure then fails the patch run instead of being retried. `apt-get update` and dry runs keep apt's normal retries. The compliance scanner install always runs with retries off, whatever this key says. On Univention Corporate Server, **Patch all** runs `univention-upgrade`, which this setting does not cover; patching selected packages is covered.

This block **is server-driven**: the value comes from **Settings → Agent Updates → Disable apt download retries**. The agent saves the server's value when it starts and when the setting changes, so a hand edit is replaced. A server older than 2.1.8 sends no value and leaves the key as it is.

### Upgrade Method on Proxmox {#upgrade-method-on-proxmox}

On Proxmox VE, Backup Server and Mail Gateway, the agent (2.2.0 or later) ends `config.yml` with a comment:

```yaml
# Upgrade method: Full upgrade (dist-upgrade), because this is a Proxmox VE host.
# Detected on this host. It is not a setting.
```

It is information only. The agent's root helper detects Proxmox itself each time it patches and never reads the method from `config.yml` or the server, so changing or deleting the comment has no effect.

### How `config.yml` Is Generated

#### Initial Generation (Installation)

The `config.yml` file is created during agent installation by the `patchmon_install.sh` script. The installer generates a fresh config with:

- `patchmon_server` set to the server URL used during installation
- `host_id` set to the ID of the host the install command was generated for (2.1.4 and later)
- `skip_ssl_verify` set based on whether `-k` curl flags were used
- All integrations set to `false` (Docker, compliance, SSH proxy)
- `package_cache_refresh_mode` set to `"always"`, with `package_cache_refresh_max_age: 60`
- Standard file paths for credentials and logs

```bash
# What the installer generates:
cat > /etc/patchmon/config.yml << EOF
# PatchMon Agent Configuration
# Generated on $(date)
host_id: "3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41"
patchmon_server: "https://patchmon.example.com"
api_version: "v1"
credentials_file: "/etc/patchmon/credentials.yml"
log_file: "/etc/patchmon/logs/patchmon-agent.log"
log_level: "info"
skip_ssl_verify: false
package_cache_refresh_mode: "always"
package_cache_refresh_max_age: 60
integrations:
  docker: false
  compliance:
    enabled: false
    openscap_enabled: true
    docker_bench_enabled: false
  ssh-proxy-enabled: false
EOF

chmod 600 /etc/patchmon/config.yml
```

The installer does not write `config_version`. The agent adds it the first time it loads the file, which is during the installer's own connectivity check, before the service starts. The Windows installer writes the same `host_id` key, and passes `--host-id` to `config set-api` when it updates an existing configuration.

#### Reinstallation Behaviour

If you run the install command on a Linux, FreeBSD or macOS host that already has a configuration:

1. The installer **checks if the existing configuration is valid** by running `patchmon-agent ping`.
2. If the ping succeeds, the installer **exits without overwriting**. The existing configuration is preserved. There are two exceptions on Linux, where it installs again: the agent's service (systemd or OpenRC) has not run for 15 seconds, or you passed `PATCHMON_RUN_AS_ROOT=1` on a host whose agent runs as `patchmon`.
3. When it installs again, for one of these reasons or because the ping fails or the binary is missing, the installer on Linux and FreeBSD:
   - Creates a timestamped backup: `config.yml.backup.YYYYMMDD_HHMMSS`
   - Keeps only the last 3 backups (older ones are deleted)
   - Writes a fresh `config.yml`, so copy across any settings you had changed by hand

   On macOS it enrols the Mac again.

On these systems, running the install command on a healthy agent does not change your configuration. On Windows the installer always installs again: see [Re-running the Installer on an Already-Enrolled Host](#re-running-the-installer-on-an-already-enrolled-host).

### How `config.yml` Is Regenerated / Updated at Runtime

The agent updates `config.yml` automatically in several scenarios. These are in-place updates: the agent reads the file, modifies the relevant field, and writes it back. Your other settings (including `ssh-proxy-enabled`) are preserved.

#### Server-Driven Updates

| Trigger | What Changes | How |
|---------|-------------|-----|
| **Agent startup** | `update_interval`, `report_offset` | Agent fetches the current interval from the server. If it differs from config, the agent updates config.yml. |
| **Agent startup** | `integrations.docker`, `integrations.compliance` | Agent fetches integration status from the server. If it differs from config, the agent updates config.yml. |
| **Agent startup** | `apt.disable_retries` | Agent fetches the global apt retries setting from the server. If it differs from config, the agent updates config.yml. |
| **WebSocket: `settings_update`** | `update_interval`, `report_offset` | Server pushes a new interval. Agent saves it and recalculates the report offset. |
| **WebSocket: `settings_update`** | `apt.disable_retries` | Server pushes the apt retries setting when it changes. Agent saves it; the next patch run uses it. |
| **WebSocket: `settings_update`** | `package_cache_refresh_mode`, `package_cache_refresh_max_age` | Server sends both values from **Settings → Agent Updates → Host Package Cache Refresh** when that or another setting it sends to agents changes. Agent saves them. |
| **WebSocket: `apply_config`** | `integrations.docker`, `integrations.compliance.enabled`, `integrations.compliance.openscap_enabled`, `integrations.compliance.docker_bench_enabled` | Toggling an integration in the UI is staged, not sent. The server holds it as a pending change until you press **Apply** on the host detail page, then pushes the whole integration block in one message. The agent saves it to config.yml and restarts itself. During a patch run, a reboot or an agent update it restarts once that has ended. |

#### Agent-Calculated Updates

| Trigger | What Changes | How |
|---------|-------------|-----|
| **First run** | `report_offset` | Calculated from `api_id` hash and `update_interval` to stagger reports. |
| **Interval change** | `report_offset` | Recalculated whenever `update_interval` changes. |
| **Any load where the version differs** | `config_version` | Set to the running agent's version after any newer config changes have been applied. |
| **Ping or report response** | `host_id` | Recorded from the server's response, only when `config.yml` has no `host_id` yet. |
| **CLI: `config set-api`** | `patchmon_server`, credentials, `host_id` | Running `patchmon-agent config set-api` overwrites the server URL and saves new credentials. `host_id` is set from `--host-id`, kept when the API ID is unchanged, and cleared then re-learned when the API ID changes. |
| **CLI: `config sync-host-id`** | `host_id` | Replaced with the server's value, even when a different value is present. |

#### What Is Never Changed Automatically

| Parameter | Why |
|-----------|-----|
| `ssh-proxy-enabled` | Security: requires manual host-level action |
| `log_level` | Only changed by manual edit or `--log-level` CLI flag |
| `log_file` | Only changed by manual edit |
| `credentials_file` | Only changed by manual edit or `config set-api` |
| `skip_ssl_verify` | Only changed by manual edit |
| `host_id` (when set) | A different value from the server is reported, not adopted. Only `config set-api`, `config sync-host-id`, or a reinstall replaces it |
| `docker_update_check` | Only changed by manual edit (the agent writes the defaults into the file if the block is missing) |
| `apk_secdb` | Only changed by manual edit (the agent writes the default into the file if the block is missing) |
| `app_store` | Only changed by manual edit (on macOS the agent writes the default into the file if the block is missing) |

#### Important: How SaveConfig Works

When the agent calls `SaveConfig()` internally, it writes **all parameters** back to the file. This means:

- Your `ssh-proxy-enabled` setting is **preserved** across server-driven updates.
- New integrations added in agent updates are **automatically added** to the file with their defaults (you will see them appear after an agent update).
- The file format may be slightly reorganised by the YAML serialiser (key ordering may change), but all values are preserved.
- The agent rewrites the file every time it loads it, from the settings it knows about. **Comments, and keys the agent does not recognise, are not kept.** The installer's `# Generated on` header disappears on the agent's first start; keep notes about a host elsewhere.
- A pre-2.1.4 agent does not know `host_id` or `config_version`, so if you downgrade to one (or serve an older binary through agent binary overrides), its first load removes both keys. Nothing breaks: when the agent is upgraded again, it stamps `config_version` and re-learns `host_id` from the server on its first ping.

### CLI Configuration Commands

The agent provides CLI commands for configuration management:

#### View Current Configuration

```bash
sudo patchmon-agent config show
```

**Output:**
```
Configuration:
  Server: https://patchmon.example.com
  Agent Version: 2.1.4
  Config Version: 2.1.4
  Host ID: 3b0c2f7e-6a1d-4c55-9a0e-2f1f7d9e8c41
  Config File: /etc/patchmon/config.yml
  Credentials File: /etc/patchmon/credentials.yml
  Log File: /etc/patchmon/logs/patchmon-agent.log
  Log Level: info

Docker Update Check:
  Enabled: true (requires integrations.docker)
  Interval: 6 hours

Credentials:
  API ID: patchmon_abc123def456
  API Key: Set ✅
```

#### Set API Credentials

```bash
sudo patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL>
```

Avoid pasting a real API key into a shell with persistent history or session recording. If your environment records command lines, use a temporary shell with history disabled, or update `credentials.yml` directly.

This command:
1. Validates the server URL format
2. Saves the server URL to `config.yml`
3. Saves the credentials to `credentials.yml`
4. Tests connectivity with a ping to the server
5. Reports success or failure

Add `--host-id <HOST_ID>` to set `host_id` at the same time. Without it, `host_id` is kept if the API ID is unchanged and cleared (then re-learned from the server) if it changes. See [`config set-api`](#config-set-api-configure-credentials).

#### Custom Config File Path

All commands support a `--config` flag to use an alternative config file:

```bash
sudo patchmon-agent --config /path/to/custom/config.yml ping
```

### Credentials File (`credentials.yml`)

The credentials file is separate from the config file for security isolation. It contains:

```yaml
api_id: "patchmon_abc123def456"
api_key: "your_api_key_here"
```

- **Permissions**: `600`, owned by the user the agent runs as (`patchmon` on a converted Linux host, otherwise root)
- **Written using atomic rename**: The agent writes to a temp file first, then atomically renames it. This prevents partial writes or race conditions.
- **Never contains the hashed key**: The plain-text API key is stored here; the server stores only the bcrypt hash.

### Troubleshooting

#### Config File Missing

If `/etc/patchmon/config.yml` does not exist, the agent uses built-in defaults. This means it will not know which server to connect to. Reinstall the agent or create the file manually.

#### Config File Permissions

```bash
# Should be 600. Owner: patchmon where the agent runs as that user
# (the default on Linux from 2.2.0), otherwise root.
ls -la /etc/patchmon/config.yml

# Fix the owner where the agent runs as patchmon
sudo chown patchmon:patchmon /etc/patchmon/config.yml

# Fix the owner where the agent runs as root
# (FreeBSD, macOS, cron installs, run_as_root: true)
sudo chown root /etc/patchmon/config.yml

# In both cases
sudo chmod 600 /etc/patchmon/config.yml
```

To see which user the agent runs as on Linux, run `sudo patchmon-agent harden --status`.

#### SSH Proxy Not Working

If the SSH terminal in the PatchMon UI shows an error like:

> SSH proxy is not enabled.
> To enable SSH proxy, edit the file /etc/patchmon/config.yml...

This means `ssh-proxy-enabled` is set to `false` (the default). Follow the [How to Enable SSH Proxy](#how-to-enable-ssh-proxy) instructions above.

#### Config Gets Overwritten

If you notice settings being changed unexpectedly, check:

1. **Server sync**: The `update_interval`, `apt.disable_retries` and integration toggles (Docker, compliance) are synced from the server on startup and via WebSocket, and the `package_cache_refresh_*` values via WebSocket. Changes made in the PatchMon UI will override local values for these fields.
2. **Agent updates**: After an agent update, new integration keys may appear in the file with default values.
3. **Reinstallation**: On Linux and FreeBSD, a reinstall writes a fresh `config.yml`. The installer reinstalls when its ping test fails and, on Linux, also when the agent's service is not running or you pass `PATCHMON_RUN_AS_ROOT=1` on a host whose agent runs as `patchmon`. See [Reinstallation Behaviour](#reinstallation-behaviour).
4. **Comments and unknown keys**: the agent rewrites the file from the settings it knows about every time it loads it, so comments and unrecognised keys are removed. This is expected.

Your `ssh-proxy-enabled`, `log_level`, `skip_ssl_verify`, and file path settings are **never overwritten** by server sync.

#### Viewing Debug Logs

```bash
sudo nano /etc/patchmon/config.yml
# Change: log_level: "debug"
# Then restart the service and follow the log
sudo systemctl restart patchmon-agent.service
sudo tail -f /etc/patchmon/logs/patchmon-agent.log
```

Only enable `debug` briefly for troubleshooting. Avoid it during active SSH sessions, since remote-access traffic is more sensitive than normal agent telemetry. Switch back to `info` once you have captured what you need.

### Example Configurations

#### Minimal Configuration

```yaml
patchmon_server: "https://patchmon.example.com"
```

All other values use defaults. The agent will function with just the server URL (and valid credentials in `credentials.yml`).

#### Full Configuration with SSH Proxy Enabled

```yaml
patchmon_server: "https://patchmon.internal.company.com"
api_version: "v1"
credentials_file: "/etc/patchmon/credentials.yml"
log_file: "/etc/patchmon/logs/patchmon-agent.log"
log_level: "info"
skip_ssl_verify: false
update_interval: 30
report_offset: 847
integrations:
  docker: true
  compliance:
    enabled: "on-demand"
    openscap_enabled: true
    docker_bench_enabled: false
  ssh-proxy-enabled: true
```

#### Self-Signed SSL with Debug Logging

```yaml
patchmon_server: "https://patchmon.lab.local"
api_version: "v1"
credentials_file: "/etc/patchmon/credentials.yml"
log_file: "/etc/patchmon/logs/patchmon-agent.log"
log_level: "debug"
skip_ssl_verify: true
update_interval: 60
integrations:
  docker: false
  compliance:
    enabled: false
    openscap_enabled: true
    docker_bench_enabled: false
  ssh-proxy-enabled: false
```

---

## Chapter 12: Server Troubleshooting {#server-troubleshooting}

### Overview

This page covers diagnosing and fixing PatchMon 2.0 **server** problems on a Docker Compose deployment. It covers container startup failures, database and Redis issues, CORS, WebSocket, reverse-proxy, and admin recovery scenarios.

If the problem is on the **agent** side (won't start, can't reach the server, credentials file missing), jump to [Agent Troubleshooting](#agent-troubleshooting) instead.

#### Reference Architecture

A stock `docker-compose.yml` deployment runs three containers on the `patchmon-internal` bridge network:

| Service | Image | Port (exposed) | Depends on |
|---------|-------|----------------|-----------|
| `server` | `ghcr.io/patchmon/patchmon-server:latest` | `${PORT:-3000}:${PORT:-3000}` | `database`, `redis` |
| `database` | `postgres:17-alpine` | not exposed | n/a |
| `redis` | `redis:7-alpine` | not exposed | n/a |

The `server` container embeds the Go HTTP server, the frontend, the queue worker, and the migration runner. No separate migration job is needed. In front of it you typically run Nginx / Traefik / Caddy / Cloudflare that terminates TLS and forwards to `server:3000`, or to whichever port you set `PORT` to.

### Gathering Diagnostic Info

Before attempting any fix, capture the current state of the stack. These commands are safe and non-destructive.

> **If the server logs look empty, check `ENABLE_LOGGING`.** It defaults to `true` from 2.0.3, but an explicit `false` silences the server completely, and `false` was the default on 2.0.2 and earlier. With it off, `docker compose logs server` shows container lifecycle output and nothing from PatchMon itself, so do not read anything into the silence.

```bash
# In the directory where your docker-compose.yml lives

# 1. Show container state (Up / Restarting / Exit)
docker compose ps

# 2. Server logs (last 200 lines)
docker compose logs --tail 200 server

# 3. Everything (server + database + redis)
docker compose logs --tail 200 --timestamps

# 4. Follow logs live
docker compose logs -f server

# 5. Health check (from the Docker host)
curl http://localhost:3000/health
# expected: 200 OK, body "healthy"

# 6. Health check as JSON
curl -H 'Accept: application/json' http://localhost:3000/health
# expected: {"status":"ok","database":"ok","redis":"ok"}

# 7. Resource usage
docker stats --no-stream
```

#### Following One Agent in the Server Log

Log lines about an agent name its host with `host_id`, the ID in the address of the host's page (`/hosts/<host_id>`):

```bash
docker compose logs server | grep '<host_id>'
```

Where the server knows only the API ID an agent presented, for example while the database is unreachable, the line carries `agent_ref` instead. It is the first 12 characters of the SHA-256 hash of the API ID, so it does not reveal the API ID. The `agent ws connected` line, logged each time an agent connects, carries both `host_id` and `agent_ref`. You can also work it out from the API ID on the host's page:

```bash
printf '%s' 'patchmon_a1b2c3d4e5f60718' | sha256sum | cut -c1-12
```

#### Health Endpoint

The health endpoint at `/health` is **public and unauthenticated** and reports the status of both the Postgres connection and the Redis connection. A `503 Service Unavailable` from `/health` means at least one dependency is down. Redis counts as down when it does not answer within 5 seconds, whatever `REDIS_COMMAND_TIMEOUT_MS` says.

The request's host name must be `localhost`, `127.0.0.1` or listed in `CORS_ORIGIN`. A check by any other IP address gets 403 `host_mismatch`. Give the monitor the URL your users open, or let it send `Host: localhost`. In a Kubernetes `httpGet` probe, set the `Host` header to `localhost`, or use a `tcpSocket` probe.

Point uptime monitors and load balancer checks at `/health` on the server's root, not under `/api/v1`. `/api/v1/health` is not a health endpoint: the server answers it with the web interface and status `200` whatever state the database and Redis are in.

Check the values of your `.env` without leaking secrets:

```bash
# Show keys only (no values) -- safe to share in a bug report
grep -v '^#' .env | grep '=' | cut -d= -f1 | sort
```

Check what the server uses at runtime:

- Sign in to PatchMon as a user with the **Manage Settings** permission.
- Go to **Settings → Environment**.
- **Value** shows the value in use and **Source** shows where it comes from: `.env`, the database or the built-in default.
- If a variable has a value both in `.env` and in the database, a note at the top of the page says so. `.env` always wins, but it is worth removing one of the two.

### 1. Container Won't Start / Crashes on Boot

#### Symptoms

- `docker compose ps` shows `server` in state `Restarting` or `Exited (1)`.
- `docker compose logs server` shows an error immediately and the container loops.

#### Diagnose

```bash
docker compose logs --tail 100 server
```

Look at the first 30 lines. The crash cause is almost always logged right there.

#### Common Causes and Fixes

| Log line | Cause | Fix |
|----------|-------|-----|
| `config: DATABASE_URL is required` | `DATABASE_URL` is empty or missing from `.env` | Set `DATABASE_URL=postgresql://user:pass@database:5432/patchmon?sslmode=disable` in `.env` and `docker compose up -d`. |
| `config: JWT_SECRET is required` | `JWT_SECRET` is missing | Generate one: `openssl rand -base64 48`. Add to `.env`. |
| `migrations failed: ...` | Database migration error at boot | See **Database Migration Errors** below. |
| `database: ...: connect: connection refused` | Postgres is not yet healthy or `DATABASE_URL` hostname is wrong | `docker compose ps database` and ensure it shows `healthy`. The hostname in `DATABASE_URL` must match the service name in `docker-compose.yml` (`database`, not `localhost`). |
| `redis: ... NOAUTH Authentication required` | Server is connecting to Redis without a password but Redis has one set | Set `REDIS_PASSWORD` to the same value as the one passed to `redis-server --requirepass` in `docker-compose.yml`. Both are read from the same `.env`. |
| `encryption key (set AI_ENCRYPTION_KEY, SESSION_SECRET or DATABASE_URL): ...` | No encryption key could be derived, so the server does not start. | Set `AI_ENCRYPTION_KEY` in `.env` (see **Encryption Keys**). |

#### Escape Hatch: Start a Shell in the Server Image

If the container crashes too fast to inspect, run it with an override command:

```bash
docker compose run --rm --entrypoint /bin/sh server
```

From the resulting shell you can `env | grep -E 'DATABASE_URL|REDIS|JWT'` and test the database port with `nc -zv database 5432`. The server image contains no Redis tools; test Redis from its own container, as shown under [Redis Connection Refused](#redis-connection-refused).

### 2. Database Migration Errors at Boot

#### Symptoms

```
[fatal] migrations failed: Dirty database version N. Fix and force version.
```

#### Background

PatchMon uses `golang-migrate` with embedded SQL files. On every server start, the server runs pending migrations before opening its HTTP listener. A **dirty** state means a previous migration started and crashed mid-way. The `schema_migrations` table records the version but the `dirty` column is `true`.

From v2.1.1 onwards the server prints the recovery SQL for you, naming the database and the exact statement to run, so in most cases you can follow that block instead of working it out by hand:

```
[migrate] Migration 42 did not complete on database "patchmon_db", so it is marked dirty and
[migrate] no further migrations will run against it until that marker is cleared.
...
[migrate]   UPDATE schema_migrations SET version = 41, dirty = false;
```

One exception: if the dirty version is `1`, there is no earlier version to rewind to. Run `DELETE FROM schema_migrations;` instead, which clears the migration marker only and touches no application data, then let the server re-run migrations from the beginning. The server prints this variant automatically.

#### Fix: Stuck on Dirty

When the server logs report `Dirty database version N. Fix and force version.`, the simplest path is to connect directly to Postgres, confirm whether the migration's actual work landed, and either mark the version clean or rewind one step so the migration re-runs. PatchMon's migrations are written to be idempotent, so re-running a clean migration is safe.

The example below uses the v2.0.2 dirty-30 case (migration `000030_v1-5-0_compliance_scan_dedup`, which adds the partial unique index `idx_compliance_scans_host_profile_completed`). Substitute the version number from your own log line.

##### 1. Connect to the database

**Community script (Proxmox LXC, bare-metal Postgres):**

```bash
sudo -u postgres psql -d patchmon_db
```

**Docker:**

```bash
docker compose exec database psql -U patchmon_user -d patchmon_db
```

(Use whatever `POSTGRES_USER` / `POSTGRES_DB` you have set in `.env`. The defaults are `patchmon_user` / `patchmon_db`. Note the compose service is named `database`, not `postgres`.)

##### 2. Check what actually migrated

```sql
-- Current migration state. Should show version=30, dirty=t
SELECT * FROM schema_migrations;

-- Did migration 30 finish creating its index?
SELECT indexname FROM pg_indexes
WHERE indexname = 'idx_compliance_scans_host_profile_completed';
```

##### 3. Pick one of these

**A. Index exists.** Migration 30's work is already done. This is the most common case, and the failure was usually a connection blip after the DDL had already committed. Mark the row clean and let migrations continue from 31:

```sql
UPDATE schema_migrations SET dirty = false WHERE version = 30;
```

**B. Index does NOT exist.** Migration 30 died before the `CREATE INDEX` ran. Roll the marker back to 29 and let PatchMon re-run 30 cleanly on the next boot:

```sql
UPDATE schema_migrations SET dirty = false, version = 29;
```

##### 4. Restart PatchMon

After updating `schema_migrations`, exit psql and restart:

- **Community script (LXC):** reboot the container, or `sudo systemctl restart patchmon-server` and tail the log with `sudo journalctl -u patchmon-server -f`.
- **Docker:** `docker compose down && docker compose up -d`, then `docker compose logs -f server`.

You should see the remaining migrations applied, then `server listening`.

#### Fix: Stuck on Dirty 98 After Upgrading to v2.2.0

Migration `000098` builds an index on `patch_runs` without locking the table against writes from other sessions. It waits for transactions that were already open on the database to finish first, so a long-running backup or query can make the first start after the upgrade take longer.

If the build is interrupted (the connection drops, or Postgres cancels it), the database is left dirty at 98. Connect to the database as shown above and check the index:

```sql
SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('patch_runs_validation_run_id');
```

If it returns `f`, drop the half-built index first, as its own statement (not inside `BEGIN`):

```sql
DROP INDEX CONCURRENTLY IF EXISTS patch_runs_validation_run_id;
```

Then, whatever the check returned:

```sql
UPDATE schema_migrations SET version = 97, dirty = false;
```

and restart PatchMon. If you skip the drop when the index is invalid, migration `000100` notices it and rebuilds it, but that rebuild locks `patch_runs` until it finishes.

#### Fix: Stuck on Dirty 42 After Upgrading to v2.1.0

v2.1.0 shipped a migration (`000042`) that failed on a small number of installs with:

```
cannot set path in scalar (22023)
```

This happens when the `host_down` row in `alert_config` stores its `metadata` as the JSON value `null` rather than an empty object, which the migration did not allow for. The migration rolls back cleanly when it fails, so nothing is half-applied, but the database is left dirty at 42 and the server crash-loops.

**Upgrade to v2.1.1 or later first.** The migration is fixed there and handles that value correctly. Rewinding on v2.1.0 will just fail the same way on the next boot.

Once you are on the fixed image, connect to the database as shown above and rewind one step:

```sql
UPDATE schema_migrations SET version = 41, dirty = false;
```

Then restart. Migration 42 re-runs and succeeds.

> **Only mark a migration clean** after you've verified the schema is actually consistent. Forcing onto an inconsistent schema hides the problem until the next migration.

#### Fix: Duplicate Usernames or Emails Block Startup {#fix-duplicate-usernames-or-emails}

Usernames and email addresses are unique regardless of letter case, so `Bob` and `bob` cannot both exist. A username also cannot equal another account's email address, because sign-in accepts either. New or changed usernames cannot contain `@` at all; existing usernames that contain `@`, including an account's own email used as its username, keep working. The database enforces this with the unique indexes `users_username_lower_key` and `users_email_lower_key`, and with the `user_identifiers` table, which holds every account's lower-cased username and email under one unique key. Older versions only enforced exact matches within each column, so an install can already hold accounts that collide. If it does, the migration that adds these refuses to run, changes nothing, and the server stops with:

```
[fatal] migrations failed: migration up (core): migration failed: PatchMon cannot make usernames and emails unique regardless of letter case, because the users table already holds values that collide once case is ignored, or a username equal to another account's email. users.username: bob (2 rows: 'Bob', 'bob'). username matching another account's email: erin@example.com (username 'erin@example.com' of user 3f2a..., email 'Erin@Example.com' of user 9c41...). ...
```

The message lists up to 20 collisions of each kind; the queries in step 1 list them all. The migration is left marked dirty, so the next start prints the `[migrate]` dirty-marker block described above instead of this list. Do not clear the marker until the duplicates are resolved, or the migration fails again.

With the stock compose file the `server` service has `restart: unless-stopped`, so Docker keeps restarting it and the list is only printed by the first of those starts. To find it, run `docker compose logs server | grep -m1 'cannot make usernames'`. Stop the loop while you work with `docker compose stop server`; the `database` service stays up.

The database is now part-way through the upgrade: the migrations before this one are applied and stay applied. The version you upgraded from will not start against it, so either finish the upgrade with the steps below or restore the database backup you took beforehand (see [Before you upgrade to 2.2.0](#before-you-upgrade-to-2-2-0)).

##### 1. List the duplicates

Connect to the database as in step 1 of "Fix: Stuck on Dirty" above, then run:

```sql
SELECT LOWER(username) AS duplicate, id, username, email, role, is_active,
       oidc_sub IS NOT NULL AS sso_linked, discord_id IS NOT NULL AS discord_linked,
       last_login, created_at
FROM users
WHERE LOWER(username) IN (SELECT LOWER(username) FROM users GROUP BY 1 HAVING COUNT(*) > 1)
ORDER BY 1, last_login DESC NULLS LAST;

SELECT LOWER(email) AS duplicate, id, username, email, role, is_active,
       oidc_sub IS NOT NULL AS sso_linked, discord_id IS NOT NULL AS discord_linked,
       last_login, created_at
FROM users
WHERE LOWER(email) IN (SELECT LOWER(email) FROM users GROUP BY 1 HAVING COUNT(*) > 1)
ORDER BY 1, last_login DESC NULLS LAST;

SELECT LOWER(a.username) AS duplicate,
       a.id AS username_owner_id, a.username, a.last_login AS username_owner_last_login,
       b.id AS email_owner_id, b.email, b.last_login AS email_owner_last_login
FROM users a
JOIN users b ON LOWER(b.email) = LOWER(a.username) AND b.id <> a.id
ORDER BY 1;
```

The third query lists accounts whose username is another account's email address.

##### 2. Decide which account keeps the name

In each group, keep the account the person actually uses: normally the one with the most recent `last_login`, or the one that is SSO or Discord linked. Check the role too, so you do not leave an administrator signing in to a lesser account.

##### 3. Rename or deactivate the others

Give every other account in the group a name or address that no longer collides. Renaming keeps the account's history, so prefer it to deleting:

```sql
-- Username collision: append a suffix to the account you are not keeping
UPDATE users SET username = username || '_dup_' || LEFT(id, 8), updated_at = NOW()
WHERE id = '<id of the account to rename>';

-- Email collision: give the account a different address, and deactivate it if nobody uses it
UPDATE users SET email = '<new unique address>', is_active = false, updated_at = NOW()
WHERE id = '<id of the account to change>';
```

The two statements are not alternatives. An account that appears in both the username list and the email list, such as `Bob` with `Bob@Example.com` next to `bob` with `bob@example.com`, needs both.

For a username that equals another account's email, rename the username with the first statement, unless the email belongs to the account nobody uses, in which case change that email with the second. The renamed username keeps its `@`, for example `erin@example.com_dup_3f2a91c0`. That is valid for an existing account, and the person can sign in with it.

Run all three queries from step 1 again. They must return no rows.

##### 4. Clear the marker and restart

Clear the marker so the migration runs again:

```sql
UPDATE schema_migrations SET version = 86, dirty = false;
```

This is the same statement the `[migrate]` block prints on the next start. Then restart PatchMon as in step 4 of "Fix: Stuck on Dirty" (`docker compose up -d` is enough if you stopped the server earlier). The migration runs again, creates the indexes and the `user_identifiers` table, and the server starts. Tell the affected people about any username or email you changed: they sign in with the new one from then on.

##### Later: a name stays blocked after its account was deleted

This applies only to a server that has completed this migration. The `user_identifiers` table does not exist before then, so do not run these statements while recovering from the failed start above. If a name stays blocked after its account was deleted with triggers disabled, list and remove leftover `user_identifiers` rows that no longer belong to any account with `SELECT * FROM user_identifiers ui WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id = ui.user_id);` followed by `DELETE FROM user_identifiers ui WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.id = ui.user_id);`.

#### Fix: Run Migrations Manually

The server runs migrations automatically at startup, so you normally never need to run them by hand.

The Docker image does not ship a separate migration tool. Migrations are embedded in the server binary and there is no `migrate` command inside the container, so drive them by restarting the server and reading its logs, and inspect or adjust state with SQL as shown above:

```sql
-- Show current version
SELECT * FROM schema_migrations;
```

If you are building from source, `make build-migrate` in `server-source-code/` produces a standalone `migrate` CLI supporting `up`, `down`, `force VERSION`, and `version`. It needs `DATABASE_URL` set and is not part of any released image.

### 3. "CORS Error" in the Browser

#### Symptoms

- Browser DevTools network panel shows `OPTIONS /api/v1/...` returning 403/404 with `No 'Access-Control-Allow-Origin' header`.
- Login or wizard requests fail silently.

#### Cause

`CORS_ORIGIN` does not match the URL the user's browser is hitting. `CORS_ORIGIN` accepts a single origin or a comma-separated list of origins, and each entry must be the origin the browser uses (protocol + host + port, no path). Spaces around commas, a trailing slash and upper-case letters are tolerated. Common mismatches:

- `.env` has `CORS_ORIGIN=http://localhost:3000` but users access PatchMon at `https://patchmon.example.com`.
- `CORS_ORIGIN=https://patchmon.example.com` but users access via `https://patchmon.example.com:8443`.
- An entry without a scheme (`patchmon.example.com` instead of `https://patchmon.example.com`). The server logs a warning at startup and the Settings UI refuses to save it.
- PatchMon is reached from more than one URL (e.g. an external domain and an internal LAN address) but only one is listed.

#### Fix

Set `CORS_ORIGIN` to the **exact origin** the browser uses (protocol + host + port, no path):

```
# .env
CORS_ORIGIN=https://patchmon.example.com
```

For multiple allowed origins (e.g. staging and production share a database during migration, or users reach PatchMon on both an external and internal URL), comma-separate them:

```
CORS_ORIGIN=https://patchmon.example.com,https://staging.patchmon.example.com
```

Then apply it:

```bash
docker compose up -d server
```

`docker compose restart` does not read `.env` again. Use `docker compose up -d server`, which recreates the container with the new values.

#### Alternative: Settings UI

You can also set `CORS_ORIGIN` in **Settings → Environment**, as long as it is not set in `.env`: the value in `.env` always wins. The change takes effect after a server restart, and here `docker compose restart server` is enough. The UI refuses values that are not origins, such as a bare hostname without `https://`.

### 4. Agent Can't Connect Over WebSocket

#### Symptoms

- Agents check in via HTTP reports (the **Reporting** pill is green) but the **WS** pill is red in the Hosts list.
- Agent log shows repeated `websocket: bad handshake` or reconnection loops.
- The "Waiting for Connection" screen after enrolment gets past **Waiting** to **Connected** slowly or never.

If the agent log names a status, it tells you which side to look at:

- `server temporarily unavailable (HTTP 503)`: the server is up but cannot reach its database. The agent's credentials are fine and it keeps retrying; see [503 from PatchMon itself](#database-unavailable).
- `server rejected the agent credentials (HTTP 401)`: the host's API ID or key is wrong or was regenerated. Re-enrol the host or update its `credentials.yml`.
- No status, only `bad handshake`: the request never reached PatchMon intact. Carry on with the proxy checks below.

#### Cause

The agent opens a WebSocket at `GET /api/v1/agents/ws` with `Upgrade: websocket` / `Connection: Upgrade`. If your reverse proxy is **not forwarding those headers**, the upgrade handshake fails and the connection falls back to HTTP, which the agent then drops.

#### Fix: Nginx

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_http_version 1.1;

    # Required for WebSocket upgrade
    proxy_set_header Upgrade    $http_upgrade;
    proxy_set_header Connection $connection_upgrade;

    proxy_set_header Host              $host;
    proxy_set_header X-Real-IP         $remote_addr;
    proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;

    # Don't time out long-lived connections (WS, SSE, patching streams)
    proxy_read_timeout 86400s;
    proxy_send_timeout 86400s;
}

# Top of the config:
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}
```

#### Fix: Traefik

Traefik forwards the required headers by default. You normally do not need extra config. If you have a custom `headers` middleware, make sure it does not strip `Upgrade` / `Connection`.

#### Fix: Caddy

```caddyfile
patchmon.example.com {
    reverse_proxy 127.0.0.1:3000
    # Caddy auto-handles WebSocket upgrades -- nothing extra needed.
}
```

#### Fix: Cloudflare

Cloudflare's free tier supports WebSocket but check the dashboard: **Network → WebSockets → On**.

#### Verify the Fix

From the server host (not the agent host), this should return `401` with the text `Missing API credentials`:

```bash
curl -i -N \
  -H "Connection: Upgrade" \
  -H "Upgrade: websocket" \
  -H "Sec-WebSocket-Version: 13" \
  -H "Sec-WebSocket-Key: $(openssl rand -base64 16)" \
  https://patchmon.example.com/api/v1/agents/ws
```

That answer shows the request reached PatchMon. It does not prove that the proxy passes the WebSocket upgrade on, because PatchMon checks the credentials first. For that, look for `WebSocket connected` in the log of an enrolled agent.

#### `X-Forwarded-Proto` Matters

Set `X-Forwarded-Proto $scheme` (Nginx) or equivalent in other proxies. Without this header, PatchMon treats the connection as HTTP, so cookies are not marked `Secure` and SSO is refused. SSO also needs `TRUST_PROXY=true`, the default.

### 5. 502 Bad Gateway from the Reverse Proxy

#### Symptoms

- Browser shows `502 Bad Gateway` or `503 Service Unavailable`.
- Nginx log shows `upstream prematurely closed connection` or `connect() failed (111: Connection refused)`.

#### Diagnose

```bash
# 1. Is the server container up?
docker compose ps server

# 2. Is it healthy?
curl http://localhost:3000/health

# 3. Can the reverse proxy reach the container?
#    From the reverse-proxy host:
curl -v -H 'Host: localhost' http://<server-host>:3000/health
```

#### Common Fixes

- **Container not running**: `docker compose up -d server`.
- **Health check failing**: follow **1. Container Won't Start** above.
- **Wrong upstream port**: the default is `3000`. If you changed `PORT` in `.env`, update the reverse-proxy config to match.
- **Firewall blocking 3000**: if the reverse proxy is on a different host, open TCP/3000 between them, or bind the container on a UNIX socket / private interface.
- **Healthcheck grace too short**: on slow storage, Postgres may take 20-60 s to become healthy on first boot. Increase `start_period` on the `database` and `redis` healthcheck, or simply wait.

#### 503 from PatchMon Itself (Database Unavailable) {#database-unavailable}

When PatchMon is running but cannot reach Postgres (the database container is restarting, a failover is in progress, or the connection limit is exhausted), it answers sign-in, session and agent requests with `503` and `{"error":"Temporarily unavailable, try again shortly"}`, plus a `Retry-After` header. It does not treat the outage as a failed sign-in:

- Signed-in users stay signed in. A page that is already open shows errors until the database is back; a page loaded during the outage shows **Server not available** with a **Try again** button that reloads once the database is reachable.
- A sign-in attempt during the outage is not counted towards the login lockout.
- Agents keep their credentials and retry. Patch results that could not be delivered are kept on the host and sent again later.
- The server log has one `lookup failed` error line per refused request, naming the lookup and the database error.

Check the database first: `docker compose ps database`, then `docker compose logs --tail 100 database`. `curl http://localhost:3000/health` reports the database as down while this lasts. No action is needed on the hosts once the database is back.

### 6. Redis Connection Refused / NOAUTH {#redis-connection-refused}

#### Symptoms

```
redis: dial tcp redis:6379: connect: connection refused
```

or

```
redis: NOAUTH Authentication required.
```

#### Cause

- **Connection refused**: the `redis` container is not running or crashed.
- **NOAUTH**: the server is connecting with no password (or the wrong one) while Redis requires one.

#### Fix

The `docker-compose.yml` starts Redis with:

```yaml
redis:
  command: redis-server --requirepass ${REDIS_PASSWORD}
```

Both the server and Redis read `REDIS_PASSWORD` from the same `.env`. If you change it, **restart both**:

```bash
docker compose up -d redis server
```

Verify from inside the network:

```bash
docker compose exec redis sh -c 'redis-cli --no-auth-warning -a "$REDIS_PASSWORD" ping'
# expected: PONG
```

Check the server sees the right password:

```bash
docker compose exec server env | grep REDIS_
```

> If you set `REDIS_PASSWORD` with special shell characters (`$`, `!`, space), Docker Compose may mis-quote them. Stick to alphanumerics + `-_` for the password or wrap it in single quotes in `.env`.

### 7. Upload / Body-Limit Errors

#### Symptoms

- Agent reports fail with HTTP 413 `Request Entity Too Large`.
- A host shows a red **Report rejected** badge in the Hosts list and a **Package data is out of date** warning on its page, while its Reporting status stays green.
- Web UI pages showing very large tables (huge Docker inventory, thousands of packages) return 413 on save.
- Agent uploads fail with HTTP 503 and `The server is busy with other large requests`.

#### Cause

PatchMon caps JSON request bodies to protect against memory exhaustion. Four separate limits apply:

| Env var | Default | What it caps |
|---------|---------|---------------|
| `JSON_BODY_LIMIT` | `5` (MB) | Every endpoint without a limit of its own: UI API and settings, and also Docker data and patch results from agents. Above 8 MB it changes nothing for the output of a patch run, which has a fixed limit of 8 MB. |
| `AGENT_UPDATE_BODY_LIMIT` | `5` (MB) | `POST /api/v1/hosts/update` only: the agent report payload. |
| `COMPLIANCE_BODY_LIMIT` | `20` (MB) | `POST /api/v1/compliance/scans` only: OpenSCAP and Docker Bench results. |
| `AGENT_PING_BODY_LIMIT` | `64` (KB) | `POST /api/v1/hosts/ping` only. |

An unsuffixed value is read as **megabytes**, except `AGENT_PING_BODY_LIMIT`, where it is read as kilobytes. You can also write the unit explicitly, e.g. `20mb`.

No limit can be set above **32 MB**. A larger value is reduced to 32 MB rather than rejected, so an existing setting keeps working after an upgrade. In `.env`, a value that is not a positive number (blank, zero, negative, or not a size at all) is ignored and the default applies. **Settings > Environment** refuses such a value instead and the save fails with a message naming the setting. The 32 MB ceiling exists because the server tries to stay under 256 MB of memory (`GOMEMLIMIT`) and a single request is several times its own size once decoded.

A request from a signed-in user can also hold at most 100,000 values (entries of lists and objects) and 100 levels of nesting. The 413 then says `it holds more than 100,000 values` or `it is nested more than 100 levels deep`. Raising a limit does not change that; send the request in smaller parts.

Some endpoints accept less, and raising `JSON_BODY_LIMIT` does not change that: 64 KB for signing in, the first set-up, enrolment and calls from AI assistants (`/mcp`, which also takes at most 1,000 values per call), and 256 KB for PatchMon's own AI features.

A host with thousands of packages + Docker can breach the 5 MB agent report default. Compliance is the more common cause of a breach: a 900-rule OpenSCAP profile carries roughly 14 KB of description and remediation text per rule, so results comfortably exceed 10 MB, and one submission can carry an OpenSCAP scan and a Docker Bench scan together. When the compliance limit is the one being hit, the agent log names it:

```
compliance data request failed with status 413: Scan results exceed the 20mb COMPLIANCE_BODY_LIMIT...
```

#### Fix

Raise the limits in `.env`:

```
JSON_BODY_LIMIT=10
AGENT_UPDATE_BODY_LIMIT=8
COMPLIANCE_BODY_LIMIT=32
```

`32` is the highest value accepted. All four are also editable from **Settings > Environment** in the web UI, which takes effect without a restart.

After raising `AGENT_UPDATE_BODY_LIMIT`, press **Fetch report** on each affected host. Once refused, the agent holds back its package report for an hour or more (doubling up to 12 hours) rather than uploading it on every check-in, so without **Fetch report** or an agent restart the fix can take that long to show. A report is also refused, with the same 413, when it lists more than 10,000 packages or when one of its lists or texts is too long; no limit change fixes those.

Apply it:

```bash
docker compose up -d server
```

If you are fronting PatchMon with Nginx, also raise its limit, otherwise Nginx 413s before the server sees the body. It must be at least as large as the biggest PatchMon limit:

```nginx
client_max_body_size 40m;
```

#### Limits on List Entries and Texts

The server counts the entries of every list in an agent's upload before it reads the upload. Above a limit it answers 413 with the name of the list. The limits are fixed, and well above what large hosts send:

| Upload | Most entries |
|--------|--------------|
| Host report | 10,000 packages, 10,000 repositories, 1,000 DNS servers. Network interfaces: 300,000 values, which is about 15,000 interfaces with one address each. Disks: 100,000 values |
| Check-in | 20,000 disks |
| Compliance scan | 5,000 scans and 50,000 rule results in one upload |
| Docker | 10,000 containers, 20,000 images, 20,000 volumes, 10,000 networks, 200,000 container labels |
| Patch results | 200 updates. The server leaves the updates out of a longer final result and keeps the rest of it. Above 5,000 it refuses the upload |

One text in an upload can have 1 MB, and the output of a patch run 8 MB. The longest rule text in the OpenSCAP content that ships with PatchMon has about 55 KB.

What the server stores is shorter still. It cuts a longer text and does not refuse the upload:

| Text | Most it keeps |
|------|---------------|
| Host details such as CPU model, kernel and uptime, package and repository names, versions, image names | 512 bytes |
| Host name | 255 bytes |
| Web addresses, reboot reason | 1 KB |
| Package description | 128 KB |
| Rule description, finding, expected and actual value | 64 KB |
| Rule remediation | 256 KB |
| Labels of one container, volume or network | 64 KB together, 8 KB for one value |
| Output of a patch run | 2 MB: the start and the end, with a line where the middle was left out |

A refused host report shows on the host page (see [Package report refused as too large](https://patchmon.net/docs/patchmon-admin-guide#package-report-refused-as-too-large) in the Admin Guide). Refused check-ins, Docker data and compliance scans appear as an error in the host's Agent Activity. Refused patch results are only in the agent's log. A host that reaches one of these limits usually has a fault of its own, such as leftover network interfaces or volumes.

#### Most Rows in One Answer

Since 2.2.0 these lists of the web interface's API have an end. A script that reads them needs more than one request to get everything:

| Request | Most rows | The rest |
|---------|-----------|----------|
| `GET /api/v1/alerts` without `page` or `limit` | 1,000, the newest first. `total` is the number of all alerts | `page` and `limit` (up to 500) |
| `GET /api/v1/alerts/{id}/history` | 200, the newest first. `total` is the number of all entries | `page` |
| `GET /api/v1/vulnerabilities/findings` | 500. `total` is the number of all findings | Send the `next` value of the answer as `after`, until `next` is `null` |
| Names of a website in `findings` and `GET /api/v1/vulnerabilities/hosts/{id}` | 50. `server_names_total` is the number of all names | `GET /api/v1/vulnerabilities/findings/server-names` with `host_id`, `ref`, `page` and `page_size` (up to 500) |
| `affected` in `GET /api/v1/vulnerabilities/cves/{id}` | 100. `total` is the number of all rows, `hosts` the number of hosts | `page` and `page_size` (up to 500) |
| `GET /api/v1/docker/containers`, `images`, `volumes`, `networks` and `hosts` | 1,000 | `page` and `limit` |

The list of patch runs and the delivery log of notifications show the first 1,024 characters of an error. `GET /api/v1/patching/runs/{id}` has the whole error of a run.

#### Large Uploads at the Same Time

The server sets aside a fixed amount of memory for large agent uploads. When it is in use, further uploads wait, and after about 20 seconds they get a 503 with a `Retry-After` header. An upload that is still arriving after 5 seconds also gets the 503 once another one has waited 5 seconds for its place. The agent sends its host report and Docker data again at the next check-in. It tries a compliance upload up to three times, and after that a scheduled scan runs again at the next check-in, while a scan started by hand shows as failed and can be started again.

Host reports, compliance scans with Docker data, and patch results each have their own share of this memory, so that they do not hold up each other. Check-ins of up to 64 KB do not need any of it.

Requests over 64 KB from the web interface, such as a logo or an action on several thousand hosts, have a share of their own too. They wait up to 4 seconds for it to receive the request and up to 4 seconds more to process it, then the page shows `The server is busy with other large requests. Try again in a few seconds`.

Pages and API answers with a lot of data, such as a host with thousands of packages, a patch run with a long output, or the list of all packages with updates, also wait for memory of their own. After about 6 seconds without it they get the same 503. Smaller pages do not wait behind them.

If agents often get this 503, give the server more memory: set `GOMEMLIMIT` in `.env`, for example `GOMEMLIMIT=1GiB`, and run `docker compose up -d`. The memory for uploads grows with it, up to a `GOMEMLIMIT` of `2GiB`. Below `256MiB` it stays the same.

#### Limiting the Memory of the Server Container

`GOMEMLIMIT` (`256MiB` in the image) is the size the server tries to stay under. It is not a hard limit. To make sure that the server cannot take memory from the database on the same machine, set a limit on the container in a `docker-compose.override.yml` next to your `docker-compose.yml`:

```yaml
services:
  server:
    mem_limit: 1g
```

Use at least 1 GB, and at least three times `GOMEMLIMIT` if you raised it. Docker stops a container that goes over its limit and the restart policy starts it again, so a limit that is too low causes restarts. Watch `docker stats` for a few days before you lower it.

### 8. Slow Queries / Database Pressure

#### Symptoms

- API responses slow down as the number of hosts grows.
- Postgres container CPU usage sustained near 100%.
- Server logs show `context deadline exceeded` on database calls.

#### Diagnose

```bash
# Postgres activity
docker compose exec database psql -U patchmon_user -d patchmon_db \
  -c "SELECT pid, state, wait_event, query_start, substr(query, 1, 120) FROM pg_stat_activity WHERE state != 'idle';"

# Check pool stats (from the server's perspective, via health+metrics if enabled)
curl -H 'Accept: application/json' http://localhost:3000/health
```

#### Common Fixes

If the server log says at startup that the database connection pool may be undersized, set `DB_CONNECTION_LIMIT` in `.env` to the value it recommends (the default is `30`). Postgres allows 100 connections by default, so raise `max_connections` in Postgres before you go near or above that.

For all variables, see the [Environment Variables Reference](#patchmon-environment-variables-reference).

If the problem persists, enable the request logger (`ENABLE_LOGGING=true`, `LOG_LEVEL=debug`) for a short window to catch which endpoint is hot.

### 9. Admin User Locked Out

#### Situation

You are the only superadmin and you:

- Forgot your password, or
- Lost access to your TFA device and backup codes, or
- Enabled `OIDC_DISABLE_LOCAL_AUTH=true` and your IdP is now broken.

#### No Built-in CLI Reset

PatchMon has no command for resetting a password or turning off two-factor authentication: user management happens in the web UI. The workaround is to change the database directly. [Recovering administrator access](#recovering-administrator-access) restores a lost administrator account in one go; the steps below fix one thing at a time.

#### Workaround: Reset the Password via `psql`

Step 1: generate a bcrypt hash of the password you want to set. PatchMon stores passwords with bcrypt cost 12. Any language works:

```bash
# With htpasswd (from apache2-utils / httpd-tools)
htpasswd -bnBC 12 "" 'new-password-here' | tr -d ':\n'
# prints something like: $2y$12$...

# Or with Python (bcrypt library)
python3 -c 'import bcrypt; print(bcrypt.hashpw(b"new-password-here", bcrypt.gensalt(12)).decode())'
```

Note: bcrypt produces hashes starting with `$2a$12$`, `$2b$12$`, or `$2y$12$`: all three are compatible.

Step 2: connect to Postgres and update the user row:

```bash
docker compose exec database psql -U patchmon_user -d patchmon_db
```

```sql
-- See what accounts exist
SELECT id, username, email, role, is_active FROM users ORDER BY created_at;

-- Reset the password hash. Replace <bcrypt-hash> with the output from step 1.
-- Keep the single quotes and escape the hash's $ signs if your shell interprets them.
UPDATE users
SET password_hash = '<bcrypt-hash>', updated_at = NOW()
WHERE username = 'admin';

-- Confirm
SELECT username, role, is_active, updated_at FROM users WHERE username = 'admin';

\q
```

Step 3: log in with the new password and immediately rotate the credentials through the UI (Profile → Change password) to confirm the flow works, and re-enrol TFA if needed.

#### Workaround: Unlock a Locked-Out Account

After too many failed sign-ins, PatchMon refuses further attempts for `LOCKOUT_DURATION_MINUTES` (default 15). Lockouts are kept in Redis, per IP address and username. To clear all of them immediately:

```bash
docker compose exec redis sh -c 'export REDISCLI_AUTH="$REDIS_PASSWORD"; for p in "login:*" "tfa:lockout:*" "tfa:failed:*"; do redis-cli --scan --pattern "$p" | xargs -r redis-cli del; done'
```

The command prints how many entries it deleted, and nothing if there were none. If you set `REDIS_DB`, add `-n <number>` to both `redis-cli` commands.

#### Workaround: Disable TFA on an Account

This turns off two-factor authentication for one account and makes PatchMon forget the devices it remembered for it:

```sql
-- Replace 'admin' with the username, in both places
BEGIN;
UPDATE users
SET tfa_enabled = false, tfa_secret = NULL, tfa_backup_codes = NULL
WHERE username = 'admin';   -- must report UPDATE 1
UPDATE user_trusted_devices SET is_revoked = true
WHERE user_id = (SELECT id FROM users WHERE username = 'admin');
COMMIT;
```

The user can re-enrol TFA after logging in.

#### Workaround: Re-enable Local Login When OIDC is Broken

If you turned on **Disable local auth** in **Settings → OIDC / SSO**, clear it in the database:

```sql
UPDATE settings SET oidc_disable_local_auth = false;
```

then restart the server (`docker compose restart server`) so the cached SSO settings are dropped straight away. Without a restart the change takes effect within ten minutes.

If `OIDC_DISABLE_LOCAL_AUTH=true` is blocking you, edit `.env`:

```
OIDC_DISABLE_LOCAL_AUTH=false
```

then:

```bash
docker compose up -d server
```

`docker compose restart server` is not enough here: it keeps the old value, and password sign-in stays closed.

Log in with local credentials, fix the OIDC config, and flip it back.

> **Always take a database backup before running `UPDATE` statements.** The last command must print `complete` before you continue.
>
> ```bash
> [ -e patchmon-backup-$(date +%F).sql ] && echo 'STOP: this file exists already' || \
> docker compose exec -T database sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB"' > patchmon-backup-$(date +%F).sql
> grep -q '^-- PostgreSQL database dump complete' patchmon-backup-$(date +%F).sql && echo complete
> ```

### 10. Quick-Reference: When to Restart What

| Change | What to restart |
|--------|-----------------|
| Any change in `.env` (`DATABASE_URL`, `REDIS_*`, `JWT_SECRET`, `SESSION_SECRET`, `CORS_ORIGIN`, `TRUST_PROXY`, `ENABLE_HSTS`, body limits, `OIDC_*`) | `docker compose up -d server`. `docker compose restart` keeps the old values |
| Postgres config change (custom `postgresql.conf`) | `docker compose restart database` (then wait for health) |
| Redis password change | `docker compose up -d redis server` (both) |
| Reverse-proxy config | Reload your reverse proxy (`nginx -s reload`, Traefik is live, etc.) |
| Agent binary rebuilt and placed in `AGENT_BINARIES_DIR` | Nothing. Agents pick it up at their next update check, and install it only with a valid PatchMon release signature. |

### See Also

- [Agent Troubleshooting](#agent-troubleshooting): decision tree for agent-side issues.
- [Managing the PatchMon Agent](#managing-the-patchmon-agent): CLI, service, logs, update, and removal.
- [Installing the PatchMon Agent](#installing-the-patchmon-agent): enrolment walkthrough.
- [Agent Configuration Reference (config.yml)](#agent-config-yml-reference): every agent config parameter.

---

## Chapter 13: Agent Troubleshooting {#agent-troubleshooting}

### Overview

This page is a **quick-reference decision tree** for the most common PatchMon agent symptoms. Each entry points to detailed steps in [Managing the PatchMon Agent: Common Troubleshooting](#common-troubleshooting) or another relevant section. Use this page to triage, then follow the linked section for the full fix.

If the problem is on the **server** side (container crashes, database migrations, CORS, reverse proxy), go to [Server Troubleshooting](#server-troubleshooting) instead.

#### The 30-Second Triage

Before anything else, run these three commands on the affected host:

```bash
sudo patchmon-agent diagnostics    # full picture in one shot
sudo systemctl status patchmon-agent    # (or: rc-service patchmon-agent status)
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

On Windows (elevated PowerShell):

```powershell
patchmon-agent diagnostics
Get-Service PatchMonAgent
Get-Content 'C:\ProgramData\PatchMon\patchmon-agent.log' -Tail 50
```

The `diagnostics` output includes system info, configuration status, network reachability, credential validity, and the last 10 log lines. In most cases it tells you immediately which part is broken. Full details: [Managing the PatchMon Agent: `diagnostics`](#diagnostics-full-system-diagnostics).

### Decision Tree

#### Symptom → Likely Cause → Where to Look

| Symptom | Likely cause | Jump to |
|---------|--------------|---------|
| Host shows **Pending** in the UI, never flips to Active | Agent not running, or first report never delivered | [Host shows Pending](#host-shows-pending) |
| Host's **WS** pill is red in the UI | WebSocket is down past the `host_down` threshold (service crashed or network dropped) | [Host WS pill is red](#host-ws-pill-is-red) |
| Host's **Reporting** pill is red ("Stale") | Agent hasn't pushed reports *and* WebSocket is disconnected. The host may be down or unreachable | [Host Reporting pill is Stale](#host-reporting-pill-is-stale) |
| Agent **won't start** | Bad `config.yml`, bad credentials, port/permission issue | [Agent won't start](#agent-wont-start) |
| Agent **can't reach server**: DNS failure | DNS resolution broken on host | [Cannot reach server: DNS](#cannot-reach-server-dns) |
| Agent **can't reach server**: TLS / cert | CA not trusted or certificate invalid | [Cannot reach server: TLS](#cannot-reach-server-tls) |
| Agent **can't reach server**: firewall | Outbound 443 blocked | [Cannot reach server: firewall](#cannot-reach-server-firewall) |
| Report interval **not updating** | Agent is using cached interval; server sync not yet completed | [Report interval not updating](#report-interval-not-updating) |
| Auto-update **failing** | Hash mismatch, SSL error on download, or update loop cooldown | [Auto-update failing](#auto-update-failing) |
| `credentials.yml` **missing or corrupt** | File deleted, permissions wrong, or YAML syntax broken | [Credentials file missing or corrupt](#credentials-file-missing-or-corrupt) |
| Agent runs but **logs not being written** | Wrong path, permission problem, or disk full | [Logs not being written](#logs-not-being-written) |
| Service **keeps restarting** in a loop | Config error or unreachable server with `Restart=always` | [Service keeps restarting](#agent-service-keeps-restarting) |
| `Permission denied` on every command | Running without `sudo` / Administrator | [Permission denied](#permission-denied) |
| Host page shows **Host ID mismatch** | `config.yml` names a different host than the credentials belong to | [Host ID mismatch](#host-id-mismatch) |
| Host page warns of a **possible clone** | Two machines report with the same credentials | [Possible cloned machine](#possible-cloned-machine) |
| Host page shows **config version out of date** or **not reported** | Agent could not save `config.yml`, or its version string cannot be recorded | [Config version out of date](#config-version-out-of-date) |

---

### Host Shows Pending

The host record was created but the agent has not sent its first report.

**Quick checks:**

```bash
sudo systemctl status patchmon-agent
sudo patchmon-agent ping
sudo patchmon-agent report      # force an immediate report
```

**If `ping` fails**, see [Cannot reach server: DNS](#cannot-reach-server-dns), [TLS](#cannot-reach-server-tls), or [firewall](#cannot-reach-server-firewall).

**If `ping` succeeds but the host stays Pending**, the agent has not pushed a report yet. Run `sudo patchmon-agent report` and read what it prints. The service's own messages are in `/etc/patchmon/logs/patchmon-agent.log`. A common cause is `413 Request Entity Too Large`. See [Server Troubleshooting: Upload/Body-Limit Errors](#server-troubleshooting).

**Full details:** [Managing the PatchMon Agent: Agent Shows "Pending" in PatchMon](#agent-shows-pending-in-patchmon).

### Host WS Pill is Red

The host sent at least one report in the past, but its WebSocket has been disconnected for longer than the `host_down` threshold (set in the **Reporting** section of the host's policy or, where no policy sets it, in **Reporting → Alert Lifecycle**; default 30 seconds). The host may still be alive. Check the **Reporting** pill: if it's green, the agent is pushing HTTP reports normally and only the real-time control channel is unavailable.

**Quick checks:**

```bash
sudo systemctl is-active patchmon-agent    # should print "active"
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

**Common causes:**

- **Service stopped or crashed**: `sudo systemctl restart patchmon-agent` and watch the logs for the underlying error.
- **Reverse proxy not forwarding WebSocket upgrade headers**: see [Server Troubleshooting: Agent Can't Connect Over WebSocket](#server-troubleshooting).
- **NAT / load balancer timing out idle connections**: raise the proxy's idle timeout to at least 65 s. The agent sends WebSocket pings every 30 s.
- **Temporary network blip**: the agent auto-reconnects with exponential backoff. Wait 60 s and re-check. The WS pill goes amber for the grace window, then red.

**Full details:** [Managing the PatchMon Agent: Agent's WS Pill is Red in PatchMon](#agents-ws-pill-is-red-in-patchmon).

### Host Reporting Pill is Stale

The agent hasn't pushed an HTTP report within its update interval **and** the WebSocket is also disconnected. This is the strongest indicator that the host is genuinely unreachable (as opposed to just losing the real-time channel).

**Quick checks:**

```bash
# From the affected host (if you can reach it):
sudo systemctl status patchmon-agent
sudo patchmon-agent ping
sudo patchmon-agent report       # force an immediate report

# From another host:
ping <host-ip>
ssh <host>                       # confirm host is alive
```

**Common causes:**

- **Host is genuinely down** (powered off, kernel panic, hardware fault). Check console / hypervisor.
- **Network partition** between the host and the PatchMon server. Verify outbound HTTPS to the server URL still works.
- **Agent service stopped without WebSocket disconnect notice** (e.g. host was suspended). `sudo systemctl restart patchmon-agent` once it's reachable.

If the host *is* online but only the **Reporting** pill is red while WS is also red, run `sudo patchmon-agent report` to push a fresh report and the pill should flip back to green.

### Agent Won't Start

The service exits immediately or never stays running.

**Diagnose:** the journal shows why the service exited, and the agent's log shows what it did before that.

```bash
sudo journalctl -u patchmon-agent -n 50 --no-pager
sudo tail -n 50 /etc/patchmon/logs/patchmon-agent.log
```

For more detail, set `log_level: "debug"` in `/etc/patchmon/config.yml`, restart the service, and set it back to `"info"` when you are done.

**Common causes:**

- **Broken `config.yml`**: YAML syntax error. Validate with `yq e . /etc/patchmon/config.yml` or reinstall to regenerate defaults.
- **Missing `credentials.yml`**: see [Credentials file missing or corrupt](#credentials-file-missing-or-corrupt).
- **Invalid `patchmon_server` URL**: must start with `http://` or `https://`, no trailing slash.
- **Port conflict (rare)**: the agent itself doesn't listen on any port, but if you've enabled the SSH-proxy integration with a static local port, check with `ss -lntp | grep patchmon`.
- **Wrong architecture binary**: `file /usr/local/bin/patchmon-agent` and compare against `uname -m`. If they disagree, reinstall from the UI so the correct binary is fetched.

**Full details:** [Managing the PatchMon Agent: Testing and Diagnostics](#testing-and-diagnostics) and [Debugging a Problem](#debugging-a-problem).

### Cannot Reach Server: DNS

Log or `ping` output contains `no such host`, `dial tcp: lookup <hostname>`, or `server misbehaving`.

**Diagnose:**

```bash
nslookup patchmon.example.com
# or
dig +short patchmon.example.com
```

**Fix:**

- If DNS resolution fails, fix `/etc/resolv.conf` or your internal DNS records.
- Inside containers (Docker/LXC/Kubernetes): make sure the container's DNS resolver can reach your internal DNS.
- If you use a `/etc/hosts` override, check the entry matches the URL in `/etc/patchmon/config.yml`.

**Full details:** [Managing the PatchMon Agent: "Connectivity Test Failed"](#connectivity-test-failed).

### Cannot Reach Server: TLS

Log contains `x509: certificate signed by unknown authority`, `tls: failed to verify certificate`, or (on Windows) `Could not establish trust relationship for the SSL/TLS secure channel`.

**Preferred fix: install the CA into the system trust store:**

- **Debian/Ubuntu:** copy CA to `/usr/local/share/ca-certificates/` (must have `.crt` extension) and run `sudo update-ca-certificates`.
- **RHEL/Rocky/Fedora:** copy CA to `/etc/pki/ca-trust/source/anchors/` and run `sudo update-ca-trust`.
- **Alpine:** `sudo apk add ca-certificates`, then same as Debian.
- **Windows:** import via `certlm.msc` into **Local Computer → Trusted Root Certification Authorities**.

**Quick bypass (lab only):** set `skip_ssl_verify: true` in `/etc/patchmon/config.yml` and restart the service, or set env var `PATCHMON_SKIP_SSL_VERIFY=true`.

> **Do not** enable `skip_ssl_verify` in production. It disables TLS verification entirely. See the warning in [Managing the PatchMon Agent: SSL Certificate Errors](#ssl-certificate-errors).

**Full details:** [Managing the PatchMon Agent: SSL Certificate Errors](#ssl-certificate-errors).

### Cannot Reach Server: Firewall

`ping` reports "connectivity test failed" but DNS and TLS are fine. Typically `i/o timeout` or `connection refused`.

**Diagnose:**

```bash
# TCP reachability on 443
timeout 5 bash -c "</dev/tcp/patchmon.example.com/443" && echo open || echo blocked
# or:
nc -vz patchmon.example.com 443
```

**Fix:**

- Open outbound TCP/443 (or whatever port your reverse proxy uses) to the PatchMon server on the host's / network's egress firewall.
- If the host is behind an outbound HTTP proxy, set `HTTPS_PROXY` and `HTTP_PROXY` in the agent's environment. On systemd, add them as `Environment=` lines to a drop-in at `/etc/systemd/system/patchmon-agent.service.d/proxy.conf`:

  ```ini
  [Service]
  Environment="HTTPS_PROXY=http://proxy.corp:3128"
  Environment="HTTP_PROXY=http://proxy.corp:3128"
  Environment="NO_PROXY=localhost,127.0.0.1"
  ```

  then `sudo systemctl daemon-reload && sudo systemctl restart patchmon-agent`.

  The agent reads the standard `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` variables for its API requests, its WebSocket connection, the version check and the agent update download. The unit file the installer writes has no `Environment=` or `EnvironmentFile=` line, so the agent service sees only what a drop-in like the one above gives it.

**Full details:** [Managing the PatchMon Agent: "Connectivity Test Failed"](#connectivity-test-failed).

### Report Interval Not Updating

You changed the report interval in **Settings → Agent Updates**, but the affected host still reports on the old schedule.

**Background:** The server pushes `update_interval` changes to connected agents via the WebSocket. If the WebSocket is down, or the change was made just before a restart, the agent may be running on its cached value in `/etc/patchmon/config.yml`.

**Fix:**

```bash
# 1. Verify the WebSocket is up (host shows as Online in the UI)
# 2. Restart the agent so it fetches fresh values on startup
sudo systemctl restart patchmon-agent

# 3. Check the value the agent sees
sudo grep update_interval /etc/patchmon/config.yml
```

The agent syncs `update_interval`, `docker_enabled`, and `compliance_enabled` from the server on startup and on every WebSocket-pushed setting change, then writes the result back to `config.yml`. No restart is normally required for runtime sync. A restart is only needed for the first startup sync.

**Full details:** [Managing the PatchMon Agent: Configuration Management](#configuration-management) (see "When do changes require a restart?" table).

### Auto-Update Failing

The agent log contains `update failed`, `hash mismatch`, `binary verification failed`, or `update was performed X ago, skipping`.

**Diagnose:**

```bash
patchmon-agent --version
sudo grep -i update /etc/patchmon/logs/patchmon-agent.log | tail -n 20
sudo ls -la /etc/patchmon/.last_update_timestamp
ls -la /usr/local/bin/patchmon-agent.backup.*
```

**Common causes:**

- **Update loop cooldown**: the agent refuses to re-update within 5 minutes of the last attempt. Wait 5 minutes.
- **Server has not shipped a new binary**: verify on the server that the file in `AGENT_BINARIES_DIR` (or `AGENTS_DIR`) matches the expected architecture. From 2.2.0, `patchmon-server agent-files 2.2.0` (with the version you expect) checks every agent file the server offers and names each one it cannot offer as that version.
- **Hash mismatch**: the server must send a SHA-256 hash of the binary. If it doesn't, the agent refuses to install (this is mandatory for security, not a bug). Update your server to a release that provides hashes.
- **SSL error during download**: treat as [Cannot reach server: TLS](#cannot-reach-server-tls). Fix the certificate trust rather than turning verification off.
- **Auto-update disabled**: the agent log says `Auto-update is disabled in server settings` or `Auto-update is disabled for this host`. Enable it at **Settings → Agent Updates → Enable Automatic Agent Updates** and the per-host toggle on the host detail page.

**Manual force:** use **Force Agent Version Upgrade** on the host page. Where the agent runs as root (FreeBSD, cron installs, `run_as_root: true`), `sudo patchmon-agent update-agent` does the same from the host.

**Full details:** [Managing the PatchMon Agent: Agent Updates](#agent-updates) and [Agent Not Auto-Updating](#agent-not-auto-updating).

### Credentials File Missing or Corrupt

Log contains `credentials file not found`, `failed to load credentials`, or `API credentials are missing`.

**Diagnose:**

```bash
ls -la /etc/patchmon/credentials.yml
# expected: -rw-------, owned by patchmon on a converted Linux host, otherwise by root

sudo cat /etc/patchmon/credentials.yml
# expected:
#   api_id: "patchmon_abc123"
#   api_key: "<64 hex chars>"
```

**If the file is missing:**

```bash
# Reconfigure using the credentials shown at enrolment time.
# If you don't have them, regenerate from the UI:
#   Hosts -> <host> -> Actions -> API keys -> Quick Install -> Regenerate
sudo patchmon-agent config set-api <API_ID> <API_KEY> <SERVER_URL>
```

A new file belongs to root. On a host where the agent runs as `patchmon`, hand it over with the `chown` below, then run `sudo systemctl restart patchmon-agent`.

**If the file is present but permissions are wrong:**

```bash
# Where the agent runs as patchmon (the default on Linux from 2.2.0)
sudo chown patchmon:patchmon /etc/patchmon/credentials.yml

# Where the agent runs as root (FreeBSD, macOS, cron installs, run_as_root: true)
sudo chown root /etc/patchmon/credentials.yml

# In both cases
sudo chmod 600 /etc/patchmon/credentials.yml
```

**If the YAML is malformed** (e.g. manually edited and broken), either restore the latest backup (`ls -la /etc/patchmon/credentials.yml.backup.*`) or re-run `config set-api`.

**Full details:** [Managing the PatchMon Agent: "Credentials File Not Found"](#credentials-file-not-found) and [`config set-api`](#config-set-api-configure-credentials).

### Logs Not Being Written

The agent is running but `/etc/patchmon/logs/patchmon-agent.log` is empty or missing.

**Diagnose:**

```bash
# Does the directory exist and is it writable by the user the agent runs as?
sudo ls -ld /etc/patchmon/logs/
# expected: drwxr-x---, owned by patchmon on a converted Linux host, otherwise by root

# Check disk space
df -h /etc/patchmon
```

**Common causes:**

- **Log directory missing or with the wrong owner**: on a converted Linux host run `sudo install -d -o patchmon -g patchmon -m 750 /etc/patchmon/logs`, elsewhere `sudo install -d -m 750 /etc/patchmon/logs`.
- **`log_file` points elsewhere**: run `sudo patchmon-agent config show` and check the path.
- **Disk full**: `df -h`. Free space or change `log_file` to a different partition.
- **Running as the wrong user** (non-standard install): the agent must run as root, or as `patchmon` on a converted Linux host. See [Permission denied](#permission-denied).

The agent uses built-in log rotation (10 MB per file, 5 backups, 14-day retention). You do **not** need logrotate.

**Full details:** [Managing the PatchMon Agent: Viewing Logs](#viewing-logs).

### Service Keeps Restarting {#agent-service-keeps-restarting}

`systemctl status patchmon-agent` shows `activating (auto-restart)` repeatedly, or the process count climbs.

**Diagnose:**

```bash
sudo systemctl status patchmon-agent
sudo journalctl -u patchmon-agent --since "15 minutes ago" --no-pager
```

**Common causes:**

- **Invalid `config.yml`** (YAML syntax error): the agent refuses to start; systemd restarts it every 10 s.
- **Invalid credentials**: the agent logs "invalid API credentials" and exits.
- **Server unreachable for long**: the agent will keep trying (it does **not** exit on network errors in normal operation), so constant restarts point at one of the two above.
- **Binary crash**: check `dmesg` for OOM kills or segfaults: `sudo dmesg -T | grep -i patchmon`.

The systemd unit uses `Restart=always` with `RestartSec=10`, which is correct for production but masks crash loops. Disable auto-restart temporarily to see the real error:

```bash
sudo systemctl edit patchmon-agent --force --full
# change: Restart=always  ->  Restart=no
sudo systemctl daemon-reload
sudo systemctl start patchmon-agent
# read the single run's output, then revert:
sudo systemctl edit patchmon-agent --force --full    # restore Restart=always
sudo systemctl daemon-reload
```

**Full details:** [Managing the PatchMon Agent: Service Keeps Restarting](#service-keeps-restarting).

### Permission Denied

Any agent command exits immediately with `permission denied` or `this script must be run as root`.

**Fix:**

- **Linux / FreeBSD:** use `sudo`. Commands run by hand need root. On a converted Linux host the service itself runs as `patchmon` and reaches root only through the privileged helper; see [Agent privilege separation](#agent-privilege-separation).
- **Windows:** open PowerShell with **Run as Administrator**. A non-elevated PowerShell cannot read installed-package inventory or manage the `PatchMonAgent` service.

If you are root and still see permission errors, check file ownership:

```bash
ls -la /etc/patchmon/config.yml /etc/patchmon/credentials.yml /usr/local/bin/patchmon-agent
# The binary should be owned by root. The two files are owned by patchmon on a
# converted Linux host and by root elsewhere.
```

**Full details:** [Managing the PatchMon Agent: "Permission Denied" Errors](#permission-denied-errors).

### Host ID Mismatch

The host page shows a **Host ID mismatch** warning, and the agent log contains `config.yml names a different host than these credentials belong to`.

The agent's `config.yml` holds a `host_id` for one host, but its credentials (`credentials.yml`) belong to another. Reports are still accepted and land on the host the credentials belong to; nothing is blocked. Common causes:

- `config.yml` was copied from another machine, or edited by hand.
- `config set-api` was run with another host's credentials by an agent older than 2.1.4.

**Check** which host the credentials belong to, and what the file says:

```bash
sudo patchmon-agent config show     # Host ID and API ID
```

**Fix**, once you are sure the credentials on this machine are the right ones:

```bash
sudo patchmon-agent config sync-host-id
```

This replaces `host_id` with the server's value. Alternatively, reinstall the agent with the install command from the correct host's page. The warning clears on the agent's next check-in. If the credentials are the wrong ones instead, run `config set-api` with this host's credentials.

The agent never fixes this on its own, because a mismatch nearly always means a copied or edited file that someone should look at.

### Possible Cloned Machine

The host page warns that two machines appear to be reporting with this host's credentials. The server log contains `possible cloned agent: two machines are reporting with this host's credentials`.

This happens when a VM or container that already had the agent installed is cloned, or made into a template and deployed. Every copy carries the same `credentials.yml` and `host_id`, so they all report as one host and its data alternates between them. PatchMon notices when the machine ID and hostname reported for the host keep switching between two values within 24 hours.

**Fix:** give each copy its own host record.

1. On each clone (not the original), remove the copied agent identity and enrol it as a new host:
   - With an auto-enrolment script, rerun it with `FORCE_NEW_HOST=true` on the clone (for the Proxmox script, `FORCE_NEW_HOST=<vmid>`). This works even while the clone's agent is running: the script moves the copied `config.yml`, `credentials.yml` and their backups into `/etc/patchmon/pre-force-new-<timestamp>/`, then enrols and installs a new host. See the Auto-Enrolment chapter of the API and integrations guide.
   - Otherwise, add a new host in PatchMon, remove `/etc/patchmon/config.yml` and `/etc/patchmon/credentials.yml` on the clone, and run the new host's install command.
2. On the original host's page, dismiss the warning (needs `can_manage_hosts`). Alternatively, regenerate the original host's credentials and apply them to the original machine; that also clears the warning and locks out any copy you missed.

If the machines keep alternating after you dismiss the warning, it comes back.

**Limits:** detection relies on the machine ID and hostname. Two copies with the same hostname and the same machine ID cannot be told apart. Agents older than 2.1.4 only send what detection needs in full reports, not in every check-in, so the warning can take longer to appear for them.

**Template hygiene:** never turn a machine into a template, golden image or snapshot for cloning while `/etc/patchmon` is present. Remove the agent first (see [Uninstalling the PatchMon Agent](#uninstalling-the-patchmon-agent)), or install the agent after cloning.

### Config Version Out of Date

The host page shows the config version alongside the agent version. Agents from 2.1.4 onwards set `config_version` in `config.yml` to their own version every time they load the file, so the two normally match from the first report after an upgrade.

| Host page shows | Meaning | Action |
|-----------------|---------|--------|
| Config version differs from the agent version | The agent could not save `config.yml` after an upgrade (for example a read-only or full filesystem), so it reports the version still in the file | Check that `/etc/patchmon/config.yml` is writable by the user the agent runs as and restart the agent |
| Config version not reported, agent 2.1.4 or later | The agent's version string does not start with a `N.N.N` release number (for example a custom build), so PatchMon does not record it | None needed, or install a release build |
| Requires agent 2.1.4 | The agent predates config versioning, including an agent downgraded to a release older than 2.1.4 (PatchMon clears the stored config version when such an agent reports) | Upgrade the agent when convenient |

To see what the agent itself has, run `sudo patchmon-agent config show` and compare `Agent Version` with `Config Version`.

### Escalation

If the decision tree above does not match your symptom, collect the following before asking for help:

```bash
# Everything in one command
sudo patchmon-agent diagnostics > /tmp/patchmon-diag.txt 2>&1
sudo journalctl -u patchmon-agent --since "1 hour ago" --no-pager \
  > /tmp/patchmon-journal.txt 2>&1
sudo tail -n 200 /etc/patchmon/logs/patchmon-agent.log \
  > /tmp/patchmon-log.txt 2>&1
sudo patchmon-agent config show > /tmp/patchmon-config.txt 2>&1
sudo patchmon-agent --version >> /tmp/patchmon-config.txt
uname -a >> /tmp/patchmon-config.txt
```

Redact the `api_id` before sharing the bundle publicly. The full `api_id` is sensitive even though the key hash is not shown by `config show`.

The server log uses a short reference instead of an agent's full `api_id`. Just after an upgrade, a refresh task queued by the previous version can still log the full ID once, so check for it before you share a log from that time. To find the lines about this host there, see [Following One Agent in the Server Log](#following-one-agent-in-the-server-log).

### See Also

- [Managing the PatchMon Agent](#managing-the-patchmon-agent): full CLI, service, log, and removal reference.
- [Managing the PatchMon Agent: Common Troubleshooting](#common-troubleshooting): the detailed counterpart to this decision tree.
- [Agent Configuration Reference (config.yml)](#agent-config-yml-reference): every config parameter.
- [Installing the PatchMon Agent](#installing-the-patchmon-agent): enrolment walkthrough.
- [Uninstalling the PatchMon Agent](#uninstalling-the-patchmon-agent): removal walkthrough.
- [Server Troubleshooting](#server-troubleshooting): for server-side issues.

---

## Chapter 14: Errors on Dashboard After Proxmox Community Update {#errors-on-dashboard-after-proxmox-community-update}

> **Note:** This only applies to **1.x versions before 1.4.2**. It is not applicable to 2.0.

### Symptom

After upgrading via Proxmox community scripts, the PatchMon dashboard shows errors like "network error" or similar. The UI loads but cannot talk to the backend.

### Cause

This is caused by a stale `VITE_API_URL` variable in the frontend environment file (`frontend/.env`). The built frontend bakes in that URL and can no longer reach the backend at runtime.

### Fix

1. Open the frontend env file:

   ```bash
   sudo nano /opt/<your-domain>/frontend/.env
   ```

2. **Remove** or comment out the line:

   ```
   VITE_API_URL=...
   ```

3. Change directory to the PatchMon install (where both `frontend/` and `backend/` live) and rebuild the frontend:

   ```bash
   cd /opt/<your-domain>
   npm run build
   ```

4. Reload the page. The dashboard should work again.

### Rule of thumb

- If `VITE_API_URL` is set, it **must** match `CORS_ORIGIN` in the backend `.env`. If you build and deploy the frontend with several different `VITE_API_URL` values (e.g. internal and external bundles served from the same backend), each of those origins must appear in `CORS_ORIGIN`, comma-separated with no spaces (e.g. `CORS_ORIGIN=https://patchmon.example.com,https://patchmon.internal.lan`).
- Ideally, leave `VITE_API_URL` unset and let the frontend use the current origin. The default build is correct for most deployments.

### Not seeing the fix?

This issue is resolved in versions ≥ 1.4.2. If you're still on an older version, upgrading to the latest is the preferred fix.

---

## Chapter 15: Verifying Release Artefacts (SBOM and Provenance) {#verifying-release-artefacts}

### Overview

Every PatchMon release publishes a software bill of materials (SBOM) and a signed build provenance attestation. Together these let you answer two questions before you deploy:

- **What is inside this build?** The SBOM lists the components and their versions.
- **Where did this build come from?** The provenance attestation is a signed statement, produced inside the GitHub Actions run that built the artefact, binding the artefact to the exact source commit and workflow that produced it.

The EU Cyber Resilience Act will require manufacturers to draw up an SBOM (Annex I, Part II) from 11 December 2027. It does not require them to publish it, and it does not ask for a provenance attestation. We publish both already, because they help you check what you deploy.

You do not need any of this to run PatchMon. It matters if you are subject to supply chain policy, are completing a security questionnaire, or simply want to confirm that the image you pulled is the one we built.

### What is published

| Artefact | Where |
|----------|-------|
| Build provenance for the server image | GitHub attestation store |
| SBOM for the server image | GitHub attestation store |
| Build provenance for release binaries | GitHub attestation store |
| `SHA256SUMS` | Release assets on the GitHub release page |
| `sbom-source.cdx.json` | Release assets on the GitHub release page |

SBOMs are CycloneDX JSON.

From 2.2.0 the attestations are not attached to the image itself. The GitHub CLI finds them in the attestation store by the digest of the image. Tools that look for attestations in the registry, and `gh attestation verify --bundle-from-oci`, find none.

### Licence texts

The licences of PatchMon and the licences of the third-party software in it are handed out with it:

| What you have | Where the texts are |
|---------------|---------------------|
| Server, however it was installed | In the web interface: **Links**, then **Licences and source code**. `patchmon-server licences` prints them, without a configuration or a database |
| Server image | Also as files in `/app/licences/`: `LICENSE`, `LICENSE-ENTERPRISE` and `THIRD-PARTY-NOTICES` |
| Agent, any operating system | `patchmon-agent licences` prints all of them |
| Agent installed with `PatchMonAgent.pkg` | Also as files in `/usr/local/libexec/patchmon/` |

To copy them out of an image without starting it:

```bash
cid=$(docker create ghcr.io/patchmon/patchmon-server:2.2.0)
docker cp "$cid:/app/licences" .
docker rm "$cid"
```

### Prerequisites

A GitHub CLI recent enough to have the `gh attestation` command set:

```bash
gh attestation verify --help
```

If that command is not recognised, update the CLI.

The CLI must be signed in to GitHub, with `gh auth login` or with a token in `GH_TOKEN`. The attestations are public, so any GitHub account will do. You do not have to sign in to the registry or pull the image first.

### Verifying the container image

```bash
gh attestation verify \
  oci://ghcr.io/patchmon/patchmon-server:2.2.0 \
  --repo PatchMon/PatchMon \
  --signer-workflow PatchMon/PatchMon/.github/workflows/docker.yml \
  --source-ref refs/tags/v2.2.0
```

Replace `2.2.0` with the version you are deploying, in both places. The command works for every release from 2.1.3.

- `--signer-workflow` accepts only an attestation signed by the workflow that builds our release images.
- `--source-ref` accepts only a build of that release tag. Without it, a development build of the main branch passes as well.

A successful run ends with "Verification succeeded!" and shows the repository, the workflow and the release tag. In a script, check the exit code: `0` means verified, and the command prints nothing when its output is not a terminal.

If the command finds no attestation for the image, or the attestation does not match, do not deploy the image. See Troubleshooting below for the cases that have another cause.

To pin by digest instead of tag, which is what we recommend in production because a tag can be moved:

```bash
gh attestation verify \
  oci://ghcr.io/patchmon/patchmon-server@sha256:<digest> \
  --repo PatchMon/PatchMon \
  --signer-workflow PatchMon/PatchMon/.github/workflows/docker.yml \
  --source-ref refs/tags/v2.2.0
```

### Verifying release binaries

Download the binary you need plus `SHA256SUMS` from the release page, then:

```bash
# Confirm the download is intact
sha256sum -c SHA256SUMS --ignore-missing

# Confirm it came from our pipeline
gh attestation verify ./patchmon-agent-linux-amd64 --repo PatchMon/PatchMon
```

The checksum check catches a truncated or corrupted download. The attestation check is the one that proves origin, so run both.

### Getting the SBOM

The simplest route is the release page: download `sbom-source.cdx.json` from the release assets.

To get the image SBOM, verify its attestation and write the contents to a file:

```bash
gh attestation verify \
  oci://ghcr.io/patchmon/patchmon-server:2.2.0 \
  --repo PatchMon/PatchMon \
  --signer-workflow PatchMon/PatchMon/.github/workflows/docker.yml \
  --source-ref refs/tags/v2.2.0 \
  --predicate-type https://cyclonedx.org/bom \
  --format json \
  --jq '.[0].verificationResult.statement.predicate' > sbom-image.cdx.json
```

Both SBOMs are also kept as build artefacts on the Actions run that produced the release, under the name `sbom-server-v<version>`, for as long as GitHub retains them.

### Why there are two SBOMs

You need both to see the whole picture, because neither one is complete on its own.

- **`sbom-image.cdx.json`** is generated by scanning the built container image. It covers the Alpine base packages and the Go module graph of the server binary and the bundled agent binaries.
- **`sbom-source.cdx.json`** is generated by scanning the source tree. It covers the npm dependency tree.

The npm tree does not appear in the image scan. The web interface is bundled by Vite and then compiled directly into the Go binary, so by the time it reaches the image there is no npm metadata left for a scanner to find. Scanning the source tree is the only way to enumerate those dependencies.

One component is in neither file: the SCAP security policy content used for compliance scanning is downloaded from the ComplianceAsCode project during the image build. It is data rather than a package, so it carries no metadata for a scanner to catalogue. A release image carries the ComplianceAsCode release pinned for that PatchMon release; development builds fetch whichever is the latest at build time. To see the version a running image has, open **Compliance** and look at **OpenSCAP content** on the **Hosts** tab, which shows it as **SSG *x.y.z***.

### Verifying an image you have already pulled

Verification works against a digest, so you can check an image that is already on the host:

```bash
docker image inspect ghcr.io/patchmon/patchmon-server:2.2.0 \
  --format '{{index .RepoDigests 0}}'
```

Feed the resulting `name@sha256:...` value to `gh attestation verify` with the `oci://` prefix.

### Troubleshooting

**"HTTP 404: Not Found" or "no attestations found"**

GitHub has no attestation for that digest. This is expected in two cases:

- Images of releases before 2.1.3 have no attestation.
- The digest is that of one platform (`linux/amd64` or `linux/arm64`). The attestation belongs to the digest of the whole image, which is the one that `docker buildx imagetools inspect ghcr.io/patchmon/patchmon-server:2.2.0` shows at the top.

In any other case, do not deploy the image.

**"To get started with GitHub CLI, please run: gh auth login"**

The CLI is not signed in, and nothing was checked. See Prerequisites above.

**Verifying the `edge` image**

`ghcr.io/patchmon/patchmon-server-edge:edge` is built from the main branch, so use `--source-ref refs/heads/main`. The tag moves with every merge, so verify it by digest rather than by tag.

**Verification fails on an image from a mirror or a private registry**

The attestation is bound to the image digest, not to its location, so a straight copy still verifies. A mirror that re-compresses or rebuilds layers changes the digest and verification will correctly fail. Verify against GHCR, then copy by digest.

**Verifying a copy held in your own registry**

Attestations are kept in the GitHub attestation store, so verification does not depend on where the image is stored. A copy mirrored into your own registry verifies normally, provided it was copied by digest. Point `gh attestation verify` at your own reference with the `oci://` prefix.

### See also

- Chapter 1: Installing PatchMon Server on Docker
- Chapter 8: Installing the PatchMon Agent
- Our security policy and vulnerability reporting process: `SECURITY.md` in the repository
