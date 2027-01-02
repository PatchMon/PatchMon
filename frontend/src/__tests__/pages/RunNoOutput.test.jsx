import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PatchingRunOutput from "../../pages/hostdetail/PatchingRunOutput";
import RunDetail from "../../pages/patching/RunDetail";

const getRunById = vi.fn();

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: { getRunById: (...args) => getRunById(...args) },
	buildRunStreamURL: () => "ws://test/stream",
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

const NONE = "(There was no output)";
const NOT_YET = "(No output yet)";

const show = (page) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={["/patching/runs/r1"]}>
				<Routes>
					<Route path="/patching/runs/:id" element={page} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);

describe.each([
	["run page", () => <RunDetail />],
	["host page", () => <PatchingRunOutput runId="r1" />],
])("A run without output on the %s", (_name, page) => {
	beforeEach(() => {
		vi.stubGlobal(
			"WebSocket",
			class {
				send() {}
				close() {}
			},
		);
	});

	it.each([
		["failed", false, NONE],
		["completed", false, NONE],
		["cancelled", false, NONE],
		["cancelled", true, NOT_YET],
		["queued", false, NOT_YET],
		["running", false, NOT_YET],
		["agent_disconnected", false, NOT_YET],
	])("%s, stopping %s: %s", async (status, stopping, text) => {
		getRunById.mockResolvedValue({
			id: "r1",
			host_id: "h1",
			patch_type: "patch_all",
			status,
			stopping,
			shell_output: "",
			hosts: { id: "h1", friendly_name: "db-01", os_type: "debian" },
		});
		show(page());
		expect(await screen.findByText(text)).toBeInTheDocument();
	});
});
