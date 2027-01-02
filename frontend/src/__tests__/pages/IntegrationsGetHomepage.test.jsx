import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import Integrations from "../../pages/settings/Integrations";
import { gethomepageConfig } from "../../utils/gethomepage";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { ui: { mac_agents: "unlicensed" } },
		canManageLicense: () => false,
		hasPermission: () => false,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: false } }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({
		info: vi.fn(),
		success: vi.fn(),
		error: vi.fn(),
		warning: vi.fn(),
	}),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(() => Promise.resolve(true)),
}));
vi.mock("../../utils/api", () => ({
	default: {
		get: vi.fn(() => Promise.resolve({ data: [] })),
		post: vi.fn(() =>
			Promise.resolve({
				data: {
					token: {
						id: "t1",
						token_name: "Homepage",
						token_key: "patchmon_ae_key",
						token_secret: "secret",
					},
				},
			}),
		),
		patch: vi.fn(),
		delete: vi.fn(),
	},
	dashboardAPI: { getHosts: vi.fn(() => Promise.resolve({ data: [] })) },
	formatDate: (d) => String(d),
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://pm.example.test" } }),
		),
	},
}));

const service = (credentials) => [
	{
		PatchMon: {
			href: "https://pm.example.test",
			description: "PatchMon Statistics",
			icon: "https://pm.example.test/assets/logo_square_default.svg",
			widget: {
				type: "customapi",
				url: "https://pm.example.test/api/v1/gethomepage/stats",
				headers: { Authorization: `Basic ${credentials}` },
				mappings: [
					{ field: "total_hosts", label: "Total Hosts" },
					{ field: "hosts_needing_updates", label: "Needs Updates" },
					{ field: "security_updates", label: "Security Updates" },
				],
			},
		},
	},
];

it("parses with a server URL that ends in a colon", () => {
	const [{ PatchMon }] = parse(gethomepageConfig("https://pm:", "YTpi"));
	expect(PatchMon.href).toBe("https://pm:");
	expect(PatchMon.widget.url).toBe("https://pm:/api/v1/gethomepage/stats");
});

describe("GetHomepage configuration", () => {
	const writeText = vi.fn(() => Promise.resolve());

	beforeEach(() => {
		vi.stubGlobal("isSecureContext", true);
		vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
		render(
			<QueryClientProvider client={new QueryClient()}>
				<MemoryRouter
					initialEntries={["/settings/integrations?tab=gethomepage"]}
				>
					<Integrations />
				</MemoryRouter>
			</QueryClientProvider>,
		);
	});
	afterEach(() => vi.unstubAllGlobals());

	it("shows YAML that parses, with mappings GetHomepage understands", async () => {
		const example = await screen.findByText(
			/^- PatchMon:\s+href: "https:\/\/pm\.example\.test"/,
		);
		expect(parse(example.textContent)).toEqual(
			service("BASE64_ENCODED_CREDENTIALS"),
		);
		const others = screen.getAllByText(/^mappings:/);
		expect(others).toHaveLength(3);
		for (const block of others) {
			const { mappings } = parse(block.textContent);
			expect(mappings).toHaveLength(2);
			for (const mapping of mappings) {
				expect(mapping).toEqual({
					field: expect.any(String),
					label: expect.any(String),
				});
			}
		}
		expect(
			screen.getByText(
				`echo -n "YOUR_API_KEY:YOUR_API_SECRET" | base64 | tr -d '\\n'`,
			),
		).toBeInTheDocument();
	});

	it("copies the YAML that the new key's dialog shows", async () => {
		fireEvent.click(await screen.findByRole("button", { name: "New API Key" }));
		fireEvent.change(screen.getByLabelText(/token name/i), {
			target: { value: "Homepage" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Create Token" }));
		const shown = await screen.findByLabelText("GetHomepage Configuration");
		expect(parse(shown.value)).toEqual(service(btoa("patchmon_ae_key:secret")));
		fireEvent.click(screen.getByRole("button", { name: "Copy Config" }));
		await waitFor(() => expect(writeText).toHaveBeenCalledWith(shown.value));
	});
});
