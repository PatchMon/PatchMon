import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [] }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ hasPermission: (p) => auth.permissions.includes(p) }),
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
			screen.getByText("Your plan includes 6 support requests a year."),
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
		).toHaveAttribute("href", `${GO}/raise-request?workspace=localhost`);
	});

	it.each([
		["can_manage_license", { state: "unlicensed" }, "See support plans"],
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
