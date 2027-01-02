import {
	QueryClient,
	QueryClientProvider,
	useQuery,
} from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/hypervisorApi", async (importOriginal) => {
	const actual = await importOriginal();
	Object.assign(actual.hypervisorAPI, {
		verify: vi.fn(),
		getLink: vi.fn(),
		confirm: vi.fn(),
	});
	return actual;
});

import VerifyLink from "../../components/host/VerifyLink";
import { ToastProvider } from "../../contexts/ToastContext";
import {
	hypervisorAPI,
	hypervisorKeys,
	hypervisorLinkQuery,
} from "../../utils/hypervisorApi";
import { linkedTo } from "../fixtures/hypervisor/link";

const LINK = linkedTo({ can_verify: true, can_confirm: true });
const PROVEN = { trust: "verified", verified_by: "proof", verifying: false };
let link;

const Card = ({ canManage }) => {
	const { data } = useQuery(hypervisorLinkQuery("h1"));
	return data ? (
		<VerifyLink
			hostId="h1"
			hostName="db-01"
			link={data}
			canManage={canManage}
		/>
	) : null;
};
const show = (first = LINK, canManage = true) => {
	link = first;
	const client = new QueryClient();
	client.setQueryData(hypervisorKeys.link("h1"), first);
	return render(
		<QueryClientProvider client={client}>
			<ToastProvider>
				<Card canManage={canManage} />
			</ToastProvider>
		</QueryClientProvider>,
	);
};
const verify = async () => {
	fireEvent.click(screen.getByRole("button", { name: "Verify" }));
	await act(() => vi.advanceTimersByTimeAsync(0));
};
const seconds = (n) => act(() => vi.advanceTimersByTimeAsync(n * 1000));
const calls = () => hypervisorAPI.getLink.mock.calls.length;
const refuse = (code) =>
	hypervisorAPI.verify.mockRejectedValue({
		response: { status: 409, data: { code, error: "Server text" } },
	});

beforeEach(() => {
	vi.clearAllMocks();
	vi.useFakeTimers();
	hypervisorAPI.verify.mockResolvedValue({ job_id: "j1" });
	hypervisorAPI.getLink.mockImplementation(() => Promise.resolve(link));
});
afterEach(() => vi.useRealTimers());

describe("VerifyLink", () => {
	it("asks every 2 seconds and stops when the link is verified", async () => {
		show();
		link = { ...LINK, verifying: true };
		await verify();
		await seconds(5);
		expect(calls()).toBeGreaterThanOrEqual(2);
		link = { ...LINK, ...PROVEN };
		await seconds(3);
		expect(screen.getByText("Verified.")).toBeVisible();
		await seconds(5);
		const settled = calls();
		await seconds(60);
		expect(calls()).toBe(settled);
	});

	it("keeps asking after a minute, says so, and shows a late answer", async () => {
		show();
		link = { ...LINK, verifying: true };
		await verify();
		await seconds(30);
		expect(screen.getByText(/This can take up to a minute/)).toBeVisible();
		await seconds(100);
		expect(
			screen.getByText("No answer yet. PatchMon is still checking."),
		).toBeVisible();
		link = { ...LINK, ...PROVEN };
		await seconds(3);
		expect(screen.getByText("Verified.")).toBeVisible();
	});

	it("says when the answer could not be asked for, and goes on", async () => {
		show({ ...LINK, verifying: true });
		hypervisorAPI.getLink.mockImplementation(() =>
			Promise.reject({ response: { status: 503, data: {} } }),
		);
		await seconds(40);
		expect(screen.getByText(/Could not refresh the answer/)).toBeVisible();
		link = { ...LINK, ...PROVEN };
		hypervisorAPI.getLink.mockImplementation(() => Promise.resolve(link));
		await seconds(5);
		expect(screen.getByText("Verified.")).toBeVisible();
	});

	it("follows a check that was already running when the page was opened", async () => {
		show({ ...LINK, verifying: true });
		link = { ...LINK, verifying: false, problem_code: "proof_failed" };
		await seconds(3);
		expect(
			screen.getByText(/could not confirm that guest 104 is db-01/),
		).toBeVisible();
		expect(screen.getByRole("button", { name: "Verify again" })).toBeEnabled();
		expect(
			screen.getByRole("button", { name: "Confirm by hand" }),
		).toBeEnabled();
	});

	const REASONS = [
		["host_agent_too_old", /The agent on db-01 is too old to prove the link\./],
		[
			"guest_offline",
			/The agent on db-01 is offline, so PatchMon cannot check the link\./,
		],
		["node_offline", /The agent on pve1 is offline\./],
	];
	it.each(REASONS)(
		"gives the reason when the request is refused: %s",
		async (code, text) => {
			refuse(code);
			show();
			await verify();
			expect(screen.getByText(text)).toBeVisible();
			expect(screen.queryByText(/could not confirm/)).toBeNull();
			expect(
				screen.getByRole("button", { name: "Verify again" }),
			).toBeEnabled();
			await seconds(10);
			expect(calls()).toBeLessThanOrEqual(1);
		},
	);

	it.each([
		REASONS[0],
		REASONS[1],
		[
			"node_offline",
			/The agent on pve1 or on db-01 went offline, so PatchMon could not check the link\./,
		],
		[
			"node_no_answer",
			/pve1 did not answer in time, so PatchMon could not check the link\./,
		],
		["check_failed", /pve1 ran into an error and could not check the link\./],
		["provider_busy", /pve1 was busy with other tasks for too long/],
	])("gives the reason when it comes with the link: %s", (code, text) => {
		const { container } = show({ ...LINK, problem_code: code });
		expect(screen.getByText(text)).toBeVisible();
		expect(container.textContent).not.toMatch(
			/start a snapshot|another snapshot/,
		);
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
