/**
 * Unit tests for PatchWizard's partial-failure contract.
 *
 * Three invariants are pinned here:
 *   1. A host that already produced a run is never submitted again.
 *   2. onSuccess fires exactly once per session, with every run that was
 *      actually created, whichever way the wizard is closed, and flags whether
 *      the report was deferred to a close or came straight off a clean submit.
 *   3. Approve mode keys everything by run, so two pending runs on one host
 *      are both approved and both reported against that host.
 */

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { toastWarning, authState, getEffective } = vi.hoisted(() => ({
	toastWarning: vi.fn(),
	authState: { canReboot: true },
	getEffective: vi.fn(),
}));

vi.mock("../../utils/hostPolicy", async (importOriginal) => ({
	...(await importOriginal()),
	hostPolicyAPI: { getEffective },
}));

vi.mock("../../contexts/AuthContext", async (importOriginal) => ({
	...(await importOriginal()),
	useAuthOptional: () => ({ canRebootHosts: () => authState.canReboot }),
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({
		warning: toastWarning,
		success: vi.fn(),
		error: vi.fn(),
		info: vi.fn(),
	}),
}));

vi.mock("../../utils/api", () => ({
	formatDate: (value) => String(value),
	getGlobalTimezone: () => null,
	packagesAPI: { getHosts: vi.fn() },
}));

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: {
		trigger: vi.fn(),
		triggerBulk: vi.fn(),
		approveRun: vi.fn(),
		getPreviewRun: vi.fn(),
	},
	pollDryRunUntilDone: vi.fn(),
	buildRunStreamURL: (id) => `ws://test/${id}`,
	STILL_RUNNING_MESSAGE: "Validation is still running on the host.",
	FOUR_EYES_WAITING_LABEL: "Waiting for approval by another user",
	awaitsSecondApprover: (r) => r?.four_eyes === "approval_required",
}));

import PatchWizard from "../../components/PatchWizard";
import { packagesAPI } from "../../utils/api";
import { patchingAPI } from "../../utils/patchingApi";
import {
	extraDependencies,
	hasExtraDependencies,
	runMessageNotice,
	skippedItemsSummary,
} from "../../utils/patchRun";
import { FakeSocket } from "../helpers/fakeSocket";

vi.stubGlobal("WebSocket", FakeSocket);

const HOSTS = [
	{ id: "h1", friendly_name: "alpha", hostname: "alpha.local" },
	{ id: "h2", friendly_name: "bravo", hostname: "bravo.local" },
	{ id: "h3", friendly_name: "charlie", hostname: "charlie.local" },
];

// patch_all + lockHosts collapses the wizard to Timing / Approval / Submit,
// so initialStep clamps straight onto Submit with no queries to satisfy
// beyond the per-host schedule preview.
const renderWizard = (presetHosts = HOSTS, extraProps = {}) => {
	const onSuccess = vi.fn();
	const onClose = vi.fn();
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	const view = render(
		<QueryClientProvider client={queryClient}>
			<PatchWizard
				isOpen
				stepped
				onClose={onClose}
				onSuccess={onSuccess}
				mode="trigger"
				patchType="patch_all"
				lockHosts
				presetHosts={presetHosts}
				initialStep={5}
				{...extraProps}
			/>
		</QueryClientProvider>,
	);
	return { ...view, onSuccess, onClose };
};

// Mirrors the approve-mode prop shape used by pages/Patching.jsx. Approve mode
// also collapses to Timing / Submit, so initialStep still clamps onto Submit.
const renderApproveWizard = (presetHosts, validationRunIds) =>
	renderWizard(presetHosts, {
		mode: "approve",
		patchType: "patch_package",
		packageNames: [],
		lockPackages: true,
		validationRunIds,
		packagesByRun: Object.fromEntries(
			validationRunIds.map((id) => [id, [`pkg-${id}`]]),
		),
		patchTypeByRun: Object.fromEntries(
			validationRunIds.map((id) => [id, "patch_package"]),
		),
	});

const clickAndSettle = async (element) => {
	await act(async () => {
		fireEvent.click(element);
	});
};

const confirmButton = () =>
	screen.getByRole("button", {
		name: /Queue & patch|Approve & patch|Retry \d+ failed (host|run)/,
	});

const triggeredHosts = () =>
	[
		...patchingAPI.trigger.mock.calls.map((c, i) => [
			patchingAPI.trigger.mock.invocationCallOrder[i],
			[c[0]],
		]),
		...patchingAPI.triggerBulk.mock.calls.map((c, i) => [
			patchingAPI.triggerBulk.mock.invocationCallOrder[i],
			c[0],
		]),
	]
		.sort((a, b) => a[0] - b[0])
		.flatMap(([, ids]) => ids);

const bulkFollowsTrigger = () =>
	patchingAPI.triggerBulk.mockImplementation(async (hostIds, ...rest) => {
		const perHost = patchingAPI.trigger.getMockImplementation();
		const created = [];
		const skipped = [];
		for (const hostId of hostIds) {
			try {
				const res = await perHost(hostId, ...rest);
				created.push({ host_id: hostId, patch_run_id: res.patch_run_id });
			} catch (err) {
				skipped.push({ host_id: hostId, reason: err.message });
			}
		}
		return { batch_id: "b1", created, skipped };
	});

const approvedRunIds = () => patchingAPI.approveRun.mock.calls.map((c) => c[0]);

describe("PatchWizard partial-failure handling", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({});
		bulkFollowsTrigger();
	});

	it("portals the overlay above the sidebar and removes it on unmount", () => {
		const { container, unmount, onClose } = renderWizard();
		const backdrop = screen.getByRole("button", { name: "Close modal" });
		const overlay = backdrop.parentElement;
		expect(container).not.toContainElement(overlay);
		expect(overlay.parentElement).toBe(document.body);
		expect(overlay).toHaveClass("z-[120]");
		fireEvent.click(backdrop);
		expect(onClose).toHaveBeenCalledTimes(1);
		unmount();
		expect(overlay).not.toBeInTheDocument();
	});

	it("does not render an overlay when closed", () => {
		renderWizard(HOSTS, { isOpen: false });
		expect(screen.queryByRole("button", { name: "Close modal" })).toBeNull();
	});

	it("never re-submits a host that already produced a run", async () => {
		let bravoAttempts = 0;
		patchingAPI.trigger.mockImplementation(async (hostId) => {
			if (hostId === "h2") {
				bravoAttempts += 1;
				if (bravoAttempts === 1) throw new Error("agent offline");
			}
			return { patch_run_id: `run-${hostId}` };
		});

		const { onSuccess, onClose } = renderWizard();

		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Retry 1 failed host/ }),
			).toBeInTheDocument(),
		);
		expect(onSuccess).not.toHaveBeenCalled();
		expect(onClose).not.toHaveBeenCalled();

		await clickAndSettle(confirmButton());

		expect(triggeredHosts()).toEqual(["h1", "h2", "h3", "h2"]);
		expect(onSuccess).toHaveBeenCalledTimes(1);
		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [
				{ hostId: "h1", runId: "run-h1", immediate: false },
				{ hostId: "h2", runId: "run-h2", immediate: false },
				{ hostId: "h3", runId: "run-h3", immediate: false },
			],
			deferred: false,
		});
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("reports a clean submit as not deferred", async () => {
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `run-${hostId}`,
		}));

		const { onSuccess } = renderWizard(HOSTS.slice(0, 1));

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));

		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [{ hostId: "h1", runId: "run-h1", immediate: false }],
			deferred: false,
		});
	});

	it("reports a run held for a second approver as waiting, not queued", async () => {
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `run-${hostId}`,
			run_at: new Date().toISOString(),
			pending_approval: true,
			four_eyes: "approval_required",
		}));

		const { onSuccess } = renderWizard(HOSTS.slice(0, 1));

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));

		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [
				{
					hostId: "h1",
					runId: "run-h1",
					immediate: false,
					awaitingApproval: true,
				},
			],
			deferred: false,
		});
	});

	it("issues no further requests when every host has already succeeded", async () => {
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `run-${hostId}`,
		}));

		const { onSuccess, onClose } = renderWizard(HOSTS.slice(0, 2));

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
		expect(triggeredHosts()).toEqual(["h1", "h2"]);

		await clickAndSettle(confirmButton());

		expect(triggeredHosts()).toEqual(["h1", "h2"]);
		expect(onSuccess).toHaveBeenCalledTimes(1);
		expect(onClose).toHaveBeenCalledTimes(2);
	});

	describe("closing after a partial failure", () => {
		const submitWithOneFailure = async () => {
			patchingAPI.trigger.mockImplementation(async (hostId) => {
				if (hostId === "h2") throw new Error("agent offline");
				return { patch_run_id: `run-${hostId}` };
			});
			const handles = renderWizard();
			await clickAndSettle(confirmButton());
			await waitFor(() =>
				expect(
					screen.getByRole("button", { name: /Retry 1 failed host/ }),
				).toBeInTheDocument(),
			);
			return handles;
		};

		// deferred: true is what stops the caller deep-linking the user into a
		// run when all they did was close the wizard.
		const expectReportedOnce = (onSuccess) => {
			expect(onSuccess).toHaveBeenCalledTimes(1);
			expect(onSuccess).toHaveBeenCalledWith("patch", {
				runs: [
					{ hostId: "h1", runId: "run-h1", immediate: false },
					{ hostId: "h3", runId: "run-h3", immediate: false },
				],
				deferred: true,
			});
		};

		it("reports the created runs when closed from the footer", async () => {
			const { onSuccess, onClose } = await submitWithOneFailure();

			await clickAndSettle(screen.getByRole("button", { name: "Done" }));

			expectReportedOnce(onSuccess);
			expect(onClose).toHaveBeenCalledTimes(1);
		});

		it("reports the created runs when closed from the backdrop", async () => {
			const { onSuccess, onClose } = await submitWithOneFailure();

			await clickAndSettle(screen.getByRole("button", { name: "Close modal" }));

			expectReportedOnce(onSuccess);
			expect(onClose).toHaveBeenCalledTimes(1);
		});

		it("reports the created runs when closed from the header X", async () => {
			const { onSuccess, onClose } = await submitWithOneFailure();
			const closeIcon = screen
				.getByRole("heading", { level: 3 })
				.parentElement.querySelector("button");

			await clickAndSettle(closeIcon);

			expectReportedOnce(onSuccess);
			expect(onClose).toHaveBeenCalledTimes(1);
		});

		it("reports the created runs when closed with Escape", async () => {
			const { onSuccess, onClose } = await submitWithOneFailure();

			await act(async () => {
				fireEvent.keyDown(document.activeElement, { key: "Escape" });
			});

			expectReportedOnce(onSuccess);
			expect(onClose).toHaveBeenCalledTimes(1);
		});

		it("does not report a second time when closed twice", async () => {
			const { onSuccess, onClose } = await submitWithOneFailure();

			await clickAndSettle(screen.getByRole("button", { name: "Done" }));
			await clickAndSettle(screen.getByRole("button", { name: "Done" }));

			expectReportedOnce(onSuccess);
			expect(onClose).toHaveBeenCalledTimes(2);
		});
	});

	it("does not report anything when the whole batch failed", async () => {
		patchingAPI.trigger.mockRejectedValue(new Error("agent offline"));

		const { onSuccess, onClose } = renderWizard(HOSTS.slice(0, 2));

		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Retry 2 failed hosts/ }),
			).toBeInTheDocument(),
		);

		expect(onSuccess).not.toHaveBeenCalled();
		expect(onClose).not.toHaveBeenCalled();
		expect(toastWarning).not.toHaveBeenCalled();

		await clickAndSettle(screen.getByRole("button", { name: "Cancel" }));

		expect(onSuccess).not.toHaveBeenCalled();
		expect(onClose).toHaveBeenCalledTimes(1);
	});
});

