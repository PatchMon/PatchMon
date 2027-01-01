import { describe, expect, it } from "vitest";
import { fillHeight } from "../../components/ui/FillView";
import { fitColumns, pageNumbers } from "../../components/ui/FitTable";
import { mergeColumns } from "../../hooks/useColumnChoice";
import { rowsThatFit } from "../../hooks/useFitRows";
import { actionRows, viewOfKind } from "../vulnerabilities/actionRows";
import {
	fixLabel,
	packageFixState,
	statusQuery,
	withFixState,
} from "../vulnerabilities/fixState";
import {
	buildInstallTarget,
	buildPatchTarget,
	narrowTarget,
} from "../vulnerabilities/patchTarget";
import { applyListChanges } from "../vulnerabilities/useListParams";

const action = (id, rest = {}) => ({
	id,
	kind: "upgrade_package",
	priority: 1,
	title: id,
	impact: { cves: 3, critical: 1 },
	hosts: [
		{ id: "a", hostname: "alpha" },
		{ id: "b", hostname: "beta" },
	],
	packages: ["x"],
	cves: ["CVE-1"],
	can_patch: true,
	...rest,
});
const install = (host_id, name, pkg, rest = {}) => ({
	host_id,
	name,
	package: pkg,
	source: "package",
	status: "fixable",
	...rest,
});

describe("fitting the window", () => {
	it("shows whole rows only", () => {
		expect(rowsThatFit({ height: 520, head: 30, row: 40 })).toBe(12);
		expect(rowsThatFit({ height: 549, head: 30, row: 40 })).toBe(12);
		expect(rowsThatFit({ height: 60, head: 30, row: 40, min: 3 })).toBe(3);
		expect(rowsThatFit({ height: 900, row: 40, max: 7 })).toBe(7);
		expect(rowsThatFit({ height: 0, row: 40 })).toBeNull();
	});

	it("ends above the bottom edge but stays usable", () => {
		expect(fillHeight({ viewport: 840, top: 140, bottom: 24, min: 360 })).toBe(
			676,
		);
		expect(fillHeight({ viewport: 400, top: 140, bottom: 24, min: 360 })).toBe(
			360,
		);
	});

	it("leaves out the least important columns first", () => {
		const columns = [
			{ id: "a", width: 100 },
			{ id: "b", width: 100, drop: 2 },
			{ id: "c", width: 100, drop: 1 },
		];
		const ids = (room) => fitColumns(columns, room).map((c) => c.id);
		expect(ids(300)).toEqual(["a", "b", "c"]);
		expect(ids(250)).toEqual(["a", "b"]);
		expect(ids(50)).toEqual(["a"]);
		expect(ids(0)).toEqual(["a", "b", "c"]);
	});

	it("names the pages around the current one", () => {
		expect(pageNumbers(1, 4)).toEqual([1, 2, 3, 4]);
		expect(pageNumbers(1, 9)).toEqual([1, 2, 3, 4, "after", 9]);
		expect(pageNumbers(5, 9)).toEqual([1, "before", 4, 5, 6, "after", 9]);
		expect(pageNumbers(9, 9)).toEqual([1, "before", 6, 7, 8, 9]);
	});
});

describe("saved columns", () => {
	it("keeps the saved order, forgets old columns and adds new ones", () => {
		const columns = [{ id: "a" }, { id: "b" }, { id: "c", hidden: true }];
		const shown = mergeColumns(columns, [
			{ id: "b", visible: false },
			{ id: "gone", visible: true },
			{ id: "a", visible: true },
		]);
		expect(shown.map((c) => [c.id, c.visible])).toEqual([
			["b", false],
			["a", true],
			["c", false],
		]);
	});
});

describe("action rows", () => {
	it("names actions in one line and says how they can be fixed", () => {
		const rows = actionRows([
			action("upgrade_kernel:6.8.0-9"),
			action("upgrade_package:curl"),
			action("mitigate_not_offered:openssh", {
				kind: "mitigate_not_offered",
				title: "Mitigate 5 CVEs in openssh: fix not in your repositories",
				can_patch: false,
			}),
			action("mitigate_no_fix:rpcbind", {
				kind: "mitigate_no_fix",
				title: "Mitigate 1 CVE in rpcbind (no fix available)",
				can_patch: false,
			}),
			action("close_port:tcp/111:x", {
				kind: "close_port",
				title: "Port 111 (rpcbind) is open to the network",
				can_patch: false,
			}),
			action("something", { kind: "new_kind" }),
			action("update_agent:/usr/local/bin/patchmon-agent", {
				kind: "update_agent",
				can_patch: false,
			}),
		]);
		expect(rows.map((r) => [r.title, r.view, r.fix])).toEqual([
			["Update kernel, then restart", "patch", "fixable"],
			["Update curl", "patch", "fixable"],
			["openssh: fix not in your repos", "not_offered", "not_offered"],
			["rpcbind: nobody has published a fix", "no_fix", "no_fix"],
			["Close port 111 (rpcbind)", "network", null],
			["something", "other", null],
			["Update the PatchMon agent", "patch", "fixable"],
		]);
		expect(rows[4].cves).toBeNull();
	});

	it("understands the filters of older links", () => {
		expect(viewOfKind("upgrade_package")).toBe("patch");
		expect(viewOfKind("close_port")).toBe("network");
		expect(viewOfKind("restart")).toBe("restart");
		expect(viewOfKind("")).toBe("all");
	});
});

