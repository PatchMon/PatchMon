import fs from "node:fs";
import path from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ApiTokensTab, {
	API_TOKEN_SCOPES,
} from "../../components/settings/ApiTokensTab";
import { apiTokensAPI } from "../../utils/api";

const toast = { success: vi.fn(), error: vi.fn() };
const confirm = vi.fn();
let granted = [];

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ hasPermission: (p) => granted.includes(p) }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => confirm,
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../utils/api", () => ({
	apiTokensAPI: { list: vi.fn(), create: vi.fn(), revoke: vi.fn() },
}));

const token = {
	id: "t1",
	name: "ansible",
	scopes: ["can_view_hosts"],
	created_at: "2026-01-01T00:00:00Z",
	expires_at: null,
	last_used_at: null,
};

const open = async (tokens = []) => {
	apiTokensAPI.list.mockResolvedValue({ data: tokens });
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<ApiTokensTab />
		</QueryClientProvider>,
	);
	await waitFor(() => expect(screen.queryByText("Loading…")).toBeNull());
};

const fillForm = () => {
	fireEvent.click(screen.getByText("New Token"));
	fireEvent.change(screen.getByLabelText("Token name"), {
		target: { value: " ci " },
	});
	fireEvent.click(screen.getByLabelText("View Hosts"));
};
const submit = () => fireEvent.click(screen.getByText("Create Token"));

describe("ApiTokensTab", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		granted = ["can_view_hosts", "can_manage_settings"];
	});

	it("offers the same scopes as the server", () => {
		const go = fs.readFileSync(
			path.resolve(
				process.cwd(),
				"../server-source-code/internal/middleware/api_token.go",
			),
			"utf8",
		);
		const block = go.match(/var ApiTokenScopes = \[\]string\{([^}]*)\}/)[1];
		expect(API_TOKEN_SCOPES.map(([key]) => key)).toEqual(
			[...block.matchAll(/"(\w+)"/g)].map((m) => m[1]),
		);
	});

	it("lists only grantable scopes the role holds, and needs one", async () => {
		await open();
		fireEvent.click(screen.getByText("New Token"));
		expect(screen.getAllByRole("checkbox")).toHaveLength(1);
		fireEvent.change(screen.getByLabelText("Token name"), {
			target: { value: "ci" },
		});
		expect(screen.getByText("Create Token").disabled).toBe(true);
	});

	it("sends an absolute expiry and shows the token once", async () => {
		apiTokensAPI.create.mockResolvedValue({
			data: { ...token, name: "ci", token: "patchmon_at_secret" },
		});
		await open();
		fillForm();
		fireEvent.change(screen.getByLabelText("Expiry date (optional)"), {
			target: { value: "2099-01-02T03:04" },
		});
		submit();
		const shown = await screen.findByLabelText("ci");
		expect(apiTokensAPI.create).toHaveBeenCalledWith({
			name: "ci",
			scopes: ["can_view_hosts"],
			expires_at: new Date(2099, 0, 2, 3, 4).toISOString(),
		});
		expect(shown.value).toBe("patchmon_at_secret");
		expect(shown.type).toBe("password");
		fireEvent.keyDown(document, { key: "Escape" });
		fireEvent.click(screen.getByText("I've saved the token"));
		expect(screen.queryByDisplayValue("patchmon_at_secret")).toBeNull();
	});

	it("keeps the form open and shows why creation failed", async () => {
		apiTokensAPI.create.mockRejectedValue({
			response: { data: { error: "You have reached the limit" } },
		});
		await open();
		fillForm();
		submit();
		expect((await screen.findByRole("alert")).textContent).toBe(
			"You have reached the limit",
		);
		expect(screen.getByLabelText("Token name").value).toBe(" ci ");
	});

	it("revokes only after confirmation and reports failure", async () => {
		await open([token]);
		confirm.mockResolvedValueOnce(false);
		fireEvent.click(screen.getByLabelText("Revoke ansible"));
		await waitFor(() => expect(confirm).toHaveBeenCalled());
		expect(apiTokensAPI.revoke).not.toHaveBeenCalled();

		confirm.mockResolvedValueOnce(true);
		apiTokensAPI.revoke.mockRejectedValue(new Error("network"));
		fireEvent.click(screen.getByLabelText("Revoke ansible"));
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith("Failed to revoke the token"),
		);
		expect(apiTokensAPI.revoke).toHaveBeenCalledWith("t1");
	});
});
