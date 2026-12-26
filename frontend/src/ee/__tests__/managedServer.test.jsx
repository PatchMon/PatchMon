import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	renderHook,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { HOME, joined, membership, serve } from "./fleetServer";

const auth = vi.hoisted(() => ({ permissions: [], entitlements: null }));
const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));
const goTo = vi.hoisted(() => vi.fn());

vi.mock("react-router-dom", async (original) => ({
	...(await original()),
	useNavigate: () => goTo,
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1", role: "admin" },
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
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => async () => true,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));

import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import {
	licenceEditionText,
	useLicenceNav,
} from "../../components/licence/LicenceNavItem";
import { useLicenseModuleRequired } from "../../components/licence/LicenceNotices";
import { RegisterBanner } from "../../components/licence/RegisterPrompt";
import UpgradeRequiredContent from "../../components/UpgradeRequiredContent";
import { activateAllowed } from "../../components/wizard/ActivateStep";
import SettingsBilling from "../../pages/settings/SettingsBilling";
import SettingsLicence from "../../pages/settings/SettingsLicence";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import { editionText } from "../../utils/edition";
import { LICENSE_MODULE_REQUIRED_EVENT } from "../../utils/license";
import MacLicenceNotice from "../macos/MacLicenceNotice";
import { useMacLicenceGate } from "../macos/useMacLicenceGate";

const MSP = HOME.name;
const BY = { host: HOME.host, name: MSP };
const MANAGED = `Managed by ${MSP}`;
const ASK_PRO = `${MSP} looks after this PatchMon. Ask them about PRO features.`;
const MANAGER = ["can_manage_license", "can_manage_billing", "can_use_support"];

const unlicensed = (over = {}) => ({
	state: "unlicensed",
	trial: false,
	managed: false,
	source: "none",
	flags: [],
	days_left: {},
	provided_by: null,
	refused_renewal: null,
	licence: null,
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 5, max_hosts: null },
	limits: [],
	pools: [],
	modules: [],
	online: { enabled: true, last_error: null, notices: [] },
	actions: { activate: true, upload: true, request_file: true, release: false },
	...over,
});
const held = (licence, over = {}) =>
	unlicensed({
		state: "active",
		source: "online",
		licence: {
			licence_id: "lic_1",
			customer: "Harbour Dental",
			mode: "online",
			expires: "2027-01-21T12:00:00Z",
			term_end: "2126-12-25T00:00:00Z",
			...licence,
		},
		...over,
	});
const provided = (over) =>
	held({ plan: "msp_client", customer: MSP }, { provided_by: MSP, ...over });
const endedTrial = (over) =>
	held(
		{ plan: "pro", term_end: "2026-12-01T00:00:00Z" },
		{ state: "read_only", trial: true, ...over },
	);
const entitlementsOf = (status, by = BY) => ({
	state: status.state,
	trial: status.trial,
	plan: status.state === "active" ? status.licence.plan : undefined,
	edition: status.state === "active" ? "pro" : "community",
	modules: {},
	catalogue: [{ key: "pmvas", label: "CVE scanning" }],
	...(status.provided_by && { provided: true }),
	...(by && { managed_by: by }),
});

const show = (node, { status = unlicensed(), by = BY, routes = {} } = {}) => {
	auth.entitlements = entitlementsOf(status, by);
	const server = serve({
		"GET /license/status": status,
		"GET /license/entitlements": auth.entitlements,
		"GET /license/support": { support_tier: null },
		"GET /fleet-membership": joined(),
		"GET /community/links": { links: [] },
		...routes,
	});
	const wrapper = ({ children }) => (
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>{children}</MemoryRouter>
		</QueryClientProvider>
	);
	return typeof node === "function"
		? { server, ...renderHook(node, { wrapper }) }
		: { server, ...render(node, { wrapper }) };
};

const sellsNothing = (container) => {
	expect(container.querySelector('a[href*="portal.example"]')).toBeNull();
	expect(container.textContent).not.toMatch(
		/Community|Register|Buy|See prices|Compare plans|for free|Every core feature|Get a (new )?licence|support plan/,
	);
};

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	auth.permissions = MANAGER;
});

