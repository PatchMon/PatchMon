import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], host: "" }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: (p) => auth.permissions.includes(p),
		tenant: { host: auth.host },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(),
		getStatus: vi.fn(),
		getSupport: vi.fn(),
	},
	communityAPI: { getLinks: vi.fn(() => Promise.reject(new Error("offline"))) },
}));

import SettingsSupport from "../../pages/settings/SettingsSupport";
import { licenseAPI } from "../../utils/api";

const GO = "https://portal.patchmon.net/patchmon/go";

const mount = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<SettingsSupport />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const renderPage = (entitlements, tier) => {
	licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
	licenseAPI.getSupport.mockResolvedValue({ data: { support_tier: tier } });
	return mount();
};

const expectHelpLinks = () => {
	expect(screen.getByRole("link", { name: /^Documentation/ })).toHaveAttribute(
		"href",
		"https://patchmon.net/docs",
	);
	expect(screen.getByRole("link", { name: /^Discord/ })).toHaveAttribute(
		"href",
		"https://patchmon.net/discord",
	);
};

describe("SettingsSupport", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.host = "acme.cloud.example.invalid";
		auth.permissions = ["can_use_support"];
		settings.value = { admin_mode: false };
		licenseAPI.getStatus.mockResolvedValue({ data: {} });
	});

	it("opens the portal for a plan with support, with no form fields", async () => {
		renderPage({ state: "active", plan: "pro" }, "standard");
		const link = await screen.findByRole("link", { name: /^Raise a request/ });
		expect(link).toHaveAttribute("href", `${GO}/raise-request`);
		expect(link).toHaveAttribute("target", "_blank");
		expect(link).toHaveAttribute("rel", "noopener noreferrer");
		expect(
			screen.getByText("Standard Support, 6 tickets a year"),
		).toBeInTheDocument();
		expect(screen.queryByRole("textbox")).toBeNull();
		expect(screen.queryByTestId("support-locked")).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		fireEvent.click(link);
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
		expectHelpLinks();
	});

	it("says how to reach us when an offline licence cannot name the support plan", async () => {
		renderPage({ state: "active", plan: "pro", mode: "offline" }, null);
		expect(
			await screen.findByText(/does not say which support plan you have/),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "support@patchmon.net" }),
		).toHaveAttribute("href", "mailto:support@patchmon.net");
		expect(
			screen.getByRole("link", { name: /^Raise a request/ }),
		).toHaveAttribute("href", `${GO}/raise-request`);
		expect(screen.queryByText(/needs a support plan/)).toBeNull();
		expect(screen.queryByText("Locked")).toBeNull();
		expect(screen.queryByRole("link", { name: /^Add support/ })).toBeNull();
	});

	it("titles the page once, with the plan beside it", async () => {
		renderPage(
			{ state: "active", plan: "pro", edition: "pro", trial: true },
			"community",
		);
		const title = await screen.findByRole("heading", { level: 1 });
		expect(title).toHaveTextContent("Support");
		expect(title.parentElement).toContainElement(
			await screen.findByText("PRO trial"),
		);
	});

	it("opens Cloud Free although it reports tier community", async () => {
		settings.value = { admin_mode: true };
		renderPage(
			{ state: "active", cloud: true, plan: "cloud_free" },
			"community",
		);
		expect(
			await screen.findByRole("link", { name: /^Raise a request/ }),
		).toHaveAttribute(
			"href",
			`${GO}/raise-request?workspace=acme.cloud.example.invalid`,
		);
	});

	it.each([
		["can_manage_license", { plan: "community" }, "See support plans"],
		["can_manage_billing", { plan: "community" }, "See support plans"],
		["can_manage_billing", { plan: "pro" }, "Add support"],
	])("offers %s with %o: %s", async (permission, entitlements, label) => {
		auth.permissions = ["can_use_support", permission];
		renderPage(entitlements, null);
		const link = await screen.findByRole("link", {
			name: new RegExp(`^${label}`),
		});
		expect(link).toHaveAttribute("href", `${GO}/support-plans`);
		expect(screen.getByTestId("support-locked")).toBeInTheDocument();
		expect(screen.queryByText(/Ask your admin/)).toBeNull();
		fireEvent.click(link);
		expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
	});

	it("opens support plans with the install ID on an unregistered server", async () => {
		auth.permissions = ["can_use_support", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { install: { install_id: "inst-1" } },
		});
		renderPage({ state: "unlicensed" }, null);
		const link = await screen.findByRole("link", {
			name: /^See support plans/,
		});
		await waitFor(() =>
			expect(link).toHaveAttribute(
				"href",
				`${GO}/support-plans?install=inst-1`,
			),
		);
		fireEvent.click(link);
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
	});

	it("opens support plans with no identifier for an unregistered billing-only user", async () => {
		auth.permissions = ["can_use_support", "can_manage_billing"];
		renderPage({ state: "unlicensed" }, null);
		expect(
			await screen.findByRole("link", { name: /^See support plans/ }),
		).toHaveAttribute("href", `${GO}/support-plans`);
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it.each(["read_only", "invalid"])(
		"sends a licence manager to the licence, not to buy, when it is %s",
		async (state) => {
			auth.permissions = [
				"can_use_support",
				"can_manage_license",
				"can_manage_billing",
			];
			renderPage({ state }, null);
			expect(
				await screen.findByRole("link", { name: "Open Licence settings" }),
			).toHaveAttribute("href", "/settings/licence");
			expect(
				screen.getByText(/Your licence isn't active on this server/),
			).toBeInTheDocument();
			expect(document.querySelector('a[href*="/patchmon/go/"]')).toBeNull();
			expect(screen.queryByText(/expired|support plan/i)).toBeNull();
		},
	);

	it.each([[[]], [["can_manage_billing"]]])(
		"asks a user with %o to have the licence checked when it is not active",
		async (extra) => {
			auth.permissions = ["can_use_support", ...extra];
			renderPage({ state: "read_only" }, null);
			expect(
				await screen.findByText(/Ask your admin to check the licence/),
			).toBeInTheDocument();
			expect(
				screen.queryByRole("link", { name: "Open Licence settings" }),
			).toBeNull();
			expect(document.querySelector('a[href*="/patchmon/go/"]')).toBeNull();
		},
	);

	it("treats a licence in its grace period as normal", async () => {
		renderPage({ state: "grace", plan: "pro" }, "standard");
		expect(
			await screen.findByRole("link", { name: /^Raise a request/ }),
		).toBeInTheDocument();
	});

	it("tells everyone else to ask their admin, with no purchase link", async () => {
		renderPage({ state: "active", plan: "pro" }, null);
		expect(
			await screen.findByText(/Ask your admin to add support/),
		).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: /support/i })).toBeNull();
		expectHelpLinks();
	});

	it("shows loading, not locked, until both answers are in", async () => {
		licenseAPI.getEntitlements.mockResolvedValue({ data: { plan: "pro" } });
		licenseAPI.getSupport.mockReturnValue(new Promise(() => {}));
		mount();
		expect(await screen.findByLabelText("Loading")).toBeInTheDocument();
		expect(screen.queryByTestId("support-locked")).toBeNull();
		expectHelpLinks();
	});

	it("shows an error with retry, not locked, when the tier cannot be read", async () => {
		licenseAPI.getEntitlements.mockResolvedValue({ data: { plan: "pro" } });
		licenseAPI.getSupport.mockRejectedValueOnce(new Error("500"));
		mount();
		expect(
			await screen.findByText("Error loading support"),
		).toBeInTheDocument();
		expect(screen.queryByTestId("support-locked")).toBeNull();
		expectHelpLinks();
		licenseAPI.getSupport.mockResolvedValue({
			data: { support_tier: "priority" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByRole("link", { name: /^Raise a request/ }),
		).toBeInTheDocument();
	});
});
