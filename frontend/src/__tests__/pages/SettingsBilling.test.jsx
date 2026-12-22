import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], host: "" }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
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
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	accountLinkAPI: {
		getStatus: vi.fn(() => Promise.resolve({ data: { available: false } })),
	},
	licenseAPI: { getEntitlements: vi.fn(), getStatus: vi.fn() },
	billingAPI: { createPortalSession: vi.fn() },
}));

import SettingsBilling from "../../pages/settings/SettingsBilling";
import { billingAPI, licenseAPI } from "../../utils/api";
import { SIGNUP_STATE_KEY } from "../../utils/licenceSignup";

const PORTAL = "https://portal.example.invalid";
const GO = `${PORTAL}/patchmon/go`;

const renderPage = (entitlements) => {
	licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
	return render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<SettingsBilling />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const expectPortalLink = (name, href) => {
	const link = screen.getByRole("link", { name });
	expect(link).toHaveAttribute("href", href);
	expect(link).toHaveAttribute("target", "_blank");
	expect(link).toHaveAttribute("rel", "noopener noreferrer");
};

const withAssign = async (run) => {
	const assign = vi.fn();
	const original = window.location;
	Object.defineProperty(window, "location", {
		configurable: true,
		value: { ...original, origin: "https://pm.example.invalid", assign },
	});
	try {
		await run(assign);
	} finally {
		Object.defineProperty(window, "location", {
			configurable: true,
			value: original,
		});
	}
};

describe("SettingsBilling", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.host = "acme.cloud.example.invalid";
		auth.permissions = ["can_manage_billing"];
		settings.value = { admin_mode: false, client_portal_url: PORTAL };
		licenseAPI.getStatus.mockResolvedValue({
			data: {
				state: "active",
				licence: { licence_id: "lic_1" },
				install: { install_id: "inst-1" },
				seats: {},
			},
		});
	});

	it("opens the portal for a paid self-hosted licence, without reading the status or naming a licence", async () => {
		renderPage({ state: "active", plan: "pro", label: "Pro" });
		expect(await screen.findByText("Pro")).toBeInTheDocument();
		expectPortalLink(/^Open in portal/, PORTAL);
		expectPortalLink(/^Payment methods/, `${GO}/payment-methods`);
		expectPortalLink(/^Invoices/, `${GO}/invoices`);
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		expect(screen.queryByText(/£|\$|€/)).toBeNull();
	});

	it("names the licence in the links for a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		renderPage({ state: "active", plan: "msp" });
		await screen.findByRole("link", { name: /^Invoices/ });
		await waitFor(() =>
			expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
		);
	});

	it("offers packs to Community Registered and waits for confirmation", async () => {
		renderPage({ state: "active", plan: "community" });
		const link = await screen.findByRole("link", { name: /^Buy packs/ });
		expect(link).toHaveAttribute("href", `${GO}/add-packs`);
		fireEvent.click(link);
		expect(screen.getByText("Waiting for confirmation")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Check now" })).toBeEnabled();
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText("Waiting for confirmation")).toBeNull();
		expect(screen.queryByRole("link", { name: /^Open in portal/ })).toBeNull();
	});

	it("starts the signup from Register to connect for a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		await withAssign(async (assign) => {
			renderPage({ state: "unlicensed" });
			const button = await screen.findByRole("button", {
				name: "Register to connect",
			});
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
			expect(url.searchParams.get("state")).toBeTruthy();
		});
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("opens the same signup from See prices", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		await withAssign(async (assign) => {
			renderPage({ state: "unlicensed" });
			const button = await screen.findByRole("button", { name: "See prices" });
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
		});
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("titles the page once, with the plan beside it", async () => {
		renderPage({ state: "active", plan: "pro", label: "Pro" });
		const title = await screen.findByRole("heading", { level: 1 });
		expect(title).toHaveTextContent("Billing");
		expect(title).toHaveClass("sr-only", "lg:not-sr-only");
		expect(await screen.findAllByText("Pro")).toHaveLength(1);
		expect(title.parentElement).toContainElement(screen.getByText("Pro"));
	});

	it("tells a billing-only user who can register the server, with no dead button", async () => {
		renderPage({ state: "unlicensed" });
		expect(
			await screen.findByText(
				"Someone who can manage the licence needs to register this server first.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Register to connect" }),
		).toBeNull();
		expect(screen.queryByRole("link")).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it.each(["read_only", "invalid"])(
		"never shows a %s licence as unregistered",
		async (state) => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			renderPage({ state, edition: "community" });
			expect(await screen.findByText("Licence not active")).toBeInTheDocument();
			expectPortalLink(/^Open in portal/, PORTAL);
			expect(
				screen.queryByRole("button", { name: "Register to connect" }),
			).toBeNull();
			expect(screen.queryByText(/Community|Register this server/)).toBeNull();
		},
	);

	const endedTrial = {
		state: "read_only",
		trial: true,
		licence: {
			licence_id: "lic_1",
			plan: "pro",
			term_end: "2020-01-01T00:00:00Z",
		},
		install: { install_id: "inst-1" },
		seats: {},
	};

	it("offers Buy PRO to a licence manager when a trial has ended", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({ data: endedTrial });
		await withAssign(async (assign) => {
			renderPage({ state: "read_only", trial: true });
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
		});
		expectPortalLink(/^Open in portal/, PORTAL);
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("names a running trial and offers Buy PRO to a licence manager", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...endedTrial, state: "active" },
		});
		await withAssign(async (assign) => {
			renderPage({ state: "active", trial: true, plan: "pro", edition: "pro" });
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.pathname).toBe("/customer-signup");
		});
		expect(screen.getByText("PRO trial")).toBeInTheDocument();
		sessionStorage.removeItem(SIGNUP_STATE_KEY);
	});

	it("names a running trial without Buy PRO for a billing-only user", async () => {
		renderPage({ state: "active", trial: true, plan: "pro", edition: "pro" });
		expect(await screen.findByText("PRO trial")).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it.each([
		["Community Registered", { state: "active", plan: "community" }],
		["active PRO", { state: "active", plan: "pro" }],
		["an active trial", { state: "active", trial: true, plan: "pro" }],
		["an ended licence", { state: "read_only" }],
	])("offers no free registration with %s", async (_name, entitlements) => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		renderPage(entitlements);
		await waitFor(() =>
			expect(screen.getAllByRole("link").length).toBeGreaterThan(0),
		);
		expect(screen.queryByRole("button", { name: /^Register/ })).toBeNull();
		expect(screen.queryByText(/for free/)).toBeNull();
	});

	it("keeps the full name for Community Registered", async () => {
		renderPage({ state: "active", plan: "community" });
		expect(await screen.findByText("Community Registered")).toBeInTheDocument();
	});

	it("does not offer Buy PRO on an ended trial without the licence permission", async () => {
		renderPage({ state: "read_only", trial: true });
		expect(
			await screen.findByRole("link", { name: /^Open in portal/ }),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it.each(["2999-01-01T00:00:00Z", "0001-01-01T00:00:00Z", undefined])(
		"does not offer Buy PRO on a read-only trial with term end %s",
		async (term_end) => {
			auth.permissions = ["can_manage_billing", "can_manage_license"];
			licenseAPI.getStatus.mockResolvedValue({
				data: { ...endedTrial, licence: { ...endedTrial.licence, term_end } },
			});
			renderPage({ state: "read_only", trial: true });
			await waitFor(() =>
				expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
			);
			expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
		},
	);

	it("does not offer Buy PRO on an expired paid licence", async () => {
		auth.permissions = ["can_manage_billing", "can_manage_license"];
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...endedTrial, trial: false },
		});
		renderPage({ state: "read_only" });
		await waitFor(() =>
			expectPortalLink(/^Invoices/, `${GO}/invoices?licence=lic_1`),
		);
		expect(screen.queryByRole("button", { name: "Buy PRO" })).toBeNull();
	});

	it("names the Cloud workspace, not the custom domain the page is opened on", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, hostname: "patching.customer.example" },
		});
		try {
			renderPage({ state: "active", cloud: true, plan: "cloud_free" });
			await screen.findByRole("link", { name: /^Add packs/ });
			expectPortalLink(/^Add packs/, `${GO}/add-packs?workspace=${auth.host}`);
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
		}
	});

	it("offers Add packs on Cloud Free", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		renderPage({ state: "active", cloud: true, plan: "cloud_free" });
		await screen.findByRole("link", { name: /^Add packs/ });
		expectPortalLink(
			/^Add packs/,
			`${GO}/add-packs?workspace=acme.cloud.example.invalid`,
		);
	});

	it("opens the portal on paid Cloud, not the payment provider", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: true,
			client_portal_url: PORTAL,
		};
		renderPage({ state: "active", cloud: true, plan: "cloud_paid" });
		await screen.findByRole("link", { name: /^Open in portal/ });
		expectPortalLink(/^Open in portal/, PORTAL);
		expectPortalLink(
			/^Invoices/,
			`${GO}/invoices?workspace=acme.cloud.example.invalid`,
		);
		expect(
			screen.queryByRole("button", { name: "Manage payment details" }),
		).toBeNull();
	});

	it("opens the payment provider's portal when billing is not in the client portal", async () => {
		settings.value = { admin_mode: true, billing_portal: false };
		billingAPI.createPortalSession.mockResolvedValueOnce({
			data: { url: "https://billing.example.invalid/session" },
		});
		await withAssign(async (assign) => {
			renderPage({ state: "active", cloud: true, plan: "cloud_paid" });
			fireEvent.click(
				await screen.findByRole("button", { name: "Manage payment details" }),
			);
			await waitFor(() =>
				expect(assign).toHaveBeenCalledWith(
					"https://billing.example.invalid/session",
				),
			);
		});
		expect(screen.queryByRole("link")).toBeNull();
	});

	it("shows an error with retry when the plan cannot be loaded", async () => {
		licenseAPI.getEntitlements.mockRejectedValueOnce(new Error("500"));
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<SettingsBilling />
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText("Error loading billing"),
		).toBeInTheDocument();
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "active", plan: "pro" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByRole("link", { name: /^Open in portal/ }),
		).toBeInTheDocument();
	});
});
