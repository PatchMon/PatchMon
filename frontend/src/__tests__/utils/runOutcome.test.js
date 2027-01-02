import { describe, expect, it } from "vitest";
import {
	hasExtraDependencies,
	unlistedAffectedCount,
} from "../../utils/patchRun";
import {
	approvalBlockReason,
	approvalReview,
	canRetryRun,
	failureExplanation,
	groupCount,
	groupForStatusValue,
	groupStatusValue,
	installedCount,
	RUN_GROUPS,
	runListSentence,
	runOutcome,
	runQuietness,
	runSummaryText,
} from "../../utils/runOutcome";

const NOW = Date.parse("2026-12-03T10:00:00Z");
const ago = (ms) => new Date(NOW - ms).toISOString();

const host = { id: "h1", friendly_name: "web-01" };

describe("a long package list in the list of runs", () => {
	const run = {
		status: "validated",
		patch_type: "patch_package",
		package_names: ["bash"],
		packages_affected: ["bash"],
		packages_affected_count: 5000,
	};
	it("counts every package", () => {
		expect(installedCount(run)).toBe(5000);
		expect(unlistedAffectedCount(run)).toBe(4999);
		expect(hasExtraDependencies(run)).toBe(true);
		expect(hasExtraDependencies({ ...run, packages_affected_count: 1 })).toBe(
			false,
		);
	});
});

describe("runOutcome", () => {
	it("states how many updates a completed run installed", () => {
		const out = runOutcome(
			{
				status: "completed",
				hosts: host,
				packages_affected: ["a", "b", "c"],
				reboot_required: true,
			},
			null,
			NOW,
		);
		expect(out.tone).toBe("success");
		expect(out.headline).toBe("3 updates installed on web-01.");
		expect(out.detail).toBe("web-01 needs a reboot to finish.");
	});

	it("treats nothing recorded as changed as its own outcome", () => {
		const out = runOutcome(
			{ status: "completed", hosts: host, packages_affected: [] },
			null,
			NOW,
		);
		expect(out.tone).toBe("info");
		expect(out.headline).toMatch(/Nothing is recorded as changed/);
	});

	it("counts per-item results when the run has items", () => {
		const out = runOutcome(
			{
				status: "completed",
				hosts: host,
				items: [
					{ status: "installed" },
					{ status: "installed_pending_reboot" },
					{ status: "failed" },
					{ status: "skipped" },
				],
			},
			null,
			NOW,
		);
		expect(out.headline).toBe("2 of 4 updates installed on web-01.");
		expect(out.detail).toBe("1 failed and 1 was skipped.");
		expect(out.tone).toBe("warning");
	});

	it("names the likely cause of a failed run", () => {
		const out = runOutcome(
			{
				status: "failed",
				hosts: host,
				started_at: ago(60_000),
				failure: { cause: "disk_full", evidence: "No space left on device" },
			},
			null,
			NOW,
		);
		expect(out.tone).toBe("danger");
		expect(out.headline).toBe("Patching web-01 failed.");
		expect(out.detail).toBe("Likely cause: the host ran out of disk space.");
	});

	const PREVIEW = {
		status: "failed",
		dry_run: true,
		hosts: host,
		started_at: ago(60_000),
		package_names: ["nosuch"],
		failure: {
			cause: "package_not_found",
			evidence: "No match for argument: nosuch",
		},
	};
	const NOT_FOUND =
		"Likely cause: package nosuch was not found in the host's repositories, or there is no update for it.";

	it("says that only the preview failed, wherever the run is described", () => {
		const headline = "The preview for web-01 failed. Nothing was installed.";
		expect(runOutcome(PREVIEW, null, NOW)).toMatchObject({
			tone: "danger",
			headline,
			detail: NOT_FOUND,
		});
		expect(
			runOutcome({ ...PREVIEW, started_at: null }, null, NOW).headline,
		).toBe(headline);
		expect(runListSentence(PREVIEW, NOW)).toBe(
			`Preview only. Nothing was installed. ${NOT_FOUND}`,
		);
		const summary = runSummaryText(PREVIEW, null, { now: NOW });
		expect(summary.split("\n").slice(0, 2)).toEqual([headline, NOT_FOUND]);
		expect(summary).toContain("Next step: Click Fetch report");
	});

	it.each([
		["timed_out", "The preview for web-01 timed out."],
		["agent_disconnected", "web-01 went offline during the preview."],
		["cancelled", "The preview for web-01 was stopped."],
	])("says that a %s preview installed nothing", (status, text) => {
		const run = { ...PREVIEW, status, failure: { cause: status } };
		const { headline, detail } = runOutcome(run, null, NOW);
		expect(headline).toBe(`${text} Nothing was installed.`);
		expect(detail ?? "").not.toMatch(/timed out|cause/);
	});

	it("does not call a missing reason a likely cause", () => {
		const run = { ...PREVIEW, dry_run: false, failure: { cause: "unknown" } };
		const text = "The host gave no reason PatchMon recognises.";
		expect(runOutcome(run, null, NOW).detail).toBe(text);
		expect(runListSentence(run, NOW)).toBe(text);
	});

	it("says who declined a run and why", () => {
		const out = runOutcome(
			{
				status: "declined",
				hosts: host,
				declined_by_username: "bob",
				decline_reason: "Release freeze",
			},
			{ username: "alice" },
			NOW,
		);
		expect(out.headline).toBe("bob declined patching web-01.");
		expect(out.detail).toBe("Reason: Release freeze");
		expect(
			runOutcome(
				{ status: "declined", hosts: host, declined_by_username: "Alice" },
				"alice",
				NOW,
			).headline,
		).toBe("You declined patching web-01.");
	});

	it("explains a host that went offline mid-run", () => {
		expect(
			runOutcome({ status: "agent_disconnected", hosts: host }, null, NOW)
				.headline,
		).toBe("web-01 went offline during the patch.");
	});
});

