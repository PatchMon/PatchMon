import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UserMcpConnectionsModal from "../../../components/mcp/UserMcpConnectionsModal";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
	api: {
		listUserConnections: vi.fn(),
		revokeUserConnection: vi.fn(),
		revokeAllUserConnections: vi.fn(),
	},
}));

vi.mock("../../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../../utils/mcpApi", async () => {
	const actual = await vi.importActual("../../../utils/mcpApi");
	return { ...actual, mcpAPI: mocks.api };
});

const user = { id: "u-7", username: "bob" };

const connection = (id, name) => ({
	id,
	client_id: `c-${id}`,
	client_name: name,
	scopes: ["hosts:read"],
	created_at: "2026-11-01T10:00:00Z",
	expires_at: "2026-12-01T10:00:00Z",
	last_used_at: "2026-11-12T10:00:00Z",
});

const renderModal = (onClose = vi.fn()) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<UserMcpConnectionsModal user={user} onClose={onClose} />
		</QueryClientProvider>,
	);
	return onClose;
};

describe("UserMcpConnectionsModal", () => {
	beforeEach(() => {
		mocks.confirm.mockReset();
		mocks.toast.success.mockReset();
		mocks.toast.error.mockReset();
		for (const fn of Object.values(mocks.api)) fn.mockReset();
	});

	it("loads the user's connections", async () => {
		mocks.api.listUserConnections.mockResolvedValue({
			data: [connection("1", "Claude")],
		});
		renderModal();
		const table = await screen.findByRole("table", {
			name: "Connections for bob",
		});
		expect(within(table).getByText("Claude")).toBeInTheDocument();
		expect(mocks.api.listUserConnections).toHaveBeenCalledWith("u-7");
	});

	it("revokes one connection for that user", async () => {
		mocks.api.listUserConnections.mockResolvedValue({
			data: [connection("1", "Claude")],
		});
		mocks.confirm.mockResolvedValue(true);
		mocks.api.revokeUserConnection.mockResolvedValue({});
		renderModal();
		const table = await screen.findByRole("table", {
			name: "Connections for bob",
		});
		await act(async () => {
			fireEvent.click(
				within(table).getByRole("button", { name: "Revoke Claude" }),
			);
		});
		expect(mocks.api.revokeUserConnection).toHaveBeenCalledWith("u-7", "1");
	});

	it("revokes all after confirmation", async () => {
		mocks.api.listUserConnections.mockResolvedValueOnce({
			data: [connection("1", "Claude"), connection("2", "Cursor")],
		});
		mocks.api.listUserConnections.mockResolvedValue({ data: [] });
		mocks.confirm.mockResolvedValue(true);
		mocks.api.revokeAllUserConnections.mockResolvedValue({
			data: { revoked: 2 },
		});
		renderModal();
		await screen.findByRole("table", { name: "Connections for bob" });
		await act(async () => {
			fireEvent.click(screen.getByRole("button", { name: "Revoke all" }));
		});
		expect(mocks.api.revokeAllUserConnections).toHaveBeenCalledWith("u-7");
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				"Revoked 2 connections for bob",
			),
		);
		expect(
			await screen.findByText("bob has no connected applications"),
		).toBeInTheDocument();
	});

	it("closes on Escape", async () => {
		mocks.api.listUserConnections.mockResolvedValue({ data: [] });
		const onClose = renderModal();
		await screen.findByText("bob has no connected applications");
		fireEvent.keyDown(document, { key: "Escape" });
		expect(onClose).toHaveBeenCalled();
	});
});