describe("PatchWizard approve mode", () => {
	let consoleError;

	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({});
		consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
	});

	afterEach(() => {
		consoleError.mockRestore();
	});

	const duplicateKeyWarnings = () =>
		consoleError.mock.calls.filter((args) =>
			args.some((a) => /same key/i.test(String(a))),
		);

	it("approves both pending runs when they share a host", async () => {
		patchingAPI.approveRun.mockImplementation(async (runId) => ({
			patch_run_id: `run-${runId}`,
		}));

		const { onSuccess } = renderApproveWizard(
			[HOSTS[0], HOSTS[0]],
			["r1", "r2"],
		);

		expect(screen.getAllByText("alpha")).toHaveLength(2);
		expect(duplicateKeyWarnings()).toEqual([]);

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));

		expect(approvedRunIds()).toEqual(["r1", "r2"]);
		expect(duplicateKeyWarnings()).toEqual([]);
	});

	it("re-approves only the failed run after a partial failure", async () => {
		let secondRunAttempts = 0;
		patchingAPI.approveRun.mockImplementation(async (runId) => {
			if (runId === "r2") {
				secondRunAttempts += 1;
				if (secondRunAttempts === 1) throw new Error("agent offline");
			}
			return { patch_run_id: `run-${runId}` };
		});

		const { onSuccess, onClose } = renderApproveWizard(
			[HOSTS[0], HOSTS[0]],
			["r1", "r2"],
		);

		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Retry 1 failed run/ }),
			).toBeInTheDocument(),
		);
		expect(onSuccess).not.toHaveBeenCalled();

		await clickAndSettle(confirmButton());

		expect(approvedRunIds()).toEqual(["r1", "r2", "r2"]);
		expect(onSuccess).toHaveBeenCalledTimes(1);
		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [
				{ hostId: "h1", runId: "run-r1", immediate: false },
				{ hostId: "h1", runId: "run-r2", immediate: false },
			],
			deferred: false,
		});
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("reports every created run against its own host", async () => {
		patchingAPI.approveRun.mockImplementation(async (runId) => ({
			patch_run_id: `run-${runId}`,
		}));

		const { onSuccess } = renderApproveWizard(
			[HOSTS[0], HOSTS[0], HOSTS[1]],
			["r1", "r2", "r3"],
		);

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));

		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [
				{ hostId: "h1", runId: "run-r1", immediate: false },
				{ hostId: "h1", runId: "run-r2", immediate: false },
				{ hostId: "h2", runId: "run-r3", immediate: false },
			],
			deferred: false,
		});
	});
});

describe("extraDependencies", () => {
	it("detects a same-size affected set with different membership", () => {
		expect(
			extraDependencies({
				package_names: ["foo", "bar"],
				packages_affected: ["foo", "baz"],
			}),
		).toEqual(["baz"]);
	});

	it("honours the legacy package_name field", () => {
		expect(
			extraDependencies({
				package_name: "foo",
				packages_affected: ["foo", "libc6"],
			}),
		).toEqual(["libc6"]);
	});

	it("prefers package_names over the legacy field when both are present", () => {
		expect(
			extraDependencies({
				package_name: "legacy",
				package_names: ["foo"],
				packages_affected: ["foo", "legacy"],
			}),
		).toEqual(["legacy"]);
	});

	it("compares case-insensitively", () => {
		expect(
			extraDependencies({
				package_names: ["OpenSSL"],
				packages_affected: ["openssl", "libssl3"],
			}),
		).toEqual(["libssl3"]);
	});

	it("returns an empty list for missing or empty inputs", () => {
		expect(extraDependencies(null)).toEqual([]);
		expect(extraDependencies({ package_names: ["foo"] })).toEqual([]);
		expect(extraDependencies({ packages_affected: ["foo"] })).toEqual(["foo"]);
	});
});

describe("hasExtraDependencies", () => {
	const run = {
		package_names: ["foo"],
		packages_affected: ["foo", "libc6"],
	};

	it("is true only for validated runs", () => {
		expect(hasExtraDependencies({ ...run, status: "validated" })).toBe(true);
		expect(hasExtraDependencies({ ...run, status: "completed" })).toBe(false);
		expect(hasExtraDependencies({ ...run, status: "pending_validation" })).toBe(
			false,
		);
		expect(hasExtraDependencies(run)).toBe(false);
	});

	it("is false for patch_all and Windows runs, which have no dependency resolution", () => {
		const validated = {
			status: "validated",
			package_names: [],
			packages_affected: ["2026-10 Cumulative Update (KB5044284)"],
		};
		expect(
			hasExtraDependencies({ ...validated, patch_type: "patch_all" }),
		).toBe(false);
		expect(
			hasExtraDependencies({
				...validated,
				windows_scope: { updates: true, apps: true },
			}),
		).toBe(false);
		expect(
			hasExtraDependencies({
				...validated,
				patch_type: "patch_package",
				package_names: ["7-Zip 24.08 (x64)"],
				hosts: { os_type: "Windows 11 Pro" },
			}),
		).toBe(false);
		expect(
			hasExtraDependencies({
				...run,
				status: "validated",
				patch_type: "patch_package",
				hosts: { os_type: "Ubuntu" },
			}),
		).toBe(true);
	});

	it("is false for a validated run with no extras", () => {
		expect(
			hasExtraDependencies({
				status: "validated",
				package_names: ["foo"],
				packages_affected: ["foo"],
			}),
		).toBe(false);
	});
});

