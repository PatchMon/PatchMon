import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ permissions: [] }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ hasPermission: (p) => auth.permissions.includes(p) }),
}));
vi.mock("../../utils/api", async (orig) => ({
	...(await orig()),
	licenseAPI: {
		getEntitlements: vi.fn(),
		getStatus: vi.fn(),
		getSupport: vi.fn(),
		refresh: vi.fn(),
	},
}));

import {
	usePurchaseWait,
	WAIT_LIMIT_MS,
	WAIT_POLL_MS,
} from "../../hooks/usePurchaseWait";
import { licenseAPI } from "../../utils/api";

const ALL = ["can_manage_license", "can_use_support"];
const STATUS = {
	managed: false,
	licence: { plan: "pro", licence_id: "l1" },
	support_tier: "community",
	seats: { max_hosts: null, active_hosts_30d: 3 },
	limits: [{ key: "pmvas", limit: 10, used: 2 }],
	actions: { refresh: true },
};

let visibility = "visible";
const setVisible = async (visible) => {
	visibility = visible ? "visible" : "hidden";
	await act(async () => {
		document.dispatchEvent(new Event("visibilitychange"));
		await vi.advanceTimersByTimeAsync(0);
	});
};
const advance = (ms) =>
	act(async () => {
		await vi.advanceTimersByTimeAsync(ms);
	});

const setup = (status = STATUS) => {
	licenseAPI.getEntitlements.mockResolvedValue({
		data: { plan: "pro", licence_id: "l1" },
	});
	licenseAPI.getStatus.mockResolvedValue({ data: status });
	licenseAPI.getSupport.mockResolvedValue({
		data: { support_tier: "community" },
	});
	const client = new QueryClient({
		defaultOptions: { queries: { gcTime: Number.POSITIVE_INFINITY } },
	});
	client.setQueryData(["license", "entitlements"], {
		plan: "pro",
		licence_id: "l1",
	});
	if (auth.permissions.includes("can_manage_license")) {
		client.setQueryData(["license", "status"], status);
	}
	const hook = renderHook(() => usePurchaseWait(), {
		wrapper: ({ children }) => (
			<QueryClientProvider client={client}>{children}</QueryClientProvider>
		),
	});
	act(() => hook.result.current.start());
	return hook;
};

describe("usePurchaseWait", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.clearAllMocks();
		visibility = "visible";
		Object.defineProperty(document, "visibilityState", {
			configurable: true,
			get: () => visibility,
		});
		auth.permissions = ALL;
		licenseAPI.refresh.mockResolvedValue({ data: {} });
	});
	afterEach(() => {
		vi.useRealTimers();
		delete document.visibilityState;
	});

	it("re-reads every 15 seconds and stops after 10 minutes", async () => {
		const { result } = setup();
		expect(result.current.phase).toBe("waiting");
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		await advance(WAIT_POLL_MS);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
		expect(licenseAPI.getSupport).toHaveBeenCalledTimes(1);
		await advance(WAIT_LIMIT_MS - WAIT_POLL_MS);
		expect(result.current.phase).toBe("stopped");
		const reads = licenseAPI.getStatus.mock.calls.length;
		expect(reads).toBe(WAIT_LIMIT_MS / WAIT_POLL_MS - 1);
		await advance(WAIT_POLL_MS * 4);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(reads);
		expect(licenseAPI.refresh).not.toHaveBeenCalled();
	});

	it("does not read while the page is hidden", async () => {
		setup();
		await setVisible(false);
		await advance(WAIT_POLL_MS * 5);
		expect(licenseAPI.getStatus).not.toHaveBeenCalled();
	});

	it("refreshes once per return to the tab and three times at most", async () => {
		setup();
		for (let i = 1; i <= 5; i++) {
			await setVisible(false);
			await setVisible(true);
			await act(async () => window.dispatchEvent(new Event("focus")));
			await advance(WAIT_POLL_MS * 2);
			expect(licenseAPI.refresh).toHaveBeenCalledTimes(Math.min(i, 3));
		}
	});

	it("checks once more on a return after the 10 minutes, then stops", async () => {
		const { result } = setup();
		await setVisible(false);
		await advance(WAIT_LIMIT_MS + WAIT_POLL_MS);
		expect(result.current.phase).toBe("waiting");
		await setVisible(true);
		await advance(0);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(1);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
		expect(result.current.phase).toBe("stopped");
	});

	it.each([
		["the permission is missing", ["can_use_support"], STATUS],
		["the server does not allow it", ALL, { ...STATUS, actions: {} }],
		["Cloud manages the licence", ALL, { ...STATUS, managed: true }],
	])("never refreshes when %s", async (_name, permissions, status) => {
		auth.permissions = permissions;
		setup(status);
		await setVisible(false);
		await setVisible(true);
		await advance(WAIT_POLL_MS);
		expect(licenseAPI.refresh).not.toHaveBeenCalled();
		expect(licenseAPI.getEntitlements).toHaveBeenCalled();
		if (!permissions.includes("can_manage_license")) {
			expect(licenseAPI.getStatus).not.toHaveBeenCalled();
		}
	});

	it.each([
		["plan", { licence: { plan: "msp", licence_id: "l1" } }],
		["licence id", { licence: { plan: "pro", licence_id: "l2" } }],
		["tier", { support_tier: "standard" }],
		["limits", { limits: [{ key: "pmvas", limit: 20, used: 2 }] }],
	])("stops and says so when the %s changes", async (_name, change) => {
		const { result } = setup();
		licenseAPI.getStatus.mockResolvedValue({ data: { ...STATUS, ...change } });
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("changed");
		const reads = licenseAPI.getStatus.mock.calls.length;
		await advance(WAIT_POLL_MS * 4);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(reads);
	});

	it("does not take a change in usage for a purchase", async () => {
		const { result } = setup();
		licenseAPI.getStatus.mockResolvedValue({
			data: {
				...STATUS,
				seats: { max_hosts: null, active_hosts_30d: 9 },
				limits: [{ key: "pmvas", limit: 10, used: 9 }],
			},
		});
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("waiting");
	});

	it("keeps waiting through a failed request and reports it", async () => {
		const { result } = setup();
		licenseAPI.getStatus.mockRejectedValue(new Error("500"));
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("waiting");
		expect(result.current.problem).toBe("Your plan could not be checked.");
	});

	it("reads on Check now without a refresh, and stops on dismiss", async () => {
		const { result } = setup();
		await act(async () => {
			await result.current.checkNow();
		});
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
		expect(licenseAPI.refresh).not.toHaveBeenCalled();
		act(() => result.current.dismiss());
		expect(result.current.phase).toBe("idle");
		await advance(WAIT_POLL_MS * 2);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
	});
});
