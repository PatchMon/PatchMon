import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	createModuleToastThrottle,
	LicenceBanner,
	useLicenseModuleRequired,
} from "../../components/licence/LicenceNotices";
import ModuleGate from "../../components/ModuleGate";
import api from "../../utils/api";
import {
	LICENSE_MODULE_REQUIRED_EVENT,
	licenseErrorMessage,
	queryRetryDelay,
	shouldRetryQuery,
} from "../../utils/license";

const toast = vi.hoisted(() => ({
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
	info: vi.fn(),
}));
const auth = vi.hoisted(() => ({
	canManageLicense: () => false,
	hasModule: () => true,
	entitlements: null,
}));

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../pages/UpgradeRequired", () => ({
	default: ({ module }) => <div>upgrade:{module}</div>,
}));

const fire = (detail) =>
	act(() => {
		window.dispatchEvent(
			new CustomEvent(LICENSE_MODULE_REQUIRED_EVENT, { detail }),
		);
	});

const failWith = (status, data) => (config) =>
	Promise.reject(
		Object.assign(new Error(`status ${status}`), {
			config,
			response: { status, data, headers: {}, config },
		}),
	);

describe("402 response interceptor", () => {
	let originalAdapter;
	let events;
	const listener = (e) => events.push(e.detail);

	beforeEach(() => {
		originalAdapter = api.defaults.adapter;
		events = [];
		window.addEventListener(LICENSE_MODULE_REQUIRED_EVENT, listener);
	});
	afterEach(() => {
		api.defaults.adapter = originalAdapter;
		window.removeEventListener(LICENSE_MODULE_REQUIRED_EVENT, listener);
	});

	it("dispatches the event with the body and does not redirect", async () => {
		const body = {
			error: "module not available",
			code: "module_not_available",
			module: "eeone",
			state: "unlicensed",
		};
		api.defaults.adapter = failWith(402, body);
		const before = window.location.href;
		const sessionExpired = vi.fn();
		window.addEventListener("auth:session-expired", sessionExpired);
		await expect(api.get("/anything")).rejects.toMatchObject({
			response: { status: 402 },
		});
		window.removeEventListener("auth:session-expired", sessionExpired);
		expect(events).toEqual([body]);
		expect(window.location.href).toBe(before);
		expect(sessionExpired).not.toHaveBeenCalled();
	});

	it("dispatches for host and module limit bodies", async () => {
		api.defaults.adapter = failWith(402, {
			code: "host_limit_reached",
			max_hosts: 10,
			active_hosts_30d: 10,
		});
		await expect(api.post("/hosts", {})).rejects.toBeTruthy();
		expect(events[0].code).toBe("host_limit_reached");
	});

	it("treats a legacy 403 module_not_available the same way", async () => {
		api.defaults.adapter = failWith(403, {
			code: "module_not_available",
			module: "eeone",
		});
		await expect(api.get("/x")).rejects.toBeTruthy();
		expect(events).toHaveLength(1);
	});

	it("ignores an ordinary 403", async () => {
		api.defaults.adapter = failWith(403, { code: "forbidden" });
		await expect(api.get("/x")).rejects.toBeTruthy();
		expect(events).toHaveLength(0);
	});
});

describe("query retries", () => {
	it("never retries a 402", () => {
		expect(shouldRetryQuery(0, { response: { status: 402 } })).toBe(false);
	});

	it("retries other failures once", () => {
		expect(shouldRetryQuery(0, { response: { status: 500 } })).toBe(true);
		expect(shouldRetryQuery(1, { response: { status: 500 } })).toBe(false);
	});

	it("keeps retrying a busy calendar after its Retry-After", () => {
		const busy = {
			response: {
				status: 429,
				data: { code: "calendar_busy" },
				headers: { "retry-after": "5" },
			},
		};
		expect(shouldRetryQuery(2, busy)).toBe(true);
		expect(shouldRetryQuery(3, busy)).toBe(false);
		expect(queryRetryDelay(0, busy)).toBe(5000);
		expect(
			queryRetryDelay(0, {
				response: { status: 429, data: { code: "calendar_busy" } },
			}),
		).toBe(5000);
		expect(queryRetryDelay(1, { response: { status: 500 } })).toBe(2000);
		expect(shouldRetryQuery(1, { response: { status: 429 } })).toBe(false);
	});
});

describe("module toast throttle", () => {
	it("allows one toast per module per minute", () => {
		const allow = createModuleToastThrottle();
		expect(allow("a", 0)).toBe(true);
		expect(allow("a", 30_000)).toBe(false);
		expect(allow("b", 30_000)).toBe(true);
		expect(allow("a", 60_000)).toBe(true);
	});
});

const Listener = () => {
	useLicenseModuleRequired();
	return null;
};

