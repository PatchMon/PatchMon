import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
import { SIGNUP_STATE_KEY } from "../../utils/licenceSignup";

const GO = "https://portal.patchmon.net/patchmon/go";

const mount = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<SettingsSupport />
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

	it("starts the signup from See support plans on an unregistered server", async () => {
		auth.permissions = ["can_use_support", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { install: { install_id: "inst-1" }, seats: {} },
		});
		const assign = vi.fn();
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, origin: "https://pm.example.invalid", assign },
		});
		try {
			renderPage({ state: "unlicensed" }, null);
			const button = await screen.findByRole("button", {
				name: "See support plans",
			});
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.pathname).toBe("/customer-signup");
			expect(url.searchParams.get("install")).toBe("inst-1");
			expect(document.querySelector('a[href*="/patchmon/go/"]')).toBeNull();
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
			sessionStorage.removeItem(SIGNUP_STATE_KEY);
		}
	});

	it("gives an unregistered billing-only user a sentence and no button", async () => {
		auth.permissions = ["can_use_support", "can_manage_billing"];
		renderPage({ state: "unlicensed" }, null);
		expect(
			await screen.findByText(
				"Someone who can manage the licence needs to register this server first.",
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("button")).toBeNull();
		expect(document.querySelector('a[href*="/patchmon/go/"]')).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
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
