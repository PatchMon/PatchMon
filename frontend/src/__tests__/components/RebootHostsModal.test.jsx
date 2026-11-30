import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import RebootHostsModal from "../../components/host/RebootHostsModal";
import { adminHostsAPI } from "../../utils/api";

vi.mock("../../utils/api", () => ({
	adminHostsAPI: { bulkRebootHosts: vi.fn() },
}));

const tree = (props) => (
	<QueryClientProvider client={client}>
		<RebootHostsModal
			hosts={[{ id: "a", friendly_name: "alpha" }]}
			onClose={() => {}}
			{...props}
		/>
	</QueryClientProvider>
);
let client;
const submit = () =>
	fireEvent.click(screen.getByRole("button", { name: /^Reboot \d/ }));

beforeEach(() => {
	client = new QueryClient();
	vi.clearAllMocks();
});

describe("RebootHostsModal", () => {
	it("sends every target and shows each host's result", async () => {
		adminHostsAPI.bulkRebootHosts.mockResolvedValue({
			data: {
				message: "Restart scheduled on 1 of 2 host(s)",
				results: [
					{ host_id: "a", name: "alpha", code: "scheduled", message: "Ok" },
					{ host_id: "b", name: "beta", code: "no_response", message: "Old" },
				],
			},
		});
		render(tree({ otherIds: ["b"], skipped: 1 }));
		expect(screen.getByText(/1 host skipped/)).toBeTruthy();
		fireEvent.change(screen.getByLabelText(/Delay/), {
			target: { value: "15" },
		});
		fireEvent.change(screen.getByLabelText(/Reason/), {
			target: { value: " kernel " },
		});
		submit();
		expect(await screen.findByText("Old")).toBeTruthy();
		expect(adminHostsAPI.bulkRebootHosts).toHaveBeenCalledWith(["a", "b"], {
			delayMinutes: 15,
			reason: "kernel",
		});
	});

	it.each(["", "0", "61", "1.5"])("refuses a delay of %j", (value) => {
		render(tree());
		fireEvent.change(screen.getByLabelText(/Delay/), { target: { value } });
		submit();
		expect(screen.getByRole("button", { name: /^Reboot \d/ }).disabled).toBe(
			true,
		);
		expect(adminHostsAPI.bulkRebootHosts).not.toHaveBeenCalled();
	});

	it("keeps the confirmed hosts when the list changes behind it", () => {
		const { rerender } = render(tree());
		rerender(tree({ hosts: [{ id: "z", friendly_name: "zeta" }] }));
		expect(screen.getByText("alpha")).toBeTruthy();
		expect(screen.queryByText("zeta")).toBeNull();
	});

	it("says a lost answer may still mean a restart", async () => {
		adminHostsAPI.bulkRebootHosts.mockRejectedValue(new Error("timeout"));
		render(tree());
		submit();
		expect((await screen.findByRole("alert")).textContent).toMatch(
			/may still reboot/,
		);
	});
});
