import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FakeSocket } from "../helpers/fakeSocket";

const HOST_ID = "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d";
const RUN_ID = "5b0f7c43-3e62-4331-b099-0ad486e1e08a";

const getPreflight = vi.fn();
const trigger = vi.fn();
const approveRun = vi.fn();
const declineRun = vi.fn();
const pollDryRun = vi.fn();

vi.mock("../../utils/patchingApi", async (importOriginal) => ({
	...(await importOriginal()),
	patchingAPI: {
		getPreflight: (...args) => getPreflight(...args),
		trigger: (...args) => trigger(...args),
		approveRun: (...args) => approveRun(...args),
		declineRun: (...args) => declineRun(...args),
		getPreviewRun: async () => ({}),
	},
	pollDryRunUntilDone: (...args) => pollDryRun(...args),
}));

vi.mock("../../utils/hostPolicy", async (importOriginal) => ({
	...(await importOriginal()),
	hostPolicyAPI: { getEffective: async () => ({}) },
}));

vi.stubGlobal("WebSocket", FakeSocket);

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

describe("a host whose policy sets a delay without a number", () => {
	const problem =
		"The host policy Lost sets a delay for manual patch runs, but no number of minutes. Set it in Host Policies, or choose to run immediately";
	const broken = (over = {}) =>
		preflight({
			schedule: {
				delayed: false,
				run_at: null,
				patch_delay_type: "delayed",
				timing_error: problem,
			},
			...over,
		});

	it("starts only when Run immediately is chosen", async () => {
		getPreflight.mockResolvedValue(broken());
		trigger.mockReset();
		trigger.mockResolvedValue({ patch_run_id: "r1" });
		renderWizard();
		const review = await screen.findByTestId("patch-review-sentences");
		expect(review).toHaveTextContent("No start time is set.");
		expect(review).toHaveTextContent("no number of minutes");
		expect(review).not.toHaveTextContent("Starts now");
		const start = screen.getByRole("button", { name: "Patch 49 updates" });
		expect(start).toBeDisabled();
		fireEvent.click(screen.getByRole("radio", { name: "Run immediately" }));
		expect(start).toBeEnabled();
		fireEvent.click(start);
		await waitFor(() => expect(trigger).toHaveBeenCalled());
		expect(trigger.mock.calls[0][4]).toMatchObject({
			schedule_override: "immediate",
		});
	});

	it("can still be sent for approval", async () => {
		getPreflight.mockResolvedValue(broken({ approval: { required: true } }));
		renderWizard();
		expect(
			await screen.findByRole("button", {
				name: "Request approval for 49 updates",
			}),
		).toBeEnabled();
	});
});

