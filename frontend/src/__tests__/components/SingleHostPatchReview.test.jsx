import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

const HOST_ID = "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d";
const RUN_ID = "5b0f7c43-3e62-4331-b099-0ad486e1e08a";

const getPreflight = vi.fn();
const trigger = vi.fn();

vi.mock("../../utils/patchingApi", async (importOriginal) => ({
	...(await importOriginal()),
	patchingAPI: {
		getPreflight: (...args) => getPreflight(...args),
		trigger: (...args) => trigger(...args),
	},
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuthOptional: () => ({ canRebootHosts: () => true }),
}));

const { default: PatchWizard } = await import("../../components/PatchWizard");

const preflight = (over = {}) => ({
	host_id: HOST_ID,
	host_name: "web-01",
	agent_connected: true,
	pending_updates: 49,
	security_updates: 15,
	active_run: null,
	schedule: {
		delayed: false,
		run_at: new Date().toISOString(),
		policy_name: "Default",
	},
	reboot: {
		default_policy: "if_required",
		can_reboot: true,
		host_allows: true,
	},
	approval: { required: false },
	can_patch: true,
	blocked: null,
	...over,
});

const renderWizard = (props = {}) => {
	const onSuccess = vi.fn();
	const onClose = vi.fn();
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={["/hosts/x"]}>
				<Routes>
					<Route
						path="/hosts/x"
						element={
							<PatchWizard
								isOpen
								onClose={onClose}
								onSuccess={onSuccess}
								mode="trigger"
								patchType="patch_all"
								lockHosts
								presetHosts={[
									{ id: HOST_ID, friendly_name: "web-01", os_type: "Ubuntu" },
								]}
								{...props}
							/>
						}
					/>
					<Route path="/patching/runs/:id" element={<p>run page</p>} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { onSuccess, onClose };
};

