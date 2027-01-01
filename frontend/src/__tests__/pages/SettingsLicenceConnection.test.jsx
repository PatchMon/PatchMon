import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import SettingsLicence, {
	SIGNUP_STATE_KEY,
} from "../../pages/settings/SettingsLicence";
import { licenseAPI } from "../../utils/api";
import {
	clearWaitingClaim,
	keepWaitingClaim,
	readWaitingClaim,
} from "../../utils/licenceClaimHandoff";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	info: vi.fn(),
}));
const auth = vi.hoisted(() => ({
	hasPermission: () => true,
	tenant: null,
	user: { id: "u1" },
}));
const settings = vi.hoisted(() => ({ value: {} }));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: settings.value }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	licenseAPI: {
		getStatus: vi.fn(),
		getEntitlements: vi.fn(),
		getReach: vi.fn(),
		activate: vi.fn(),
		redeemClaim: vi.fn(),
		inspectClaim: vi.fn(),
		downloadRequestFile: vi.fn(),
		upload: vi.fn(),
	},
}));

const CODE = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB";
const STATE = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC";
const ADDRESS = "licence.example.test (https, port 8443)";
const CVE = "For CVE scanning, also allow cve.example.test (https, port 443).";
const RETURN = `/settings/licence#claim=${CODE}&state=${STATE}`;

const status = (over = {}) => ({
	state: "unlicensed",
	trial: false,
	source: "none",
	managed: false,
	flags: [],
	licence: null,
	days_left: {},
	install: { install_id: "inst-1" },
	seats: { active_hosts_30d: 3, macos_agents: 0 },
	limits: [],
	modules: [],
	online: {
		enabled: true,
		notices: [],
	},
	services: {
		licence: { scheme: "https", host: "licence.example.test", port: "8443" },
		cve: { scheme: "https", host: "cve.example.test", port: "443" },
	},
	actions: { activate: true, upload: true, request_file: true },
	offline_files: false,
	...over,
});

const refusal = (code, httpStatus, error = "x") => ({
	response: { status: httpStatus, data: { code, error } },
});

const Place = () => {
	const { pathname, hash } = useLocation();
	return <output data-testid="place">{`${pathname}${hash}`}</output>;
};

const show = (value = status(), path = "/settings/licence") => {
	licenseAPI.getStatus.mockResolvedValue({ data: value });
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={[path]}>
				<ConfirmProvider>
					<SettingsLicence />
					<Place />
				</ConfirmProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const reach = (state) =>
	licenseAPI.getReach.mockResolvedValue({ data: { state } });

const original = window.location;
let assign;

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	auth.hasPermission = () => true;
	auth.user = { id: "u1" };
	settings.value = {
		admin_mode: false,
		client_portal_url: "https://portal.example.invalid",
	};
	licenseAPI.getEntitlements.mockResolvedValue({
		data: { state: "unlicensed", modules: {} },
	});
	licenseAPI.redeemClaim.mockResolvedValue({ data: {} });
	reach("reachable");
	assign = vi.fn();
	Object.defineProperty(window, "location", {
		configurable: true,
		value: { ...original, origin: "https://pm.example.invalid", assign },
	});
});

afterEach(() => {
	Object.defineProperty(window, "location", {
		configurable: true,
		value: original,
	});
});

