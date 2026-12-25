import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/hypervisorApi", async (importOriginal) => ({
	...(await importOriginal()),
	hypervisorAPI: { verify: vi.fn(), getLink: vi.fn(), confirm: vi.fn() },
}));

import VerifyLink from "../../components/host/VerifyLink";
import { ToastProvider } from "../../contexts/ToastContext";
import { hypervisorAPI } from "../../utils/hypervisorApi";
import { linkedTo } from "../fixtures/hypervisor/link";

const LINK = linkedTo({ can_verify: true, can_confirm: true });
const show = (link = LINK, canManage = true) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ToastProvider>
				<VerifyLink
					hostId="h1"
					hostName="db-01"
					link={link}
					canManage={canManage}
				/>
			</ToastProvider>
		</QueryClientProvider>,
	);
const verify = () =>
	fireEvent.click(screen.getByRole("button", { name: "Verify" }));

beforeEach(() => {
	vi.clearAllMocks();
	vi.useFakeTimers();
	hypervisorAPI.verify.mockResolvedValue({ job_id: "j1" });
});
afterEach(() => vi.useRealTimers());

describe("VerifyLink", () => {
	it("polls every 2 seconds and stops when the link is verified", async () => {
		hypervisorAPI.getLink
			.mockResolvedValueOnce({ ...LINK, verifying: true })
			.mockResolvedValue({ ...LINK, trust: "verified" });
		show();
		verify();
		await act(() => vi.advanceTimersByTimeAsync(10000));
		expect(hypervisorAPI.getLink).toHaveBeenCalledTimes(2);
	});

	it("gives up after a minute and then offers to confirm by hand", async () => {
		hypervisorAPI.getLink.mockResolvedValue({ ...LINK, verifying: true });
		show();
		expect(
			screen.queryByRole("button", { name: "Confirm by hand" }),
		).toBeNull();
		verify();
		await act(() => vi.advanceTimersByTimeAsync(64000));
		expect(screen.getByText(/no answer within a minute/)).toBeVisible();
		expect(
			screen.getByRole("button", { name: "Confirm by hand" }),
		).toBeEnabled();
	});

	it("sends the typed ID for the server to compare", async () => {
		vi.useRealTimers();
		hypervisorAPI.confirm.mockRejectedValue({
			response: { data: { error: "That is not the ID of this guest." } },
		});
		show({ ...LINK, problem_code: "proof_failed" });
		expect(
			screen.getByText(/could not confirm that guest 104 is db-01/),
		).toBeVisible();
		fireEvent.click(screen.getByRole("button", { name: "Confirm by hand" }));
		const submit = screen.getByRole("button", { name: "They are the same" });
		expect(submit).toBeDisabled();
		fireEvent.change(screen.getByLabelText(/Type the VMID/), {
			target: { value: " 105 " },
		});
		fireEvent.click(submit);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"That is not the ID of this guest.",
		);
		expect(hypervisorAPI.confirm).toHaveBeenCalledWith(
			"h1",
			"guest-104",
			"105",
		);
	});

	it("does not suggest confirming by hand when the server refuses it", () => {
		show({ ...LINK, can_confirm: false, problem_code: "proof_failed" });
		expect(screen.getByText(/then verify again\.$/)).toBeVisible();
		expect(screen.queryByText(/by hand/)).toBeNull();
		expect(screen.getByRole("button", { name: "Verify again" })).toBeEnabled();
	});

	it("says who verified it, and offers nothing to those who cannot", () => {
		show({ ...LINK, trust: "verified", verified_by: "person" });
		expect(screen.getByText(/confirmed this link by hand/)).toBeVisible();
		show(LINK, false);
		expect(screen.queryByRole("button")).toBeNull();
		expect(screen.getByText(/Someone who can manage hosts/)).toBeVisible();
	});
});
