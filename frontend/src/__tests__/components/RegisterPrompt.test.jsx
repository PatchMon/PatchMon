import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	dismissRegisterPrompt,
	REGISTER_DISMISS_MS,
	RegisterBanner,
	registerPromptDismissed,
} from "../../components/licence/RegisterPrompt";
import { licenseAPI } from "../../utils/api";
import { SIGNUP_STATE_KEY } from "../../utils/licenceSignup";

const auth = vi.hoisted(() => ({
	value: {
		canManageLicense: () => true,
		entitlements: { state: "unlicensed", cloud: false },
		user: { id: "u1" },
	},
}));
const settings = vi.hoisted(() => ({ value: { admin_mode: false } }));

vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth.value }));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	licenseAPI: { getStatus: vi.fn() },
}));

const STATUS = {
	state: "unlicensed",
	managed: false,
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 7, macos_agents: 1 },
};
const TEXT = "Unlock security on 25 hosts for free";
const DETAIL =
	"CVE scanning and the macOS agent. Patching stays free on unlimited hosts.";

const renderBanner = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<RegisterBanner />
		</QueryClientProvider>,
	);

describe("RegisterBanner", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		const stored = {};
		localStorage.getItem.mockImplementation((k) => stored[k] ?? null);
		localStorage.setItem.mockImplementation((k, v) => {
			stored[k] = String(v);
		});
		sessionStorage.clear();
		auth.value = {
			canManageLicense: () => true,
			entitlements: { state: "unlicensed", cloud: false },
			user: { id: "u1" },
		};
		settings.value = { admin_mode: false };
		licenseAPI.getStatus.mockResolvedValue({ data: STATUS });
	});

	it("invites an unlicensed self-hosted install to register and opens the portal signup", async () => {
		const assign = vi.fn();
		const original = window.location;
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...original, origin: "https://pm.example.invalid", assign },
		});
		try {
			renderBanner();
			expect(await screen.findByText(TEXT)).toBeInTheDocument();
			expect(screen.getByText(DETAIL)).toBeInTheDocument();
			fireEvent.click(screen.getByRole("button", { name: "Register free" }));
			await waitFor(() => expect(assign).toHaveBeenCalled());
			const url = new URL(assign.mock.calls[0][0]);
			expect(url.pathname).toBe("/customer-signup");
			expect(url.searchParams.get("install")).toBe("inst-1");
			expect(url.searchParams.get("hosts")).toBe("7");
			expect(url.searchParams.get("macs")).toBe("1");
			expect(url.searchParams.get("return")).toBe("https://pm.example.invalid");
			expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBe(
				url.searchParams.get("state"),
			);
		} finally {
			Object.defineProperty(window, "location", {
				configurable: true,
				value: original,
			});
		}
	});

	it("stays away once dismissed, per user, for 30 days", async () => {
		renderBanner();
		fireEvent.click(await screen.findByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText(TEXT)).toBeNull();
		const now = Date.now();
		expect(registerPromptDismissed("u1", now)).toBe(true);
		expect(registerPromptDismissed("u2", now)).toBe(false);
		expect(registerPromptDismissed("u1", now + REGISTER_DISMISS_MS + 1)).toBe(
			false,
		);
	});

	it("comes back after 30 days", async () => {
		dismissRegisterPrompt("u1", Date.now() - REGISTER_DISMISS_MS - 1000);
		renderBanner();
		expect(await screen.findByText(TEXT)).toBeInTheDocument();
	});

	it("does not show on Cloud, on a licensed install or to users who cannot manage the licence", async () => {
		for (const value of [
			{ ...auth.value, entitlements: { state: "unlicensed", cloud: true } },
			{ ...auth.value, entitlements: { state: "active", cloud: false } },
			{ ...auth.value, canManageLicense: () => false },
		]) {
			auth.value = value;
			const { unmount } = renderBanner();
			await Promise.resolve();
			expect(screen.queryByText(TEXT)).toBeNull();
			unmount();
		}
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});
});

describe("RegisterBanner on a server with a licence", () => {
	it.each(["active", "grace", "read_only", "invalid"])(
		"stays away when the licence is %s, whichever answer says so",
		async (state) => {
			localStorage.getItem.mockImplementation(() => null);
			settings.value = { admin_mode: false };
			for (const [cached, current] of [
				[state, state],
				["unlicensed", state],
				[state, "unlicensed"],
			]) {
				auth.value = {
					canManageLicense: () => true,
					entitlements: { state: cached, cloud: false },
					user: { id: "u1" },
				};
				licenseAPI.getStatus.mockClear();
				licenseAPI.getStatus.mockResolvedValue({
					data: { ...STATUS, state: current },
				});
				const { unmount } = renderBanner();
				if (cached === "unlicensed") {
					await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalled());
				}
				await act(async () => {});
				expect(screen.queryByText(TEXT)).toBeNull();
				expect(
					screen.queryByRole("button", { name: "Register free" }),
				).toBeNull();
				unmount();
			}
		},
	);
});
