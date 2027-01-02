import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const RUN_ID = "5b0f7c43-3e62-4331-b099-0ad486e1e08a";
const HOST_ID = "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d";

const getRunById = vi.fn();
const listForHost = vi.fn();

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: {
		getRunById: (...args) => getRunById(...args),
		approveRun: vi.fn(),
		retryValidation: vi.fn(),
		stopRun: vi.fn(),
	},
	buildRunStreamURL: () => "ws://test/stream",
}));

vi.mock("../../utils/rebootApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		rebootAPI: {
			...actual.rebootAPI,
			listForHost: (...args) => listForHost(...args),
		},
	};
});

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuthOptional: () => ({ user: { username: "alice" } }),
}));

const { default: RunPhaseList, ResponsiveRunPhaseList } = await import(
	"../../components/patching/RunPhaseList"
);
const { default: RunDetail } = await import("../../pages/patching/RunDetail");
const { PHASE } = await import("../../utils/runPhases");

const steps = (scope = screen) =>
	within(scope.getByRole("list", { name: "Run progress" })).getAllByRole(
		"listitem",
	);

const verticalSteps = () =>
	steps(within(screen.getByTestId("run-steps-vertical")));

describe("RunPhaseList", () => {
	const phases = [
		{ id: "a", step: 1, title: "Asked for by you", state: PHASE.DONE },
		{
			id: "b",
			step: 2,
			title: "Installing updates",
			state: PHASE.CURRENT,
			detail: "4 min",
		},
		{ id: "c", step: 3, title: "Check the result", state: PHASE.UPCOMING },
		{
			id: "d",
			step: 4,
			title: "Reboot refused",
			state: PHASE.FAILED,
			note: "policy.yaml forbids it",
		},
		{
			id: "e",
			step: 5,
			title: "Reboot",
			state: PHASE.SKIPPED,
			detail: "Not asked for",
		},
	];

	it("renders numbered steps with one spoken label each", () => {
		render(<RunPhaseList phases={phases} />);
		const items = steps();
		expect(items).toHaveLength(5);
		expect(items[0]).toHaveTextContent("Step 1 of 5: Asked for by you, done");
		expect(items[1]).toHaveAttribute("aria-current", "step");
		expect(items[1]).toHaveTextContent(
			"Step 2 of 5: Installing updates, in progress, 4 min",
		);
		expect(items[0]).not.toHaveAttribute("aria-current");
		expect(items[2].querySelector('[aria-hidden="true"]')).toHaveTextContent(
			"3",
		);
		expect(items[3]).toHaveAttribute("data-state", PHASE.FAILED);
		expect(items[3]).toHaveTextContent("policy.yaml forbids it");
		expect(items[4]).toHaveTextContent(
			"Step 5 of 5: Reboot, skipped, Not asked for",
		);
	});

	it("lays the steps out left to right when horizontal", () => {
		render(<RunPhaseList phases={phases} orientation="horizontal" />);
		const list = screen.getByRole("list", { name: "Run progress" });
		expect(list).toHaveAttribute("data-orientation", "horizontal");
		expect(list.className).toMatch(/\bflex\b/);
		expect(list.className).not.toMatch(/flex-col/);
		const items = steps();
		expect(items).toHaveLength(5);
		expect(items[1]).toHaveAttribute("aria-current", "step");
		expect(items[1]).toHaveTextContent(
			"Step 2 of 5: Installing updates, in progress, 4 min",
		);
		expect(items[0].className).toMatch(/flex-col/);
	});

	it("shows the vertical list below md and the horizontal one from md up", () => {
		render(<ResponsiveRunPhaseList phases={phases} label="Run progress" />);
		const vertical = screen.getByTestId("run-steps-vertical");
		const horizontal = screen.getByTestId("run-steps-horizontal");
		expect(vertical.className.split(" ")).toContain("md:hidden");
		expect(horizontal.className.split(" ")).toEqual(
			expect.arrayContaining(["hidden", "md:block"]),
		);
		expect(within(vertical).getByRole("list")).toHaveAttribute(
			"data-orientation",
			"vertical",
		);
		expect(within(horizontal).getByRole("list")).toHaveAttribute(
			"data-orientation",
			"horizontal",
		);
	});

	it("renders nothing for no phases", () => {
		const { container } = render(<RunPhaseList phases={[]} />);
		expect(container).toBeEmptyDOMElement();
	});
});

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
	started_at: new Date(Date.now() - 500_000).toISOString(),
	completed_at: new Date(Date.now() - 60_000).toISOString(),
	triggered_by_username: "alice",
	approved_by_username: "bob",
	shell_output: "",
	hosts: { id: HOST_ID, friendly_name: "web-1", os_type: "Ubuntu" },
};

describe("RunDetail progress card", () => {
	beforeEach(() => {
		vi.stubGlobal(
			"WebSocket",
			class {
				close() {}
			},
		);
	});
	afterEach(() => {
		vi.unstubAllGlobals();
		getRunById.mockReset();
		listForHost.mockReset();
	});

	it("shows the reboot that followed a completed run", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "completed",
			reboot_policy: "always",
		});
		listForHost.mockResolvedValue([
			{ id: "r0", patch_run_id: "another-run", status: "failed" },
			{
				id: "r1",
				patch_run_id: RUN_ID,
				status: "completed",
				completed_at: new Date().toISOString(),
			},
		]);
		renderPage();
		expect(
			await screen.findByRole("heading", { name: "Progress" }),
		).toBeInTheDocument();
		const vertical = within(screen.getByTestId("run-steps-vertical"));
		expect(
			await vertical.findByText(/Step 6 of 6: Rebooted, done/),
		).toBeInTheDocument();
		expect(
			vertical.getByText(/Step 1 of 6: Asked for by you/),
		).toBeInTheDocument();
		expect(
			vertical.getByText(/Step 2 of 6: Approved by bob/),
		).toBeInTheDocument();
		expect(listForHost).toHaveBeenCalledWith(HOST_ID, 50);
	});

	it("marks a failed run's install step failed and skips the rest", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "failed",
			error_message: "dpkg was interrupted",
			reboot_policy: "if_required",
		});
		renderPage();
		await screen.findByRole("heading", { name: "Progress" });
		const items = verticalSteps();
		expect(items.map((li) => li.getAttribute("data-state"))).toEqual([
			PHASE.DONE,
			PHASE.DONE,
			PHASE.DONE,
			PHASE.FAILED,
			PHASE.SKIPPED,
			PHASE.SKIPPED,
		]);
		expect(listForHost).not.toHaveBeenCalled();
	});
});
