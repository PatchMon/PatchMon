import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AutoPatchHosts from "../../components/AutoPatchHosts";
import { patchingAPI } from "../../utils/patchingApi";

const toastError = vi.fn();
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ error: toastError }),
}));
vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: { getAutoPatchHosts: vi.fn(), setHostAutoPatch: vi.fn() },
}));

const host = (id, state, allowed) => ({
	id,
	friendly_name: id,
	state,
	allowed,
});
const show = (enabled = true) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<AutoPatchHosts policy={{ id: "p1", auto_patch_enabled: enabled }} />
		</QueryClientProvider>,
	);

beforeEach(() => vi.resetAllMocks());

describe("AutoPatchHosts", () => {
	it("shows what happens to each host", async () => {
		patchingAPI.getAutoPatchHosts.mockResolvedValue([
			host("alpha", "included", true),
			host("beta", "not_allowed", false),
			host("gamma", "unsupported", false),
			host("delta", "excluded", true),
		]);
		show();
		expect((await screen.findByLabelText(/alpha/)).checked).toBe(true);
		expect(screen.getByText("Patched automatically")).toBeTruthy();
		expect(screen.getByLabelText(/beta/).checked).toBe(false);
		expect(screen.getByLabelText(/gamma/).disabled).toBe(true);
		expect(screen.getByText("Excluded from this policy")).toBeTruthy();
	});

	it("does not claim hosts are patched while the schedule is off", async () => {
		patchingAPI.getAutoPatchHosts.mockResolvedValue([
			host("alpha", "included", true),
		]);
		show(false);
		expect(await screen.findByText("Allowed")).toBeTruthy();
		expect(screen.getByText(/Off for this policy/)).toBeTruthy();
	});

	it("saves a tick and reloads", async () => {
		patchingAPI.getAutoPatchHosts
			.mockResolvedValueOnce([host("beta", "not_allowed", false)])
			.mockResolvedValue([host("beta", "included", true)]);
		patchingAPI.setHostAutoPatch.mockResolvedValue({ enabled: true });
		show();
		fireEvent.click(await screen.findByLabelText(/beta/));
		await waitFor(() =>
			expect(screen.getByLabelText(/beta/).checked).toBe(true),
		);
		expect(patchingAPI.setHostAutoPatch).toHaveBeenCalledWith("beta", true);
	});

	it("reports a tick that could not be saved and leaves it off", async () => {
		patchingAPI.getAutoPatchHosts.mockResolvedValue([
			host("beta", "not_allowed", false),
		]);
		patchingAPI.setHostAutoPatch.mockRejectedValue(new Error("no access"));
		show();
		fireEvent.click(await screen.findByLabelText(/beta/));
		await waitFor(() => expect(toastError).toHaveBeenCalledWith("no access"));
		expect(screen.getByLabelText(/beta/).checked).toBe(false);
	});

	it("says so when the hosts cannot be loaded", async () => {
		patchingAPI.getAutoPatchHosts.mockRejectedValue(new Error("down"));
		show();
		expect(await screen.findByText(/Could not load/)).toBeTruthy();
	});
});
