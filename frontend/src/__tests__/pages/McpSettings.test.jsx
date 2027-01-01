import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import McpSettings from "../../pages/settings/McpSettings";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	settings: {},
	tenant: null,
	toast: { success: vi.fn(), error: vi.fn() },
	api: {
		getStatus: vi.fn(),
		getSettings: vi.fn(),
		updateSettings: vi.fn(),
		listClients: vi.fn(),
		createClient: vi.fn(),
		setClientEnabled: vi.fn(),
		getActivity: vi.fn(),
	},
}));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false, reduceMotion: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: mocks.settings }),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageLicense: () => true, tenant: mocks.tenant }),
}));
vi.mock("../../utils/mcpApi", async () => {
	const actual = await vi.importActual("../../utils/mcpApi");
	return {
		...actual,
		mcpAPI: mocks.api,
		fetchMcpStatus: () =>
			mocks.api
				.getStatus()
				.then((res) => res.data)
				.catch((err) => {
					if (err?.response?.status === 404) return actual.MCP_NOT_CONFIGURED;
					throw err;
				}),
	};
});

const STATUS = {
	configured: true,
	licensed: true,
	enabled: true,
	patching_write_enabled: false,
	mcp_url: "https://pm.example/mcp",
};

const renderPage = (tab) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter
				initialEntries={[`/settings/mcp${tab ? `?tab=${tab}` : ""}`]}
			>
				<McpSettings />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("McpSettings", () => {
	beforeEach(() => {
		mocks.settings = {};
		mocks.tenant = null;
		for (const fn of Object.values(mocks.api)) fn.mockReset();
		mocks.confirm.mockReset();
		mocks.toast.success.mockReset();
		mocks.toast.error.mockReset();
		mocks.api.getStatus.mockResolvedValue({ data: STATUS });
		mocks.api.getSettings.mockResolvedValue({
			data: { enabled: true, patching_write_enabled: false, licensed: true },
		});
		mocks.api.getActivity.mockResolvedValue({ data: { audit: [] } });
	});

	it.each([
		["whoever runs the server", {}, null, "let the server reach that address"],
		["a hosted instance", { admin_mode: true }, null, "contact support"],
		["a workspace", {}, { workspace: true }, "ask your provider"],
	])(
		"says when a client's metadata could not be fetched, for %s",
		async (_name, settings, tenant, advice) => {
			mocks.settings = settings;
			mocks.tenant = tenant;
			mocks.api.getActivity.mockResolvedValue({
				data: {
					audit: [
						{
							at: new Date().toISOString(),
							client_id: "https://claude.ai/oauth/client",
							event: "client_metadata_unreachable",
							detail: "DNS lookup failed",
						},
					],
				},
			});
			renderPage();
			expect(
				await screen.findByText(
					"PatchMon could not check an application that tried to connect",
				),
			).toBeInTheDocument();
			expect(
				screen.getByText(/https:\/\/claude\.ai\/oauth\/client/),
			).toHaveTextContent(
				new RegExp(`DNS lookup failed.*Clients tab.*${advice}`),
			);
			expect(screen.queryByRole("link")).toBeNull();
		},
	);

	it("explains how to set it up when the server has no MCP config", async () => {
		mocks.api.getStatus.mockRejectedValue({ response: { status: 404 } });
		renderPage();
		expect(
			await screen.findByText(
				"AI assistant access is not set up on this server",
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("switch")).toBeNull();
		expect(mocks.api.getSettings).not.toHaveBeenCalled();
	});

	it("shows the URL and Claude Code command", async () => {
		renderPage();
		expect(
			await screen.findByText("https://pm.example/mcp"),
		).toBeInTheDocument();
		expect(
			screen.getByText(
				"claude mcp add --transport http patchmon https://pm.example/mcp",
			),
		).toBeInTheDocument();
		expect(
			screen.getByText(/If this server cannot reach claude\.ai/),
		).toBeInTheDocument();
		expect(
			screen.queryByText("Your licence does not include AI assistant access"),
		).toBeNull();
		expect(
			screen.queryByText(
				"PatchMon could not check an application that tried to connect",
			),
		).toBeNull();
	});

	it("shows a licence notice when unlicensed", async () => {
		mocks.api.getStatus.mockResolvedValue({
			data: { ...STATUS, licensed: false },
		});
		renderPage();
		expect(
			await screen.findByText(
				"Your licence does not include AI assistant access",
			),
		).toBeInTheDocument();
		expect(screen.getByRole("link", { name: "View licence" })).toHaveAttribute(
			"href",
			"/settings/licence",
		);
	});

	it("flips the patching toggle at once and sends both settings", async () => {
		renderPage();
		const toggle = await screen.findByRole("switch", {
			name: "Allow patching from AI assistants",
		});
		expect(toggle).toHaveAttribute("aria-checked", "false");
		let resolve;
		mocks.api.updateSettings.mockReturnValue(
			new Promise((r) => {
				resolve = r;
			}),
		);
		await act(async () => {
			fireEvent.click(toggle);
		});
		await waitFor(() => expect(toggle).toHaveAttribute("aria-checked", "true"));
		expect(mocks.api.updateSettings).toHaveBeenCalledWith({
			enabled: true,
			patching_write_enabled: true,
		});
		mocks.api.getSettings.mockResolvedValue({
			data: { enabled: true, patching_write_enabled: true, licensed: true },
		});
		await act(async () =>
			resolve({
				data: { enabled: true, patching_write_enabled: true, licensed: true },
			}),
		);
		await waitFor(() => expect(mocks.api.getSettings).toHaveBeenCalledTimes(2));
		expect(toggle).toHaveAttribute("aria-checked", "true");
	});

	it("rolls the toggle back when saving fails", async () => {
		mocks.api.updateSettings.mockRejectedValue({
			response: { status: 500, data: { error: "nope" } },
		});
		renderPage();
		const toggle = await screen.findByRole("switch", {
			name: "Allow AI assistants",
		});
		await act(async () => {
			fireEvent.click(toggle);
		});
		await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledWith("nope"));
		expect(toggle).toHaveAttribute("aria-checked", "true");
	});

	describe("clients", () => {
		beforeEach(() => {
			mocks.api.listClients.mockResolvedValue({
				data: [
					{
						id: "env-client",
						name: "Env client",
						redirect_uris: ["https://a.example/cb"],
						enabled: true,
						source: "environment",
						created_at: null,
					},
					{
						id: "db-client",
						name: "Db client",
						redirect_uris: ["https://b.example/cb"],
						enabled: true,
						source: "database",
						created_at: "2026-11-01T00:00:00Z",
					},
				],
			});
		});

		const table = () =>
			screen.getByRole("table", { name: "AI assistant clients" });

		it("keeps environment clients read-only", async () => {
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			expect(
				within(table()).getByRole("switch", {
					name: "Env client is managed in the server environment",
				}),
			).toBeDisabled();
			expect(
				within(table()).getByRole("switch", { name: "Enable Db client" }),
			).not.toBeDisabled();
		});

		it("confirms before disabling and warns that connections are revoked", async () => {
			mocks.confirm.mockResolvedValue(false);
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			await act(async () => {
				fireEvent.click(
					within(table()).getByRole("switch", { name: "Enable Db client" }),
				);
			});
			expect(mocks.confirm).toHaveBeenCalledWith(
				expect.objectContaining({
					warning: expect.stringContaining("revokes every existing connection"),
				}),
			);
			expect(mocks.api.setClientEnabled).not.toHaveBeenCalled();

			mocks.confirm.mockResolvedValue(true);
			mocks.api.setClientEnabled.mockResolvedValue({ data: {} });
			await act(async () => {
				fireEvent.click(
					within(table()).getByRole("switch", { name: "Enable Db client" }),
				);
			});
			expect(mocks.api.setClientEnabled).toHaveBeenCalledWith(
				"db-client",
				false,
			);
		});

		it("validates and registers a client", async () => {
			mocks.api.createClient.mockResolvedValue({
				data: {
					id: "new",
					name: "New client",
					redirect_uris: ["https://new.example/cb", "http://127.0.0.1:3000/cb"],
					enabled: true,
					source: "database",
				},
			});
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			fireEvent.click(screen.getByRole("button", { name: "Register client" }));
			const dialog = screen.getByRole("dialog", { name: "Register client" });
			fireEvent.change(within(dialog).getByLabelText("Application"), {
				target: { value: "other" },
			});
			expect(within(dialog).getByLabelText(/Client ID/)).toHaveValue("");

			fireEvent.change(within(dialog).getByLabelText(/Client ID/), {
				target: { value: "new" },
			});
			fireEvent.change(within(dialog).getByLabelText(/Name/), {
				target: { value: "New client" },
			});
			fireEvent.change(within(dialog).getByLabelText(/Redirect URIs/), {
				target: { value: "not-a-url" },
			});
			const submit = within(dialog).getByRole("button", {
				name: "Register client",
			});
			await act(async () => {
				fireEvent.click(submit);
			});
			expect(within(dialog).getByRole("alert")).toHaveTextContent(
				"is not a valid URL",
			);
			expect(mocks.api.createClient).not.toHaveBeenCalled();

			fireEvent.change(within(dialog).getByLabelText(/Redirect URIs/), {
				target: { value: "https://new.example/cb\n\nhttp://127.0.0.1:3000/cb" },
			});
			await act(async () => {
				fireEvent.click(submit);
			});
			expect(mocks.api.createClient).toHaveBeenCalledWith({
				id: "new",
				name: "New client",
				redirect_uris: ["https://new.example/cb", "http://127.0.0.1:3000/cb"],
			});
			await waitFor(() =>
				expect(
					screen.queryByRole("dialog", { name: "Register client" }),
				).toBeNull(),
			);
			const setup = screen.getByRole("dialog", { name: "Connect New client" });
			expect(within(setup).getByText(STATUS.mcp_url)).toBeInTheDocument();
			expect(within(setup).getByText("new")).toBeInTheDocument();
		});

		it("shows the Claude Code command after saving and again from the row", async () => {
			const saved = {
				id: "claude-code",
				name: "Claude Code",
				redirect_uris: ["http://localhost:8080/callback"],
				enabled: true,
				source: "database",
				created_at: "2026-11-01T00:00:00Z",
			};
			const command =
				"claude mcp add --transport http --client-id claude-code --callback-port 8080 patchmon https://pm.example/mcp";
			mocks.api.createClient.mockResolvedValue({ data: saved });
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			mocks.api.listClients.mockResolvedValue({
				data: [
					saved,
					{
						...saved,
						id: "https://claude.ai/oauth/x",
						name: "Doc client",
						source: "metadata_document",
					},
				],
			});
			fireEvent.click(screen.getByRole("button", { name: "Register client" }));
			await act(async () => {
				fireEvent.click(
					within(
						screen.getByRole("dialog", { name: "Register client" }),
					).getByRole("button", { name: "Register client" }),
				);
			});
			expect(mocks.api.createClient).toHaveBeenCalledWith({
				id: "claude-code",
				name: "Claude Code",
				redirect_uris: ["http://localhost:8080/callback"],
			});
			const name = "Connect Claude Code";
			const setup = await screen.findByRole("dialog", { name });
			const add = within(setup).getByText(command);
			const remove = within(setup).getByText("claude mcp remove patchmon");
			expect(
				remove.compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING,
			).toBeTruthy();
			expect(
				within(setup).getByRole("button", { name: "Copy Claude Code command" }),
			).toBeInTheDocument();
			fireEvent.keyDown(document.activeElement, { key: "Escape" });
			expect(screen.queryByRole("dialog", { name })).toBeNull();

			fireEvent.click(
				await within(table()).findByRole("button", {
					name: "Set-up steps for Claude Code",
				}),
			);
			const again = screen.getByRole("dialog", { name });
			expect(within(again).getByText(command)).toBeInTheDocument();
			expect(
				within(table()).queryByRole("button", {
					name: "Set-up steps for Doc client",
				}),
			).toBeNull();

			fireEvent.change(within(again).getByLabelText("Show steps for"), {
				target: { value: "claude" },
			});
			expect(
				within(again).getByText(/cannot use this client's redirect URIs/),
			).toBeInTheDocument();
		});

		it("opens an unrecognised client on Other and says what is untested", async () => {
			mocks.api.listClients.mockResolvedValue({
				data: [
					{
						id: "inhouse-bot",
						name: "Bot",
						redirect_uris: [
							"http://localhost:3000/callback",
							"http://127.0.0.1:19876/callback",
						],
						enabled: true,
						source: "database",
					},
				],
			});
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			fireEvent.click(
				within(table()).getByRole("button", { name: "Set-up steps for Bot" }),
			);
			const dialog = screen.getByRole("dialog", { name: "Connect Bot" });
			const choice = within(dialog).getByLabelText("Show steps for");
			expect(choice).toHaveValue("other");
			fireEvent.change(choice, { target: { value: "opencode" } });
			expect(
				within(dialog).getByText(/have not been tested with PatchMon/),
			).toBeInTheDocument();
		});

		it("shows the server's own refusal", async () => {
			mocks.api.createClient.mockRejectedValue({
				response: { status: 400, data: { error: "Refused by the server" } },
			});
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			fireEvent.click(screen.getByRole("button", { name: "Register client" }));
			const dialog = screen.getByRole("dialog", { name: "Register client" });
			await act(async () => {
				fireEvent.click(
					within(dialog).getByRole("button", { name: "Register client" }),
				);
			});
			expect(await within(dialog).findByRole("alert")).toHaveTextContent(
				"Refused by the server",
			);
		});

		it("explains a duplicate client ID", async () => {
			mocks.api.createClient.mockRejectedValue({
				response: { status: 409, data: { error: "exists" } },
			});
			renderPage("clients");
			await screen.findByRole("table", { name: "AI assistant clients" });
			fireEvent.click(screen.getByRole("button", { name: "Register client" }));
			const dialog = screen.getByRole("dialog", { name: "Register client" });
			fireEvent.change(within(dialog).getByLabelText(/Client ID/), {
				target: { value: "db-client" },
			});
			fireEvent.change(within(dialog).getByLabelText(/Name/), {
				target: { value: "Dup" },
			});
			fireEvent.change(within(dialog).getByLabelText(/Redirect URIs/), {
				target: { value: "https://dup.example/cb" },
			});
			await act(async () => {
				fireEvent.click(
					within(dialog).getByRole("button", { name: "Register client" }),
				);
			});
			expect(
				await within(dialog).findByText(
					"A client with this ID already exists.",
				),
			).toBeInTheDocument();
		});
	});

	it("shows usernames, not user IDs, in activity", async () => {
		mocks.api.getActivity.mockResolvedValue({
			data: {
				events: [
					{
						at: "2026-11-10T09:00:00Z",
						user_id: "uid-1",
						username: "alice",
						client_id: "c1",
						client_name: "Claude",
						tool: "list_hosts",
						allowed: true,
					},
					{
						at: "2026-11-10T09:01:00Z",
						user_id: "uid-2",
						username: "",
						client_id: "c1",
						client_name: "Claude",
						tool: "start_patch",
						allowed: false,
					},
				],
				patch_requests: [
					{
						at: "2026-11-10T09:02:00Z",
						user_id: "uid-1",
						username: "alice",
						client_id: "c1",
						client_name: "Claude",
						host_id: "h1",
						host_name: "web-01",
						packages: ["openssl", "curl", "bash", "zlib"],
						state: "submitted",
						run_status: "completed",
						run_id: "r1",
					},
				],
				audit: [
					{
						at: "2026-11-10T09:03:00Z",
						user_id: "uid-1",
						username: "alice",
						client_id: "c1",
						event: "grant_created",
						detail: "",
					},
				],
			},
		});
		renderPage("activity");
		const tools = await screen.findByRole("table", { name: "Tool calls" });
		expect(within(tools).getByText("alice")).toBeInTheDocument();
		expect(within(tools).getByText("Unknown user")).toBeInTheDocument();
		expect(within(tools).getByText("Refused")).toBeInTheDocument();
		expect(screen.queryByText("uid-1")).toBeNull();
		expect(screen.queryByText("uid-2")).toBeNull();

		const patches = screen.getByRole("table", { name: "Patch requests" });
		expect(
			within(patches).getByRole("link", { name: "web-01" }),
		).toHaveAttribute("href", "/hosts/h1");
		expect(
			within(patches).getByText("openssl, curl, bash and 1 more"),
		).toBeInTheDocument();
		expect(
			within(patches).getByRole("link", { name: "Completed" }),
		).toHaveAttribute("href", "/patching/runs/r1");

		const audit = screen.getByRole("table", { name: "Audit log" });
		expect(within(audit).getByText("Connection approved")).toBeInTheDocument();
	});
});