describe("PatchWizard on Windows hosts", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({});
	});

	const WIN = [
		{
			id: "w1",
			friendly_name: "win11",
			hostname: "win11",
			os_type: "Windows 11",
		},
	];

	const scopeButton = (name) => screen.getByRole("button", { name });

	it("offers both Patch all scopes, ticked, and blocks continuing with neither", async () => {
		renderWizard(WIN, { initialStep: 0 });
		const updates = scopeButton("Windows Updates");
		const apps = scopeButton("Applications (winget)");
		expect(updates).toHaveAttribute("aria-pressed", "true");
		expect(apps).toHaveAttribute("aria-pressed", "true");
		expect(
			screen.getByRole("button", { name: "Run validation" }),
		).toBeEnabled();

		await clickAndSettle(updates);
		await clickAndSettle(apps);
		expect(updates).toHaveAttribute("aria-pressed", "false");
		expect(
			screen.getByRole("button", { name: "Skip validation" }),
		).toBeDisabled();
		expect(
			screen.getByRole("button", { name: "Run validation" }),
		).toBeDisabled();
	});

	it("counts what Patch all takes in the chosen scope and names the rest", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			patch_all: { updates: 4, apps: 2, left_out: { driver: 1 } },
		});
		renderWizard(WIN, { initialStep: 0 });
		expect(
			await screen.findByText("6 updates are waiting for it on this host now."),
		).toBeInTheDocument();
		expect(screen.getByTestId("patch-all-left-out")).toHaveTextContent(
			"1 driver update isn't included. Choose it with Patch selected.",
		);
		await clickAndSettle(
			screen.getByRole("button", { name: "Applications (winget)" }),
		);
		expect(
			screen.getByText("4 updates are waiting for it on this host now."),
		).toBeInTheDocument();
	});

	it("sends the chosen scope with the Patch all trigger", async () => {
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "r1" });
		renderWizard(WIN, { initialStep: 0 });
		await clickAndSettle(scopeButton("Applications (winget)"));
		await clickAndSettle(
			screen.getByRole("button", { name: "Skip validation" }),
		);
		await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
		await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
		expect(
			screen.getByText(/except optional, driver and feature upgrades\./),
		).toBeInTheDocument();
		await clickAndSettle(confirmButton());
		await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(1));
		const [hostId, patchType, , , opts] = patchingAPI.trigger.mock.calls[0];
		expect(hostId).toBe("w1");
		expect(patchType).toBe("patch_all");
		expect(opts.windows_scope).toEqual({ updates: true, apps: false });
	});

	it("dry-runs Patch all on Windows with the scope", async () => {
		const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v1" });
		pollDryRunUntilDone.mockResolvedValue({
			status: "validated",
			packages_affected: ["7-Zip 24.08 (x64)"],
			shell_output: "",
			error: null,
		});
		renderWizard(WIN, { initialStep: 0 });
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await waitFor(() =>
			expect(pollDryRunUntilDone).toHaveBeenCalledWith(
				"v1",
				expect.objectContaining({ signal: expect.any(AbortSignal) }),
			),
		);
		const [, patchType, , , opts] = patchingAPI.trigger.mock.calls[0];
		expect(patchType).toBe("patch_all");
		expect(opts).toMatchObject({
			dry_run: true,
			windows_scope: { updates: true, apps: true },
		});
		expect(screen.queryByText(/extra dep/)).toBeNull();
		expect(screen.queryByText("Validated with skipped items")).toBeNull();
	});

	it("shows a long validation as still running, not offline", async () => {
		const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v3" });
		pollDryRunUntilDone.mockResolvedValue({
			status: "still_running",
			packages_affected: [],
			shell_output: "",
			error:
				"Validation is still running on the host. Check Runs & History for the result.",
		});
		renderWizard(WIN, { initialStep: 0 });
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await waitFor(() =>
			expect(screen.getByText("Still running")).toBeInTheDocument(),
		);
		expect(screen.getByText(/Check Runs & History/)).toBeInTheDocument();
		expect(screen.queryByText("Offline")).toBeNull();
		expect(screen.queryByText(/may be offline/)).toBeNull();
	});

	it.each([
		["validated", null, "validation-summary-clean", "Validated 1 / 1"],
		["failed", "boom", "validation-summary-failed", "Validated 0 / 1"],
		["timeout", "offline", "validation-summary-warning", "Validated 0 / 1"],
		["still_running", "slow", "validation-summary-warning", "Validated 0 / 1"],
	])(
		"summarises a %s validation honestly",
		async (status, error, icon, text) => {
			const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
			patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v4" });
			pollDryRunUntilDone.mockResolvedValue({
				status,
				packages_affected: [],
				shell_output: "",
				error,
			});
			renderWizard(WIN, { initialStep: 0 });
			await clickAndSettle(
				screen.getByRole("button", { name: "Run validation" }),
			);
			await waitFor(() => expect(screen.getByTestId(icon)).toBeInTheDocument());
			expect(
				screen.getByText(
					(_, el) => el?.tagName === "SPAN" && el.textContent === text,
				),
			).toBeInTheDocument();
		},
	);

	it("shows what validation will leave alone above the install list", async () => {
		const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v2" });
		pollDryRunUntilDone.mockResolvedValue({
			status: "validated",
			packages_affected: ["2026-10 Cumulative Update (KB5044284)"],
			shell_output: "",
			skip_note: "1 skipped: 7zip.7zip (pinned in winget)",
			error: null,
		});
		renderWizard(WIN, { initialStep: 0 });
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		const note = await screen.findByText("Validated with skipped items");
		const box = note.closest('[role="status"]');
		expect(box).toHaveTextContent("7zip.7zip (pinned in winget)");
		const list = screen.getByText(/will be updated/);
		expect(
			box.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING,
		).toBeTruthy();
	});

	it("lists every update and app the validation found", async () => {
		const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
		const affected = [
			"2026-09 Cumulative Update for Microsoft server operating system version 21H2 for x64-based Systems (KB5122882)",
			"Security Intelligence Update for Microsoft Defender Antivirus - KB2267602 (Version 1.461.27.0) - Current Channel (Broad)",
			"Windows Malicious Software Removal Tool x64 - v5.146 (KB890830)",
			"7-Zip 26.02 (x64 edition)",
			"Notepad++ (x64)",
			"VLC media player",
		];
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v6" });
		pollDryRunUntilDone.mockResolvedValue({
			status: "validated",
			packages_affected: affected,
			shell_output: "",
			error: null,
		});
		renderWizard(WIN, { initialStep: 0 });
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await screen.findByText(/6 packages/);
		const list = screen.getByText("VLC media player").closest("ul");
		expect(
			[...list.querySelectorAll("li")].map((li) => li.textContent),
		).toEqual(affected);
		expect(list).not.toHaveClass("max-h-20");
		expect(list).toHaveClass("max-h-48", "scrollbar-thin");
	});

	it("lists every package to patch on the Hosts step", async () => {
		const names = [
			"2026-09 Cumulative Update for Microsoft server operating system version 21H2 for x64-based Systems (KB5122882)",
			"Security Intelligence Update for Microsoft Defender Antivirus - KB2267602 (Version 1.461.27.0) - Current Channel (Broad)",
			"Windows Malicious Software Removal Tool x64 - v5.146 (KB890830)",
			"7-Zip 26.02 (x64 edition)",
			"Notepad++ (x64)",
			"VLC media player",
		];
		packagesAPI.getHosts.mockResolvedValue({
			data: {
				hosts: [{ id: "h1", friendly_name: "alpha", os_type: "Ubuntu" }],
			},
		});
		renderWizard([], {
			lockHosts: false,
			patchType: "patch_package",
			packageNames: names,
			initialStep: 0,
		});
		const heading = await screen.findByText("Packages to patch:");
		const list = heading.nextElementSibling;
		expect(
			[...list.querySelectorAll("li")].map((li) => li.textContent),
		).toEqual(names);
		expect(list).not.toHaveClass("max-h-16");
		expect(list).toHaveClass("max-h-48", "scrollbar-thin");
		await waitFor(() =>
			expect(
				packagesAPI.getHosts.mock.calls.map(([packageName]) => packageName),
			).toEqual(names),
		);
	});

	it("keeps Linux Patch all without a Validate step or scope", () => {
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		expect(
			screen.queryByRole("button", { name: "Windows Updates" }),
		).toBeNull();
		expect(screen.queryByRole("button", { name: "Run validation" })).toBeNull();
	});

	it("warns before patching a feature upgrade", () => {
		renderWizard(WIN, {
			patchType: "patch_package",
			packageNames: ["Windows 11, version 25H2"],
			lockPackages: true,
			packageMeta: {
				"Windows 11, version 25H2": { source: "wua", featureUpgrade: true },
			},
		});
		expect(screen.getByRole("alert")).toHaveTextContent(/several GB/);
		expect(screen.getAllByText("Feature upgrade").length).toBeGreaterThan(0);
		expect(screen.getByText("Windows Updates (1)")).toBeInTheDocument();
	});

	it("lists unpatchable pairs and does not offer those hosts", async () => {
		const { packagesAPI } = await import("../../utils/api");
		packagesAPI.getHosts.mockResolvedValue({
			data: {
				hosts: [
					{
						hostId: "w2",
						friendlyName: "winsrv",
						osType: "Windows Server 2025",
						needsUpdate: true,
						patchable: false,
						notPatchableReason: "no_winget_id",
					},
				],
			},
		});
		const queryClient = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		render(
			<QueryClientProvider client={queryClient}>
				<PatchWizard
					isOpen
					stepped
					onClose={vi.fn()}
					mode="trigger"
					patchType="patch_package"
					packageNames={["Legacy App"]}
				/>
			</QueryClientProvider>,
		);
		await waitFor(() =>
			expect(screen.getByText("Not patchable (1)")).toBeInTheDocument(),
		);
		expect(
			screen.getByText(/cannot be patched on any of the hosts/),
		).toBeInTheDocument();
		expect(screen.getByText(/not found in winget/)).toBeInTheDocument();
		expect(
			screen.getByText("Not patchable (1)").nextElementSibling,
		).toHaveClass("max-h-32", "scrollbar-thin");
	});
});

