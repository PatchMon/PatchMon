import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "../..");
const ALLOWED = new Set([
	"components/host/HypervisorLogo.jsx",
	"utils/hypervisorText.js",
	"utils/osIcons.jsx",
	"pages/settings/Integrations.jsx",
]);

// Proxmox as the host's own operating system, which decides how it is upgraded, not how guests are linked.
const HOST_OS = new Set([
	"components/AddHostWizard.jsx",
	"components/PatchWizard.jsx",
	"components/dashboard/osDistributionGroups.js",
	"components/host/UpgradeMethodField.jsx",
	"components/patching/SingleHostPatchReview.jsx",
	"components/policies/PolicySettingsSections.jsx",
	"components/reboot/RebootHostsModal.jsx",
	"ee/msp/client/ClientRebootDialog.jsx",
	"ee/msp/client/clientPatch.js",
	"ee/msp/client/clientRuns.js",
	"ee/vulnerabilities/HostVulnerabilitiesTab.jsx",
	"pages/hostdetail/CredentialsModal.jsx",
	"utils/patchReview.js",
	"utils/proxmox.js",
	"utils/repoOsIcon.js",
	"utils/runOutcome.js",
]);

const sources = (dir) =>
	readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name);
		if (entry.isDirectory()) {
			return entry.name === "__tests__" ? [] : sources(path);
		}
		return /\.[jt]sx?$/.test(entry.name) ? [path] : [];
	});

describe("hypervisor platforms", () => {
	it("are named only in the logo, label and enrolment files", () => {
		const files = sources(SRC);
		expect(files.length).toBeGreaterThan(300);
		const named = files
			.filter((path) => /proxmox/i.test(readFileSync(path, "utf8")))
			.map((path) => relative(SRC, path))
			.filter((path) => !ALLOWED.has(path) && !HOST_OS.has(path));
		expect(named).toEqual([]);
	});
});
