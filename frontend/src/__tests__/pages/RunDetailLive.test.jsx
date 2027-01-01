import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import {
	afterEach,
	beforeAll,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vitest";

const RUN_ID = "8d0ebe43-3e62-4331-b099-0ad486e1e08a";
const SKIP_LINE =
	"PATCHMON: skipped Keynote: update via the App Store (mas not installed or not signed in)";

const baseRun = {
	id: RUN_ID,
	host_id: "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d",
	patch_type: "patch_package",
	package_name: null,
	package_names: ["Keynote"],
	dry_run: false,
	packages_affected: null,
	validation_run_id: "33cf790a-aac6-4b8a-aaec-95292fce48e6",
	policy_snapshot: { patch_delay_type: "immediate" },
	macos_scope: null,
	windows_scope: null,
	error_message: null,
	items: null,
	hosts: {
		id: "a91135ca-f016-4852-b0b3-6b5a4bf5fa0d",
		friendly_name: "mac",
		os_type: "macOS",
	},
};

const getRunById = vi.fn();

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: {
		getRunById: (...args) => getRunById(...args),
		approveRun: vi.fn(),
		retryValidation: vi.fn(),
		stopRun: vi.fn(),
	},
	buildRunStreamURL: () => "ws://test/stream",
}));

const getAllPackages = vi.fn();

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	packagesAPI: { getAll: (...args) => getAllPackages(...args) },
}));

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

class FakeSocket {
	static instances = [];
	constructor() {
		FakeSocket.instances.push(this);
		setTimeout(() => this.onopen?.(), 0);
	}
	send() {}
	close() {
		this.onclose?.();
	}
	emit(msg) {
		this.onmessage?.({ data: JSON.stringify(msg) });
	}
}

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