describe("PatchWizard on Linux hosts", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({});
	});

	it("validates a Linux host past the dry-run package limit", async () => {
		const { pollDryRunUntilDone } = await import("../../utils/patchingApi");
		const names = ["p1", "p2", "p3", "p4", "p5", "p6"];
		patchingAPI.trigger.mockResolvedValue({ patch_run_id: "v1" });
		pollDryRunUntilDone.mockResolvedValue({
			status: "validated",
			packages_affected: names,
			shell_output: "",
			error: null,
		});
		renderWizard(HOSTS.slice(0, 1), {
			patchType: "patch_package",
			packageNames: names,
			lockPackages: true,
			initialStep: 0,
		});
		const run = screen.getByRole("button", { name: "Run validation" });
		expect(run).toBeEnabled();
		expect(
			screen.getByRole("button", { name: "Skip validation" }),
		).toBeEnabled();
		expect(screen.queryByText("Skip (too many packages)")).toBeNull();
		await clickAndSettle(run);
		await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(1));
		const [hostId, patchType, , pkgs, opts] = patchingAPI.trigger.mock.calls[0];
		expect(hostId).toBe("h1");
		expect(patchType).toBe("patch_package");
		expect(pkgs).toEqual(names);
		expect(opts).toMatchObject({ dry_run: true });
	});
});

describe("runMessageNotice", () => {
	it("treats a user stop as neutral, not an error", () => {
		for (const error_message of [
			"Cancelled by user",
			"Run stopped by user",
			"cancelled by the user",
			null,
		]) {
			expect(runMessageNotice({ status: "cancelled", error_message })).toEqual({
				tone: "info",
				title: "Stopped by user",
				detail: null,
			});
		}
	});

	it("keeps another cancel reason as neutral detail", () => {
		expect(
			runMessageNotice({ status: "cancelled", error_message: "Host deleted" }),
		).toEqual({ tone: "info", title: "Run cancelled", detail: "Host deleted" });
	});

	it("shows a skip summary on a successful run as a neutral note", () => {
		const detail = "1 skipped: 7zip.7zip (pinned in winget)";
		expect(
			runMessageNotice({ status: "completed", error_message: detail }),
		).toEqual({ tone: "info", title: "Completed with skipped items", detail });
		for (const status of ["validated", "dry_run_completed"]) {
			expect(runMessageNotice({ status, error_message: detail })).toEqual({
				tone: "info",
				title: "Validated with skipped items",
				detail,
			});
		}
	});

	it("keeps the error panel for a failed run with skips mixed in", () => {
		const detail =
			"1 of 2 failed: KB5044284 (0x800f0922); 1 skipped: 7zip.7zip (pinned in winget)";
		expect(
			runMessageNotice({ status: "failed", error_message: detail }),
		).toEqual({ tone: "error", title: "Run reported an error", detail });
	});

	it("reports real failures as errors, and nothing when there is no message", () => {
		expect(
			runMessageNotice({ status: "failed", error_message: "1 of 1 failed" }),
		).toEqual({
			tone: "error",
			title: "Run reported an error",
			detail: "1 of 1 failed",
		});
		expect(runMessageNotice({ status: "completed" })).toBeNull();
	});
});

describe("skippedItemsSummary", () => {
	it("prefers the server summary", () => {
		expect(
			skippedItemsSummary({
				status: "validated",
				error_message: "1 skipped: 7zip.7zip (pinned in winget)",
				items: [],
			}),
		).toBe("1 skipped: 7zip.7zip (pinned in winget)");
	});

	it("builds one from skipped items", () => {
		expect(
			skippedItemsSummary({
				status: "validated",
				items: [
					{ status: "would_install", title: "KB5044284" },
					{
						status: "skipped",
						identifier: "7zip.7zip",
						message: "pinned in winget",
					},
					{ status: "skipped", title: "Driver X" },
				],
			}),
		).toBe("2 skipped: 7zip.7zip (pinned in winget), Driver X");
	});

	it("is null when nothing is skipped", () => {
		expect(skippedItemsSummary({ status: "validated", items: [] })).toBeNull();
		expect(skippedItemsSummary({})).toBeNull();
	});
});

