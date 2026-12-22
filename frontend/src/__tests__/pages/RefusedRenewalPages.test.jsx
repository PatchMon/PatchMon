import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [], entitlements: null }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: (p) => auth.permissions.includes(p),
		canManageLicense: () => auth.permissions.includes("can_manage_license"),
		entitlements: auth.entitlements,
		tenant: { host: "acme.cloud.example.invalid" },
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../components/licence/AccountBilling", () => ({
	default: () => null,
}));
vi.mock("../../components/support/SupportTickets", () => ({
	default: () => <div>tickets</div>,
}));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(),
		getStatus: vi.fn(),
		getSupport: vi.fn(),
		refresh: vi.fn(),
	},
	communityAPI: { getLinks: vi.fn(() => Promise.reject(new Error("offline"))) },
}));

import { LicenceBanner } from "../../components/licence/LicenceNotices";
import SettingsBilling from "../../pages/settings/SettingsBilling";
import SettingsLicence from "../../pages/settings/SettingsLicence";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import { licenseAPI } from "../../utils/api";
import { formatLicenceDate } from "../../utils/licenceDisplay";

const PORTAL = "https://portal.example.invalid";
const END = "2027-01-21T12:00:00Z";
const ENDED = "Your licence has ended. Licensed modules are read-only.";
const CLOCK = "The server clock is behind the last licence check.";
const PAGES = [
	["licence", SettingsLicence],
	["billing", SettingsBilling],
	["support", SettingsSupport],
];
const MANAGER = ["can_manage_license", "can_manage_billing", "can_use_support"];

const statusOf = ({
	reason = "suspended",
	active = true,
	end = END,
	...extra
} = {}) => ({
	state: active ? "active" : "read_only",
	trial: false,
	managed: false,
	source: "online",
	flags: ["refresh_failing"],
	days_left: {},
	licence: {
		licence_id: "lic_1",
		plan: "pro",
		mode: "online",
		expires: END,
		term_end: END,
	},
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 3, max_hosts: null },
	limits: [],
	pools: [],
	modules: [],
	online: {
		enabled: true,
		last_error: "licence_inactive:suspended",
		notices: [{ code: "term_ending", message: "The licence term ends soon." }],
	},
	actions: { refresh: true, activate: true },
	refused_renewal: { reason, features_active: active, features_end: end },
	...extra,
});

const show = (path, Page, { status, entitlements = {}, banner } = {}) => {
	const ent = {
		state: status?.state ?? "active",
		plan: "pro",
		edition: "pro",
		...entitlements,
	};
	auth.entitlements = {
		...ent,
		banner: banner && { level: "danger", message: banner },
	};
	licenseAPI.getEntitlements.mockResolvedValue({ data: ent });
	licenseAPI.getSupport.mockResolvedValue({
		data: { support_tier: "standard" },
	});
	if (status) licenseAPI.getStatus.mockResolvedValue({ data: status });
	return render(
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
};

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	auth.permissions = MANAGER;
	settings.value = { admin_mode: false, client_portal_url: PORTAL };
});

describe.each(PAGES)("a refused renewal on the %s page", (path, Page) => {
	it("shows one notice, the badge and the portal when suspended", async () => {
		show(path, Page, { status: statusOf() });
		expect(
			await screen.findByText("Your licence is suspended"),
		).toBeInTheDocument();
		expect(
			screen.getByText(new RegExp(`stay on until ${formatLicenceDate(END)}`)),
		).toBeInTheDocument();
		expect(screen.getByText("Suspended")).toHaveClass("badge-danger");
		expect(screen.queryByText("Active")).toBeNull();
		expect(
			screen.getByRole("link", { name: /^Open the portal/ }),
		).toHaveAttribute("href", PORTAL);
		expect(screen.queryByText(/licence_inactive|last attempts/)).toBeNull();
		expect(screen.queryByText(/term ends soon|Paying the renewal/)).toBeNull();
		expect(screen.queryByText(/renews daily/)).toBeNull();
	});

	it("offers a new licence through the signup when revoked", async () => {
		const assign = vi.fn();
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, origin: "https://pm.example.invalid", assign },
		});
		try {
			show(path, Page, { status: statusOf({ reason: "revoked" }) });
			expect(
				await screen.findByText("Your licence has been revoked"),
			).toBeInTheDocument();
			expect(screen.getByText("Revoked")).toHaveClass("badge-danger");
			expect(screen.getByText(/will need a new licence/)).toBeInTheDocument();
			fireEvent.click(
				screen.getByRole("button", { name: "Get a new licence" }),
			);
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.origin + url.pathname).toBe(`${PORTAL}/customer-signup`);
			expect(url.searchParams.get("install")).toBe("inst-1");
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
		}
	});

	it("replaces the ended banner once PRO features have stopped", async () => {
		show(path, Page, { status: statusOf({ active: false }), banner: ENDED });
		expect(
			await screen.findByText(/PRO features stopped on/),
		).toBeInTheDocument();
		expect(screen.queryByText(ENDED)).toBeNull();
		expect(screen.queryByText(/PRO modules are read-only/)).toBeNull();
		expect(screen.queryByText("Licence not active")).toBeNull();
		expect(screen.queryByText(/comes back when it is/)).toBeNull();
	});

	it("keeps a banner about the clock and gives no date", async () => {
		show(path, Page, {
			status: statusOf({ active: false, end: null, flags: ["clock_rollback"] }),
			banner: CLOCK,
		});
		expect(
			await screen.findByText(/PRO features have stopped/),
		).toBeInTheDocument();
		expect(screen.getByText(new RegExp(CLOCK))).toBeInTheDocument();
	});

	it("keeps the ended banner, and shows no notice, when nothing was refused", async () => {
		show(path, Page, {
			status: statusOf({ active: false, refused_renewal: null, flags: [] }),
			banner: ENDED,
		});
		expect(await screen.findByText(new RegExp(ENDED))).toBeInTheDocument();
		expect(screen.queryByText(/suspended|revoked/i)).toBeNull();
	});

	it.each(["suspended", "revoked"])(
		"sends a Cloud workspace to the portal when %s",
		async (reason) => {
			settings.value = {
				admin_mode: true,
				billing_portal: true,
				client_portal_url: PORTAL,
			};
			show(path, Page, {
				status: statusOf({ reason, managed: true, source: "provisioned" }),
				entitlements: { cloud: true, plan: "cloud_paid" },
			});
			expect(
				await screen.findByRole("link", { name: /^Open the portal/ }),
			).toHaveAttribute("href", PORTAL);
			expect(
				screen.queryByRole("button", { name: "Get a new licence" }),
			).toBeNull();
			expect(screen.queryByText(/licence_inactive|term ends soon/)).toBeNull();
		},
	);

	it("sends a Cloud workspace billed elsewhere to support", async () => {
		settings.value = {
			admin_mode: true,
			billing_portal: false,
			client_portal_url: PORTAL,
		};
		show(path, Page, {
			status: statusOf({ managed: true, source: "provisioned" }),
			entitlements: { cloud: true, plan: "cloud_paid" },
		});
		expect(
			await screen.findByRole("link", { name: /^Raise a request/ }),
		).toHaveAttribute(
			"href",
			`${PORTAL}/patchmon/go/raise-request?workspace=acme.cloud.example.invalid`,
		);
	});
});

