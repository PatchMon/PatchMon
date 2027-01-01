import { describe, expect, it } from "vitest";
import {
	installPolicyEnv,
	installShellCommand,
} from "../../components/AddHostWizard";
import { markRebootCancelled } from "../../pages/hostdetail/AgentActivityTab";
import {
	blockingLock,
	dockerAccessState,
	effectiveRows,
	hostLockRows,
	lockFix,
	sourceBadge,
	winningPolicyText,
} from "../../utils/hostPolicy";
import { patchRunsToast } from "../../utils/patchingApi";
import {
	applyDeliveryToast,
	bulkApplySummary,
	pendingApplyState,
	pendingChangeRows,
} from "../../utils/pendingConfig";
import { runItemSourceLabel, runItemStatus } from "../../utils/windowsPatching";

const effective = {
	schedule: { trigger: "recurring", recurrence: "weekly", weekdays: [1, 3] },
	reboot: { reboot_policy: "never", wait_minutes: 0 },
	run_options: { autoremove: false, purge: false, clean_cache: true },
	integrations: { docker_enabled: false, compliance_mode: "scheduled" },
	approval: { approver_must_differ: true },
	sources: {
		"schedule.trigger": {
			kind: "group",
			policy_id: "p1",
			policy_name: "Weekly",
			group_id: "g1",
			group_name: "Web",
		},
		"reboot.reboot_policy": { kind: "host_lock" },
		"integrations.docker_enabled": { kind: "host_lock" },
		"integrations.compliance_mode": { kind: "host" },
		"run_options.clean_cache": { kind: "default", policy_id: "d" },
	},
	host_locks: { allow_reboot: false, allow_docker_socket: false },
};

describe("sourceBadge", () => {
	it("names where each value comes from", () => {
		expect(sourceBadge(effective.sources["schedule.trigger"]).label).toBe(
			"Group Web via Weekly",
		);
		expect(sourceBadge({ kind: "host" }).label).toBe("Host override");
		expect(
			sourceBadge({ kind: "host", policy_id: "p2", policy_name: "Pinned" })
				.label,
		).toBe("Policy Pinned (assigned to host)");
		expect(sourceBadge({ kind: "default", policy_id: "d" }).label).toBe(
			"Default policy",
		);
		expect(sourceBadge({ kind: "default" }).label).toBe("Built-in default");
		expect(sourceBadge({ kind: "host_lock" }).className).toBe("badge-danger");
	});
});

describe("effectiveRows", () => {
	const sections = effectiveRows(effective, "ubuntu");
	const row = (key) =>
		sections.flatMap((s) => s.rows).find((r) => r.key === key);

	it("formats values and hides rows that do not apply", () => {
		expect(row("schedule.recurrence").value).toBe(
			"Weekly on Monday, Wednesday",
		);
		expect(row("schedule.delay_minutes")).toBeUndefined();
		expect(row("integrations.compliance_mode").value).toBe("Scheduled");
		expect(row("integrations.openscap_enabled").value).toBeNull();
		expect(row("approval.approver_must_differ").value).toBe("Yes");
	});

	it("says when manual patch runs start", () => {
		const text = (schedule) =>
			effectiveRows({ ...effective, schedule }, "ubuntu")
				.flatMap((s) => s.rows)
				.find((r) => r.key === "schedule.patch_delay_type").value;
		expect(text({ patch_delay_type: "immediate" })).toBe("Immediately");
		expect(
			text({ patch_delay_type: "delayed", manual_delay_minutes: 45 }),
		).toBe("45 min after someone starts them");
		expect(text({ patch_delay_type: "delayed", delay_minutes: 30 })).toBe(
			"After a delay, but no number of minutes is set",
		);
		expect(
			text({ patch_delay_type: "fixed_time", manual_fixed_time: "02:00" }),
		).toBe("At 02:00 (organisation time zone)");
	});

	it("marks values the host's policy.yaml forces with the fix", () => {
		expect(row("reboot.reboot_policy").lock).toBe("allow_reboot");
		expect(row("reboot.reboot_policy").fix).toMatch(/PATCHMON_ALLOW_REBOOT=1/);
		expect(row("integrations.docker_enabled").lock).toBe("allow_docker_socket");
		expect(row("integrations.docker_enabled").fix).toMatch(
			/PATCHMON_ALLOW_DOCKER=1/,
		);
		expect(row("integrations.compliance_mode").lock).toBeNull();
	});

	it("picks the purge key that actually forbids it", () => {
		const purgeRow = {
			key: "run_options.purge",
			lock: ["allow_package_purge", "allow_package_cleanup"],
		};
		expect(
			blockingLock(purgeRow, {
				sources: { "run_options.purge": { kind: "host_lock" } },
				host_locks: { allow_package_purge: true, allow_package_cleanup: false },
			}),
		).toBe("allow_package_cleanup");
	});

	it("gives the Windows path and no install flag on Windows", () => {
		expect(lockFix("allow_reboot", "windows")).toBe(
			"Set allow_reboot: true in %ProgramData%\\PatchMon\\policy.yaml on the host.",
		);
	});
});