const renderWithClient = (ui) => {
	const queryClient = new QueryClient();
	const spy = vi.spyOn(queryClient, "invalidateQueries");
	render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>{ui}</MemoryRouter>
		</QueryClientProvider>,
	);
	return spy;
};

describe("license:module-required listener", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.canManageLicense = () => false;
		auth.entitlements = {
			catalogue: [{ key: "eeone", label: "Server label one", ee: true }],
		};
	});

	it("toasts once per module per minute and invalidates entitlements", () => {
		const spy = renderWithClient(<Listener />);
		const detail = {
			code: "module_not_available",
			module: "eeone",
			state: "unlicensed",
		};
		fire(detail);
		fire(detail);
		expect(toast.warning).toHaveBeenCalledTimes(1);
		expect(toast.warning).toHaveBeenCalledWith(
			"This needs the Server label one module. Ask an administrator.",
		);
		expect(spy).toHaveBeenCalledTimes(2);
		expect(spy).toHaveBeenCalledWith({ queryKey: ["license"] });
	});

	it("does not toast for a limit body but still invalidates", () => {
		const spy = renderWithClient(<Listener />);
		fire({ code: "host_limit_reached", max_hosts: 1, active_hosts_30d: 1 });
		expect(toast.warning).not.toHaveBeenCalled();
		expect(spy).toHaveBeenCalledTimes(1);
	});
});

describe("ModuleGate", () => {
	beforeEach(() => {
		auth.hasModule = () => true;
	});

	it("renders children when the module is present", () => {
		renderWithClient(
			<ModuleGate module="eeone">
				<div>content</div>
			</ModuleGate>,
		);
		expect(screen.getByText("content")).toBeInTheDocument();
	});

	it("renders the upgrade screen when the module is absent", () => {
		auth.hasModule = () => false;
		renderWithClient(
			<ModuleGate module="eeone">
				<div>content</div>
			</ModuleGate>,
		);
		expect(screen.getByText("upgrade:eeone")).toBeInTheDocument();
	});

	it.each([
		[
			"402",
			{ code: "module_not_available", module: "eeone", state: "unlicensed" },
		],
		["legacy 403", { code: "module_not_available", module: "eeone" }],
	])("switches to the upgrade screen on a %s refusal", (_label, detail) => {
		renderWithClient(
			<ModuleGate module="eeone">
				<div>content</div>
			</ModuleGate>,
		);
		fire(detail);
		expect(screen.getByText("upgrade:eeone")).toBeInTheDocument();
	});

	it("keeps children for a read-only refusal or another module", () => {
		renderWithClient(
			<ModuleGate module="eeone">
				<div>content</div>
			</ModuleGate>,
		);
		fire({ code: "module_not_available", module: "eeone", state: "read_only" });
		fire({ code: "module_not_available", module: "other" });
		expect(screen.getByText("content")).toBeInTheDocument();
	});
});

describe("LicenceBanner", () => {
	beforeEach(() => {
		sessionStorage.clear();
	});

	it("shows the server banner to licence managers and dismisses per session", () => {
		auth.canManageLicense = () => true;
		auth.entitlements = {
			banner: { level: "warning", message: "Your licence is in grace." },
		};
		renderWithClient(<LicenceBanner />);
		expect(screen.getByText(/Your licence is in grace\./)).toBeInTheDocument();
		act(() => {
			screen.getByRole("button", { name: "Dismiss licence notice" }).click();
		});
		expect(screen.queryByText(/Your licence is in grace\./)).toBeNull();
		expect(sessionStorage.getItem("licence_banner_dismissed")).toBe(
			"Your licence is in grace.",
		);
	});

	it("is hidden from users without can_manage_license", () => {
		auth.canManageLicense = () => false;
		auth.entitlements = {
			banner: { level: "danger", message: "Read-only." },
		};
		renderWithClient(<LicenceBanner />);
		expect(screen.queryByText(/Read-only\./)).toBeNull();
	});
});

describe("licenseErrorMessage", () => {
	it("maps known codes and reports attempts left", () => {
		expect(
			licenseErrorMessage(
				{ response: { data: { code: "invalid_code", attempts_remaining: 2 } } },
				"x",
			),
		).toBe("That code is not right. 2 attempts left.");
		expect(
			licenseErrorMessage({ response: { data: { code: "unknown_kid" } } }, "x"),
		).toMatch(/Update PatchMon/);
	});

	it("falls back to the server error, then the fallback", () => {
		expect(
			licenseErrorMessage(
				{ response: { data: { code: "other", error: "server says" } } },
				"x",
			),
		).toBe("server says");
		expect(licenseErrorMessage(undefined, "fallback")).toBe("fallback");
	});
});