describe("PatchWizard validation lifecycle", () => {
	const WIN2 = [
		{
			id: "w1",
			friendly_name: "win-a",
			hostname: "win-a",
			os_type: "Windows 11",
		},
		{
			id: "w2",
			friendly_name: "win-b",
			hostname: "win-b",
			os_type: "Windows 11",
		},
	];
	let pollDryRunUntilDone;
	let signals;

	const hangUntilAborted =
		(onStart) =>
		(_runId, { signal, onStatus } = {}) => {
			signals.push(signal);
			onStart?.(onStatus);
			return new Promise((resolve) => {
				signal?.addEventListener("abort", () => resolve(null));
			});
		};

	const validated = {
		status: "validated",
		packages_affected: ["KB1"],
		shell_output: "",
		error: null,
	};

	const props = (extra = {}) => ({
		mode: "trigger",
		patchType: "patch_all",
		lockHosts: true,
		presetHosts: WIN2,
		initialStep: 0,
		onClose: vi.fn(),
		onSuccess: vi.fn(),
		...extra,
	});

	const renderOpen = (p) => {
		const queryClient = new QueryClient({
			defaultOptions: { queries: { retry: false } },
		});
		const ui = (open) => (
			<QueryClientProvider client={queryClient}>
				<PatchWizard isOpen={open} stepped {...p} />
			</QueryClientProvider>
		);
		const view = render(ui(true));
		return {
			...view,
			reopen: () => {
				view.rerender(ui(false));
				view.rerender(ui(true));
			},
		};
	};

	const startValidation = async () => {
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await waitFor(() =>
			expect(screen.getAllByText("Validating…").length).toBeGreaterThan(0),
		);
	};

	const nextUntilConfirm = async () => {
		for (let i = 0; i < 4; i++) {
			if (screen.queryByRole("button", { name: /Queue & patch/ })) return;
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
		}
	};

	beforeEach(async () => {
		vi.clearAllMocks();
		signals = [];
		patchingAPI.getPreviewRun.mockResolvedValue({});
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `v-${hostId}`,
		}));
		patchingAPI.approveRun.mockImplementation(async (id) => ({
			patch_run_id: `run-${id}`,
		}));
		({ pollDryRunUntilDone } = await import("../../utils/patchingApi"));
	});

	it("can be cancelled mid-validation and reopens with re-run available", async () => {
		pollDryRunUntilDone.mockImplementation(hangUntilAborted());
		const p = props();
		const { reopen } = renderOpen(p);
		await startValidation();
		const cancel = screen.getByRole("button", { name: "Cancel" });
		expect(cancel).toBeEnabled();
		await clickAndSettle(cancel);
		expect(p.onClose).toHaveBeenCalledTimes(1);
		expect(signals.length).toBe(2);
		expect(signals.every((sig) => sig.aborted)).toBe(true);
		await act(async () => reopen());
		expect(screen.getAllByText("Still running")).toHaveLength(2);
		expect(screen.queryByText("Validating…")).toBeNull();
		expect(
			screen.getByRole("button", { name: /Re-run validation/ }),
		).toBeInTheDocument();
	});

	describe("live output", () => {
		const openSockets = () => FakeSocket.instances.filter((ws) => !ws.closed);
		const say = (ws, msg) => act(async () => ws.emit(msg));

		beforeEach(() => {
			FakeSocket.instances = [];
		});

		it("streams the first host at once and shows its final output at the end", async () => {
			let finish;
			pollDryRunUntilDone.mockImplementation((runId, opts) =>
				runId === "v-w1"
					? new Promise((resolve) => {
							finish = resolve;
						})
					: hangUntilAborted()(runId, opts),
			);
			renderOpen(props());
			await startValidation();
			expect(FakeSocket.instances.map((ws) => ws.url)).toEqual([
				"ws://test/v-w1",
			]);
			const [ws] = FakeSocket.instances;
			await act(async () => ws.open());
			await say(ws, { type: "snapshot", shell_output: "Reading lists\n" });
			await say(ws, { type: "chunk", chunk: "Inst KB1\rInst KB2" });
			expect(screen.getByRole("log").textContent).toBe(
				"Reading lists\nInst KB1\nInst KB2",
			);
			expect(screen.getByText("Live")).toBeInTheDocument();
			const toggle = screen.getByRole("button", { name: "Hide live output" });
			toggle.focus();
			await act(async () =>
				finish({ ...validated, shell_output: "The whole output" }),
			);
			expect(screen.getByRole("log")).toHaveTextContent("The whole output");
			expect(screen.queryByText("Live")).toBeNull();
			expect(document.activeElement).toHaveTextContent(
				"Hide validation output",
			);
			expect(openSockets()).toHaveLength(0);
		});

		it("follows one host at a time and closes the socket on collapse", async () => {
			pollDryRunUntilDone.mockImplementation(hangUntilAborted());
			renderOpen(props());
			await startValidation();
			await clickAndSettle(
				screen.getByRole("button", { name: "Show live output" }),
			);
			expect(openSockets().map((ws) => ws.url)).toEqual(["ws://test/v-w2"]);
			await clickAndSettle(
				screen.getByRole("button", { name: "Hide live output" }),
			);
			expect(openSockets()).toHaveLength(0);
			expect(signals.some((sig) => sig.aborted)).toBe(false);
		});

		it.each(["Continue without waiting", "Cancel"])(
			"closes the socket on %s",
			async (name) => {
				pollDryRunUntilDone.mockImplementation(hangUntilAborted());
				renderOpen(props());
				await startValidation();
				expect(openSockets()).toHaveLength(1);
				await clickAndSettle(screen.getByRole("button", { name }));
				expect(openSockets()).toHaveLength(0);
			},
		);

		it("shows the polled output when the socket fails", async () => {
			let status;
			pollDryRunUntilDone.mockImplementation(
				hangUntilAborted((onStatus) => {
					status = onStatus;
				}),
			);
			renderOpen(props({ presetHosts: [WIN2[0]] }));
			await startValidation();
			await act(async () => FakeSocket.instances[0].close());
			expect(
				screen.getByText(/live connection is not available/),
			).toBeInTheDocument();
			await act(async () => status("running", { shell_output: "From a poll" }));
			expect(screen.getByRole("log")).toHaveTextContent("From a poll");
		});

		it("prefers a newer poll over the text of a socket that failed", async () => {
			let status;
			pollDryRunUntilDone.mockImplementation(
				hangUntilAborted((onStatus) => {
					status = onStatus;
				}),
			);
			renderOpen(props({ presetHosts: [WIN2[0]] }));
			await startValidation();
			const [ws] = FakeSocket.instances;
			await act(async () => ws.open());
			await act(async () => status("running", { shell_output: "old" }));
			await say(ws, { type: "chunk", chunk: "a long text from the socket" });
			await act(async () => ws.close());
			expect(screen.getByRole("log")).toHaveTextContent("from the socket");
			await act(async () => status("running", { shell_output: "newer" }));
			expect(screen.getByRole("log").textContent).toBe("newer");
		});

		it("asks for the result as soon as the stream ends", async () => {
			let wake;
			pollDryRunUntilDone.mockImplementation((runId, opts) => {
				wake = vi.fn();
				opts.wake.addEventListener("wake", wake);
				return hangUntilAborted()(runId, opts);
			});
			renderOpen(props({ presetHosts: [WIN2[0]] }));
			await startValidation();
			await say(FakeSocket.instances[0], { type: "done", stage: "validated" });
			expect(wake).toHaveBeenCalledTimes(1);
			expect(screen.queryByText(/live connection is not available/)).toBeNull();
		});
	});

	it("moves on without waiting and stops polling", async () => {
		pollDryRunUntilDone.mockImplementation(hangUntilAborted());
		renderOpen(props());
		await startValidation();
		await clickAndSettle(
			screen.getByRole("button", { name: "Continue without waiting" }),
		);
		expect(signals.every((sig) => sig.aborted)).toBe(true);
		expect(screen.getByTitle("Timing").firstChild).toHaveClass(
			"bg-primary-100",
		);
		expect(
			screen.queryByRole("button", { name: "Continue without waiting" }),
		).toBeNull();
	});

	it("closes on Escape while validating", async () => {
		pollDryRunUntilDone.mockImplementation(hangUntilAborted());
		const p = props();
		renderOpen(p);
		await startValidation();
		await act(async () => {
			fireEvent.keyDown(document.activeElement, { key: "Escape" });
		});
		expect(p.onClose).toHaveBeenCalledTimes(1);
		expect(signals.every((sig) => sig.aborted)).toBe(true);
	});

	it("shows an agent reconnect instead of failing the host", async () => {
		pollDryRunUntilDone.mockImplementation(
			hangUntilAborted((onStatus) => onStatus?.("agent_disconnected")),
		);
		renderOpen(props());
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await waitFor(() =>
			expect(screen.getAllByText("Agent reconnecting…")).toHaveLength(2),
		);
		expect(screen.queryByText("Failed")).toBeNull();
	});

	it("continues without waiting and leaves still-validating hosts out", async () => {
		pollDryRunUntilDone.mockImplementation((runId, opts) =>
			runId === "v-w1"
				? Promise.resolve(validated)
				: hangUntilAborted()(runId, opts),
		);
		renderOpen(props());
		await startValidation();
		await waitFor(() => expect(screen.getByText("Clean")).toBeInTheDocument());
		await clickAndSettle(
			screen.getByRole("button", { name: "Continue without waiting" }),
		);
		expect(signals.every((sig) => sig.aborted)).toBe(true);
		await nextUntilConfirm();
		expect(
			screen.getByText(/still validating and will be left out/),
		).toBeInTheDocument();
		const confirm = screen.getByRole("button", { name: /Queue & patch/ });
		expect(confirm).toHaveTextContent("Queue & patch 1 host");
		await clickAndSettle(confirm);
		await waitFor(() =>
			expect(patchingAPI.approveRun).toHaveBeenCalledTimes(1),
		);
		expect(patchingAPI.approveRun.mock.calls[0][0]).toBe("v-w1");
		expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
	});

	it("disables submit when every host is still validating", async () => {
		pollDryRunUntilDone.mockImplementation(hangUntilAborted());
		renderOpen(props());
		await startValidation();
		await clickAndSettle(
			screen.getByRole("button", { name: "Continue without waiting" }),
		);
		await nextUntilConfirm();
		expect(
			screen.getByRole("button", { name: /Queue & patch/ }),
		).toBeDisabled();
		expect(
			screen.getByText(/still validating and will be left out/),
		).toBeInTheDocument();
		expect(patchingAPI.approveRun).not.toHaveBeenCalled();
		expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
	});

	describe("hosts without a passed dry run", () => {
		const failedResult = {
			status: "failed",
			packages_affected: [],
			shell_output: "",
			error: "Not enough disk space",
		};

		const validateThenConfirmStep = async (results, presetHosts = WIN2) => {
			pollDryRunUntilDone.mockImplementation(async (runId) => results[runId]);
			renderOpen(props({ presetHosts }));
			await clickAndSettle(
				screen.getByRole("button", { name: "Run validation" }),
			);
			await waitFor(() =>
				expect(
					screen.getByRole("button", { name: /Re-run validation/ }),
				).toBeInTheDocument(),
			);
			await nextUntilConfirm();
		};

		it("names the host and the reason, and leaves it out", async () => {
			await validateThenConfirmStep({
				"v-w1": validated,
				"v-w2": failedResult,
			});
			expect(screen.getByRole("status")).toHaveTextContent(
				/1 of 2 hosts did not pass the dry run: win-b\. It is left out/,
			);
			expect(screen.getByText("Not enough disk space")).toBeInTheDocument();
			const confirm = screen.getByRole("button", { name: /Queue & patch/ });
			expect(confirm).toHaveTextContent("Queue & patch 1 host");
			await clickAndSettle(confirm);
			await waitFor(() => expect(approvedRunIds()).toEqual(["v-w1"]));
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
			expect(patchingAPI.triggerBulk).not.toHaveBeenCalled();
		});

		it("patches the host when it is ticked", async () => {
			await validateThenConfirmStep({
				"v-w1": validated,
				"v-w2": failedResult,
			});
			await clickAndSettle(
				screen.getByRole("button", { name: "Patch win-b anyway" }),
			);
			const confirm = screen.getByRole("button", { name: /Queue & patch/ });
			expect(confirm).toHaveTextContent("Queue & patch 2 hosts");
			await clickAndSettle(confirm);
			await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(3));
			const [hostId, , , , opts] = patchingAPI.trigger.mock.calls[2];
			expect(hostId).toBe("w2");
			expect(opts.dry_run).toBeUndefined();
		});

		it("cannot submit when no host passed and none is ticked", async () => {
			await validateThenConfirmStep({
				"v-w1": failedResult,
				"v-w2": failedResult,
			});
			expect(
				screen.getByRole("button", { name: /Queue & patch/ }),
			).toBeDisabled();
		});

		it("forgets the tick when validation runs again", async () => {
			await validateThenConfirmStep({
				"v-w1": validated,
				"v-w2": failedResult,
			});
			await clickAndSettle(
				screen.getByRole("button", { name: "Patch win-b anyway" }),
			);
			for (let i = 0; i < 3; i++) {
				await clickAndSettle(screen.getByRole("button", { name: /Back/ }));
			}
			await clickAndSettle(
				screen.getByRole("button", { name: /Re-run validation/ }),
			);
			await waitFor(() =>
				expect(
					screen.getByRole("button", { name: /Re-run validation/ }),
				).toBeInTheDocument(),
			);
			await nextUntilConfirm();
			expect(
				screen.getByRole("button", { name: /Queue & patch/ }),
			).toHaveTextContent("Queue & patch 1 host");
		});

		it("still leaves it out after the scope was changed", async () => {
			await validateThenConfirmStep({
				"v-w1": validated,
				"v-w2": failedResult,
			});
			await clickAndSettle(
				screen.getByRole("button", { name: "Patch win-b anyway" }),
			);
			for (let i = 0; i < 3; i++) {
				await clickAndSettle(screen.getByRole("button", { name: /Back/ }));
			}
			for (let i = 0; i < 2; i++) {
				await clickAndSettle(
					screen.getByRole("button", { name: /Applications \(winget\)/ }),
				);
			}
			await clickAndSettle(
				screen.getByRole("button", { name: "Skip validation" }),
			);
			await nextUntilConfirm();
			expect(
				screen.getByText(
					"Its last dry run did not pass: Not enough disk space",
				),
			).toBeInTheDocument();
			expect(
				screen.getByRole("button", { name: /Queue & patch/ }),
			).toHaveTextContent("Queue & patch 1 host");
		});

		it("leaves out a host whose dry run could not be started", async () => {
			patchingAPI.trigger.mockImplementation(async (hostId) => {
				if (hostId === "w2") throw new Error("Agent too old");
				return { patch_run_id: `v-${hostId}` };
			});
			await validateThenConfirmStep({ "v-w1": validated });
			await clickAndSettle(
				screen.getByRole("button", { name: /Queue & patch/ }),
			);
			await waitFor(() => expect(approvedRunIds()).toEqual(["v-w1"]));
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
		});

		it("does not submit it for approval either", async () => {
			pollDryRunUntilDone.mockImplementation(async (runId) =>
				runId === "v-w1" ? validated : failedResult,
			);
			renderOpen(props());
			await clickAndSettle(
				screen.getByRole("button", { name: "Run validation" }),
			);
			await waitFor(() =>
				expect(
					screen.getByRole("button", { name: /Re-run validation/ }),
				).toBeInTheDocument(),
			);
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
			await clickAndSettle(
				screen.getByRole("button", { name: /^Submit for approval/ }),
			);
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
			await clickAndSettle(
				screen.getByRole("button", { name: "Submit for approval" }),
			);
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
			expect(patchingAPI.triggerBulk).not.toHaveBeenCalled();
		});

		it("leaves out hosts whose dry run had not started when the user moved on", async () => {
			const six = ["a", "b", "c", "d", "e", "f"].map((id) => ({
				id,
				friendly_name: `win-${id}`,
				hostname: `win-${id}`,
				os_type: "Windows 11",
			}));
			pollDryRunUntilDone.mockImplementation(hangUntilAborted());
			renderOpen(props({ presetHosts: six }));
			await startValidation();
			await clickAndSettle(
				screen.getByRole("button", { name: "Continue without waiting" }),
			);
			await nextUntilConfirm();
			expect(
				screen.getByRole("button", { name: /Queue & patch/ }),
			).toBeDisabled();
			expect(
				screen.getByRole("button", { name: "Patch win-f anyway" }),
			).toBeInTheDocument();
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(5);
		});
	});

	it("approves an offline host's pending validation instead of re-triggering", async () => {
		pollDryRunUntilDone.mockResolvedValue({
			status: "timeout",
			packages_affected: [],
			shell_output: "",
			error: "Validation skipped (host offline)",
		});
		renderOpen(props());
		await clickAndSettle(
			screen.getByRole("button", { name: "Run validation" }),
		);
		await waitFor(() => expect(screen.getAllByText("Offline")).toHaveLength(2));
		await nextUntilConfirm();
		expect(
			screen.getByText(
				/They will patch without validation once the hosts are back online/,
			),
		).toBeInTheDocument();
		await clickAndSettle(screen.getByRole("button", { name: /Queue & patch/ }));
		await waitFor(() =>
			expect(patchingAPI.approveRun).toHaveBeenCalledTimes(2),
		);
		expect(approvedRunIds().sort()).toEqual(["v-w1", "v-w2"]);
		expect(patchingAPI.trigger).toHaveBeenCalledTimes(2);
	});

	describe("reusing a validation run", () => {
		const pkgProps = () =>
			props({
				patchType: "patch_package",
				presetHosts: [{ id: "h1", friendly_name: "alpha", hostname: "alpha" }],
				packageNames: ["pkg-a", "pkg-b"],
				initialStep: 1,
			});

		const offlineResult = {
			status: "timeout",
			packages_affected: [],
			shell_output: "",
			error: "Validation skipped (host offline)",
		};

		const validateAndSubmit = async (result, { deselect = false } = {}) => {
			pollDryRunUntilDone.mockResolvedValue(result);
			renderOpen(pkgProps());
			await clickAndSettle(
				screen.getByRole("button", { name: "Run validation" }),
			);
			await waitFor(() =>
				expect(
					screen.getByText(result.status === "timeout" ? "Offline" : "Clean"),
				).toBeInTheDocument(),
			);
			if (deselect) {
				await clickAndSettle(screen.getByRole("button", { name: /Back/ }));
				await clickAndSettle(
					screen.getByText("pkg-b").closest("tr").querySelector("button"),
				);
			}
			await nextUntilConfirm();
			await clickAndSettle(
				screen.getByRole("button", { name: /Queue & patch/ }),
			);
		};

		const cleanResult = {
			...validated,
			packages_affected: ["pkg-a", "pkg-b"],
		};

		it("approves the validation run when the selection is unchanged", async () => {
			await validateAndSubmit(cleanResult);
			await waitFor(() =>
				expect(patchingAPI.approveRun).toHaveBeenCalledTimes(1),
			);
			expect(patchingAPI.approveRun.mock.calls[0][0]).toBe("v-h1");
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(1);
		});

		it("leaves the validation run waiting where the policy needs a second person", async () => {
			getEffective.mockResolvedValue({
				approval: { approver_must_differ: true },
			});
			try {
				await validateAndSubmit(cleanResult);
				await waitFor(() =>
					expect(
						screen.getByText("Waiting for approval by another user"),
					).toBeInTheDocument(),
				);
				expect(patchingAPI.approveRun).not.toHaveBeenCalled();
				expect(patchingAPI.trigger).toHaveBeenCalledTimes(1);
			} finally {
				getEffective.mockReset();
			}
		});

		it("triggers afresh when a validated selection changed", async () => {
			await validateAndSubmit(cleanResult, { deselect: true });
			await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(2));
			expect(patchingAPI.approveRun).not.toHaveBeenCalled();
			const [hostId, patchType, , packages, opts] =
				patchingAPI.trigger.mock.calls[1];
			expect([hostId, patchType, packages]).toEqual([
				"h1",
				"patch_package",
				["pkg-a"],
			]);
			expect(opts.dry_run).toBeUndefined();
		});

		it("says an offline host waits where the policy needs a second person", async () => {
			getEffective.mockResolvedValue({
				approval: { approver_must_differ: true },
			});
			try {
				await validateAndSubmit(offlineResult);
				expect(
					screen.getByText(
						/It waits for approval\. If it is approved before the host is back online/,
					),
				).toBeInTheDocument();
				expect(screen.queryByText(/will patch without validation/)).toBeNull();
				expect(patchingAPI.approveRun).not.toHaveBeenCalled();
			} finally {
				getEffective.mockReset();
			}
		});

		it("says an offline host will patch without validation", async () => {
			pollDryRunUntilDone.mockResolvedValue(offlineResult);
			renderOpen(pkgProps());
			await clickAndSettle(
				screen.getByRole("button", { name: "Run validation" }),
			);
			await waitFor(() =>
				expect(screen.getByText("Offline")).toBeInTheDocument(),
			);
			await nextUntilConfirm();
			expect(
				screen.getByText("Host offline, will patch without validation"),
			).toBeInTheDocument();
			expect(
				screen.getByText(
					/It will patch without validation once the host is back online/,
				),
			).toBeInTheDocument();
		});

		it("leaves out an offline host whose selection changed", async () => {
			await validateAndSubmit(offlineResult, { deselect: true });
			expect(
				screen.getByText(/pending validation for a different selection/),
			).toBeInTheDocument();
			expect(
				screen.getByText(/Runs & History, then patch again/),
			).toBeInTheDocument();
			expect(
				screen.getByRole("button", { name: /Queue & patch/ }),
			).toBeDisabled();
			expect(screen.queryByText(/will patch without validation/)).toBeNull();
			expect(patchingAPI.approveRun).not.toHaveBeenCalled();
			expect(patchingAPI.trigger).toHaveBeenCalledTimes(1);
		});

		it("shows the server's refusal for a host that had validated", async () => {
			const refusal =
				"Only validated, pending-validation, or pending-approval runs can be approved";
			patchingAPI.approveRun.mockRejectedValue({
				response: { status: 400, data: { error: refusal } },
			});
			await validateAndSubmit(cleanResult);
			await waitFor(() =>
				expect(screen.getByText(refusal)).toBeInTheDocument(),
			);
			expect(screen.queryByText(/The host came back/)).toBeNull();
		});

		it("explains when the host came back before the approval", async () => {
			patchingAPI.approveRun.mockRejectedValue({
				response: {
					status: 400,
					data: {
						error:
							"Only validated, pending-validation, or pending-approval runs can be approved",
					},
				},
			});
			await validateAndSubmit(offlineResult);
			await waitFor(() =>
				expect(
					screen.getByText(/The host came back and is validating now/),
				).toBeInTheDocument(),
			);
		});
	});
});

