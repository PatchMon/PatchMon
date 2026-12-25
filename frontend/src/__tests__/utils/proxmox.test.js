import { describe, expect, it } from "vitest";
import { reviewSentences } from "../../utils/patchReview";
import { removedPackagesTitle } from "../../utils/patchRun";
import {
	PROXMOX_PARTIAL_UPGRADE,
	PROXMOX_VE_REBOOT_WARNING,
	proxmoxRebootWarning,
	upgradeMethod,
} from "../../utils/proxmox";
import { approvalReview } from "../../utils/runOutcome";
import hostDetail from "../fixtures/hostDetail.json";

// hostDetail.json is a GET /dashboard/hosts/:id response: a Proxmox VE host on an agent that reports Debian.
const withPackage = (name) => ({
	...hostDetail,
	host_packages: [{ ...hostDetail.host_packages[0], packages: { name } }],
});

describe("upgradeMethod", () => {
	it("asks for an agent update on a Proxmox host still reported as Debian", () => {
		const hint =
			"Standard upgrade. Update the agent to use full upgrade on this host";
		expect(upgradeMethod(hostDetail)).toBe(hint);
		expect(upgradeMethod(withPackage("proxmox-backup-server"))).toBe(hint);
		expect(upgradeMethod(withPackage("pmg-api"))).toBe(hint);
	});

	it("names the full upgrade and why", () => {
		expect(upgradeMethod({ ...hostDetail, os_type: "Proxmox VE" })).toBe(
			"Full upgrade (dist-upgrade), because this is a Proxmox VE host",
		);
	});

	it("names the standard upgrade on other apt hosts only", () => {
		const debian = withPackage("proxmox-backup-client");
		expect(upgradeMethod(debian)).toBe(
			"Standard upgrade. Patch all never removes packages",
		);
		expect(
			upgradeMethod({
				...debian,
				os_type: "Rocky Linux",
				package_manager: "dnf",
			}),
		).toBeNull();
		expect(
			upgradeMethod({ ...debian, os_type: "Univention Corporate Server" }),
		).toBeNull();
	});
});

describe("proxmoxRebootWarning", () => {
	it("is for Proxmox VE only, which runs guests", () => {
		expect(proxmoxRebootWarning(["Proxmox VE"])).toBe(
			PROXMOX_VE_REBOOT_WARNING,
		);
		expect(proxmoxRebootWarning(["Proxmox Backup Server"])).toBeNull();
		expect(proxmoxRebootWarning(["Debian GNU/Linux", undefined])).toBeNull();
	});

	it("counts the Proxmox VE hosts in a selection", () => {
		expect(proxmoxRebootWarning(["Proxmox VE", "Ubuntu"])).toMatch(
			/^1 of these hosts is a Proxmox VE host/,
		);
		expect(
			proxmoxRebootWarning(["Proxmox VE", "Proxmox VE", "Ubuntu"]),
		).toMatch(/^2 of these hosts are Proxmox VE hosts/);
	});
});

describe("removed packages", () => {
	const run = {
		status: "validated",
		patch_type: "patch_package",
		package_names: ["app"],
		packages_removed: ["oldlib"],
		hosts: { friendly_name: "web" },
	};

	it("says what a run removes, or only planned to", () => {
		expect(removedPackagesTitle(run)).toBe("This run will remove 1 package");
		expect(removedPackagesTitle({ ...run, status: "completed" })).toBe(
			"This run removed 1 package",
		);
		expect(removedPackagesTitle({ ...run, status: "failed" })).toBe(
			"This run planned to remove 1 package",
		);
	});

	it("tells the approver of a Patch all that removals are not known yet", () => {
		const all = {
			status: "pending_approval",
			patch_type: "patch_all",
			hosts: { friendly_name: "pve1", os_type: "Proxmox VE" },
		};
		expect(approvalReview(all, null).join(" ")).toMatch(
			/can also remove packages/,
		);
		expect(
			approvalReview(
				{ ...all, hosts: { os_type: "Debian GNU/Linux" } },
				null,
			).join(" "),
		).not.toMatch(/remove packages/);
	});

	it("says when the list is cut short", () => {
		expect(
			removedPackagesTitle({ ...run, packages_removed_truncated: true }),
		).toBe("This run will remove more than 1 package");
		const unreadable = {
			...run,
			packages_removed: undefined,
			packages_removed_truncated: true,
		};
		expect(removedPackagesTitle(unreadable)).toBe(
			"Some removals could not be listed",
		);
		expect(approvalReview(unreadable, null)).toContain(
			"Some removals could not be listed. See the shell output.",
		);
	});

	it("tells the approver", () => {
		expect(approvalReview(run, null)).toContain(
			"It will remove 1 package: oldlib.",
		);
	});
});

describe("patching selected packages", () => {
	const sentences = (os_type, patchType) =>
		reviewSentences({
			hostName: "pve1",
			patchType,
			packageNames: ["app"],
			preflight: { os_type, pending_updates: 1 },
			restart: "never",
		});

	it("advises a full upgrade on Proxmox only", () => {
		expect(sentences("Proxmox VE", "patch_package")).toContain(
			PROXMOX_PARTIAL_UPGRADE,
		);
		expect(sentences("Proxmox VE", "patch_all")).not.toContain(
			PROXMOX_PARTIAL_UPGRADE,
		);
		expect(sentences("Debian GNU/Linux", "patch_package")).not.toContain(
			PROXMOX_PARTIAL_UPGRADE,
		);
	});
});
