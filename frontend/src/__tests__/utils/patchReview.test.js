import { describe, expect, it } from "vitest";
import {
	defaultRestart,
	restartLock,
	reviewResult,
	reviewSentences,
	singleHostReviewApplies,
	submitLabel,
} from "../../utils/patchReview";

const linux = { id: "h1", friendly_name: "web-01", os_type: "Ubuntu" };

describe("singleHostReviewApplies", () => {
	it("uses the review for one Linux host", () => {
		expect(
			singleHostReviewApplies({
				lockHosts: true,
				presetHosts: [linux],
				patchType: "patch_all",
			}),
		).toBe(true);
		expect(
			singleHostReviewApplies({
				lockHosts: true,
				presetHosts: [linux],
				packageNames: ["openssl"],
			}),
		).toBe(true);
	});

	it("keeps the stepped wizard for several hosts, approvals, Windows and macOS", () => {
		expect(
			singleHostReviewApplies({
				lockHosts: true,
				presetHosts: [linux, { ...linux, id: "h2" }],
				patchType: "patch_all",
			}),
		).toBe(false);
		expect(
			singleHostReviewApplies({
				mode: "approve",
				lockHosts: true,
				presetHosts: [linux],
				patchType: "patch_all",
			}),
		).toBe(false);
		expect(
			singleHostReviewApplies({
				lockHosts: true,
				presetHosts: [{ ...linux, os_type: "Windows" }],
				patchType: "patch_all",
			}),
		).toBe(false);
		expect(
			singleHostReviewApplies({
				lockHosts: true,
				presetHosts: [{ ...linux, os_type: "macOS" }],
				patchType: "patch_all",
			}),
		).toBe(false);
		expect(
			singleHostReviewApplies({ lockHosts: false, presetHosts: [linux] }),
		).toBe(false);
	});
});

describe("restart default", () => {
	it("follows the host's effective policy", () => {
		expect(
			defaultRestart({
				reboot: { default_policy: "if_required", can_reboot: true },
			}),
		).toBe("if_required");
	});

	it("is never, with a reason, when the user or host cannot restart", () => {
		const noRole = {
			reboot: { default_policy: "always", can_reboot: false },
		};
		expect(defaultRestart(noRole)).toBe("never");
		expect(restartLock(noRole)).toMatch(/Your role cannot restart hosts/);
		const hostLocked = {
			reboot: {
				default_policy: "always",
				can_reboot: true,
				host_allows: false,
			},
		};
		expect(defaultRestart(hostLocked)).toBe("never");
		expect(restartLock(hostLocked)).toMatch(/does not allow/);
	});
});

describe("review sentences and button", () => {
	const preflight = {
		pending_updates: 49,
		security_updates: 15,
		schedule: { delayed: true, run_at: "2026-12-08T02:00:00Z" },
		reboot: { default_policy: "if_required", can_reboot: true },
		approval: { required: false },
		agent_connected: true,
	};

	it("states what, when and restart for patch all", () => {
		expect(
			reviewSentences({
				hostName: "web-01",
				patchType: "patch_all",
				preflight,
				when: "window",
				restart: "if_required",
				formatTime: () => "Tue 8 Dec 02:00",
			}),
		).toEqual([
			"49 updates will be installed on web-01.",
			"15 are security updates.",
			"Starts Tue 8 Dec 02:00 in this host's patch window.",
			"The host restarts afterwards if the updates need it.",
		]);
		expect(
			submitLabel({ patchType: "patch_all", preflight, askApproval: false }),
		).toBe("Patch 49 updates");
	});

	it("says a second person must approve and changes the button verb", () => {
		const fourEyes = { ...preflight, approval: { required: true } };
		const lines = reviewSentences({
			hostName: "web-01",
			patchType: "patch_package",
			packageNames: ["openssl"],
			preflight: fourEyes,
			when: "window",
			restart: "never",
		});
		expect(lines).toContain("Someone else must approve this before it runs.");
		expect(
			submitLabel({
				patchType: "patch_package",
				packageNames: ["openssl"],
				preflight: fourEyes,
			}),
		).toBe("Request approval for 1 update");
	});

	it("mentions an offline host and an immediate start", () => {
		const lines = reviewSentences({
			hostName: "web-01",
			patchType: "patch_package",
			packageNames: ["a", "b"],
			preflight: { ...preflight, agent_connected: false },
			when: "now",
			restart: "always",
		});
		expect(lines).toEqual([
			"2 updates will be installed on web-01.",
			"The host is offline, so the patch starts when its agent reconnects.",
			"The host restarts afterwards.",
		]);
	});

	it("words the result of the submit", () => {
		expect(
			reviewResult({
				response: { pending_approval: true },
				hostName: "web-01",
			}),
		).toMatch(/^Sent for approval/);
		expect(
			reviewResult({
				response: { run_at: new Date().toISOString() },
				hostName: "web-01",
				preflight: { agent_connected: true },
				formatTime: (x) => x,
			}),
		).toBe("Patch run queued for web-01. It starts now.");
	});
});
