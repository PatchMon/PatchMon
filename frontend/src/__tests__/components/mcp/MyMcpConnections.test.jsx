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
import MyMcpConnections from "../../../components/mcp/MyMcpConnections";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
	api: {
		listConnections: vi.fn(),
		revokeConnection: vi.fn(),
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

const connection = (id, name, scopes = ["hosts:read"]) => ({
	id,
	client_id: `client-${id}`,
	client_name: name,
	scopes,
	created_at: "2026-11-01T10:00:00Z",
	expires_at: "2026-12-01T10:00:00Z",
	last_used_at: null,
});

const renderList = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<MyMcpConnections />
		</QueryClientProvider>,
	);
	return queryClient;
};

const desktopTable = () =>
	screen.getByRole("table", { name: "Connected applications" });

describe("MyMcpConnections", () => {
	beforeEach(() => {
		mocks.confirm.mockReset();
		mocks.toast.success.mockReset();
		mocks.toast.error.mockReset();
		mocks.api.listConnections.mockReset();
		mocks.api.revokeConnection.mockReset();
	});

	it("lists connections with permissions in plain words", async () => {
		mocks.api.listConnections.mockResolvedValue({
			data: [connection("1", "Claude", ["hosts:read", "patching:write"])],
		});
		renderList();
		const table = await screen.findByRole("table", {
			name: "Connected applications",
		});
		expect(within(table).getByText("Claude")).toBeInTheDocument();
		expect(within(table).getByText("View hosts")).toBeInTheDocument();
		expect(within(table).getByText("Run patches")).toBeInTheDocument();
		expect(within(table).getByText("Never")).toBeInTheDocument();
	});

	it("shows an empty state", async () => {
		mocks.api.listConnections.mockResolvedValue({ data: [] });
		renderList();
		expect(
			await screen.findByText("No connected applications"),
		).toBeInTheDocument();
	});

	it("does nothing when the revoke is not confirmed", async () => {
		mocks.api.listConnections.mockResolvedValue({
			data: [connection("1", "Claude")],
		});
		mocks.confirm.mockResolvedValue(false);
		renderList();
		await screen.findByRole("table", { name: "Connected applications" });
		await act(async () => {
			fireEvent.click(
				within(desktopTable()).getByRole("button", { name: "Revoke Claude" }),
			);
		});
		expect(mocks.confirm).toHaveBeenCalledTimes(1);
		expect(mocks.api.revokeConnection).not.toHaveBeenCalled();
	});

	it("removes the row before the server answers", async () => {
		mocks.api.listConnections.mockResolvedValueOnce({
			data: [connection("1", "Claude"), connection("2", "Cursor")],
		});
		mocks.confirm.mockResolvedValue(true);
		let resolve;
		mocks.api.revokeConnection.mockReturnValue(
			new Promise((r) => {
				resolve = r;
			}),
		);
		renderList();
		await screen.findByRole("table", { name: "Connected applications" });
		mocks.api.listConnections.mockResolvedValue({
			data: [connection("2", "Cursor")],
		});

		await act(async () => {
			fireEvent.click(
				within(desktopTable()).getByRole("button", { name: "Revoke Claude" }),
			);
		});
		await waitFor(() =>
			expect(within(desktopTable()).queryByText("Claude")).toBeNull(),
		);
		expect(mocks.api.revokeConnection).toHaveBeenCalledWith("1");
		expect(within(desktopTable()).getByText("Cursor")).toBeInTheDocument();

		await act(async () => resolve({}));
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				"Revoked access for Claude",
			),
		);
	});

	it("puts the row back when the revoke fails", async () => {
		mocks.api.listConnections.mockResolvedValue({
			data: [connection("1", "Claude")],
		});
		mocks.confirm.mockResolvedValue(true);
		mocks.api.revokeConnection.mockRejectedValue({
			response: { status: 500, data: { error: "boom" } },
		});
		renderList();
		await screen.findByRole("table", { name: "Connected applications" });
		await act(async () => {
			fireEvent.click(
				within(desktopTable()).getByRole("button", { name: "Revoke Claude" }),
			);
		});
		await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledWith("boom"));
		expect(within(desktopTable()).getByText("Claude")).toBeInTheDocument();
	});
});