describe("the Licence page of a server that an MSP looks after", () => {
	it("names the MSP and sells nothing", async () => {
		const { container } = show(<SettingsLicence />);
		expect(await screen.findByText(MANAGED)).toBeInTheDocument();
		expect(screen.getByText(ASK_PRO)).toBeInTheDocument();
		expect(
			await screen.findByText(
				/which calls itself Example MSP \(not verified\)/,
			),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Apply licence" }),
		).not.toHaveClass("btn-primary");
		sellsNothing(container);
	});

	it("falls back to the address of a home without a name", async () => {
		show(<SettingsLicence />, { by: { host: HOME.host, name: null } });
		expect(
			await screen.findByText(`Managed by ${HOME.host}`),
		).toBeInTheDocument();
		expect(
			screen.getByText(new RegExp(`^${HOME.host} looks after`)),
		).toBeInTheDocument();
	});

	it("keeps its badge when the provided licence arrives", async () => {
		const { container } = show(<SettingsLicence />, { status: provided() });
		expect(await screen.findByText(MANAGED)).toBeInTheDocument();
		expect(screen.getByText("Active")).toBeInTheDocument();
		expect(screen.getByText(`Licence provided by ${MSP}`)).toBeInTheDocument();
		expect(screen.queryByText(ASK_PRO)).toBeNull();
		sellsNothing(container);
	});

	it("says that a trial has ended, without an offer", async () => {
		const { container } = show(<SettingsLicence />, { status: endedTrial() });
		expect(
			await screen.findByText(/Your PRO trial has ended/),
		).toBeInTheDocument();
		expect(screen.getByText(ASK_PRO)).toBeInTheDocument();
		expect(screen.getByText(MANAGED)).toBeInTheDocument();
		sellsNothing(container);
	});

	it("offers no new licence for a trial that was revoked", async () => {
		const { container } = show(<SettingsLicence />, {
			status: endedTrial({
				refused_renewal: { reason: "revoked", features_active: false },
			}),
		});
		expect(
			await screen.findByText("Your licence has been revoked"),
		).toBeInTheDocument();
		sellsNothing(container);
	});

	it.each([
		["paid", { plan: "pro" }, "Manage in portal"],
		[
			"Community Registered",
			{ plan: "community" },
			"Security is unlocked on 25 hosts",
		],
	])("is today's page with a %s licence of its own", async (_, own, text) => {
		show(<SettingsLicence />, { status: held(own), by: null });
		expect(await screen.findByText("Compare plans")).toBeInTheDocument();
		expect(screen.getByText(text)).toBeInTheDocument();
		expect(screen.queryByText(/Managed by|looks after/)).toBeNull();
	});

	it("is today's page again after leaving the fleet", async () => {
		let left = false;
		show(<SettingsLicence />, {
			routes: {
				"GET /license/entitlements": () =>
					entitlementsOf(unlicensed(), left ? null : BY),
				"GET /fleet-membership": () => (left ? membership() : joined()),
				"POST /fleet-membership/leave": () => {
					left = true;
					return membership();
				},
			},
		});
		fireEvent.click(await screen.findByRole("button", { name: "Leave fleet" }));
		expect(await screen.findByText("Compare plans")).toBeInTheDocument();
		expect(
			screen.getAllByRole("button", { name: "Register free" }).length,
		).toBeGreaterThan(0);
		expect(screen.getByRole("button", { name: "Buy PRO" })).toBeInTheDocument();
		expect(screen.queryByText(MANAGED)).toBeNull();
	});

	it("does not show an offer before it knows who looks after the server", async () => {
		let answer;
		show(<SettingsLicence />, {
			routes: {
				"GET /license/entitlements": () =>
					new Promise((resolve) => {
						answer = () => resolve(entitlementsOf(unlicensed()));
					}),
			},
		});
		await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
		expect(screen.queryByText("Buy PRO")).toBeNull();
		await act(async () => answer());
		expect(await screen.findByText(MANAGED)).toBeInTheDocument();
	});
});