describe("RunDetail live to completed", () => {
	beforeEach(() => {
		FakeSocket.instances = [];
		vi.stubGlobal("WebSocket", FakeSocket);
		getAllPackages.mockResolvedValue({
			data: {
				packages: [
					{
						name: "Keynote",
						packageHosts: [
							{
								hostId: baseRun.host_id,
								osType: "macOS",
								category: "app-store",
								homepage: "https://apps.apple.com/app/id409183694",
							},
						],
					},
				],
			},
		});
	});
	beforeAll(async () => {
		await import("../../ee/macos/MacSkippedNotice");
	});
	afterEach(() => {
		vi.unstubAllGlobals();
		getRunById.mockReset();
	});

	it.each([
		["no items", null],
		["empty items", []],
		[
			"a sparse item",
			[{ id: "i1", kind: null, identifier: null, title: null, status: null }],
		],
	])(
		"survives the live stream and the switch to completed (%s)",
		async (_label, items) => {
			getRunById.mockResolvedValueOnce({
				...baseRun,
				items,
				status: "running",
				shell_output: null,
			});
			getRunById.mockResolvedValue({
				...baseRun,
				items,
				status: "completed",
				shell_output: `Resolving packages against the current inventory...\n${SKIP_LINE}\n`,
			});
			const errors = vi.spyOn(console, "error").mockImplementation(() => {});
			renderPage();
			await waitFor(() => expect(FakeSocket.instances).toHaveLength(1));
			const ws = FakeSocket.instances[0];
			await act(async () => {
				ws.emit({ type: "snapshot", stage: "running", shell_output: null });
				ws.emit({ type: "chunk", chunk: `${SKIP_LINE}\n` });
				ws.emit({ type: "done", stage: "completed" });
			});
			await waitFor(
				() =>
					expect(
						screen.getByText("Completed with skipped items"),
					).toBeInTheDocument(),
				{ timeout: 5000 },
			);
			expect(
				screen.getByText(
					"update via the App Store (mas not installed or not signed in)",
				),
			).toBeInTheDocument();
			const link = await screen.findByRole("link", {
				name: "View Keynote in the App Store",
			});
			expect(link).toHaveAttribute(
				"href",
				"https://apps.apple.com/app/id409183694",
			);
			expect(link).toHaveAttribute("rel", "noopener noreferrer");
			expect(errors).not.toHaveBeenCalled();
			errors.mockRestore();
		},
	);

	it("keeps the live view while a stopped run waits for the package manager", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "cancelled",
			stopping: true,
			started_at: "2026-12-26T12:00:00Z",
			shell_output: "Setting up foo",
		});
		renderPage();
		await waitFor(() => expect(FakeSocket.instances).toHaveLength(1));
		const ws = FakeSocket.instances[0];
		await act(async () => {
			await new Promise((r) => setTimeout(r, 5));
			ws.emit({ type: "snapshot", shell_output: "Setting up foo\n" });
			ws.emit({
				type: "chunk",
				chunk: "[patchmon] Waiting for foo.postinst (PID 12)\n",
			});
		});
		expect(await screen.findByText(/foo\.postinst \(PID 12\)/)).toBeVisible();
		expect(screen.getByText("Live")).toBeVisible();
		expect(screen.getByText("Stopping")).toBeVisible();

		getRunById.mockResolvedValue({
			...baseRun,
			status: "cancelled",
			stopping: false,
			started_at: "2026-12-26T12:00:00Z",
			shell_output: "The whole output",
		});
		await act(async () => {
			ws.emit({ type: "done", stage: "cancelled" });
		});
		expect(await screen.findByText(/The whole output/)).toBeVisible();
		expect(screen.queryByText("Live")).toBeNull();
		expect(FakeSocket.instances).toHaveLength(1);
	});

	it("says what a finished Patch all left on the host", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			patch_type: "patch_all",
			status: "completed",
			shell_output: "The whole output",
			patch_all_left_out: { driver: 1 },
		});
		renderPage();
		expect(
			await screen.findByText(
				"Not part of Patch all, waiting on this host now",
			),
		).toBeInTheDocument();
		expect(screen.getByTestId("patch-all-left-out")).toHaveTextContent(
			"1 driver update isn't included. Choose it with Patch selected.",
		);
	});

	it("does not name the policy's delay for a run that was started at once", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "completed",
			started_at: "2026-12-26T12:00:00Z",
			policy_name: "Weekly",
			policy_snapshot: {
				patch_delay_type: "delayed",
				delay_minutes: 6,
				started_at_once: true,
			},
			shell_output: "Done",
		});
		renderPage();
		expect(await screen.findByText(/^Started immediately/)).toBeVisible();
		expect(screen.queryByText(/Delayed by/)).toBeNull();
	});

	it("says that a waiting run is set to start immediately", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "queued",
			started_at: null,
			policy_name: "Weekly",
			policy_snapshot: { patch_delay_type: "delayed", started_at_once: true },
		});
		renderPage();
		expect(await screen.findByText(/^Set to start immediately/)).toBeVisible();
		expect(screen.queryByText(/^Started immediately/)).toBeNull();
	});

	it("says that a dry run starts immediately under a policy with a delay", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			dry_run: true,
			status: "validated",
			validation_run_id: null,
			policy_name: "Weekly",
			policy_snapshot: { patch_delay_type: "delayed", delay_minutes: 6 },
			shell_output: "Done",
		});
		renderPage();
		expect(
			await screen.findByText("A dry run starts immediately"),
		).toBeVisible();
		expect(screen.queryByText(/Delayed by/)).toBeNull();
	});

	it("gives the reason of a cancelled run once", async () => {
		const reason = 'Stopped by API credential "Automation"';
		getRunById.mockResolvedValue({
			...baseRun,
			status: "cancelled",
			stopping: false,
			error_message: reason,
			failure: { cause: "cancelled", evidence: reason },
		});
		renderPage();
		expect(await screen.findAllByText(reason)).toHaveLength(1);
		expect(screen.getByText("Run cancelled")).toBeVisible();
		expect(screen.queryByText("Likely cause")).toBeNull();
	});

	it("opens no live view for a run that was stopped and has ended", async () => {
		getRunById.mockResolvedValue({
			...baseRun,
			status: "cancelled",
			stopping: false,
			shell_output: "The whole output",
		});
		renderPage();
		expect(await screen.findByText(/The whole output/)).toBeVisible();
		expect(FakeSocket.instances).toHaveLength(0);
	});
});
