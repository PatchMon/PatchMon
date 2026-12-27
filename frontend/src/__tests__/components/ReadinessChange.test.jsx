import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
}));

import { ToastProvider } from "../../contexts/ToastContext";
import { useReadinessChange } from "../../hooks/useReadinessNotice";
import api from "../../utils/api";
import readiness from "../fixtures/hypervisor/server/readiness.json";
import refused from "../fixtures/hypervisor/server/readiness_refused.json";

const SNAPSHOT = {
	version: 1,
	actions: [{ phase: "pre", kind: "guest_snapshot" }],
};
const NONE = { total: 0, check: "", hosts: [] };
let policies;
let reports;

const answer = (_url, body) => {
	if (!body.policy_id && !body.host_ids) {
		return Promise.reject({ response: { status: 400, data: refused } });
	}
	const report = reports[body.policy_id];
	return report
		? Promise.resolve({ data: report })
		: Promise.reject({ response: { status: 404, data: {} } });
};

const setup = () =>
	renderHook(() => useReadinessChange(), {
		wrapper: ({ children }) => (
			<QueryClientProvider client={new QueryClient()}>
				<ToastProvider>{children}</ToastProvider>
			</QueryClientProvider>
		),
	}).result.current;
const asked = () => api.post.mock.calls.map(([, body]) => body);
const settle = () => act(() => new Promise((r) => setTimeout(r, 20)));

beforeEach(() => {
	vi.clearAllMocks();
	policies = [
		{ id: "a", settings: { version: 1 } },
		{ id: "b", settings: SNAPSHOT },
	];
	reports = { a: NONE, b: NONE };
	api.get.mockImplementation(() => Promise.resolve({ data: { policies } }));
	api.post.mockImplementation(answer);
});

it("asks nothing where no policy takes snapshots", async () => {
	policies = [policies[0]];
	const change = vi.fn(() => Promise.resolve("done"));
	expect(await setup()(change)).toBe("done");
	await settle();
	expect(change).toHaveBeenCalledTimes(1);
	expect(api.post).not.toHaveBeenCalled();
	expect(screen.queryByText(/could not check/)).toBeNull();
});

it("names the hosts that are no longer ready after the change", async () => {
	const change = () => {
		reports.b = readiness;
		return Promise.resolve();
	};
	const withReadiness = setup();
	await act(() => withReadiness(change));
	expect(
		await screen.findByText(/2 hosts will not be patched until they are ready/),
	).toBeInTheDocument();
	expect(asked()).toEqual([{ policy_id: "b" }, { policy_id: "b" }]);
});

it("does not repeat hosts that were not ready before", async () => {
	reports.b = { ...readiness, total: 1, hosts: [readiness.hosts[0]] };
	const change = () => {
		reports.b = readiness;
		return Promise.resolve();
	};
	const withReadiness = setup();
	await act(() => withReadiness(change));
	expect(
		await screen.findByText(/^1 host will not be patched until it is ready/),
	).toBeInTheDocument();
});

it("stays quiet when nothing gets worse", async () => {
	reports.b = readiness;
	const withReadiness = setup();
	await act(() => withReadiness(() => Promise.resolve()));
	await settle();
	expect(asked()).toHaveLength(2);
	expect(screen.queryByText(/patched|could not check/)).toBeNull();
});

it("does not ask about a policy that it has just deleted", async () => {
	policies.push({ id: "c", settings: SNAPSHOT });
	reports.c = NONE;
	const change = () => {
		delete reports.c;
		return Promise.resolve();
	};
	const withReadiness = setup();
	await act(() => withReadiness(change, { deletes: "c" }));
	await waitFor(() => expect(asked()).toHaveLength(3));
	expect(asked().at(-1)).toEqual({ policy_id: "b" });
	expect(screen.queryByText(/could not check/)).toBeNull();
});

it("passes on a refused change without any notice", async () => {
	const error = new Error("refused");
	await expect(setup()(() => Promise.reject(error))).rejects.toBe(error);
	await settle();
	expect(asked()).toHaveLength(1);
});

it.each([
	["fails", { response: { status: 503, data: {} } }, true],
	["is not for this role", { response: { status: 403, data: {} } }, false],
])(
	"makes the change and says so when the policy list %s",
	async (_name, error, told) => {
		api.get.mockImplementation(() => Promise.reject(error));
		const change = vi.fn(() => Promise.resolve("done"));
		const withReadiness = setup();
		let result;
		await act(async () => {
			result = await withReadiness(change);
		});
		await settle();
		expect(result).toBe("done");
		expect(change).toHaveBeenCalledTimes(1);
		expect(screen.queryAllByText(/could not check whether/)).toHaveLength(
			told ? 1 : 0,
		);
	},
);