describe("PatchWizard bulk trigger and reboot policy", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({});
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `run-${hostId}`,
		}));
		bulkFollowsTrigger();
	});

	const goToConfirm = async () => {
		for (let i = 0; i < 4; i++) {
			if (screen.queryByRole("button", { name: /Queue & patch/ })) return;
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
		}
	};

	it("sends several hosts in one bulk request", async () => {
		const { onSuccess } = renderWizard();
		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
		expect(patchingAPI.trigger).not.toHaveBeenCalled();
		expect(patchingAPI.triggerBulk).toHaveBeenCalledTimes(1);
		const [hostIds, patchType, packages, opts] =
			patchingAPI.triggerBulk.mock.calls[0];
		expect(hostIds).toEqual(["h1", "h2", "h3"]);
		expect(patchType).toBe("patch_all");
		expect(packages).toBeNull();
		expect(opts).toMatchObject({
			reboot_policy: "never",
			max_concurrent: 5,
			stagger_seconds: 0,
		});
	});

	it("carries the reboot policy, concurrency and stagger from the Timing step", async () => {
		renderWizard(HOSTS, { initialStep: 0 });
		fireEvent.change(screen.getByLabelText("Reboot after patching"), {
			target: { value: "always" },
		});
		fireEvent.change(screen.getByLabelText("Hosts patching at once"), {
			target: { value: "10" },
		});
		fireEvent.change(screen.getByLabelText("Seconds between host starts"), {
			target: { value: "30" },
		});
		await goToConfirm();
		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(patchingAPI.triggerBulk).toHaveBeenCalledTimes(1),
		);
		expect(patchingAPI.triggerBulk.mock.calls[0][3]).toMatchObject({
			reboot_policy: "always",
			max_concurrent: 10,
			stagger_seconds: 30,
		});
	});

	it("hides the concurrency fields and sends the reboot policy for one host", async () => {
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		expect(screen.queryByLabelText("Hosts patching at once")).toBeNull();
		fireEvent.change(screen.getByLabelText("Reboot after patching"), {
			target: { value: "if_required" },
		});
		await goToConfirm();
		await clickAndSettle(confirmButton());
		await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(1));
		expect(patchingAPI.triggerBulk).not.toHaveBeenCalled();
		expect(patchingAPI.trigger.mock.calls[0][4]).toMatchObject({
			reboot_policy: "if_required",
		});
	});

	it("shows a skipped host's reason and retries only that host", async () => {
		patchingAPI.triggerBulk.mockResolvedValueOnce({
			batch_id: "b1",
			created: [
				{ host_id: "h1", patch_run_id: "run-h1" },
				{ host_id: "h3", patch_run_id: "run-h3" },
			],
			skipped: [{ host_id: "h2", reason: "Host already has an active run" }],
		});
		const { onSuccess } = renderWizard();
		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Retry 1 failed host/ }),
			).toBeInTheDocument(),
		);
		expect(
			screen.getAllByText(/Host already has an active run/).length,
		).toBeGreaterThan(0);
		await clickAndSettle(confirmButton());
		expect(triggeredHosts()).toEqual(["h1", "h2", "h3", "h2"]);
		expect(onSuccess).toHaveBeenCalledTimes(1);
	});

	it("marks every host failed when the bulk request itself fails", async () => {
		patchingAPI.triggerBulk.mockRejectedValueOnce(new Error("network down"));
		const { onSuccess } = renderWizard(HOSTS.slice(0, 2));
		await clickAndSettle(confirmButton());
		await waitFor(() =>
			expect(
				screen.getByRole("button", { name: /Retry 2 failed hosts/ }),
			).toBeInTheDocument(),
		);
		expect(onSuccess).not.toHaveBeenCalled();
	});

	describe("without the Reboot Hosts permission", () => {
		beforeEach(() => {
			authState.canReboot = false;
		});
		afterEach(() => {
			authState.canReboot = true;
		});

		it("locks Reboot after patching to Never and sends no reboot", async () => {
			renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
			const select = screen.getByLabelText("Reboot after patching");
			expect(select).toBeDisabled();
			expect(select).toHaveValue("never");
			expect(
				screen.getByText(/needs the Reboot Hosts permission/),
			).toBeInTheDocument();
			await goToConfirm();
			await clickAndSettle(confirmButton());
			await waitFor(() => expect(patchingAPI.trigger).toHaveBeenCalledTimes(1));
			expect(patchingAPI.trigger.mock.calls[0][4].reboot_policy).toBe("never");
		});
	});

	it("explains a reboot permission refusal from the server", async () => {
		patchingAPI.trigger.mockRejectedValue({
			response: {
				status: 403,
				data: { code: "reboot_permission_required", error: "forbidden" },
			},
		});
		renderWizard(HOSTS.slice(0, 1));
		await clickAndSettle(confirmButton());
		expect(
			(await screen.findAllByText(/needs the Reboot Hosts permission/)).length,
		).toBeGreaterThan(0);
	});

	it("shares one batch across bulk requests so the concurrency cap is global", async () => {
		const mixed = [
			{ id: "w1", friendly_name: "win", hostname: "win", os_type: "windows" },
			...HOSTS.slice(0, 2),
		];
		const { onSuccess } = renderWizard(mixed);
		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
		expect(patchingAPI.trigger).not.toHaveBeenCalled();
		expect(patchingAPI.triggerBulk).toHaveBeenCalledTimes(2);
		const [first, second] = patchingAPI.triggerBulk.mock.calls;
		expect(first[3].batch_id).toBeUndefined();
		expect(second[3].batch_id).toBe("b1");
		expect([...first[0], ...second[0]].sort()).toEqual(["h1", "h2", "w1"]);
	});

	it("shows the batch's own settings when they differ from the inputs", async () => {
		patchingAPI.triggerBulk.mockResolvedValueOnce({
			batch_id: "b1",
			batch: { max_concurrent: 2, stagger_seconds: 10 },
			created: [{ host_id: "h1", patch_run_id: "run-h1" }],
			skipped: [{ host_id: "h2", reason: "busy" }],
		});
		renderWizard(HOSTS.slice(0, 2));
		await clickAndSettle(confirmButton());
		expect(
			await screen.findByText(/This batch runs 2 at once with 10s/),
		).toBeInTheDocument();
	});
});