describe("winningPolicyText", () => {
	it("names the policy a host follows and why", () => {
		expect(
			winningPolicyText({
				id: "p1",
				name: "Web",
				via: "group",
				group_name: "Web servers",
			}),
		).toEqual({ id: "p1", name: "Web", via: "through group Web servers" });
		expect(winningPolicyText({ via: "default" })).toEqual({
			id: null,
			name: "Default",
			via: "the default policy",
		});
		expect(winningPolicyText(undefined)).toBeNull();
	});
});

describe("hostLockRows and dockerAccessState", () => {
	it("lists the reported policy.yaml keys", () => {
		expect(hostLockRows(effective)).toEqual([
			{ key: "allow_docker_socket", label: "Docker socket", allowed: false },
			{ key: "allow_reboot", label: "Reboots", allowed: false },
		]);
	});

	it("reads the docker access status", () => {
		expect(
			dockerAccessState({
				status: {
					status: "blocked_by_policy",
					blocked_by_policy: true,
					message: "No",
				},
			}),
		).toEqual({ state: "blocked_by_policy", message: "No" });
		expect(dockerAccessState({ status: { status: "ready" } }).state).toBe(
			"ready",
		);
		expect(dockerAccessState({ status: null })).toBeNull();
	});
});

describe("pending config", () => {
	it("keys the Apply toast on delivery", () => {
		expect(
			applyDeliveryToast({ delivery: "queued_for_next_check_in" }),
		).toMatchObject({
			type: "info",
			message: expect.stringMatching(/offline/),
		});
		expect(
			applyDeliveryToast({
				delivery: "queued_for_next_check_in",
				queued_reason: "patch_run",
			}),
		).toMatchObject({
			type: "info",
			message: expect.stringMatching(
				/^A patch run is queued or active on this host/,
			),
		});
		expect(
			applyDeliveryToast({
				delivery: "queued_for_next_check_in",
				queued_reason: "reboot",
			}).message,
		).toMatch(/about to reboot/);
		expect(applyDeliveryToast({ delivery: "sent" }).message).toMatch(/sent/);
		const message =
			"Configuration applied. The scan interval could not be sent; try Apply again.";
		expect(
			applyDeliveryToast({
				delivery: "sent",
				scannerInstallQueued: true,
				compliance_scan_interval: "failed",
				message,
			}),
		).toEqual({ type: "warning", message });
		expect(
			applyDeliveryToast({ delivery: "sending", message: "Already" }),
		).toEqual({ type: "info", message: "Already" });
	});

	it("reads the queued and re-apply state", () => {
		expect(
			pendingApplyState({
				pending_config_exists: true,
				queued_for_next_check_in: true,
				apply_requested_at: "2026-11-13T10:00:00Z",
				needs_reapply: false,
			}),
		).toMatchObject({ pending: true, queued: true, reapply: false });
	});

	it("summarises a bulk apply with partial results", () => {
		const s = bulkApplySummary({
			sent: 2,
			queued_for_next_check_in: 1,
			nothing_pending: 3,
			failed: 1,
		});
		expect(s.type).toBe("warning");
		expect(s.message).toBe(
			"Sent to 2 hosts, queued for 1 host that is offline, being patched or rebooting, 3 hosts had nothing pending, 1 host failed.",
		);
		expect(bulkApplySummary({ failed: 2 }).type).toBe("error");
		expect(bulkApplySummary({ sent: 1, deferred: 3 }).message).toBe(
			"Sent to 1 host, 3 hosts are applying in the background.",
		);
		expect(bulkApplySummary({ nothing_pending: 2 }).type).toBe("info");
	});
});

describe("pendingChangeRows", () => {
	it("lists pending changes in order and hides values the mode covers", () => {
		expect(
			pendingChangeRows({
				compliance_enabled: true,
				docker_enabled: false,
				compliance_mode: "on-demand",
			}),
		).toEqual([
			{ key: "docker_enabled", label: "Docker monitoring", value: "Disabled" },
			{ key: "compliance_mode", label: "Compliance mode", value: "On-demand" },
		]);
	});
});

