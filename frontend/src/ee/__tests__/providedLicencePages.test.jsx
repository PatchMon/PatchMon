import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { membership, serve } from "./fleetServer";

const auth = vi.hoisted(() => ({ permissions: [], entitlements: null }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: (p) => auth.permissions.includes(p),
		canManageLicense: () => auth.permissions.includes("can_manage_license"),
		entitlements: auth.entitlements,
		tenant: {},
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: { client_portal_url: "https://portal.example" },
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));

import { LicenceBanner } from "../../components/licence/LicenceNotices";
import SettingsBilling from "../../pages/settings/SettingsBilling";
import SettingsLicence from "../../pages/settings/SettingsLicence";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import { planName } from "../../utils/edition";
import { formatLicenceDate } from "../../utils/licenceDisplay";
import { licenseErrorMessage } from "../../utils/license";

const MSP = "Example MSP Ltd";
const END = "2027-01-21T12:00:00Z";
const MANAGER = ["can_manage_license", "can_manage_billing", "can_use_support"];
const PAGES = [
	["licence", SettingsLicence],
	["billing", SettingsBilling],
	["support", SettingsSupport],
];

const statusOf = (over = {}) => ({
	state: "active",
	trial: false,
	managed: false,
	source: "online",
	flags: [],
	days_left: { term: 36500 },
	provided_by: MSP,
	refused_renewal: null,
	licence: {
		licence_id: "lic_1",
		plan: "msp_client",
		customer: MSP,
		mode: "online",
		expires: END,
		term_end: "2126-12-25T00:00:00Z",
	},
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 3, max_hosts: null },
	limits: [],
	pools: [],
	modules: [],
	online: { enabled: true, last_error: null, notices: [] },
	actions: {
		refresh: true,
		activate: true,
		upload: true,
		request_file: true,
		release: false,
	},
	...over,
});
const refusal = (over = {}) => ({
	reason: "suspended",
	features_active: true,
	features_end: END,
	...over,
});

const show = (path, Page, { status = statusOf(), banner } = {}) => {
	const ent = {
		state: status.state,
		plan: status.state === "active" ? status.licence.plan : undefined,
		provided: status.licence.plan === "msp_client",
		edition: "pro",
		modules: {},
	};
	auth.entitlements = {
		...ent,
		banner: banner && { level: "warning", message: banner },
	};
	const server = serve({
		"GET /license/status": status,
		"GET /license/entitlements": ent,
		"GET /license/support": { support_tier: null },
		"GET /fleet-membership": membership({ available: false }),
		"GET /community/links": { links: [] },
		"POST /license/refresh": {},
	});
	const view = render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[`/settings/${path}`]}>
				<LicenceBanner />
				<Page />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return { server, ...view };
};

beforeEach(() => {
	auth.permissions = MANAGER;
});

const noPortal = (container) => {
	expect(container.querySelector('a[href*="portal.example"]')).toBeNull();
	for (const name of [/portal/i, /^Buy/, /renew/i, /Get a new licence/]) {
		expect(screen.queryByRole("button", { name })).toBeNull();
		expect(screen.queryByRole("link", { name })).toBeNull();
	}
};