describe.each([
	[
		"Billing",
		SettingsBilling,
		"can_manage_billing",
		`${MSP} looks after this PatchMon, so there is nothing to pay here. Ask them about billing.`,
		`Your licence is provided by ${MSP}, so there is nothing to pay here. Ask them about billing.`,
	],
	[
		"Support",
		SettingsSupport,
		"can_use_support",
		`${MSP} looks after this PatchMon. Ask them for support.`,
		`Your licence is provided by ${MSP}. Ask them for support.`,
	],
])("%s", (_, Page, permission, text, providedText) => {
	it.each([
		["Manage licence", MANAGER, 1],
		["this page only", [permission], 0],
	])("sends a person with %s to the MSP", async (_who, permissions, reads) => {
		auth.permissions = permissions;
		const { server, container } = show(<Page />);
		expect(await screen.findByText(text)).toBeInTheDocument();
		expect(screen.getByText(MANAGED)).toBeInTheDocument();
		expect(server.count("GET /license/status")).toBe(reads);
		sellsNothing(container);
	});

	it("keeps the badge with a provided licence, also without Manage licence", async () => {
		auth.permissions = [permission];
		show(<Page />, { status: provided() });
		expect(await screen.findByText(providedText)).toBeInTheDocument();
		expect(screen.getByText(MANAGED)).toBeInTheDocument();
	});

	it("shows what is wrong with a provided licence, but no fault for a trial that ended", async () => {
		const first = show(<Page />, { status: provided({ state: "read_only" }) });
		expect(await screen.findByText("Licence not active")).toBeInTheDocument();
		expect(screen.getByText(MANAGED)).toBeInTheDocument();
		first.unmount();
		const { container } = show(<Page />, { status: endedTrial() });
		expect(await screen.findByText(text)).toBeInTheDocument();
		expect(screen.queryByText("Licence not active")).toBeNull();
		sellsNothing(container);
	});

	it("is today's page with a licence of its own", async () => {
		show(<Page />, { status: held({ plan: "pro" }), by: null });
		expect((await screen.findAllByText("PRO")).length).toBeGreaterThan(0);
		expect(screen.queryByText(/looks after|Managed by/)).toBeNull();
	});
});

describe("the other places that name or sell a plan", () => {
	it("the dashboard shows no register banner", async () => {
		const { server, container } = show(<RegisterBanner />);
		await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
		expect(container).toBeEmptyDOMElement();
		expect(server.count("GET /license/status")).toBe(0);
	});

	it.each([
		["with", MANAGER],
		["without", []],
	])("a locked page names the MSP %s Manage licence", (_, permissions) => {
		auth.permissions = permissions;
		show(<UpgradeRequiredContent module="pmvas" />);
		expect(screen.getByText(ASK_PRO)).toBeInTheDocument();
		expect(screen.queryByRole("link")).toBeNull();
		expect(screen.queryByText("Ask an administrator.")).toBeNull();
	});

	it("a refused request says whom to ask, once that is known", () => {
		const refused = () =>
			act(() => {
				window.dispatchEvent(
					new CustomEvent(LICENSE_MODULE_REQUIRED_EVENT, {
						detail: { code: "module_not_available", module: "pmvas" },
					}),
				);
			});
		const { rerender } = show(() => useLicenseModuleRequired());
		const known = auth.entitlements;
		auth.entitlements = undefined;
		rerender();
		refused();
		expect(toast.warning).not.toHaveBeenCalled();
		auth.entitlements = known;
		rerender();
		refused();
		expect(toast.warning).toHaveBeenCalledWith(
			`This needs the CVE scanning module. Ask ${MSP}.`,
		);
	});

	it("a licence limit links nowhere", () => {
		const { container } = show(<LicenceLimitLink />);
		expect(container).toHaveTextContent(`Ask ${MSP} about it.`);
		expect(screen.queryByRole("link")).toBeNull();
	});

	it("macOS agents point to the MSP", () => {
		const { result } = show(() => useMacLicenceGate());
		expect(result.current.redirect()).toBe(false);
		const text = `macOS agents need a licence. Ask ${MSP}.`;
		expect(toast.info).toHaveBeenCalledWith(text);
		expect(goTo).not.toHaveBeenCalled();
		render(<MacLicenceNotice {...result.current} />);
		expect(screen.getByText(text)).toBeInTheDocument();
		expect(screen.queryByRole("button")).toBeNull();
	});

	it("the wizard has no plan step", () => {
		const status = unlicensed();
		const step = (by) =>
			activateAllowed({ status, entitlements: entitlementsOf(status, by) });
		expect(step(BY)).toBe(false);
		expect(step(null)).toBe(true);
	});

	it("the menu says Managed, and by whom when it is folded", async () => {
		for (const status of [unlicensed(), endedTrial(), provided()]) {
			const entitlements = entitlementsOf(status);
			expect(licenceEditionText(entitlements)).toBe("Managed");
			expect(editionText(entitlements)).toBe(MANAGED);
		}
		const { result } = show(() => useLicenceNav());
		await waitFor(() => expect(result.current.edition).toBe("Managed"));
		expect(result.current.label).toBe(`Licence: ${MANAGED}`);
	});
});
