import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const RUN_ID = "5b0f7c43-3e62-4331-b099-0ad486e1e08a";
const NEW_RUN_ID = "7c1f7c43-3e62-4331-b099-0ad486e1e08b";
const HOST_ID = "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d";

const getRunById = vi.fn();
const approveRun = vi.fn();
const declineRun = vi.fn();
const retryRun = vi.fn();
const writeText = vi.fn();
let canManage = true;

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: {
		getRunById: (...args) => getRunById(...args),
		approveRun: (...args) => approveRun(...args),
		declineRun: (...args) => declineRun(...args),
		retryRun: (...args) => retryRun(...args),
		retryValidation: vi.fn(),
		stopRun: vi.fn(),
	},
	buildRunStreamURL: () => "ws://test/stream",
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({
		success: vi.fn(),
		error: vi.fn(),
		info: vi.fn(),
		warning: vi.fn(),
	}),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuthOptional: () => ({
		user: { username: "alice" },
		canManagePatching: () => canManage,
	}),
}));

const confirm = vi.fn();
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => confirm }));

const { default: RunDetail } = await import("../../pages/patching/RunDetail");

const renderPage = () => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[`/patching/runs/${RUN_ID}`]}>
				<Routes>
					<Route path="/patching/runs/:id" element={<RunDetail />} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const baseRun = {
	id: RUN_ID,
	host_id: HOST_ID,
	patch_type: "patch_all",
	dry_run: false,
	created_at: new Date(Date.now() - 600_000).toISOString(),
	triggered_by_username: "alice",
	shell_output: "",
	reboot_policy: "never",
	hosts: { id: HOST_ID, friendly_name: "web-1", os_type: "Ubuntu" },
};