describe("a provided licence on the Licence page", () => {
	it("names the provider and drops everything that is the provider's business", async () => {
		const { container } = show("licence", SettingsLicence);
		expect(
			await screen.findByText(`Licence provided by ${MSP}`),
		).toBeInTheDocument();
		expect(screen.getByText("Ask them for support.")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Apply licence" }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Refresh licence now" }),
		).toBeInTheDocument();
		noPortal(container);
		expect(screen.queryByText(/Licence term/)).toBeNull();
		expect(screen.queryByText("Compare plans")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Apply licence" }));
		await screen.findByRole("dialog");
		expect(screen.queryByRole("button", { name: "Remove licence" })).toBeNull();
	});

	it("changes nothing for a licence of its own", async () => {
		const own = statusOf({ provided_by: null });
		own.licence.plan = "pro";
		show("licence", SettingsLicence, { status: own });
		expect(
			await screen.findByRole("link", { name: "Manage in portal" }),
		).toBeInTheDocument();
		expect(screen.getByText(/Licence term ends/)).toBeInTheDocument();
		expect(screen.getByText("Compare plans")).toBeInTheDocument();
		expect(screen.queryByText(/Licence provided by/)).toBeNull();
	});

	it("says how to remove it when the server refuses", () => {
		expect(
			licenseErrorMessage(
				{ response: { data: { code: "leave_fleet_instead", error: "x" } } },
				"Could not remove the licence",
			),
		).toBe("Leave the fleet to remove this licence.");
	});

	it("calls the plan PRO", () => {
		expect(planName("msp_client")).toBe("PRO");
	});
});

describe("Billing and Support with a provided licence", () => {
	it("Billing sends people to the provider", async () => {
		const { container } = show("billing", SettingsBilling);
		expect(
			await screen.findByText(
				`Your licence is provided by ${MSP}, so there is nothing to pay here. Ask them about billing.`,
			),
		).toBeInTheDocument();
		noPortal(container);
	});

	it("Support sends people to the provider", async () => {
		const { container } = show("support", SettingsSupport);
		expect(
			await screen.findByText(
				`Your licence is provided by ${MSP}. Ask them for support.`,
			),
		).toBeInTheDocument();
		noPortal(container);
	});

	it.each(
		["active", "grace", "read_only", "invalid"].flatMap((state) => [
			["billing", state, SettingsBilling, ["can_manage_billing"]],
			["support", state, SettingsSupport, ["can_use_support"]],
		]),
	)(
		"%s, licence %s, works for a role that may not read the status",
		async (path, state, Page, permissions) => {
			auth.permissions = permissions;
			const { server, container } = show(path, Page, {
				status: statusOf({ state }),
			});
			expect(
				await screen.findByText(/provided by your IT provider/),
			).toBeInTheDocument();
			expect(server.count("GET /license/status")).toBe(0);
			noPortal(container);
		},
	);
});

describe("a provided licence that is not renewed", () => {
	const DATE = formatLicenceDate(END);

	it.each(
		PAGES.flatMap(([path, Page]) => [
			[
				path,
				Page,
				refusal(),
				"Your licence is suspended.",
				`PRO features stay on until ${DATE}.`,
			],
			[
				path,
				Page,
				refusal({ reason: "revoked", features_active: false }),
				"Your licence has been revoked.",
				`PRO features stopped on ${DATE}.`,
			],
		]),
	)(
		"%s says it once, with the date and who to ask",
		async (path, Page, refused, title, date) => {
			const banner = `${title} ${date} Contact ${MSP}, who provides it, or apply your own licence.`;
			const { container } = show(path, Page, {
				status: statusOf({ refused_renewal: refused }),
				banner,
			});
			const notice = (await screen.findByText(title)).parentElement;
			expect(notice).toHaveTextContent(
				`${date} Contact ${MSP}, who provides it, or apply your own licence.`,
			);
			await waitFor(() =>
				expect(screen.queryByText(new RegExp(banner))).toBeNull(),
			);
			expect(screen.getAllByText(new RegExp(`Contact ${MSP}`))).toHaveLength(1);
			noPortal(container);
		},
	);

	it("keeps the banner on every other page", () => {
		show("users", () => null, {
			status: statusOf({ refused_renewal: refusal() }),
			banner: "Your licence is suspended. PRO features stay on.",
		});
		expect(screen.getByRole("status")).toHaveTextContent(
			"Your licence is suspended.",
		);
	});

	it("leaves the date out when it is not known", async () => {
		show("licence", SettingsLicence, {
			status: statusOf({ refused_renewal: refusal({ features_end: null }) }),
		});
		expect(
			await screen.findByText(/^Contact Example MSP Ltd/),
		).toBeInTheDocument();
	});
});
