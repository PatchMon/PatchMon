import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));

vi.mock("../../utils/rebootApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		rebootAPI: {
			getHistory: vi.fn().mockResolvedValue([
				{ id: "r1", status: "queued", source: "manual" },
				{ id: "r2", status: "sent", source: "manual" },
				{ id: "r3", status: "rebooting", source: "manual" },
				{ id: "r4", status: "completed", source: "patch_run" },
			]),
			cancel: vi.fn(),
		},
	};
});

import RebootHistory from "../../components/reboot/RebootHistory";
import { rebootAPI } from "../../utils/rebootApi";

const renderHistory = (canReboot) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<RebootHistory hostId="h1" canReboot={canReboot} />
		</QueryClientProvider>,
	);

describe("RebootHistory", () => {
	it("offers Cancel for queued, sent and rebooting reboots only", async () => {
		renderHistory(true);
		await screen.findAllByText("Rebooting");
		expect(
			screen.getAllByRole("button", { name: "Cancel reboot" }),
		).toHaveLength(6);
	});

	it("hides Cancel without the permission", async () => {
		renderHistory(false);
		await screen.findAllByText("Rebooting");
		expect(screen.queryByRole("button", { name: "Cancel reboot" })).toBeNull();
	});

	it.each([
		[{ cancel_requested: true }, "Cancel requested"],
		[{}, "Reboot cancelled"],
	])("reports %o as %s", async (response, message) => {
		toast.success.mockClear();
		rebootAPI.cancel.mockResolvedValueOnce(response);
		renderHistory(true);
		await screen.findAllByText("Rebooting");
		await act(async () => {
			fireEvent.click(
				screen.getAllByRole("button", { name: "Cancel reboot" })[0],
			);
		});
		expect(toast.success).toHaveBeenCalledWith(message);
	});
});
