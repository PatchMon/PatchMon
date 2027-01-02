import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));

vi.mock("../../utils/rebootApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		rebootAPI: { rebootHost: vi.fn(), bulkReboot: vi.fn() },
	};
});

import RebootHostsModal, {
	scheduledAtError,
} from "../../components/reboot/RebootHostsModal";
import { setGlobalTimezone } from "../../utils/api";
import { toLocalInputValue } from "../../utils/localDateTime";
import { rebootAPI } from "../../utils/rebootApi";

const renderModal = (hosts, props = {}) => {
	const onClose = vi.fn();
	const onDone = vi.fn();
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<RebootHostsModal
				isOpen
				hosts={hosts}
				onClose={onClose}
				onDone={onDone}
				{...props}
			/>
		</QueryClientProvider>,
	);
	return { onClose, onDone };
};

const click = async (el) => {
	await act(async () => {
		fireEvent.click(el);
	});
};

const online = { reboot_available: true, reboot_schedulable: true };

describe("RebootHostsModal, one host", () => {
	beforeEach(() => vi.clearAllMocks());
	afterEach(() => setGlobalTimezone(null));

	it("shows the chosen time in the organisation's zone when it differs", async () => {
		const pick = async () => {
			await click(screen.getByLabelText("At a scheduled time"));
			fireEvent.change(screen.getByLabelText("Scheduled time"), {
				target: {
					value: toLocalInputValue(new Date(Date.now() + 2 * 60 * 60 * 1000)),
				},
			});
		};
		setGlobalTimezone("Pacific/Kiritimati");
		renderModal([{ id: "h1", ...online }]);
		expect(screen.queryByText(/your time\)/)).toBeNull();
		await pick();
		expect(
			screen.getByText(/^Reboot at .+ Kiritimati time \(.+ your time\)\.$/),
		).toBeVisible();
	});

	it("adds nothing when both zones are the same", async () => {
		setGlobalTimezone(Intl.DateTimeFormat().resolvedOptions().timeZone);
		renderModal([{ id: "h1", ...online }]);
		await click(screen.getByLabelText("At a scheduled time"));
		fireEvent.change(screen.getByLabelText("Scheduled time"), {
			target: {
				value: toLocalInputValue(new Date(Date.now() + 2 * 60 * 60 * 1000)),
			},
		});
		expect(screen.queryByText(/your time\)/)).toBeNull();
	});

	it("warns that a Proxmox VE host's guests stop", () => {
		renderModal([
			{ id: "h1", friendly_name: "pve1", os_type: "Proxmox VE", ...online },
		]);
		expect(
			screen.getByText(/stops the virtual machines and containers/),
		).toBeTruthy();
	});

	it("reboots now with a reason and closes", async () => {
		rebootAPI.rebootHost.mockResolvedValue({ reboot: { id: "r1" } });
		const { onClose, onDone } = renderModal([
			{ id: "h1", friendly_name: "alpha", ...online },
		]);
		fireEvent.change(screen.getByLabelText("Reason (optional)"), {
			target: { value: "Kernel update" },
		});
		await click(screen.getByRole("button", { name: "Reboot now" }));
		await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
		expect(rebootAPI.rebootHost).toHaveBeenCalledWith("h1", {
			delay_seconds: 0,
			reason: "Kernel update",
		});
		expect(onDone).toHaveBeenCalledWith({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [],
		});
	});

	it("reboots after the chosen delay", async () => {
		rebootAPI.rebootHost.mockResolvedValue({ reboot: { id: "r1" } });
		renderModal([{ id: "h1", ...online }]);
		await click(screen.getByLabelText("After a delay"));
		fireEvent.change(screen.getByLabelText("Delay"), {
			target: { value: "300" },
		});
		await click(screen.getByRole("button", { name: "Reboot after delay" }));
		expect(rebootAPI.rebootHost).toHaveBeenCalledWith("h1", {
			delay_seconds: 300,
			reason: "",
		});
	});

	it("schedules a reboot at a future time", async () => {
		rebootAPI.rebootHost.mockResolvedValue({ reboot: { id: "r1" } });
		renderModal([{ id: "h1", ...online }]);
		await click(screen.getByLabelText("At a scheduled time"));
		const button = screen.getByRole("button", { name: "Schedule reboot" });
		expect(button).toBeDisabled();
		const when = new Date(Date.now() + 2 * 60 * 60 * 1000);
		fireEvent.change(screen.getByLabelText("Scheduled time"), {
			target: { value: toLocalInputValue(when) },
		});
		await click(button);
		const body = rebootAPI.rebootHost.mock.calls[0][1];
		expect(body.scheduled_at).toMatch(/Z$/);
		expect(body.delay_seconds).toBeUndefined();
	});

	it("offers only a scheduled time for an offline host", () => {
		renderModal([
			{
				id: "h1",
				reboot_available: false,
				reboot_schedulable: true,
				reboot_unavailable_reason: "offline",
				reboot_unavailable_message: "The agent is not connected.",
				reboot_unavailable_fix: "Schedule it for later.",
			},
		]);
		expect(screen.getByLabelText("Now")).toBeDisabled();
		expect(screen.getByLabelText("After a delay")).toBeDisabled();
		expect(screen.getByLabelText("At a scheduled time")).toBeChecked();
		expect(
			screen.getByText(/The agent is not connected\. Schedule it for later\./),
		).toBeInTheDocument();
	});

	it("keeps a picked time when the agent reconnects", () => {
		const offline = {
			id: "h1",
			reboot_available: false,
			reboot_schedulable: true,
			reboot_unavailable_reason: "offline",
		};
		const queryClient = new QueryClient();
		const view = (host) => (
			<QueryClientProvider client={queryClient}>
				<RebootHostsModal isOpen hosts={[host]} onClose={vi.fn()} />
			</QueryClientProvider>
		);
		const { rerender } = render(view(offline));
		rerender(view({ id: "h1", ...online }));
		expect(screen.getByLabelText("At a scheduled time")).toBeChecked();
		expect(screen.getByLabelText("Now")).not.toBeDisabled();
		expect(
			screen.getByRole("button", { name: "Schedule reboot" }),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Reboot now" })).toBeNull();
	});

	it("shows the reason and fix with no action button when reboots are not allowed", () => {
		renderModal([
			{
				id: "h1",
				reboot_available: false,
				reboot_schedulable: false,
				reboot_unavailable_reason: "policy_forbids",
				reboot_unavailable_message:
					"This host's policy.yaml does not allow reboots.",
				reboot_unavailable_fix: "Set allow_reboot: true.",
			},
		]);
		expect(screen.getByRole("alert")).toHaveTextContent(
			"This host's policy.yaml does not allow reboots.",
		);
		expect(screen.getByRole("alert")).toHaveTextContent(
			"Set allow_reboot: true.",
		);
		expect(screen.queryByRole("button", { name: /^Reboot/ })).toBeNull();
		expect(screen.getAllByRole("button", { name: "Close" })).toHaveLength(2);
	});

	it("turns a 422 policy refusal into the policy state", async () => {
		rebootAPI.rebootHost.mockRejectedValue({
			response: {
				status: 422,
				data: {
					code: "reboot_not_permitted",
					reboot_unavailable_reason: "policy_forbids",
				},
			},
		});
		const { onClose } = renderModal([{ id: "h1", ...online }]);
		await click(screen.getByRole("button", { name: "Reboot now" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			/policy\.yaml does not allow reboots/,
		);
		expect(screen.queryByRole("button", { name: "Reboot now" })).toBeNull();
		expect(onClose).not.toHaveBeenCalled();
	});

	it("closes on Escape", async () => {
		const { onClose } = renderModal([{ id: "h1", ...online }]);
		await act(async () => {
			fireEvent.keyDown(document, { key: "Escape" });
		});
		expect(onClose).toHaveBeenCalledTimes(1);
	});
});

describe("RebootHostsModal, several hosts", () => {
	beforeEach(() => vi.clearAllMocks());

	it("sends only the hosts that can reboot and lists the rest", async () => {
		rebootAPI.bulkReboot.mockResolvedValue({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [],
		});
		const { onDone } = renderModal([
			{ id: "h1", friendly_name: "alpha", ...online },
			{
				id: "h2",
				friendly_name: "bravo",
				reboot_available: false,
				reboot_unavailable_reason: "offline",
				reboot_unavailable_message: "Agent offline.",
			},
		]);
		expect(screen.getByText("1 host will be skipped:")).toBeInTheDocument();
		fireEvent.change(screen.getByLabelText("Seconds between hosts"), {
			target: { value: "30" },
		});
		await click(screen.getByRole("button", { name: "Reboot 1 host" }));
		expect(rebootAPI.bulkReboot).toHaveBeenCalledWith(["h1"], {
			delay_seconds: 0,
			stagger_seconds: 30,
			reason: "",
		});
		expect(await screen.findByText("Agent offline.")).toBeInTheDocument();
		expect(onDone).toHaveBeenCalledWith({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [
				{
					host_id: "h2",
					reason: "Agent offline.",
					reboot_unavailable_fix: expect.stringMatching(/Schedule the reboot/),
				},
			],
		});
	});

	it("includes offline hosts when a scheduled time is chosen", async () => {
		rebootAPI.bulkReboot.mockResolvedValue({
			created: [
				{ host_id: "h1", reboot_id: "r1" },
				{ host_id: "h2", reboot_id: "r2" },
			],
			skipped: [],
		});
		renderModal([
			{ id: "h1", friendly_name: "alpha", ...online },
			{
				id: "h2",
				friendly_name: "bravo",
				reboot_available: false,
				reboot_schedulable: true,
				reboot_unavailable_reason: "offline",
			},
			{
				id: "h3",
				friendly_name: "charlie",
				reboot_available: false,
				reboot_schedulable: false,
				reboot_unavailable_reason: "policy_forbids",
			},
		]);
		expect(screen.getByText("2 hosts will be skipped:")).toBeInTheDocument();
		fireEvent.change(screen.getByLabelText("When"), {
			target: { value: "scheduled" },
		});
		expect(screen.getByText("1 host will be skipped:")).toBeInTheDocument();
		const button = screen.getByRole("button", { name: "Schedule 2 hosts" });
		expect(button).toBeDisabled();
		fireEvent.change(screen.getByLabelText("Scheduled time"), {
			target: {
				value: toLocalInputValue(new Date(Date.now() + 3 * 60 * 60 * 1000)),
			},
		});
		await click(button);
		const [ids, body] = rebootAPI.bulkReboot.mock.calls[0];
		expect(ids).toEqual(["h1", "h2"]);
		expect(body.scheduled_at).toMatch(/Z$/);
		expect(body.delay_seconds).toBe(0);
	});

	it("offers a scheduled time when every host is offline", () => {
		renderModal([
			{
				id: "h1",
				reboot_available: false,
				reboot_schedulable: true,
				reboot_unavailable_reason: "offline",
			},
			{
				id: "h2",
				reboot_available: false,
				reboot_schedulable: true,
				reboot_unavailable_reason: "offline",
			},
		]);
		expect(
			screen.getByText(/choosing At a scheduled time/),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Reboot" })).toBeDisabled();
	});

	it("lists skipped hosts the server refused", async () => {
		rebootAPI.bulkReboot.mockResolvedValue({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [
				{
					host_id: "h2",
					reason: "A patch run is active",
					code: "reboot_not_permitted",
					reboot_unavailable_reason: "policy_forbids",
					reboot_unavailable_fix: "Set allow_reboot: true.",
				},
			],
		});
		const { onClose } = renderModal([
			{ id: "h1", friendly_name: "alpha", ...online },
			{ id: "h2", friendly_name: "bravo", ...online },
		]);
		await click(screen.getByRole("button", { name: "Reboot 2 hosts" }));
		expect(
			await screen.findByText("A patch run is active"),
		).toBeInTheDocument();
		expect(toast.warning).toHaveBeenCalled();
		expect(screen.getByText("Set allow_reboot: true.")).toBeInTheDocument();
		await click(screen.getByRole("button", { name: "Done" }));
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("offers no action when no host can reboot", () => {
		renderModal([
			{ id: "h1", agent_permissions: null },
			{ id: "h2", agent_permissions: { allow_reboot: false } },
		]);
		expect(screen.getByText("2 hosts will be skipped:")).toBeInTheDocument();
		expect(
			screen.getByText(/Reboots disabled in policy.yaml/),
		).toBeInTheDocument();
		expect(screen.getByText(/Agent too old/)).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /^Reboot \d/ })).toBeNull();
	});
});

describe("scheduledAtError", () => {
	const now = Date.parse("2026-11-13T12:00:00Z");
	it("needs a time within 30 days in the future", () => {
		expect(scheduledAtError("", now)).toMatch(/Choose/);
		expect(scheduledAtError("2026-11-13T11:00:00Z", now)).toMatch(
			/at least a minute/,
		);
		expect(scheduledAtError("2026-11-13T12:00:30Z", now)).toMatch(
			/at least a minute/,
		);
		expect(scheduledAtError("2026-12-20T12:00:00Z", now)).toMatch(/30 days/);
		expect(scheduledAtError("2026-11-14T12:00:00Z", now)).toBeNull();
	});
});