describe("what goes to the patch wizard", () => {
	const rows = actionRows([
		action("upgrade_package:openssl", {
			packages: ["libssl3", "openssl-libs"],
		}),
		action("upgrade_package:curl", { packages: ["curl"] }),
		action("upgrade_kernel:6", {
			hosts: [{ id: "b", hostname: "beta" }],
			packages: ["linux-generic"],
		}),
	]);

	it("gives each host only its own packages that have a fix", () => {
		const target = buildPatchTarget(rows, [
			install("a", "openssl", "libssl3"),
			install("b", "openssl", "openssl-libs"),
			install("b", "curl", "curl", { status: "no_fix" }),
			install("a", "other", "other"),
			install("z", "openssl", "libssl3"),
		]);
		expect(target.packagesByHost).toEqual({
			a: ["libssl3"],
			b: ["linux-generic", "openssl-libs"],
		});
		expect(target.packageNames).toEqual([
			"libssl3",
			"linux-generic",
			"openssl-libs",
		]);
		expect(target.presetHosts.map((h) => h.id)).toEqual(["a", "b"]);
	});

	it("offers nothing when the fixes are gone", () => {
		expect(buildPatchTarget([rows[1]], []).presetHosts).toEqual([]);
	});

	it("patches a CVE or a package only where a fix is offered, the kernel through its own packages", () => {
		const installs = [
			install("a", "openssl", "libssl3"),
			install("b", "openssl", "libssl3", { status: "not_offered" }),
			install("a", "tool", "tool", { source: "application" }),
			install("b", "linux", "linux-image-6", { source: "kernel" }),
			install("c", "linux", "linux-image-6", { source: "kernel" }),
		];
		expect(buildInstallTarget(installs, [rows[2]]).packagesByHost).toEqual({
			a: ["libssl3"],
			b: ["linux-generic"],
		});
	});

	it("keeps a host out of the package list when one run cannot hold its packages", () => {
		const many = (host, n) =>
			Array.from({ length: n }, (_, i) => install(host, "openssl", `p${i}`));
		const target = buildInstallTarget(
			[...many("a", 101), ...many("b", 100)],
			[],
		);
		expect(target.presetHosts.map((h) => h.id)).toEqual(["b"]);
		expect(target.packageNames).toHaveLength(100);
		expect(target.tooMany).toMatchObject([{ id: "a", packages: 101 }]);
	});

	it("narrows a patch to a group without changing what each host gets", () => {
		const target = buildInstallTarget(
			[
				install("a", "x", "x1"),
				install("b", "y", "y1"),
				install("c", "x", "x1"),
			],
			[],
		);
		expect(narrowTarget(target, new Set(["a", "b", "z"]))).toMatchObject({
			presetHosts: [{ id: "a" }, { id: "b" }],
			packageNames: ["x1", "y1"],
			packagesByHost: { a: ["x1"], b: ["y1"] },
		});
		const one = narrowTarget(target, new Set(["b"]));
		expect(one.packageNames).toEqual(["y1"]);
		expect(one.packagesByHost).toBeUndefined();
	});

	it("leaves the quick review possible for one host", () => {
		const target = buildPatchTarget([rows[2]]);
		expect(target.packagesByHost).toBeUndefined();
		expect(target.packageNames).toEqual(["linux-generic"]);
	});
});

describe("list addresses", () => {
	it("returns to the first page when a filter changes", () => {
		const next = applyListChanges("tab=cves&page=4&severity=high", {
			severity: ["low", "high"],
			kev: null,
		});
		expect(next.toString()).toBe("tab=cves&severity=low%2Chigh");
		expect(
			applyListChanges("page=4&q=a", { action: "x" }, { keepPage: true }).get(
				"page",
			),
		).toBe("4");
	});
});

describe("the fix state", () => {
	it.each([
		[{ fix_state: "available" }, "Fix available"],
		[{ fix_state: "not_in_repositories" }, "Fix not in your repos"],
		[{ fix_state: "none", status: "no_fix" }, "No fix yet"],
		[{ fix_state: "none", status: "unconfirmed" }, "Not known yet"],
		[{ fix_state: "unknown", status: "unconfirmed" }, "Not known yet"],
		[{ fix_state: "restart_required" }, "Restart to apply"],
		[{ fix_state: "unknown" }, "Not known yet"],
		[{ status: "unconfirmed" }, "Not known yet"],
		[{ status: "fixable" }, "Fix available"],
	])("%j reads %s", (row, label) =>
		expect(fixLabel(withFixState(row).status)).toBe(label),
	);

	it("asks the server for everything that reads Not known yet", () => {
		expect(statusQuery(["no_fix", "unknown"])).toBe(
			"no_fix,unknown,unconfirmed",
		);
		expect(statusQuery([])).toBeUndefined();
	});

	it.each([
		[{ fixable: 2, no_fix: 1 }, "fixable"],
		[{ fixable: 2, fix_state: "not_in_repositories" }, "not_offered"],
		[{ reboot: 1, not_offered: 1 }, "reboot_required"],
		[{ fixable: 0, not_offered: 1, fix_version: "2" }, "not_offered"],
		[{ fix_unknown: 1, no_fix: 1 }, "unknown"],
		[{ fixable: 0, no_fix: 1, fix_version: "2" }, "no_fix"],
		[{ unconfirmed: 1 }, "unknown"],
		[{ unconfirmed: 1, fix_state: "none" }, "unknown"],
		[{ unconfirmed: 1, no_fix: 1, fix_state: "none" }, "no_fix"],
	])("of a package: %j is %s", (p, state) =>
		expect(packageFixState(p)).toBe(state),
	);
});