describe("patchRunsToast", () => {
	it("never calls a run that waits for a second approver queued", () => {
		expect(patchRunsToast([{ awaitingApproval: true }])).toMatchObject({
			type: "info",
			message: expect.stringMatching(/^Waiting for approval by another user/),
		});
		expect(
			patchRunsToast([{ awaitingApproval: true }, { awaitingApproval: false }])
				.message,
		).toMatch(/Patch queued on 1 host\. 1 run is waiting for approval/);
		expect(patchRunsToast([{}]).message).toBe(
			"Patch queued. View progress in Patching.",
		);
	});

	it("says when runs were approved in the requester's name", () => {
		expect(patchRunsToast([{ selfApproved: true }]).message).toBe(
			"Patch queued. View progress in Patching. No one else can approve this run, so it was approved in your name.",
		);
		expect(
			patchRunsToast([{ selfApproved: true }, { selfApproved: true }]).message,
		).toBe(
			"Patch queued on 2 hosts. View progress in Patching. No one else can approve these 2 runs, so they were approved in your name.",
		);
	});

	it("separates hosts that start now from hosts waiting to reconnect", () => {
		expect(
			patchRunsToast([
				{ immediate: true },
				{ agentOffline: true },
				{ agentOffline: true },
				{ agentOffline: true },
			]),
		).toEqual({
			type: "warning",
			message:
				"Patch queued on 4 hosts: 1 starting now, 3 waiting for their hosts to reconnect.",
		});
		expect(
			patchRunsToast([{ immediate: false }, { agentOffline: true }]).message,
		).toBe(
			"Patch queued on 2 hosts: 1 scheduled by policy, 1 waiting for its host to reconnect.",
		);
		expect(
			patchRunsToast([{ agentOffline: true, immediate: true }]).message,
		).toBe(
			"Patch queued. The host is offline, so the run starts when it reconnects.",
		);
		expect(
			patchRunsToast([{ agentOffline: true, immediate: false }]).message,
		).toBe(
			"Patch queued and scheduled by policy. The host is offline, so the run starts once its scheduled time has passed and the host has reconnected.",
		);
		expect(
			patchRunsToast([
				{ agentOffline: true },
				{ agentOffline: true },
				{ awaitingApproval: true },
			]).message,
		).toBe(
			"Patch queued on 2 hosts: 2 waiting for their hosts to reconnect. 1 run is waiting for approval by another user.",
		);
	});
});

describe("install command", () => {
	it.each([
		["linux", true, false, "sudo env PATCHMON_ALLOW_REBOOT=1 sh"],
		["linux", false, false, "sudo env PATCHMON_ALLOW_REBOOT=0 sh"],
		[
			"linux",
			true,
			true,
			"sudo env PATCHMON_ALLOW_REBOOT=1 PATCHMON_ALLOW_DOCKER=1 sh",
		],
		["freebsd", true, false, "env PATCHMON_ALLOW_REBOOT=1 sh"],
		[
			"freebsd",
			false,
			true,
			"env PATCHMON_ALLOW_REBOOT=0 PATCHMON_ALLOW_DOCKER=1 sh",
		],
		["macos", true, false, "sudo env PATCHMON_ALLOW_REBOOT=1 sh"],
		["macos", false, false, "sudo env PATCHMON_ALLOW_REBOOT=0 sh"],
	])("%s reboot=%s docker=%s", (platform, allowReboot, allowDocker, cmd) => {
		expect(installShellCommand({ platform, allowReboot, allowDocker })).toBe(
			cmd,
		);
	});

	it("adds no flags on Windows", () => {
		expect(
			installPolicyEnv({
				platform: "windows",
				allowReboot: false,
				allowDocker: true,
			}),
		).toEqual([]);
	});
});

describe("markRebootCancelled", () => {
	const data = {
		items: [
			{
				kind: "reboot",
				id: "r1",
				status: "queued",
				reboot: { cancellable: true },
			},
			{
				kind: "reboot",
				id: "r2",
				status: "rebooting",
				reboot: { cancellable: true },
			},
			{ kind: "job", id: "r1", status: "waiting" },
		],
	};

	it("cancels a queued reboot and marks a running one as requested", () => {
		const a = markRebootCancelled(data, "r1").items;
		expect(a[0]).toMatchObject({
			status: "cancelled",
			reboot: { cancellable: false },
		});
		expect(a[2].status).toBe("waiting");
		const b = markRebootCancelled(data, "r2").items;
		expect(b[1]).toMatchObject({
			status: "rebooting",
			reboot: { cancellable: true, cancel_requested: true },
		});
	});
});

describe("run item labels", () => {
	it("labels macOS system updates and confirmed items", () => {
		expect(runItemSourceLabel("softwareupdate")).toBe("macOS system update");
		expect(runItemSourceLabel("wua")).toBe("Windows Update");
		expect(runItemStatus("confirmed")).toEqual({
			label: "Confirmed installed",
			className: "badge-success",
		});
	});
});