describe("a run that is stopping", () => {
	it("says that the package manager finishes first and offers no retry", () => {
		for (const status of ["running", "cancelled"]) {
			const run = { status, stopping: true, hosts: host, started_at: "x" };
			const o = runOutcome(run, null, NOW);
			expect(o.headline).toBe("The patch on web-01 is stopping.");
			expect(o.detail).toMatch(/runs to its end/);
			expect(canRetryRun(run)).toBe(false);
		}
		expect(canRetryRun({ status: "cancelled", stopping: false })).toBe(true);
	});
});

describe("failureExplanation", () => {
	it("returns null without a cause", () => {
		expect(failureExplanation({ status: "failed" })).toBeNull();
	});

	it.each([
		"No match for argument: MariaDB-server",
		"Error: Unable to find a match: MariaDB-server",
		"No package MariaDB-server available.",
		"E: Unable to locate package MariaDB-server",
		"E: Package 'MariaDB-server' has no installation candidate",
		"E: Version '9.9.9' for 'MariaDB-server' was not found",
		"No provider of 'MariaDB-server' found.",
		"ERROR: Package 'MariaDB-server' not found",
		"MariaDB-server (no such package):",
		"error: target not found: MariaDB-server",
		"pkg: No packages available to install matching 'MariaDB-server' have been found in the repositories",
		"PATCHMON: skipped MariaDB-server: not found in the current inventory",
		'Error: No available formula with the name "MariaDB-server".',
		"Error: Cask 'MariaDB-server' is unavailable: No Cask with this name exists.",
	])("names the package in: %s", (evidence) => {
		const run = {
			status: "failed",
			package_names: ["a", "b"],
			failure: { cause: "package_not_found", evidence },
		};
		expect(runListSentence(run)).toBe(
			"Likely cause: package MariaDB-server was not found in the host's repositories, or there is no update for it.",
		);
	});

	it("names several missing packages, or the only one asked for", () => {
		const title = (evidence, package_names) =>
			failureExplanation({
				package_names,
				failure: { cause: "package_not_found", evidence },
			}).title;
		expect(title("Error: Unable to find a match: foo bar", ["x"])).toMatch(
			/^Packages foo, bar were not found/,
		);
		expect(
			title(
				"PATCHMON: skipped Visual Studio: not found in the current inventory",
			),
		).toMatch(/^Package Visual Studio was not found/);
		const nameless = "Error: No packages marked for upgrade.";
		expect(title(nameless, ["nano"])).toMatch(/^Package nano was not found/);
		expect(title(nameless, ["a", "b"])).toMatch(/^A package was not found/);
	});

	it("names the package whose install script failed", () => {
		const f = failureExplanation({
			failure: {
				cause: "install_script_failed",
				evidence: "dpkg: error processing package nginx-common (--configure):",
			},
		});
		expect(f.title).toBe("The install script for nginx-common failed");
		expect(f.nextStep).toMatch(/retry/);
	});

	it("finds the package in dpkg's post-installation line", () => {
		expect(
			failureExplanation({
				failure: {
					cause: "install_script_failed",
					evidence:
						"installed nginx-common package post-installation script subprocess returned error exit status 1",
				},
			}).title,
		).toBe("The install script for nginx-common failed");
	});

	it("does not ask to wait for a report after a run was cut off", () => {
		const f = failureExplanation({
			failure: { cause: "interrupted", evidence: "The agent stopped" },
		});
		expect(f.title).toBe("The agent or the host stopped during the run");
		expect(f.nextStep).toBe("Check the packages on the host, then retry.");
	});

	it("falls back to the unknown wording for a code it does not know", () => {
		expect(failureExplanation({ failure: { cause: "new_code" } }).title).toBe(
			"The host gave no reason PatchMon recognises",
		);
	});
});

