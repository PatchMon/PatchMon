import { describe, expect, it } from "vitest";
import {
	apiErrorText,
	deleteProblem,
	entryInfo,
	isGuestStuck,
	notReadySentences,
	outcomeCounts,
	platformOf,
	reasonInfo,
	rollbackHelp,
	snapshotRefusalText,
	snapshotSkipText,
	snapshotWarningText,
} from "../../utils/hypervisorText";
import { REASON_ENTRIES, REPORT } from "../fixtures/hypervisor/readiness";

const EXPECTED = {
	not_linked: ["db-01 is not linked to a hypervisor.", "Link it."],
	link_ambiguous: [
		"db-01 matches more than one guest.",
		"Choose the right one.",
	],
	link_not_verified: [
		"db-01 is linked, but the link is not verified.",
		"Verify the link.",
	],
	link_changed: [
		"The guest linked to db-01 has changed.",
		"Check the link and verify it again.",
	],
	link_mismatch: [
		"db-01 matches another guest, not the one it is linked to.",
		"Verify the link, or choose the right guest.",
	],
	guest_gone: [
		"VMID 104 is no longer on pve1.",
		"If db-01 was moved to another node of its cluster, PatchMon finds it there by itself, usually within 15 minutes. If it was deleted or restored, link it again.",
	],
	node_offline: ["The agent on pve1 is offline.", "Bring it back online."],
	inventory_stale: [
		"pve1 has not sent its guest list for over an hour.",
		"Check the agent on pve1.",
	],
	node_agent_too_old: [
		"The agent on pve1 is too old to take snapshots.",
		"Update the agent on pve1.",
	],
	host_agent_too_old: [
		"The agent on db-01 is too old to prove the link.",
		"Update it, or confirm the link by hand.",
	],
	inventory_not_allowed: [
		"pve1 does not share its guest list.",
		"As root on pve1, set this line in /etc/patchmon/policy.yaml:",
		"allow_guest_inventory: true",
	],
	snapshots_not_allowed: [
		"Snapshots are not allowed on pve1.",
		"As root on pve1, set this line in /etc/patchmon/policy.yaml:",
		"allow_guest_snapshots: true",
	],
	hypervisor_too_old: [
		"Snapshots need Proxmox VE 9.1 or newer. pve1 runs an older version.",
		"Update Proxmox VE on pve1, or turn the snapshot off for this host.",
	],
	snapshots_not_supported: ["PatchMon cannot take snapshots on pve1."],
	storage_unsupported: [
		"A disk or mount of db-01 is on storage PatchMon cannot snapshot.",
		"PatchMon supports LVM-thin and local ZFS. Proxmox VE cannot snapshot a container with a bind mount at all, so remove the bind mount or turn the snapshot off for this host.",
	],
	storage_too_full: [
		"The storage for db-01 is 91% full. The limit on pve1 is 85%.",
		"Free some space.",
	],
	guest_protected: [
		"db-01 uses high availability or replication. PatchMon does not take snapshots of these yet.",
	],
	guest_locked: [
		"pve1 is busy with another task on db-01.",
		"Try again later.",
	],
};