describe("PatchWizard offline hosts", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockImplementation(async (hostId) => ({
			host_id: hostId,
			agent_connected: hostId === "h1",
		}));
		patchingAPI.trigger.mockImplementation(async (hostId) => ({
			patch_run_id: `run-${hostId}`,
		}));
		bulkFollowsTrigger();
	});

	it("names the offline hosts before submit and flags their runs", async () => {
		const { onSuccess } = renderWizard();

		expect(
			await screen.findByText("2 of 3 hosts are offline:"),
		).toBeInTheDocument();
		expect(
			screen.getByText(/bravo, charlie\. Their runs are queued/),
		).toBeInTheDocument();

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [
				{ hostId: "h1", runId: "run-h1", immediate: false },
				{
					hostId: "h2",
					runId: "run-h2",
					immediate: false,
					agentOffline: true,
				},
				{
					hostId: "h3",
					runId: "run-h3",
					immediate: false,
					agentOffline: true,
				},
			],
			deferred: false,
		});
	});

	it("lets the user leave the offline hosts out", async () => {
		const { onSuccess } = renderWizard();

		await clickAndSettle(
			await screen.findByRole("button", { name: "Leave offline hosts out" }),
		);
		expect(screen.queryByText(/hosts are offline/)).toBeNull();

		await clickAndSettle(confirmButton());
		await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
		expect(triggeredHosts()).toEqual(["h1"]);
		expect(onSuccess.mock.calls[0][1].runs).toEqual([
			{ hostId: "h1", runId: "run-h1", immediate: false },
		]);
	});

	it("does not offer to leave out the only host", async () => {
		renderWizard(HOSTS.slice(1, 2));
		expect(
			await screen.findByText("This host is offline."),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Leave offline hosts out" }),
		).toBeNull();
	});
});