describe("RunDetail clarity", () => {
	beforeEach(() => {
		canManage = true;
		vi.stubGlobal(
			"WebSocket",
			class {
				close() {}
			},
		);
		Object.defineProperty(navigator, "clipboard", {
			value: { writeText },
			configurable: true,
		});
	});
	afterEach(() => {
		vi.unstubAllGlobals();
		getRunById.mockReset();
		approveRun.mockReset();
		declineRun.mockReset();
		retryRun.mockReset();
		writeText.mockReset();
	});

	it("leads with the outcome and the likely failure cause", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "failed",
			started_at: new Date(Date.now() - 300_000).toISOString(),
			completed_at: new Date().toISOString(),
			error_message: "apt-get exited with status 100",
			failure: {
				cause: "package_manager_locked",
				evidence:
					"E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234",
			},
		});
		renderPage();
		expect(
			await screen.findByRole("heading", { name: "Patching web-1 failed." }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("heading", {
				name: "Another update was already running on the host",
			}),
		).toBeInTheDocument();
		expect(screen.getByText(/Could not get lock/)).toBeInTheDocument();
		expect(
			screen.getByText("apt-get exited with status 100", { exact: false }),
		).toBeInTheDocument();
	});

	it("offers to run immediately when the policy sets no start time", async () => {
		const refusal = {
			response: {
				data: {
					code: "manual_start_unset",
					error: "The host policy Lost sets a delay, but no number of minutes",
				},
			},
		};
		getRunById.mockResolvedValue({ ...baseRun, status: "failed" });
		retryRun
			.mockRejectedValueOnce(refusal)
			.mockResolvedValue({ patch_run_id: NEW_RUN_ID, queued: true });
		confirm.mockResolvedValue(true);
		renderPage();
		fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
		await waitFor(() =>
			expect(retryRun).toHaveBeenLastCalledWith(RUN_ID, {
				schedule_override: "immediate",
			}),
		);
		expect(confirm).toHaveBeenCalledWith(
			expect.objectContaining({
				confirmLabel: "Run immediately",
				message: "The host policy Lost sets a delay, but no number of minutes.",
			}),
		);
	});

	it("retries a failed run and copies a summary", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "failed",
			failure: { cause: "unknown" },
		});
		retryRun.mockResolvedValue({ patch_run_id: NEW_RUN_ID, queued: true });
		renderPage();
		fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
		await waitFor(() => expect(retryRun).toHaveBeenCalledWith(RUN_ID));

		fireEvent.click(
			await screen.findByRole("button", { name: "Copy summary" }),
		);
		await waitFor(() => expect(writeText).toHaveBeenCalled());
		expect(writeText.mock.calls[0][0]).toMatch(/^The patch on web-1/);
	});

	it("links to the retry instead of offering another", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "failed",
			retried_as_run_id: NEW_RUN_ID,
		});
		renderPage();
		expect(
			await screen.findByRole("link", { name: "View retry" }),
		).toHaveAttribute("href", `/patching/runs/${NEW_RUN_ID}`);
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});

	it("hides retry from a role that cannot manage patching", async () => {
		canManage = false;
		getRunById.mockResolvedValue({ ...baseRun, status: "failed" });
		renderPage();
		await screen.findByRole("button", { name: "Copy summary" });
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});

	it("explains why the requester cannot approve and offers decline instead", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "pending_approval",
			approval: {
				can_approve: false,
				reason: "approver_is_requester",
				second_person_required: true,
			},
		});
		renderPage();
		expect(
			await screen.findByTestId("approval-blocked-reason"),
		).toHaveTextContent(/needs a second person to approve it/);
		expect(
			screen.queryByRole("button", { name: /Approve/ }),
		).not.toBeInTheDocument();
		expect(
			screen.getByText("You asked to patch web-1 10 min ago."),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Decline" })).toBeEnabled();
	});

	it("declines with a required reason", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "pending_approval",
			triggered_by_username: "bob",
			approval: { can_approve: true, reason: null },
		});
		declineRun.mockResolvedValue({ status: "declined" });
		renderPage();
		expect(
			await screen.findByRole("button", { name: "Approve and patch" }),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Decline" }));
		const submit = screen.getByRole("button", { name: "Decline run" });
		expect(submit).toBeDisabled();
		fireEvent.change(screen.getByLabelText("Reason"), {
			target: { value: "  Release freeze until Friday  " },
		});
		expect(submit).toBeEnabled();
		fireEvent.click(submit);
		await waitFor(() =>
			expect(declineRun).toHaveBeenCalledWith(
				RUN_ID,
				"Release freeze until Friday",
			),
		);
	});

	it("shows who declined a run and why", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "declined",
			declined_by_username: "bob",
			decline_reason: "Release freeze",
			completed_at: new Date().toISOString(),
		});
		renderPage();
		expect(
			await screen.findByRole("heading", {
				name: "bob declined patching web-1.",
			}),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});

	it("warns when a running run has been silent for minutes", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "running",
			started_at: new Date(Date.now() - 20 * 60_000).toISOString(),
			last_activity_at: new Date(Date.now() - 7 * 60_000).toISOString(),
		});
		renderPage();
		expect(
			await screen.findByText(
				/Nothing from the host for 7 min\. It may be busy, or the agent may have stopped\./,
			),
		).toBeInTheDocument();
	});

	it("links a dry run that was used without an approval to its patch run", async () => {
		const used = {
			...baseRun,
			status: "approved",
			dry_run: true,
			used_by_run_id: NEW_RUN_ID,
			used_without_approval: true,
			completed_at: new Date().toISOString(),
		};
		getRunById.mockResolvedValue(used);
		renderPage();
		expect(
			await screen.findByRole("link", { name: "View the patch run" }),
		).toHaveAttribute("href", `/patching/runs/${NEW_RUN_ID}`);
		expect(
			screen.getByRole("heading", { name: "Used for a patch run on web-1." }),
		).toBeInTheDocument();
		expect(screen.queryByText("Approved")).toBeNull();
	});
});