describe("reason texts", () => {
	it("tells a missing answer and an older snapshot from a failed snapshot", () => {
		const names = { host: "db-01", node: "pve1" };
		expect(reasonInfo("node_no_answer", names)).toMatchObject({
			text: "pve1 did not answer in time, so PatchMon did not start a snapshot.",
			fix: "Check the agent on pve1, then patch db-01 again.",
		});
		expect(reasonInfo("check_failed", names)).toMatchObject({
			text: "pve1 could not check db-01, so PatchMon did not start a snapshot.",
			fix: "Check the agent on pve1, then patch db-01 again.",
		});
		expect(reasonInfo("old_snapshot_not_removed", names)).toMatchObject({
			text: "The older snapshot of db-01 could not be deleted, so PatchMon did not take a new one.",
			fix: "The list of snapshots on the host's page says why.",
		});
	});

	it("does not speak of starting a snapshot when one could not be deleted", () => {
		expect(
			deleteProblem({ last_code: "node_no_answer", node_name: "pve2" }),
		).toBe("pve2 did not answer in time. Check the agent on pve2.");
		expect(
			deleteProblem({ last_code: "check_failed", node_name: "pve2" }),
		).toBe(
			"pve2 ran into an error when it checked the guest. Check the agent on pve2.",
		);
		expect(deleteProblem({ last_code: "node_no_answer" })).toBe(
			"The hypervisor did not answer in time. Check the agent on the hypervisor.",
		);
	});

	it("covers every code in the fixtures", () => {
		expect(Object.keys(EXPECTED).sort()).toEqual(
			Object.keys(REASON_ENTRIES).sort(),
		);
	});

	it.each(Object.entries(EXPECTED))(
		"%s says which host, why and what to do",
		(code, [text, fix = null, line = null]) => {
			expect(entryInfo(REASON_ENTRIES[code], "proxmox")).toEqual({
				text,
				fix,
				line,
			});
		},
	);

	it("keeps a host name exactly as it is written", () => {
		expect(reasonInfo("guest_protected", { host: "db-01" }).text).toMatch(
			/^db-01 /,
		);
	});

	it("starts with a capital when the name is not known", () => {
		expect(reasonInfo("link_ambiguous").text).toBe(
			"This host matches more than one guest.",
		);
	});

	it("uses the server's text for a code it does not know", () => {
		expect(
			entryInfo({ reason: "brand_new", message: "Something else." }).text,
		).toBe("Something else.");
	});

	it("uses the server's text when the hypervisor's name is not sent apart", () => {
		expect(
			entryInfo({
				host_name: "web-02",
				reason: "snapshots_not_allowed",
				message: "Snapshots are not allowed on pve1.",
			}),
		).toEqual({
			text: "Snapshots are not allowed on pve1.",
			fix: "As root on the hypervisor, set this line in policy.yaml:",
			line: "allow_guest_snapshots: true",
		});
	});

	it("names no provider for a platform it does not know", () => {
		expect(
			reasonInfo("snapshots_not_allowed", { node: "hv1", platform: "other" }),
		).toEqual({
			text: "Snapshots are not allowed on hv1.",
			fix: "As root on hv1, set this line in policy.yaml:",
			line: "allow_guest_snapshots: true",
		});
		expect(
			reasonInfo("storage_unsupported", { platform: "constructor" }).fix,
		).toBeNull();
		expect(reasonInfo("hypervisor_too_old").text).toBe(
			"Snapshots need a newer version of the hypervisor. The hypervisor runs an older version.",
		);
	});
});