const PROBLEMS = [
	["off", /PATCHMON_LICENSE_ONLINE=off/],
	["bad_address", /PATCHMON_LICENSE_SERVER_URL is set to an address/],
	["no_answer", /got no answer from licence\.example\.test/],
	["untrusted", /doesn't trust the certificate/],
];

describe("leaving for the portal", () => {
	it("asks nothing before a button is used, and leaves when the service answers", async () => {
		show();
		const button = await screen.findByRole("button", { name: "Buy PRO" });
		expect(licenseAPI.getReach).not.toHaveBeenCalled();
		fireEvent.click(button);
		await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
		expect(assign.mock.calls[0][0]).not.toContain("delivery");
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it.each(PROBLEMS)(
		"says so first when the connection is %s",
		async (state, reason) => {
			reach(state);
			show();
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			const dialog = await screen.findByRole("dialog", {
				name: "This server can't reach the licence service",
			});
			expect(within(dialog).getByText(reason)).toBeInTheDocument();
			expect(dialog).toHaveTextContent(ADDRESS);
			expect(dialog).toHaveTextContent(CVE);
			expect(dialog).toHaveTextContent(/Offline licences aren't available yet/);
			expect(assign).not.toHaveBeenCalled();
			fireEvent.click(
				within(dialog).getByRole("button", { name: "Stay here" }),
			);
			await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
			expect(assign).not.toHaveBeenCalled();

			fireEvent.click(screen.getByRole("button", { name: "Buy PRO" }));
			fireEvent.click(
				await screen.findByRole("button", { name: "Continue to the portal" }),
			);
			await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
			expect(assign.mock.calls[0][0]).not.toContain("delivery");
		},
	);

	it("names the offline file instead when this build can verify one", async () => {
		reach("no_answer");
		show(status({ offline_files: true }));
		fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
		const dialog = await screen.findByRole("dialog");
		expect(dialog).toHaveTextContent(/ask for an offline licence file/);
		expect(dialog).toHaveTextContent(
			/come with a paid licence, not with the free one/,
		);
		expect(dialog).toHaveTextContent(
			/still needs this server to reach cve\.example\.test/,
		);
		expect(dialog).not.toHaveTextContent(/aren't available yet/);
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Continue to the portal" }),
		);
		await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
		expect(new URL(assign.mock.calls[0][0]).searchParams.get("delivery")).toBe(
			"offline",
		);
	});

	it.each(["reachable", "failing"])(
		"does not ask for an offline file when the service is %s",
		async (state) => {
			reach(state);
			show(status({ offline_files: true }));
			fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
			if (state === "failing") {
				fireEvent.click(
					await screen.findByRole("button", { name: "Continue to the portal" }),
				);
			}
			await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
			expect(assign.mock.calls[0][0]).not.toContain("delivery");
		},
	);

	it("says that the service itself fails, without blaming the network", async () => {
		reach("failing");
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
		const dialog = await screen.findByRole("dialog", {
			name: "The licence service isn't working right now",
		});
		expect(dialog).not.toHaveTextContent(/Allow outbound/);
		expect(dialog).not.toHaveTextContent(/Offline licences/);
	});

	it("does not stand in the way when the check itself fails", async () => {
		licenseAPI.getReach.mockRejectedValue(new Error("down"));
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
		await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
	});

	it("shows that it is checking, and stays put when the page is left meanwhile", async () => {
		let answer;
		licenseAPI.getReach.mockReturnValue(
			new Promise((resolve) => {
				answer = resolve;
			}),
		);
		const { unmount } = show();
		fireEvent.click(await screen.findByRole("button", { name: "Buy PRO" }));
		expect(
			await screen.findByRole("button", { name: "Checking..." }),
		).toBeDisabled();
		unmount();
		await act(async () => answer({ data: { state: "reachable" } }));
		expect(assign).not.toHaveBeenCalled();
	});
});

const OFFLINE_STATES = ["off", "bad_address"];
const UNREACHABLE = refusal("license_server_unreachable", 502);

describe("coming back from the portal", () => {
	beforeEach(() => sessionStorage.setItem(SIGNUP_STATE_KEY, STATE));

	it.each(PROBLEMS)(
		"keeps the code and says why when the connection is %s",
		async (state, reason) => {
			reach(state);
			licenseAPI.redeemClaim.mockRejectedValueOnce(
				OFFLINE_STATES.includes(state)
					? refusal("license_online_disabled", 409)
					: refusal("license_server_unreachable", 502),
			);
			show(status(), RETURN);
			expect(
				await screen.findByText(
					"Your licence is registered, but it couldn't be installed on this server",
				),
			).toBeInTheDocument();
			expect(screen.getByText(reason)).toBeInTheDocument();
			expect(
				screen.getByText(/Offline licences aren't available yet/),
			).toBeInTheDocument();
			expect(document.body).toHaveTextContent(ADDRESS);
			expect(document.body).toHaveTextContent(CVE);
			expect(
				screen.queryByRole("button", { name: /Download licence request/ }),
			).toBeNull();
			expect(screen.getByTestId("place")).toHaveTextContent(
				/^\/settings\/licence$/,
			);
			expect(document.body).not.toHaveTextContent(CODE);
			expect(licenseAPI.redeemClaim).toHaveBeenCalledTimes(1);
			expect(readWaitingClaim("u1")).toMatchObject({
				code: CODE,
				trusted: true,
			});

			reach("reachable");
			fireEvent.click(screen.getByRole("button", { name: "Try again" }));
			await waitFor(() =>
				expect(licenseAPI.redeemClaim).toHaveBeenCalledTimes(2),
			);
			expect(licenseAPI.redeemClaim).toHaveBeenLastCalledWith(CODE, false);
			await waitFor(() =>
				expect(screen.queryByRole("button", { name: "Try again" })).toBeNull(),
			);
			expect(readWaitingClaim("u1")).toBeNull();
		},
	);

	it("installs without a check first, however slow the service is", async () => {
		reach("no_answer");
		show(status(), RETURN);
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith("Licence installed"),
		);
		expect(licenseAPI.getReach).not.toHaveBeenCalled();
		expect(readWaitingClaim("u1")).toBeNull();
	});

	it("blames the clock, not the network, for a certificate out of date", async () => {
		reach("clock");
		licenseAPI.redeemClaim.mockRejectedValue(UNREACHABLE);
		show(status(), RETURN);
		expect(
			await screen.findByText(/The server's clock may be wrong/),
		).toBeInTheDocument();
		expect(document.body).not.toHaveTextContent(/HTTPS inspection/);
		expect(document.body).not.toHaveTextContent(/allow outbound/);
	});

	it.each([
		["another licence", { licence_id: "lic_2", key_hint: "AAAA" }],
		[
			"the same licence with a new key",
			{ licence_id: "lic_1", key_hint: "BBBB" },
		],
	])(
		"drops the notice when the server turns out to hold %s",
		async (_name, licence) => {
			const before = {
				licence_id: "lic_1",
				key_hint: "AAAA",
				plan: "community",
			};
			licenseAPI.redeemClaim.mockImplementation(() => {
				licenseAPI.getStatus.mockResolvedValue({
					data: status({
						state: "active",
						source: "online",
						licence: { ...before, ...licence },
					}),
				});
				return Promise.reject(UNREACHABLE);
			});
			show(
				status({ state: "active", source: "online", licence: before }),
				RETURN,
			);
			await waitFor(() => expect(licenseAPI.getReach).toHaveBeenCalled());
			await waitFor(() => expect(readWaitingClaim("u1")).toBeNull());
			expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
		},
	);

	it("replaces nothing on Try again when somebody installed a licence meanwhile", async () => {
		reach("no_answer");
		licenseAPI.redeemClaim.mockRejectedValue(UNREACHABLE);
		show(status(), RETURN);
		const again = await screen.findByRole("button", { name: "Try again" });
		await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalledTimes(2));
		licenseAPI.getStatus.mockResolvedValue({
			data: status({
				state: "active",
				source: "online",
				licence: { licence_id: "lic_9", key_hint: "ZZZZ", plan: "pro" },
			}),
		});
		fireEvent.click(again);
		await waitFor(() =>
			expect(toast.info).toHaveBeenCalledWith(
				expect.stringMatching(/has changed meanwhile/),
			),
		);
		expect(licenseAPI.redeemClaim).toHaveBeenCalledTimes(1);
		expect(readWaitingClaim("u1")).toBeNull();
	});

	it("asks on Try again when it can't tell which licence is held", async () => {
		reach("no_answer");
		licenseAPI.redeemClaim.mockRejectedValue(UNREACHABLE);
		licenseAPI.inspectClaim.mockResolvedValue({ data: { plan_key: "pro" } });
		show(status(), RETURN);
		const again = await screen.findByRole("button", { name: "Try again" });
		await waitFor(() => expect(licenseAPI.getStatus).toHaveBeenCalledTimes(2));
		licenseAPI.getStatus.mockRejectedValue(new Error("down"));
		fireEvent.click(again);
		expect(
			await screen.findByRole("dialog", { name: /Install the licence/ }),
		).toBeInTheDocument();
		expect(licenseAPI.redeemClaim).toHaveBeenCalledTimes(1);
	});

	it("finishes the wizard when Try again installs the licence", async () => {
		sessionStorage.setItem("patchmon.licence.signup_from_wizard", "1");
		reach("no_answer");
		licenseAPI.redeemClaim.mockRejectedValueOnce(UNREACHABLE);
		show(status(), RETURN);
		fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
		await waitFor(() =>
			expect(screen.getByTestId("place")).toHaveTextContent(/^\/$/),
		);
	});

	it("keeps no code when the person signs out during the install", async () => {
		let fail;
		licenseAPI.redeemClaim.mockReturnValue(
			new Promise((_resolve, reject) => {
				fail = reject;
			}),
		);
		show(status(), RETURN);
		await waitFor(() => expect(licenseAPI.redeemClaim).toHaveBeenCalled());
		clearWaitingClaim();
		await act(async () => fail(UNREACHABLE));
		await waitFor(() => expect(licenseAPI.getReach).toHaveBeenCalled());
		expect(readWaitingClaim("u1")).toBeNull();
	});

	it("shows the offline steps when this build can verify offline files", async () => {
		reach("no_answer");
		licenseAPI.redeemClaim.mockRejectedValue(UNREACHABLE);
		show(status({ offline_files: true }), RETURN);
		expect(
			await screen.findByRole("button", { name: /Download licence request/ }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /this server's page/ }),
		).toHaveAttribute(
			"href",
			"https://portal.example.invalid/patchmon/self-hosted/setup?install=inst-1",
		);
		expect(screen.queryByText(/aren't available yet/)).toBeNull();
		expect(screen.getByText(/We sign each file by hand/)).toBeInTheDocument();
		expect(
			screen.getByText(/An offline file covers the licence only/),
		).toHaveTextContent("cve.example.test (https, port 443)");
		licenseAPI.upload.mockResolvedValue({ data: {} });
		fireEvent.change(screen.getByTestId("licence-file-input"), {
			target: { files: [new File(["x"], "a.pmlic")] },
		});
		await waitFor(() => expect(readWaitingClaim("u1")).toBeNull());
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
	});

	it.each([
		["license_server_unreachable", 502],
		["license_service_unavailable", 503],
		["rate_limited", 429],
	])("keeps the code when the install answers %s", async (code, http) => {
		licenseAPI.redeemClaim.mockRejectedValue(refusal(code, http));
		show(status(), RETURN);
		expect(
			await screen.findByRole("button", { name: "Try again" }),
		).toBeInTheDocument();
		expect(readWaitingClaim("u1")?.code).toBe(CODE);
		expect(Boolean(screen.queryByText(/For the licence, allow outbound/))).toBe(
			code === "license_server_unreachable",
		);
	});

	it("drops the code and shows the reason when the service refuses it", async () => {
		licenseAPI.redeemClaim.mockRejectedValue(
			refusal("claim_expired", 410, "This link has expired."),
		);
		show(status(), RETURN);
		expect(
			await screen.findByText("This link has expired."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
		expect(readWaitingClaim("u1")).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
		expect(screen.queryByText("This link has expired.")).toBeNull();
	});

	it("asks again before it installs a link this browser did not start", async () => {
		sessionStorage.clear();
		reach("off");
		licenseAPI.inspectClaim.mockRejectedValueOnce(
			refusal("license_online_disabled", 409),
		);
		show(status(), RETURN);
		expect(
			await screen.findByText(
				"The licence from the PatchMon portal couldn't be installed on this server",
			),
		).toBeInTheDocument();
		reach("reachable");
		licenseAPI.inspectClaim.mockResolvedValue({ data: { plan_key: "pro" } });
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(
			await screen.findByRole("dialog", { name: /Install the licence/ }),
		).toBeInTheDocument();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("keeps the code of a link when the page is left during the check", async () => {
		sessionStorage.clear();
		let answer;
		licenseAPI.inspectClaim.mockReturnValue(
			new Promise((resolve) => {
				answer = resolve;
			}),
		);
		const { unmount } = show(status(), RETURN);
		await waitFor(() => expect(licenseAPI.inspectClaim).toHaveBeenCalled());
		unmount();
		await act(async () => answer({ data: {} }));
		expect(readWaitingClaim("u1")?.code).toBe(CODE);
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
	});

	it("tells someone without the permission that nothing was installed", async () => {
		auth.hasPermission = (p) => p === "can_manage_billing";
		show(status(), RETURN);
		expect(
			await screen.findByText(/Your role can't install a licence/),
		).toBeInTheDocument();
		expect(licenseAPI.getReach).not.toHaveBeenCalled();
		expect(licenseAPI.redeemClaim).not.toHaveBeenCalled();
		expect(readWaitingClaim("u1")).toBeNull();
	});

	it("leaves PatchMon Cloud as it was", async () => {
		settings.value = { ...settings.value, admin_mode: true };
		licenseAPI.redeemClaim.mockRejectedValue(refusal("license_managed", 403));
		show(status({ managed: true }), RETURN);
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith(
				"Your licence is managed by PatchMon Cloud.",
			),
		);
		expect(licenseAPI.getReach).not.toHaveBeenCalled();
		expect(readWaitingClaim("u1")).toBeNull();
	});
});

describe("a code that waits", () => {
	const claim = { code: CODE, trusted: true, state: "no_answer", held: " " };

	it("is still there after a reload, without a new check", async () => {
		keepWaitingClaim(claim, "u1");
		show();
		expect(
			await screen.findByRole("button", { name: "Try again" }),
		).toBeInTheDocument();
		expect(licenseAPI.getReach).not.toHaveBeenCalled();
	});

	it("belongs to one person and does not wait for ever", () => {
		keepWaitingClaim(claim, "u1", 1000);
		expect(readWaitingClaim("u1", 1000 + 59 * 60 * 1000)?.code).toBe(CODE);
		expect(readWaitingClaim("u1", 1000 + 61 * 60 * 1000)).toBeNull();
		keepWaitingClaim(claim, "u1", 1000);
		expect(readWaitingClaim("u2", 1000)).toBeNull();
		expect(readWaitingClaim("u1", 1000)).toBeNull();
	});
});

describe("Apply licence", () => {
	const open = async (tab) => {
		fireEvent.click(
			await screen.findByRole("button", { name: "Apply licence" }),
		);
		fireEvent.click(screen.getByRole("radio", { name: tab }));
	};

	it("offers no offline steps when this build can't verify offline files", async () => {
		show();
		await open("Offline file");
		const dialog = screen.getByRole("dialog");
		expect(dialog).toHaveTextContent(/Offline licences aren't available yet/);
		expect(dialog).toHaveTextContent(ADDRESS);
		expect(dialog).toHaveTextContent(CVE);
		expect(
			screen.queryByRole("button", { name: /Upload licence file/ }),
		).toBeNull();
	});

	it("explains a server that is kept offline", async () => {
		reach("bad_address");
		show(
			status({
				online: { enabled: false, notices: [] },
				actions: { activate: false, upload: true, request_file: true },
			}),
		);
		await open("Licence key");
		expect(
			await screen.findByText(
				/PATCHMON_LICENSE_SERVER_URL is set to an address/,
			),
		).toBeInTheDocument();
	});

	it("explains a key that could not be activated for want of a connection", async () => {
		reach("no_answer");
		licenseAPI.activate.mockRejectedValue(
			refusal("license_server_unreachable", 502),
		);
		show();
		await open("Licence key");
		fireEvent.change(screen.getByLabelText("Licence key"), {
			target: { value: "PMK1-ABCD" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		expect(await screen.findByText(/got no answer from/)).toBeInTheDocument();
		expect(
			screen.getByText(/Offline licences aren't available yet/),
		).toBeInTheDocument();
	});

	it("takes an old explanation away on the next submit", async () => {
		reach("no_answer");
		licenseAPI.activate.mockRejectedValueOnce(UNREACHABLE);
		show();
		await open("Licence key");
		fireEvent.change(screen.getByLabelText("Licence key"), {
			target: { value: "PMK1-ABCD" },
		});
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		expect(await screen.findByText(/got no answer from/)).toBeInTheDocument();
		licenseAPI.activate.mockRejectedValueOnce(
			refusal("activation_refused", 422),
		);
		fireEvent.click(screen.getByRole("button", { name: "Activate" }));
		await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(2));
		expect(screen.queryByText(/got no answer from/)).toBeNull();
	});

	it("keeps a pasted claim code and points to the Offline file tab", async () => {
		reach("no_answer");
		licenseAPI.inspectClaim.mockRejectedValue(
			refusal("license_server_unreachable", 502),
		);
		show(status({ offline_files: true }));
		await open("Claim code");
		fireEvent.change(screen.getByLabelText("Enter claim code"), {
			target: { value: CODE },
		});
		fireEvent.click(screen.getByRole("button", { name: "Install" }));
		expect(
			await screen.findByText(/use the Offline file tab/),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Enter claim code")).toHaveValue(CODE);
	});
});
