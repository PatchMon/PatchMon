# macOS installer package

`build-pkg.sh` produces `build/PatchMonAgent.pkg`: a universal (arm64 + x86_64) agent at `/usr/local/libexec/patchmon/patchmon-agent`, the agent's own `mas` at `/usr/local/libexec/patchmon/mas` (with `mas-LICENSE`), the licence texts beside them (`LICENSE`, `THIRD-PARTY-NOTICES` and, where the source has `ee/LICENSE`, `LICENSE-ENTERPRISE`), plus `/Applications/PatchMon Agent.app`. Needs macOS with Xcode command line tools, Go, and network access to GitHub for `mas`.

## Build

```sh
# Unsigned (ad-hoc signed binary). Installs locally; Gatekeeper rejects it once downloaded.
VERSION=2.1.0 ./build-pkg.sh

# Without the menu-bar app
VERSION=2.1.0 SKIP_APP=1 ./build-pkg.sh

# Without the bundled mas (App Store updates are then skipped on hosts installed from it)
VERSION=2.1.0 SKIP_MAS=1 ./build-pkg.sh

# Only the signed per-arch binaries (agent-source-code/build/patchmon-agent-darwin-*), as CI uses for self-update
VERSION=2.1.0 BINARIES_ONLY=1 ./build-pkg.sh

# From already signed dir/patchmon-agent-darwin-{arm64,amd64}, joined as they are (release-macos.yml)
VERSION=2.1.0 PREBUILT_DIR=dir ./build-pkg.sh

# Signed and notarised
VERSION=2.1.0 \
  SIGN_APP_IDENTITY="Developer ID Application: <Name> (<TEAMID>)" \
  SIGN_INSTALLER_IDENTITY="Developer ID Installer: <Name> (<TEAMID>)" \
  NOTARY_PROFILE=patchmon-notary \
  ./build-pkg.sh
```

Instead of `NOTARY_PROFILE`, CI passes an App Store Connect API key with `NOTARY_KEY` (path to the `.p8`), `NOTARY_KEY_ID` and `NOTARY_ISSUER`. Notarisation requires both identities.

## One-off setup for signing

1. In the Apple Developer portal (Account Holder role), create a **Developer ID Application** and a **Developer ID Installer** certificate and install both in the login keychain. Check with `security find-identity -v` (Application) and `security find-identity -v -p basic` (Installer).
2. Store notary credentials in the keychain, using an app-specific password from appleid.apple.com:

   ```sh
   xcrun notarytool store-credentials patchmon-notary \
     --apple-id <apple-id> --team-id <TEAMID> --password <app-specific-password>
   ```

   or with an App Store Connect API key: `--key AuthKey_XXXX.p8 --key-id <id> --issuer <issuer-uuid>`.

## CI secrets (`docker.yml` job `build-macos-pkg`, and `release-macos.yml` for releases)

| Secret | Content |
|---|---|
| `MACOS_DEVELOPER_ID_APP_P12` | base64 of the exported Developer ID Application `.p12` (cert + private key) |
| `MACOS_DEVELOPER_ID_INSTALLER_P12` | base64 of the exported Developer ID Installer `.p12` |
| `MACOS_CERT_PASSWORD` | export password of both `.p12` files |
| `MACOS_NOTARY_KEY_ID` | App Store Connect API key ID |
| `MACOS_NOTARY_ISSUER` | App Store Connect issuer UUID |
| `MACOS_NOTARY_KEY_P8` | contents of `AuthKey_<id>.p8` |

Without them the job builds an unsigned pkg and ad-hoc signed binaries, except on a `v*` tag, where it fails so nothing unsigned ships (the image and release then go out without macOS artefacts). Signing is never attempted on `pull_request_target`. The darwin per-arch binaries come from this job, not the Linux agent job.

## Install behaviour

- Two components, so Installer never rewrites the permissions of `/Applications` or `/usr/local`: `net.patchmon.agent.app.pkg` (the app, not relocatable, no version check) and `net.patchmon.agent.pkg` (the binary, carries the scripts). Uninstall forgets both receipts.

- `preinstall` boots out `system/net.patchmon.agent` if an agent is already installed.
- `postinstall` runs `patchmon-agent service install` and opens the app for the console user. It does not enrol: the daemon enrols itself from `/Library/Managed Preferences/net.patchmon.agent.plist` on start, and a second enrolment from postinstall could race it into a duplicate host. Output goes to `/Library/Logs/PatchMon/install.log` (root, 0600). Works unattended (`installer -pkg PatchMonAgent.pkg -target /`, MDM).
- `uninstall.sh` removes everything; its path list must match the darwin branch of `server-source-code/internal/agents/patchmon_remove.sh`.

## Inspect a build

```sh
pkgutil --payload-files build/PatchMonAgent.pkg
pkgutil --expand build/PatchMonAgent.pkg /tmp/pm-pkg && lsbom /tmp/pm-pkg/PatchMonAgent-component.pkg/Bom
pkgutil --check-signature build/PatchMonAgent.pkg
```

## Bundled mas

`packaging/macos/mas/build-mas.sh build <dir>` builds the open-source App Store client `mas` from the release pinned in `packaging/macos/mas/mas.pin` (repo, version, tag, commit, and the sha256 of its `Package.resolved` and `LICENSE`) as an unsigned universal binary, after applying `packaging/macos/mas/mas-patchmon.patch` (sha256 pinned in `mas.pin`; the build fails unless it applies cleanly). The patch removes upstream's warnings-as-errors setting, the installer fallback, which PatchMon does not use, and the Spotlight auto-indexing that spawned `mdimport`. The build then refuses source that still has either, or that changes privileges, spawns processes or names a system binary outside seven reviewed files, and both modes refuse a binary that lacks the pinned commit or the patch's error text, or still contains `/usr/sbin/installer` or `/usr/bin/mdimport`. The patch ships in the package as `mas-patchmon.patch` beside `mas-LICENSE`. It needs no secrets, so CI runs it in a job of its own. `packaging/macos/mas/build-mas.sh sign <dir>` signs it with identifier `net.patchmon.mas`: with `SIGN_APP_IDENTITY` as Developer ID (hardened runtime, timestamp), refusing an identity whose team is not `PatchMonTeamID` in `ee/macos/mas.go`; without one ad-hoc, which the agent refuses to run. `build-pkg.sh` builds and signs it unless `PREBUILT_MAS_DIR` points at a `build` output, in which case it only signs. The agent only ever runs this copy, as root, for the user logged in at the screen.
