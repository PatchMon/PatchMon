import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, renderHook, screen } from "@testing-library/react";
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

import PurchaseWait from "../../components/licence/PurchaseWait";
import {
	usePurchaseWait,
	WAIT_LIMIT_MS,
	WAIT_POLL_MS,
} from "../../hooks/usePurchaseWait";
import { licenseAPI } from "../../utils/api";
import { LICENSE_REFRESH_KEY } from "../../utils/license";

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
	return { ...hook, client };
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
		["host limit", { seats: { max_hosts: 50, active_hosts_30d: 3 } }],
		["limits", { limits: [{ key: "pmvas", limit: 20, used: 2 }] }],
		["term end", { licence: { ...STATUS.licence, term_end: "2028-01-01" } }],
	])("stops and says so when the %s changes", async (_name, change) => {
		const { result } = setup();
		licenseAPI.getStatus.mockResolvedValue({ data: { ...STATUS, ...change } });
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("changed");
		const reads = licenseAPI.getStatus.mock.calls.length;
		await advance(WAIT_POLL_MS * 4);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(reads);
	});

	it("takes the same licence becoming active again for a renewal", async () => {
		const { result } = setup({ ...STATUS, state: "read_only" });
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("waiting");
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...STATUS, state: "active" },
		});
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("changed");
	});

	const ENTITLED = { state: "active", plan: "pro", licence_id: "l1" };
	const LAPSED = {
		...STATUS,
		state: "read_only",
		support_tier: null,
		limits: [{ key: "pmvas", limit: null, used: 2 }],
	};
	const serve = (entitlements, status, tier) => {
		licenseAPI.getEntitlements.mockResolvedValue({ data: entitlements });
		licenseAPI.getStatus.mockResolvedValue({ data: status });
		licenseAPI.getSupport.mockResolvedValue({ data: { support_tier: tier } });
	};

	it.each([
		["read_only", LAPSED, { state: "read_only", licence_id: "l1" }],
		[
			"invalid",
			{ ...LAPSED, state: "invalid", licence: null },
			{ state: "invalid" },
		],
	])(
		"does not take a licence turning %s for a purchase, but does take its return",
		async (_n, status, entitlements) => {
			const active = { ...STATUS, state: "active" };
			const { result } = setup(active);
			serve(ENTITLED, active, "standard");
			await advance(WAIT_POLL_MS);
			expect(result.current.phase).toBe("changed");
			act(() => result.current.start());
			serve(entitlements, status, null);
			await advance(WAIT_POLL_MS * 2);
			expect(result.current.phase).toBe("waiting");
			serve(ENTITLED, active, "standard");
			await advance(WAIT_POLL_MS);
			expect(result.current.phase).toBe("changed");
		},
	);

	it("follows entitlements in both directions for a billing-only user", async () => {
		auth.permissions = [];
		const { result } = setup();
		const plan = { state: "active", plan: "pro" };
		licenseAPI.getEntitlements.mockResolvedValue({ data: plan });
		await advance(WAIT_POLL_MS);
		act(() => result.current.start());
		licenseAPI.getEntitlements.mockResolvedValue({
			data: { state: "read_only" },
		});
		await advance(WAIT_POLL_MS * 2);
		expect(result.current.phase).toBe("waiting");
		licenseAPI.getEntitlements.mockResolvedValue({ data: plan });
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("changed");
	});

	it("takes another licence for a change even when neither is active", async () => {
		const { result } = setup(LAPSED);
		licenseAPI.getStatus.mockResolvedValue({
			data: { ...LAPSED, licence: { plan: "pro", licence_id: "l2" } },
		});
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("changed");
	});

	it("does not take the daily renewal or the grace period for a purchase", async () => {
		const { result } = setup({ ...STATUS, state: "active" });
		licenseAPI.getStatus.mockResolvedValue({
			data: {
				...STATUS,
				state: "grace",
				licence: { ...STATUS.licence, expires: "2027-02-01" },
			},
		});
		await advance(WAIT_POLL_MS);
		expect(result.current.phase).toBe("waiting");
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

	const checkNow = (result) =>
		act(async () => {
			await result.current.checkNow();
		});

	it("shares three refreshes between Check now and returns to the tab", async () => {
		const { result } = setup();
		await checkNow(result);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(1);
		await setVisible(false);
		await setVisible(true);
		await advance(0);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(2);
		await checkNow(result);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(3);
		const reads = licenseAPI.getStatus.mock.calls.length;
		await checkNow(result);
		await setVisible(false);
		await setVisible(true);
		await advance(0);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(3);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(reads + 2);
	});

	it("never runs two refreshes at once, even across a restarted wait", async () => {
		let finish;
		licenseAPI.refresh.mockReturnValueOnce(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		const { result } = setup();
		act(() => {
			result.current.checkNow();
			result.current.checkNow();
		});
		act(() => result.current.dismiss());
		act(() => result.current.start());
		await checkNow(result);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(1);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
		await act(async () => finish({ data: {} }));
		await checkNow(result);
		expect(licenseAPI.refresh).toHaveBeenCalledTimes(2);
	});

	it("only re-reads while Refresh licence now is running", async () => {
		const { result, client } = setup();
		client
			.getMutationCache()
			.build(client, {
				mutationKey: LICENSE_REFRESH_KEY,
				mutationFn: () => new Promise(() => {}),
			})
			.execute();
		await checkNow(result);
		expect(licenseAPI.refresh).not.toHaveBeenCalled();
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
	});

	it("keeps a refused refresh showing until the next attempt works", async () => {
		licenseAPI.refresh.mockRejectedValueOnce({ response: { status: 429 } });
		const { result } = setup();
		await checkNow(result);
		await advance(WAIT_POLL_MS * 3);
		expect(licenseAPI.getStatus.mock.calls.length).toBeGreaterThan(1);
		expect(result.current.problem).toMatch(/refreshed too often/);
		await checkNow(result);
		expect(result.current.problem).toBe("");
	});

	it("clears a refused refresh on dismiss", async () => {
		licenseAPI.refresh.mockRejectedValueOnce({ response: { status: 429 } });
		const { result } = setup();
		await checkNow(result);
		act(() => result.current.dismiss());
		expect(result.current.problem).toBe("");
		act(() => result.current.start());
		await advance(WAIT_POLL_MS);
		expect(result.current.problem).toBe("");
	});

	it.each([
		[429, "check"],
		[502, "refresh"],
	])(
		"after a refresh refused with %i, stops with the advice to %s",
		async (status, advice) => {
			licenseAPI.refresh.mockRejectedValueOnce({ response: { status } });
			const { result } = setup();
			await checkNow(result);
			await advance(WAIT_LIMIT_MS);
			expect(result.current.phase).toBe("stopped");
			expect(result.current.problem).not.toBe("");
			expect(result.current.advice).toBe(advice);
		},
	);

	it("explains a refused refresh and keeps waiting", async () => {
		licenseAPI.refresh.mockRejectedValue({ response: { status: 429 } });
		const { result } = setup();
		await checkNow(result);
		expect(result.current.phase).toBe("waiting");
		expect(result.current.problem).toBe(
			"The licence was refreshed too often. Wait a few minutes, then check again.",
		);
		expect(licenseAPI.getStatus).toHaveBeenCalledTimes(1);
	});

	it.each([
		["a user who can refresh", ALL, STATUS, false, /use Refresh licence now/],
		["a user without the permission", [], STATUS, false, /your admin can/],
		[
			"an offline licence",
			ALL,
			{ ...STATUS, actions: {} },
			false,
			/check again/,
		],
		["Cloud", [], STATUS, true, /check again/],
	])(
		"when it stops, tells %s what to do",
		async (_n, perms, status, cloud, text) => {
			auth.permissions = perms;
			const { result, client } = setup(status);
			if (cloud) {
				const data = { plan: "pro", licence_id: "l1", cloud: true };
				client.setQueryData(["license", "entitlements"], data);
				licenseAPI.getEntitlements.mockResolvedValue({ data });
			}
			await advance(WAIT_LIMIT_MS);
			expect(result.current.phase).toBe("stopped");
			render(<PurchaseWait wait={result.current} />);
			expect(screen.getByText(text)).toBeInTheDocument();
		},
	);

	it("reads on Check now without a refresh for a user who cannot refresh, and stops on dismiss", async () => {
		auth.permissions = ["can_use_support"];
		const { result } = setup();
		await act(async () => {
			await result.current.checkNow();
		});
		expect(licenseAPI.getEntitlements).toHaveBeenCalledTimes(1);
		expect(licenseAPI.refresh).not.toHaveBeenCalled();
		act(() => result.current.dismiss());
		expect(result.current.phase).toBe("idle");
		await advance(WAIT_POLL_MS * 2);
		expect(licenseAPI.getEntitlements).toHaveBeenCalledTimes(1);
	});
});