it.each(PAGES.slice(1))(
	"shows no notice and asks for no status on the %s page without can_manage_license",
	async (path, Page) => {
		auth.permissions = ["can_manage_billing", "can_use_support"];
		show(path, Page, {
			entitlements: { label: "Example plan" },
		});
		expect(await screen.findByText("Example plan")).toHaveClass(
			"badge-primary",
		);
		expect(screen.queryByText(/suspended|revoked/i)).toBeNull();
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	},
);

it("shows no notice on the Cloud licence page to a billing-only user", async () => {
	auth.permissions = ["can_manage_billing"];
	settings.value = { admin_mode: true, billing_portal: true };
	show("licence", SettingsLicence, {
		entitlements: { cloud: true, plan: "cloud_paid", label: "Cloud Pro" },
	});
	expect(await screen.findByText("Cloud Pro")).toBeInTheDocument();
	expect(licenseAPI.getStatus).not.toHaveBeenCalled();
});

it.each([
	[
		"an ended trial",
		{
			active: false,
			trial: true,
			licence: {
				licence_id: "l",
				plan: "pro",
				term_end: "2020-01-01T00:00:00Z",
			},
		},
	],
	[
		"an ended PRO licence",
		{
			active: false,
			licence: {
				licence_id: "l",
				plan: "pro",
				term_end: "2020-01-01T00:00:00Z",
			},
		},
	],
	["Community Registered", { licence: { licence_id: "l", plan: "community" } }],
])(
	"offers no other purchase on the licence page for %s",
	async (_name, extra) => {
		show("licence", SettingsLicence, { status: statusOf(extra) });
		await screen.findByText("Your licence is suspended");
		for (const name of [
			/^Buy PRO/,
			/^Pay or renew/,
			/^Add packs/,
			/^See prices/,
		]) {
			expect(screen.queryByRole("button", { name })).toBeNull();
			expect(screen.queryByRole("link", { name })).toBeNull();
		}
		expect(
			screen.getByRole("link", { name: "Manage in portal" }),
		).toBeInTheDocument();
	},
);

it("reads the status again after a refused Refresh licence now", async () => {
	licenseAPI.refresh.mockRejectedValue({
		response: { status: 422, data: { code: "licence_inactive" } },
	});
	show("licence", SettingsLicence, {
		status: statusOf({ refused_renewal: null, flags: [] }),
	});
	const button = await screen.findByRole("button", {
		name: "Refresh licence now",
	});
	licenseAPI.getStatus.mockResolvedValue({ data: statusOf() });
	fireEvent.click(button);
	await waitFor(() =>
		expect(screen.getByText("Your licence is suspended")).toBeInTheDocument(),
	);
});

describe.each([
	["self-hosted", {}, {}],
	[
		"Cloud",
		{ managed: true, source: "provisioned" },
		{ cloud: true, plan: "cloud_paid" },
	],
])("a licence in use on another server, %s", (_name, extra, entitlements) => {
	const ELSEWHERE = "This licence is now in use on another server.";
	const FLAGS = ["refresh_failing", "upgrade_required", "bound_elsewhere"];

	it.each([
		["with a refusal", { flags: FLAGS }, true, true],
		[
			"without a refusal",
			{ flags: ["bound_elsewhere"], refused_renewal: null },
			false,
			true,
		],
		["not flagged, with a refusal", { flags: FLAGS.slice(0, 2) }, true, false],
	])("%s", async (_case, status, refused, elsewhere) => {
		show("licence", SettingsLicence, {
			status: statusOf({ ...extra, ...status }),
			entitlements,
		});
		await screen.findByText(refused ? "Suspended" : "Active");
		expect(screen.queryAllByText("Your licence is suspended")).toHaveLength(
			refused ? 1 : 0,
		);
		expect(screen.queryAllByText(ELSEWHERE)).toHaveLength(elsewhere ? 1 : 0);
		expect(
			screen.queryByText(/licence_inactive|last attempts|newer version/),
		).toBeNull();
	});
});
