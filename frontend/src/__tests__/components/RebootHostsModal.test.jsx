import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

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

import RebootHostsModal from "../../components/reboot/RebootHostsModal";
import {
	REBOOT_POLICY_DISABLED_MESSAGE,
	rebootAPI,
} from "../../utils/rebootApi";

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

describe("RebootHostsModal", () => {
	beforeEach(() => vi.clearAllMocks());

	it("sends a single reboot with the chosen delay and closes", async () => {
		rebootAPI.rebootHost.mockResolvedValue({ reboot: { id: "r1" } });
		const { onClose, onDone } = renderModal([
			{ id: "h1", friendly_name: "alpha" },
		]);
		expect(screen.queryByLabelText("Seconds between hosts")).toBeNull();
		fireEvent.change(screen.getByLabelText("When"), {
			target: { value: "300" },
		});
		await click(screen.getByRole("button", { name: "Reboot" }));
		await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
		expect(rebootAPI.rebootHost).toHaveBeenCalledWith("h1", {
			delay_seconds: 300,
		});
		expect(onDone).toHaveBeenCalledWith({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [],
		});
		expect(toast.success).toHaveBeenCalled();
	});

	it("explains a policy refusal and stays open", async () => {
		rebootAPI.rebootHost.mockRejectedValue({
			response: { status: 422, data: { code: "reboot_not_permitted" } },
		});
		const { onClose } = renderModal([{ id: "h1", friendly_name: "alpha" }]);
		await click(screen.getByRole("button", { name: "Reboot" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			REBOOT_POLICY_DISABLED_MESSAGE,
		);
		expect(onClose).not.toHaveBeenCalled();
	});

	it("lists skipped hosts with their reasons after a bulk reboot", async () => {
		rebootAPI.bulkReboot.mockResolvedValue({
			created: [{ host_id: "h1", reboot_id: "r1" }],
			skipped: [{ host_id: "h2", reason: "A patch run is active" }],
		});
		const { onClose } = renderModal([
			{ id: "h1", friendly_name: "alpha" },
			{ id: "h2", friendly_name: "bravo" },
		]);
		fireEvent.change(screen.getByLabelText("Seconds between hosts"), {
			target: { value: "30" },
		});
		await click(screen.getByRole("button", { name: "Reboot 2 hosts" }));
		expect(
			await screen.findByText("A patch run is active"),
		).toBeInTheDocument();
		expect(screen.getByText("bravo")).toBeInTheDocument();
		expect(rebootAPI.bulkReboot).toHaveBeenCalledWith(["h1", "h2"], {
			delay_seconds: 0,
			stagger_seconds: 30,
		});
		expect(toast.warning).toHaveBeenCalled();
		await click(screen.getByRole("button", { name: "Done" }));
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("closes on Escape", async () => {
		const { onClose } = renderModal([{ id: "h1" }]);
		await act(async () => {
			fireEvent.keyDown(document, { key: "Escape" });
		});
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("counts hosts that will be skipped and blocks a batch of only those", () => {
		renderModal([
			{ id: "h1", agent_permissions: null },
			{ id: "h2", agent_permissions: { allow_reboot: false } },
		]);
		expect(screen.getByText("2 hosts will be skipped:")).toBeInTheDocument();
		expect(screen.getByText(/disabled in policy.yaml/)).toBeInTheDocument();
		expect(screen.getByText(/agent too old/)).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Reboot 2 hosts" }),
		).toBeDisabled();
	});
});