describe("single-host patch review", () => {
	afterEach(() => {
		getPreflight.mockReset();
		trigger.mockReset();
	});

	it("states the consequences and submits with the host's reboot policy", async () => {
		getPreflight.mockResolvedValue(preflight());
		trigger.mockResolvedValue({
			patch_run_id: RUN_ID,
			run_at: new Date().toISOString(),
			queued: true,
		});
		const { onSuccess } = renderWizard();
		const sentences = await screen.findByTestId("patch-review-sentences");
		expect(sentences).toHaveTextContent(
			"49 updates will be installed on web-01.",
		);
		expect(sentences).toHaveTextContent("15 are security updates.");
		expect(sentences).toHaveTextContent(
			"The host reboots afterwards if the updates need it.",
		);
		expect(
			screen.getByRole("radio", { name: /Reboot if the updates need it/ }),
		).toBeChecked();
		fireEvent.click(screen.getByRole("button", { name: "Patch 49 updates" }));
		await waitFor(() =>
			expect(trigger).toHaveBeenCalledWith(HOST_ID, "patch_all", null, null, {
				reboot_policy: "if_required",
			}),
		);
		expect(
			await screen.findByText("Patch run queued for web-01. It starts now."),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "View run" }));
		expect(await screen.findByText("run page")).toBeInTheDocument();
		expect(onSuccess).toHaveBeenCalledWith("patch", {
			runs: [{ hostId: HOST_ID, runId: RUN_ID, immediate: false }],
			deferred: true,
		});
	});

	it("asks for approval when the policy needs a second person", async () => {
		getPreflight.mockResolvedValue(
			preflight({ approval: { required: true, policy_name: "Prod" } }),
		);
		renderWizard({ patchType: "patch_package", packageNames: ["openssl"] });
		expect(
			await screen.findByRole("button", {
				name: "Request approval for 1 update",
			}),
		).toBeInTheDocument();
		expect(
			screen.getByText("Someone else must approve this before it runs."),
		).toBeInTheDocument();
	});

	it("waits for approval when asked and someone else can give it", async () => {
		getPreflight.mockResolvedValue(
			preflight({
				approval: {
					required: false,
					others_can_approve: true,
					others_can_approve_reboot: true,
				},
			}),
		);
		trigger.mockResolvedValue({
			patch_run_id: RUN_ID,
			pending_approval: true,
			status: "pending_approval",
		});
		const { onSuccess } = renderWizard();
		fireEvent.click(
			await screen.findByRole("radio", {
				name: "Wait for approval before it runs",
			}),
		);
		expect(
			screen.getByText("It waits for approval before it runs."),
		).toBeInTheDocument();
		fireEvent.click(
			screen.getByRole("button", { name: "Request approval for 49 updates" }),
		);
		await waitFor(() =>
			expect(trigger).toHaveBeenCalledWith(HOST_ID, "patch_all", null, null, {
				reboot_policy: "if_required",
				pending_approval: true,
			}),
		);
		expect(
			await screen.findByText(
				"Sent for approval. web-01 is patched once the run is approved.",
			),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Done" }));
		expect(onSuccess).toHaveBeenCalledWith("approval", expect.anything());
	});

	it("runs without waiting when no one else can approve the run", async () => {
		getPreflight.mockResolvedValue(
			preflight({
				approval: {
					required: false,
					others_can_approve: true,
					others_can_approve_reboot: false,
				},
			}),
		);
		trigger.mockResolvedValue({
			patch_run_id: RUN_ID,
			run_at: new Date().toISOString(),
			queued: true,
			self_approved: true,
		});
		renderWizard();
		expect(
			await screen.findByTestId("patch-review-only-approver"),
		).toHaveTextContent(
			"No one else can approve this run, so it starts without waiting for approval.",
		);
		expect(
			screen.queryByRole("radio", { name: "Wait for approval before it runs" }),
		).not.toBeInTheDocument();
		fireEvent.click(screen.getByRole("radio", { name: /Do not reboot/ }));
		fireEvent.click(
			await screen.findByRole("radio", {
				name: "Wait for approval before it runs",
			}),
		);
		fireEvent.click(screen.getByRole("radio", { name: /Always reboot/ }));
		expect(
			screen.getByTestId("patch-review-only-approver"),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Patch 49 updates" }));
		await waitFor(() =>
			expect(trigger).toHaveBeenCalledWith(HOST_ID, "patch_all", null, null, {
				reboot_policy: "always",
			}),
		);
		expect(
			await screen.findByText(
				"No one else can approve this run, so it was approved in your name. Patch run queued for web-01. It starts now.",
			),
		).toBeInTheDocument();
	});

	it("replaces the button with the reason when the host cannot be patched", async () => {
		getPreflight.mockResolvedValue(
			preflight({
				can_patch: false,
				active_run: { id: RUN_ID, status: "running" },
				blocked: {
					code: "active_run",
					message: "A patch run is already in progress on this host.",
				},
			}),
		);
		renderWizard();
		expect(await screen.findByTestId("patch-review-blocked")).toHaveTextContent(
			"A patch run is already in progress on this host.",
		);
		expect(
			screen.queryByRole("button", { name: /^Patch / }),
		).not.toBeInTheDocument();
	});

	it("hands a host the preflight reports as Windows to the stepped wizard", async () => {
		getPreflight.mockResolvedValue(
			preflight({ os_type: "Windows Server 2022" }),
		);
		renderWizard({
			presetHosts: [{ id: HOST_ID, friendly_name: "win-01" }],
		});
		await waitFor(() => expect(getPreflight).toHaveBeenCalled());
		await waitFor(() =>
			expect(document.getElementById("patch-wizard-title")).not.toBeNull(),
		);
		expect(screen.queryByText(/Patch win-01/)).not.toBeInTheDocument();
		expect(
			screen.queryByTestId("patch-review-sentences"),
		).not.toBeInTheDocument();
	});

	it("can switch to the step-by-step wizard", async () => {
		getPreflight.mockResolvedValue(preflight());
		renderWizard();
		fireEvent.click(
			await screen.findByRole("button", {
				name: "Use the step-by-step wizard",
			}),
		);
		expect(
			screen.queryByTestId("patch-review-sentences"),
		).not.toBeInTheDocument();
	});
});