describe("PatchWizard host policy on the Timing step", () => {
	const weekly = {
		winning_policy: {
			id: "p1",
			name: "Weekly window",
			via: "group",
			group_name: "Production",
		},
		schedule: {
			trigger: "recurring",
			recurrence: "weekly",
			weekdays: [0],
			window_start: "02:00",
			timezone: "Europe/London",
		},
	};

	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({
			policy_name: "Default (immediate)",
			policy_id: "",
			run_at_iso: "2026-12-03T10:00:00Z",
			agent_connected: true,
		});
		getEffective.mockResolvedValue(weekly);
	});

	it("names the host policy that applies and links to Host Policies", async () => {
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		const select = await screen.findByRole("combobox", {
			name: "Host policy for alpha",
		});
		await waitFor(() =>
			expect(select).toHaveDisplayValue("Use host policy (Weekly window)"),
		);
		expect(getEffective).toHaveBeenCalledWith("h1");
		expect(
			screen.getByText(/Weekly window also patches on its own/),
		).toHaveTextContent("A run you start here does not wait for that schedule");
		const link = screen.getByRole("link", { name: /Host Policies/ });
		expect(link).toHaveAttribute("href", "/policies");
		expect(link).toHaveAttribute("target", "_blank");
		expect(screen.queryByText(/Patching → Policies/)).toBeNull();
		expect(screen.queryByText(/Default \(immediate\)/)).toBeNull();
	});

	it("says which host policy sets the start time", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			policy_name: "Nightly 03:00",
			policy_id: "p2",
			patch_delay_type: "fixed_time",
			timing_source: {
				kind: "host",
				policy_id: "p2",
				policy_name: "Nightly 03:00",
			},
			run_at_iso: "2026-12-04T03:00:00Z",
			agent_connected: true,
		});
		getEffective.mockResolvedValue({
			winning_policy: { id: "p2", name: "Nightly 03:00", via: "host" },
			schedule: { trigger: "manual" },
		});
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		expect(
			await screen.findByText("Start time set by host policy Nightly 03:00."),
		).toBeInTheDocument();
		expect(screen.queryByText(/also patches on its own/)).toBeNull();
		fireEvent.change(
			screen.getByRole("combobox", { name: "Host policy for alpha" }),
			{
				target: { value: "immediate" },
			},
		);
		expect(screen.queryByText(/Start time set/)).toBeNull();
	});

	it("says when the host itself sets the start time", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			policy_name: "Weekly window",
			policy_id: "p1",
			patch_delay_type: "delayed",
			timing_source: { kind: "host" },
			run_at_iso: "2026-12-04T03:00:00Z",
		});
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		expect(
			await screen.findByText("Start time set on this host."),
		).toBeInTheDocument();
	});

	it("shows no start time note for a policy that starts runs at once", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			policy_name: "Weekly window",
			policy_id: "p1",
			patch_delay_type: "immediate",
			timing_source: {
				kind: "default",
				policy_id: "d",
				policy_name: "Default",
			},
			run_at_iso: "2026-12-04T03:00:00Z",
		});
		renderWizard(HOSTS.slice(0, 1), { initialStep: 0 });
		expect(await screen.findByText("Immediately")).toBeInTheDocument();
		expect(screen.queryByText(/Start time set/)).toBeNull();
	});

	it.each([
		["Timing", 0],
		["Submit", undefined],
	])(
		"does not say Immediately on the %s step when no start time is set",
		async (_, initialStep) => {
			patchingAPI.getPreviewRun.mockResolvedValue({
				policy_name: "Lost",
				policy_id: "p1",
				patch_delay_type: "delayed",
				run_at_iso: null,
				timing_error:
					"The host policy Lost sets a delay for manual patch runs, but no number of minutes. Set it in Host Policies, or choose to run immediately",
			});
			renderWizard(
				HOSTS.slice(0, 1),
				initialStep === undefined ? {} : { initialStep },
			);
			expect(await screen.findByText("No start time set")).toBeInTheDocument();
			expect(screen.getByRole("alert")).toHaveTextContent(
				"no number of minutes",
			);
			expect(screen.queryByText("Immediately")).toBeNull();
			fireEvent.click(screen.getByRole("button", { name: "Run immediately" }));
			expect(await screen.findByText("Immediately")).toBeInTheDocument();
			expect(screen.queryByText("No start time set")).toBeNull();
		},
	);

	it("shows the host policy on the Submit step", async () => {
		renderWizard(HOSTS.slice(0, 1));
		expect(
			await screen.findByText("Host policy: Weekly window"),
		).toBeInTheDocument();
	});
});

describe("PatchWizard approval and timing", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getPreviewRun.mockResolvedValue({
			patch_delay_type: "immediate",
		});
		const answer = { patch_run_id: "r", run_at: null };
		patchingAPI.trigger.mockResolvedValue(answer);
		patchingAPI.triggerBulk.mockImplementation(async (hostIds) => ({
			created: hostIds.map((host_id) => ({ host_id, ...answer })),
			skipped: [],
		}));
	});
	afterEach(() => getEffective.mockReset());

	const cases = [];
	for (const count of [1, 3])
		for (const decision of ["approve_now", "submit"])
			for (const timing of ["default", "immediate"])
				for (const held of count === 1 ? [0, 1] : [0, 1, 3])
					cases.push({ count, decision, timing, held });

	it.each(cases)(
		"$count host(s), $decision, $timing timing, $held with a second approver",
		async ({ count, decision, timing, held }) => {
			const presetHosts = HOSTS.slice(0, count);
			getEffective.mockImplementation(async (id) => ({
				approval: {
					approver_must_differ:
						presetHosts.findIndex((h) => h.id === id) < held,
				},
			}));
			renderWizard(presetHosts, { initialStep: 0 });
			if (timing === "immediate") {
				const choices = screen
					.getAllByRole("combobox")
					.filter((s) => s.querySelector('option[value="immediate"]'));
				expect(choices).toHaveLength(count);
				for (const choice of choices)
					fireEvent.change(choice, { target: { value: "immediate" } });
			}
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
			if (decision === "submit")
				await clickAndSettle(
					screen.getByRole("button", { name: /^Submit for approval/ }),
				);
			const step = () => screen.getByRole("dialog").textContent;
			if (decision === "submit") {
				await waitFor(() =>
					expect(step().includes("no one else can approve")).toBe(held < count),
				);
				expect(step()).not.toContain("another person's");
			} else if (held === 0) {
				await act(() => Promise.resolve());
				expect(step()).not.toMatch(
					/another person|waits? for approval\. (?!Review)/,
				);
				expect(step()).not.toContain("this creates");
			} else {
				await waitFor(() => expect(step()).toContain("another person's"));
			}
			await clickAndSettle(screen.getByRole("button", { name: /Next/ }));
			const waiting = decision === "submit" ? count : held;
			await waitFor(() =>
				expect(screen.queryAllByText("After it is approved")).toHaveLength(
					waiting,
				),
			);
			await clickAndSettle(
				screen.getByRole("button", {
					name: /^(Queue & patch|Submit for approval|Submit \d+ hosts)/,
				}),
			);
			const sent = JSON.stringify([
				...patchingAPI.trigger.mock.calls,
				...patchingAPI.triggerBulk.mock.calls,
			]);
			expect(sent.includes('"pending_approval":true')).toBe(
				decision === "submit",
			);
			expect(sent.includes('"schedule_override":"immediate"')).toBe(
				decision === "approve_now" && timing === "immediate",
			);
		},
	);
});