describe("switching between the quick review and the wizard", () => {
	const PACKAGES = ["openssl", "curl"];
	const press = async (name) =>
		fireEvent.click(await screen.findByRole("button", { name }));
	const toWizard = () => press("Use the step-by-step wizard");
	const toReview = () => press("Use the quick review");
	const renderPackages = (over) => {
		getPreflight.mockResolvedValue(preflight(over));
		trigger.mockResolvedValue({ patch_run_id: "dry-1" });
		return renderWizard({ patchType: "patch_package", packageNames: PACKAGES });
	};
	const validate = async (result) => {
		pollDryRun.mockResolvedValue({
			packages_affected: ["curl"],
			shell_output: "Inst curl",
			error: null,
			...result,
		});
		await press("Run validation");
		await screen.findByRole("button", { name: "Hide validation output" });
	};

	afterEach(() => {
		for (const fn of [
			getPreflight,
			trigger,
			approveRun,
			declineRun,
			pollDryRun,
		]) {
			fn.mockReset();
		}
	});

	it("keeps the choices in both directions", async () => {
		renderPackages({
			schedule: { delayed: true, run_at: "2027-01-01T02:00:00Z" },
			approval: {
				required: false,
				others_can_approve: true,
				others_can_approve_reboot: true,
			},
		});
		fireEvent.click(await screen.findByRole("radio", { name: "Now" }));
		fireEvent.click(screen.getByRole("radio", { name: /Always reboot/ }));
		fireEvent.click(
			screen.getByRole("radio", { name: "Wait for approval before it runs" }),
		);
		await toWizard();
		await press("Select none");
		fireEvent.click(
			screen.getByText("curl").closest("tr").querySelector("button"),
		);
		await press("Next");
		await press("Skip validation");
		expect(screen.getByLabelText("Reboot after patching")).toHaveValue(
			"always",
		);
		await toReview();
		expect(
			await screen.findByText("1 update will be installed on web-01."),
		).toBeInTheDocument();
		expect(screen.getByRole("radio", { name: /Always reboot/ })).toBeChecked();
		expect(
			screen.getByRole("radio", { name: "Wait for approval before it runs" }),
		).toBeChecked();
		fireEvent.click(
			screen.getByRole("radio", { name: "Run without approval" }),
		);
		expect(screen.getByRole("radio", { name: "Now" })).toBeChecked();

		await toWizard();
		expect(screen.getByLabelText("Reboot after patching")).toHaveValue(
			"always",
		);
		await press("Back");
		await press("Back");
		expect(screen.getByText("1 of 2 selected")).toBeInTheDocument();
	});

	it("uses a passed dry run of the same selection", async () => {
		const { onSuccess } = renderPackages();
		await toWizard();
		await press("Next");
		await validate({ status: "validated" });
		await toReview();
		expect(await screen.findByTestId("patch-review-dry-run")).toHaveTextContent(
			"The dry run passed: 1 package will be updated",
		);
		approveRun.mockResolvedValue({
			patch_run_id: RUN_ID,
			run_at: new Date().toISOString(),
		});
		await press("Patch 2 updates");
		await press("Done");
		expect(approveRun).toHaveBeenCalledWith("dry-1", {
			reboot_policy: "if_required",
		});
		expect(trigger).toHaveBeenCalledTimes(1);
		expect(onSuccess).toHaveBeenCalledWith("patch", expect.anything());
	});

	it("leaves out a dry run of another selection and finds it again in the wizard", async () => {
		renderPackages();
		await toWizard();
		await press("Next");
		await validate({ status: "validated" });
		await press("Back");
		fireEvent.click(
			screen.getByText("openssl").closest("tr").querySelector("button"),
		);
		await toReview();
		await screen.findByText("1 update will be installed on web-01.");
		expect(screen.queryByTestId("patch-review-dry-run")).toBeNull();
		await toWizard();
		await press("Next");
		expect(
			await screen.findByRole("button", { name: "Show validation output" }),
		).toBeInTheDocument();
	});

	const NOT_PASSED = [
		["failed", { status: "failed", error: "Not enough disk space" }],
		[
			"declined",
			{
				status: "failed",
				declined: true,
				error: "Declined by bob: Release freeze",
			},
		],
	];
	const patchButton = (name) => screen.findByRole("button", { name });
	const ANYWAY = "Patch web-01 anyway";

	it.each(NOT_PASSED)(
		"holds the patch back after a %s dry run until it is ticked",
		async (_label, result) => {
			renderPackages();
			await toWizard();
			await press("Next");
			await validate(result);
			await toReview();
			expect(await patchButton("Patch 2 updates")).toBeDisabled();
			expect(screen.getByTestId("patch-review-dry-run")).toHaveTextContent(
				`The last dry run on this host did not pass: ${result.error}`,
			);
			await press(ANYWAY);
			expect(await patchButton("Patch 2 updates")).toBeEnabled();

			await toWizard();
			await toReview();
			expect(await patchButton(ANYWAY)).toHaveAttribute("aria-pressed", "true");
			await press("Patch 2 updates");
			await screen.findByRole("button", { name: "Done" });
			expect(trigger).toHaveBeenCalledTimes(2);
			expect(trigger.mock.calls[1][4]).not.toHaveProperty("dry_run");
		},
	);

	it("holds the patch back when the selection changed after the failure, until a dry run passes", async () => {
		renderPackages();
		await toWizard();
		await press("Next");
		await validate(NOT_PASSED[0][1]);
		await press("Back");
		fireEvent.click(
			screen.getByText("openssl").closest("tr").querySelector("button"),
		);
		await toReview();
		expect(await patchButton("Patch 1 update")).toBeDisabled();

		await toWizard();
		await press("Next");
		pollDryRun.mockReturnValue(new Promise(() => {}));
		await press("Re-run validation");
		await press("Continue without waiting");
		await toReview();
		expect(await patchButton("Patch 1 update")).toBeDisabled();

		await toWizard();
		await press("Back");
		pollDryRun.mockResolvedValue({
			status: "validated",
			packages_affected: ["curl"],
			shell_output: "Inst curl",
		});
		await press("Re-run validation");
		await screen.findByText("Clean");
		await toReview();
		expect(await patchButton("Patch 1 update")).toBeEnabled();
		expect(screen.queryByRole("button", { name: ANYWAY })).toBeNull();
	});

	it("holds the patch back when the dry run could not be started", async () => {
		renderPackages();
		trigger.mockRejectedValue(new Error("Host is busy"));
		await toWizard();
		await press("Next");
		await press("Run validation");
		await screen.findByText("Failed");
		await toReview();
		expect(await patchButton("Patch 2 updates")).toBeDisabled();
	});

	it("uses the host's own reboot setting while Timing was not shown", async () => {
		getPreflight.mockRejectedValueOnce(new Error("down"));
		getPreflight.mockResolvedValue(
			preflight({
				reboot: {
					default_policy: "always",
					can_reboot: true,
					host_allows: true,
				},
			}),
		);
		renderWizard({ patchType: "patch_package", packageNames: PACKAGES });
		await screen.findByRole("alert");
		await toWizard();
		await toReview();
		expect(
			await screen.findByRole("radio", { name: /Always reboot/ }),
		).toBeChecked();
	});

	it("does not turn Never on Timing into the policy's reboot", async () => {
		getPreflight.mockRejectedValueOnce(new Error("down"));
		getPreflight.mockResolvedValue(preflight());
		renderWizard({ patchType: "patch_package", packageNames: PACKAGES });
		await screen.findByRole("alert");
		await toWizard();
		await press("Next");
		await press("Skip validation");
		expect(screen.getByLabelText("Reboot after patching")).toHaveValue("never");
		await toReview();
		expect(
			await screen.findByRole("radio", { name: /Do not reboot/ }),
		).toBeChecked();
	});

	describe("asking for approval after a passed dry run", () => {
		const askWith = async (reboot) => {
			renderPackages({
				approval: {
					required: false,
					others_can_approve: true,
					others_can_approve_reboot: true,
				},
			});
			await screen.findByTestId("patch-review-sentences");
			await toWizard();
			await press("Next");
			await validate({ status: "validated" });
			await toReview();
			fireEvent.click(await screen.findByRole("radio", { name: reboot }));
			fireEvent.click(
				screen.getByRole("radio", { name: "Wait for approval before it runs" }),
			);
			trigger.mockResolvedValue({
				patch_run_id: RUN_ID,
				pending_approval: true,
			});
			await press("Request approval for 2 updates");
			await screen.findByRole("button", { name: "Done" });
		};

		it("sends the dry run itself when the reboot setting is the same", async () => {
			await askWith(/Reboot if the updates need it/);
			expect(trigger).toHaveBeenCalledTimes(1);
			expect(declineRun).not.toHaveBeenCalled();
		});

		it("withdraws the dry run that a new request replaces", async () => {
			declineRun.mockResolvedValue({});
			await askWith(/Always reboot/);
			expect(trigger).toHaveBeenCalledTimes(2);
			expect(declineRun).toHaveBeenCalledWith("dry-1", expect.any(String));
			expect(screen.queryByText(/earlier dry run/)).toBeNull();
		});

		it("says so when the dry run could not be withdrawn", async () => {
			declineRun.mockRejectedValue(new Error("no"));
			await askWith(/Always reboot/);
			expect(
				screen.getByText(
					/may still be waiting for approval, or may already have been approved/,
				),
			).toBeInTheDocument();
		});
	});

	it("offers no way back without packages or while validating", async () => {
		renderPackages();
		await toWizard();
		await press("Select none");
		expect(
			screen.queryByRole("button", { name: "Use the quick review" }),
		).toBeNull();
		await press("Select all");
		await press("Next");
		pollDryRun.mockReturnValue(new Promise(() => {}));
		await press("Run validation");
		expect(
			screen.getByRole("button", { name: "Use the quick review" }),
		).toBeDisabled();
	});

	it("offers no way back when the preflight forced the wizard", async () => {
		renderPackages({ os_type: "Windows Server 2022" });
		await waitFor(() =>
			expect(document.getElementById("patch-wizard-title")).not.toBeNull(),
		);
		expect(
			screen.queryByRole("button", { name: "Use the quick review" }),
		).toBeNull();
	});
});