describe("runQuietness", () => {
	const running = (updatedMsAgo) => ({
		status: "running",
		last_activity_at: ago(updatedMsAgo),
	});

	it("is silent for runs that are not running", () => {
		expect(runQuietness({ status: "completed" }, { now: NOW })).toBeNull();
	});

	it("says output is arriving when the host was just heard from", () => {
		expect(runQuietness(running(5_000), { now: NOW }).text).toBe(
			"Output from the host is arriving now.",
		);
	});

	it("warns when nothing has been heard for five minutes", () => {
		const q = runQuietness(running(6 * 60_000), { now: NOW });
		expect(q.tone).toBe("warning");
		expect(q.text).toBe(
			"Nothing from the host for 6 min. It may be busy, or the agent may have stopped.",
		);
	});

	it("separates a quiet log from a silent agent", () => {
		const q = runQuietness(running(30_000), {
			now: NOW,
			lastOutputAt: NOW - 3 * 60_000,
		});
		expect(q.tone).toBe("info");
		expect(q.text).toMatch(/^No new output for 3 min\. The agent checked in/);
	});
});

describe("approval review", () => {
	it("explains why the requester cannot approve under four-eyes", () => {
		expect(
			approvalBlockReason({
				can_approve: false,
				reason: "approver_is_requester",
			}),
		).toMatch(/needs a second person/);
		expect(approvalBlockReason({ can_approve: true })).toBeNull();
		expect(
			approvalBlockReason({ can_approve: false, reason: "unknown" }),
		).toMatch(/could not check this host's approval policy/);
		expect(approvalBlockReason(undefined)).toBeNull();
	});

	it("states who, what, when, checked and reboot", () => {
		const lines = approvalReview(
			{
				status: "validated",
				hosts: host,
				triggered_by_username: "alice",
				created_at: ago(12 * 60_000),
				patch_type: "patch_package",
				package_names: ["openssl", "curl"],
				packages_affected: ["openssl", "curl", "libssl3"],
				reboot_policy: "if_required",
			},
			"bob",
			NOW,
		);
		expect(lines).toEqual([
			"alice asked to patch web-01 12 min ago.",
			"2 packages will be installed.",
			"Checked first: it will also install 1 other package.",
			"Starts as soon as it is approved.",
			"The host reboots afterwards if the updates need it.",
		]);
	});

	it("is honest that an unchecked patch-all can change", () => {
		const lines = approvalReview(
			{ status: "pending_approval", hosts: host, patch_type: "patch_all" },
			null,
			NOW,
		);
		expect(lines).toContain("All pending updates will be installed.");
		expect(lines.some((l) => l.startsWith("Not checked first."))).toBe(true);
	});
});

describe("runs list groups", () => {
	it("maps each group to the server's group filter and back", () => {
		for (const g of RUN_GROUPS) {
			expect(groupStatusValue(g)).toBe(`group:${g.id}`);
			expect(groupForStatusValue(groupStatusValue(g))).toBe(g);
		}
		expect(groupForStatusValue("failed")).toBeNull();
	});

	it("reads a group's count from the server's group counts", () => {
		const failed = RUN_GROUPS.find((g) => g.id === "failed");
		expect(groupCount(failed, { failed: 3, done: 7 })).toBe(3);
		expect(groupCount(failed, undefined)).toBe(0);
	});

	it("words each row by what the viewer must do", () => {
		expect(
			runListSentence({
				status: "pending_approval",
				approval: { can_approve: true },
			}),
		).toBe("Needs your approval.");
		expect(
			runListSentence({
				status: "pending_approval",
				approval: { can_approve: false, reason: "approver_is_requester" },
			}),
		).toBe("Waiting for another person to approve.");
		expect(
			runListSentence({
				status: "failed",
				failure: { cause: "package_manager_locked" },
			}),
		).toBe("Likely cause: another update was already running on the host.");
	});
});

describe("retry and summary", () => {
	it("only offers retry on failed real runs", () => {
		expect(canRetryRun({ status: "failed", dry_run: false })).toBe(true);
		expect(canRetryRun({ status: "failed", dry_run: true })).toBe(false);
		expect(canRetryRun({ status: "completed" })).toBe(false);
		expect(
			canRetryRun({
				status: "failed",
				dry_run: false,
				policy_snapshot: { source: "policy" },
			}),
		).toBe(false);
		expect(
			canRetryRun({ status: "failed", dry_run: false, retried_as_run_id: "x" }),
		).toBe(false);
	});

	it("copies a plain-text summary with the outcome first", () => {
		const text = runSummaryText(
			{
				status: "failed",
				hosts: host,
				patch_type: "patch_all",
				started_at: "2026-12-03T09:00:00Z",
				triggered_by_username: "alice",
				reboot_policy: "never",
				failure: { cause: "network_unreachable" },
			},
			null,
			{ url: "https://pm.example/patching/runs/r1", now: NOW },
		);
		const lines = text.split("\n");
		expect(lines[0]).toBe("Patching web-01 failed.");
		expect(lines[1]).toBe(
			"Likely cause: the host could not reach its package repositories.",
		);
		expect(text).toContain("Host: web-01");
		expect(text).toContain("What: All pending updates");
		expect(text).toContain("Reboot: Never");
		expect(text).toContain("Run: https://pm.example/patching/runs/r1");
		expect(text).not.toMatch(/—/);
	});

	it("says that a dry run was used when nobody approved it", () => {
		const used = {
			status: "approved",
			dry_run: true,
			used_without_approval: true,
			hosts: { friendly_name: "web-1" },
		};
		expect(runOutcome(used).headline).toBe("Used for a patch run on web-1.");
		expect(runSummaryText(used)).toContain("Status: Used for a patch run");
		expect(runOutcome({ ...used, dry_run: false }).headline).toMatch(
			/^Approved/,
		);
	});
});

describe("approval of a run that a credential started", () => {
	const run = {
		status: "pending_approval",
		patch_type: "patch_all",
		hosts: { friendly_name: "web-1" },
		triggered_by_username: "alice",
		api_credential_name: "Nightly job",
	};

	it("names the credential and its owner", () => {
		expect(approvalReview(run, "bob")[0]).toBe(
			"API credential Nightly job of alice asked to patch web-1.",
		);
		expect(approvalReview(run, "alice")[0]).toBe(
			"API credential Nightly job of alice asked to patch web-1.",
		);
		expect(approvalReview({ ...run, triggered_by_username: null })[0]).toBe(
			"API credential Nightly job asked to patch web-1.",
		);
		expect(runSummaryText(run, "alice")).toContain(
			"Asked for by: API credential Nightly job of alice",
		);
	});

	it("says nothing of a credential for a run without one", () => {
		expect(
			approvalReview({ ...run, api_credential_name: null }).join(" "),
		).not.toContain("API credential");
	});
});