describe("a guest left locked or paused", () => {
	it.each([
		[
			"guest_left_locked",
			"An interrupted snapshot task on pve1 left db-01 locked.",
		],
		[
			"guest_left_paused",
			"An interrupted snapshot task on pve1 left db-01 paused, so it does not run.",
		],
	])("%s says what to check and leads to the guide", (code, text) => {
		const names = { host: "db-01", node: "pve1" };
		const known = reasonInfo(code, { ...names, platform: "proxmox" });
		expect(isGuestStuck(code)).toBe(true);
		expect(known.text).toBe(text);
		expect(known.fix).toMatch(/task history/);
		expect(known.fix).toMatch(/Do not unlock a virtual machine first/);
		expect(known.guide).toMatch(/#if-a-snapshot-task-was-interrupted$/);
		expect(reasonInfo(code, names).fix).not.toMatch(/proxmox/i);
	});

	it("is not the same as a guest that is busy", () => {
		expect(isGuestStuck("guest_locked")).toBe(false);
		expect(reasonInfo("guest_locked").guide).toBeUndefined();
	});
});

it("says where to look when a guest moved with its snapshot", () => {
	const info = reasonInfo("guest_not_here", {
		node: "pve1",
		label: "VMID",
		id: "104",
	});
	expect(info.text).toBe("VMID 104 is no longer on pve1.");
	expect(info.fix).toMatch(/which hypervisor has the guest now/);
});

describe("what happens to hosts that are not ready", () => {
	it("counts waiting hosts, ticked hosts and those the server patches anyway", () => {
		expect(notReadySentences(outcomeCounts(REPORT))).toEqual([
			"2 hosts will not be patched until they are ready.",
		]);
		expect(notReadySentences(outcomeCounts(REPORT, new Set(["h1"])))).toEqual([
			"1 host will not be patched until it is ready.",
			"1 host will be patched without a snapshot.",
		]);
		const anyway = {
			total: 250,
			hosts: REPORT.hosts.map((h) => ({
				...h,
				outcome: "patched_without_snapshot",
			})),
		};
		expect(notReadySentences(outcomeCounts(anyway))).toEqual([
			"250 hosts will be patched without a snapshot.",
		]);
	});

	it("counts hosts that are not listed as waiting", () => {
		expect(
			outcomeCounts({ ...REPORT, total: 250 }, new Set(["h1", "h2"])),
		).toEqual({ without: 2, waiting: 248 });
	});
});

describe("starting a run", () => {
	const entry = REASON_ENTRIES.not_linked;
	it("says why nothing was patched", () => {
		const text =
			"Not patched, because no snapshot can be taken first. db-01 is not linked to a hypervisor. Link it.";
		expect(
			snapshotRefusalText({
				response: { data: { code: "snapshot_not_ready", hosts: [entry] } },
			}),
		).toBe(text);
		expect(snapshotSkipText({ ...entry, code: "snapshot_not_ready" })).toBe(
			text,
		);
		expect(
			snapshotRefusalText({ response: { data: { error: "Other" } } }),
		).toBeNull();
		expect(snapshotSkipText({ reason: "offline" })).toBeNull();
	});

	it("shows a client user the server's message", () => {
		const message =
			"This host needs a snapshot before patching, and none can be taken now. Ask your provider.";
		const neutral = {
			host_id: "h1",
			reason: "snapshot_not_ready",
			message,
			waits: false,
			fix: null,
			outcome: "not_patched",
			params: { node: null, id: null, label: null, n: null, m: null },
		};
		expect(
			snapshotRefusalText({
				response: { data: { code: "snapshot_not_ready", hosts: [neutral] } },
			}),
		).toBe(message);
		expect(snapshotSkipText({ ...neutral, code: "snapshot_not_ready" })).toBe(
			message,
		);
		expect(snapshotWarningText([neutral])).toBe(
			`This run patches without a snapshot. ${message}`,
		);
	});

	it("warns when a run goes on without a snapshot", () => {
		expect(snapshotWarningText([entry])).toMatch(
			/^This run patches without a snapshot\. db-01 is not linked/,
		);
		expect(snapshotWarningText([entry, entry])).toMatch(
			/^2 hosts will be patched without a snapshot\./,
		);
		expect(snapshotWarningText(undefined)).toBeNull();
	});
});

describe("rollbackHelp", () => {
	const snapshot = {
		platform: "proxmox",
		kind: "vm",
		external_id: "104",
		node_name: "pve1",
		name: "patchmon-20261230T0200-1a2b3c4d",
	};
	it("gives the command for a VM and for a container", () => {
		expect(rollbackHelp(snapshot).command).toBe(
			"qm rollback 104 patchmon-20261230T0200-1a2b3c4d",
		);
		expect(rollbackHelp({ ...snapshot, kind: "container" }).command).toBe(
			"pct rollback 104 patchmon-20261230T0200-1a2b3c4d",
		);
	});
	it("never guesses the command when the kind of guest is not known", () => {
		expect(rollbackHelp({ ...snapshot, kind: undefined }).command).toBeNull();
	});
	it("gives no command for a hypervisor it does not know", () => {
		expect(rollbackHelp({ ...snapshot, platform: "other" }).command).toBeNull();
	});
});

describe("platformOf", () => {
	const pve = { node_host_id: "a", platform: "one" };
	it("uses the node, or the only platform there is, and never guesses", () => {
		const other = { node_host_id: "b", platform: "two" };
		expect(platformOf([pve, other], "b")).toBe("two");
		expect(platformOf([pve], undefined)).toBe("one");
		expect(platformOf([pve, other], undefined)).toBeNull();
		expect(platformOf(undefined, "a")).toBeNull();
	});
});

describe("apiErrorText", () => {
	const text = (code) =>
		apiErrorText({ response: { data: { code, error: "server" } } }, "x");
	it("explains the codes people meet, and passes on the rest", () => {
		expect(text("confirm_mismatch")).toMatch(/not the ID of the linked guest/);
		expect(text("confirm_no_match")).toMatch(/share no UUID or MAC/);
		expect(text("confirm_ambiguous")).toMatch(/matches more than one guest/);
		expect(text("confirm_other_host")).toMatch(/another host matches/);
		expect(text("snapshot_in_use")).toMatch(/cannot be deleted now/);
		expect(text("other")).toBe("server");
		expect(apiErrorText(new Error("x"), "fallback")).toBe("fallback");
	});
});
