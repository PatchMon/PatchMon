import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ user: null, permissions: [] }));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: auth.user,
		hasPermission: (p) => auth.permissions.includes(p),
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	accountLinkAPI: { getStatus: vi.fn(), cloudStart: vi.fn() },
}));

import ConnectBanner from "../../components/licence/ConnectBanner";
import { accountLinkAPI } from "../../utils/api";

const PORTAL = "https://portal.example.invalid";
const BOTH = "Connect your PatchMon account to see billing and support here.";

const status = ({ me, ...rest } = {}) => ({
	available: true,
	reason: null,
	deployment: "cloud",
	server: { status: "active", company: "Example Ltd" },
	me: {
		status: "none",
		as: null,
		scopes: [],
		missing: ["billing", "tickets"],
		can_connect: true,
		available: ["billing", "tickets"],
		...me,
	},
	portal_url: PORTAL,
	...rest,
});
const answer = (over) =>
	accountLinkAPI.getStatus.mockResolvedValue({ data: status(over) });

const show = () => {
	const client = new QueryClient();
	const page = () => (
		<QueryClientProvider client={client}>
			<ConnectBanner />
		</QueryClientProvider>
	);
	const view = render(page());
	return { ...view, again: () => view.rerender(page()) };
};
const settle = () => act(() => new Promise((r) => setTimeout(r, 20)));
const expectNothing = async (view, asked = 1) => {
	await settle();
	expect(accountLinkAPI.getStatus).toHaveBeenCalledTimes(asked);
	expect(view.container).toBeEmptyDOMElement();
};

const originalLocation = window.location;
const assign = vi.fn();
let stored;

beforeEach(() => {
	vi.clearAllMocks();
	stored = {};
	localStorage.getItem.mockImplementation((k) => stored[k] ?? null);
	localStorage.setItem.mockImplementation((k, v) => {
		stored[k] = String(v);
	});
	sessionStorage.clear();
	auth.user = { id: "u1" };
	auth.permissions = ["can_manage_billing", "can_use_support"];
	settings.value = {
		admin_mode: true,
		billing_portal: true,
		client_portal_url: PORTAL,
	};
	answer();
	Object.defineProperty(window, "location", {
		configurable: true,
		value: { ...originalLocation, assign },
	});
});
afterEach(() => {
	Object.defineProperty(window, "location", {
		configurable: true,
		value: originalLocation,
	});
});

describe("ConnectBanner", () => {
	it("offers Connect to a billing manager who is not connected", async () => {
		show();
		expect(
			await screen.findByRole("region", { name: BOTH }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Connect" })).toBeEnabled();
	});

	it("starts Connect and comes back to Billing", async () => {
		const url = `${PORTAL}/patchmon/handoff?ctx=acme&state=state-1`;
		accountLinkAPI.cloudStart.mockResolvedValue({ data: { url } });
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Connect" }));
		await waitFor(() => expect(assign).toHaveBeenCalledWith(url));
		expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
			"/settings/billing",
			null,
		);
	});

	it.each([
		["billing", { missing: ["billing"] }, {}, "/settings/billing"],
		["support", { missing: ["tickets"] }, {}, "/settings/support"],
		[
			"support",
			{ missing: ["billing", "tickets"] },
			{ billing_portal: false },
			"/settings/support",
		],
	])(
		"names only what there is to see: %s (%#)",
		async (what, me, extra, returnPath) => {
			settings.value = { ...settings.value, ...extra };
			answer({ me });
			accountLinkAPI.cloudStart.mockRejectedValue(new Error("offline"));
			show();
			expect(
				await screen.findByText(
					`Connect your PatchMon account to see ${what} here.`,
				),
			).toBeInTheDocument();
			fireEvent.click(screen.getByRole("button", { name: "Connect" }));
			await waitFor(() =>
				expect(accountLinkAPI.cloudStart).toHaveBeenCalledWith(
					returnPath,
					null,
				),
			);
		},
	);

	it("says why Connect did not start, and stays", async () => {
		accountLinkAPI.cloudStart.mockRejectedValue(
			Object.assign(new Error("503"), {
				response: { status: 503, data: { code: "temporarily_unavailable" } },
			}),
		);
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Connect" }));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			/cannot be reached/,
		);
		expect(screen.getByRole("button", { name: "Connect" })).toBeEnabled();
		expect(assign).not.toHaveBeenCalled();
	});

	it("stays away once dismissed, for that person only", async () => {
		const first = show();
		fireEvent.click(await screen.findByRole("button", { name: /^Dismiss/ }));
		expect(first.container).toBeEmptyDOMElement();
		first.unmount();
		await expectNothing(show());

		auth.user = { id: "u2" };
		show();
		expect(await screen.findByText(BOTH)).toBeInTheDocument();
	});

	it("still goes away when the browser keeps nothing", async () => {
		localStorage.getItem.mockImplementation(() => {
			throw new Error("blocked");
		});
		localStorage.setItem.mockImplementation(() => {
			throw new Error("blocked");
		});
		const view = show();
		fireEvent.click(await screen.findByRole("button", { name: /^Dismiss/ }));
		expect(view.container).toBeEmptyDOMElement();
	});

	it("shows the next person their own offer in the same tab", async () => {
		const view = show();
		fireEvent.click(await screen.findByRole("button", { name: /^Dismiss/ }));
		auth.user = { id: "u2" };
		view.again();
		expect(await screen.findByText(BOTH)).toBeInTheDocument();
	});

	it.each([
		["self-hosted", { admin_mode: false }, ["can_manage_billing"]],
		["settings that have not loaded", null, ["can_manage_billing"]],
		["somebody without Manage billing", {}, ["can_use_support"]],
	])("asks nothing for %s", async (_name, extra, permissions) => {
		settings.value = extra && { ...settings.value, ...extra };
		auth.permissions = permissions;
		await expectNothing(show(), 0);
	});

	it.each([
		["the link is switched off", { available: false, reason: "switched_off" }],
		["there is no licence yet", { available: false, reason: "no_licence" }],
		["they are connected", { me: { status: "linked", browser: "known" } }],
		["this browser is not known", { me: { status: "linked" } }],
		["their connection has ended", { me: { status: "reconnect" } }],
		["they may not connect", { me: { can_connect: false } }],
		["there is nothing to see", { me: { missing: [] } }],
		[
			"they are at the workspace's own domain",
			{ me: { browser: "other_address" } },
		],
	])("shows nothing when %s", async (_name, over) => {
		answer(over);
		await expectNothing(show());
	});

	it("shows nothing when the status cannot be read", async () => {
		accountLinkAPI.getStatus.mockRejectedValue(new Error("Network Error"));
		await expectNothing(show());
	});
});
