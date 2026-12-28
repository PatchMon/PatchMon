import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import BlockedHostsNotice from "../../components/docker/BlockedHostsNotice";
import api from "../../utils/api";

const auth = vi.hoisted(() => ({ canViewHosts: true }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canViewHosts: () => auth.canViewHosts }),
}));

const host = (n, changes = {}) => ({
	id: `h${n}`,
	friendly_name: `web-${n}`,
	docker_enabled: true,
	agent_permissions: { mode: "full", allow_docker_socket: false },
	...changes,
});
const allowed = { mode: "full", allow_docker_socket: true };

let hosts;
let withData;
let refusal;

const server = (url, config) => {
	if (refusal) {
		return Promise.reject(
			Object.assign(new Error("Request failed"), {
				response: { status: refusal, data: { error: "Refused" } },
			}),
		);
	}
	const [path, query] = url.split("?");
	const params = new URLSearchParams(query ?? config?.params);
	const limit = Number(params.get("limit"));
	if (path === "/dashboard/hosts") {
		expect(params.get("fIntegrations")).toBe("docker");
		const offset = Number(params.get("offset"));
		const items = hosts.slice(offset, offset + limit);
		return Promise.resolve({ data: { items, total: hosts.length } });
	}
	expect(path).toBe("/docker/hosts");
	const page = Number(params.get("page"));
	return Promise.resolve({
		data: {
			hosts: withData
				.slice((page - 1) * limit, page * limit)
				.map((id) => ({ id })),
			pagination: { totalPages: Math.ceil(withData.length / limit) || 1 },
		},
	});
};

beforeEach(() => {
	auth.canViewHosts = true;
	hosts = [];
	withData = [];
	refusal = null;
	vi.spyOn(api, "get").mockReset().mockImplementation(server);
});

const show = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<BlockedHostsNotice />
			</MemoryRouter>
		</QueryClientProvider>,
	).container;
const settled = async (calls) => {
	await waitFor(() => expect(api.get).toHaveBeenCalledTimes(calls));
	await new Promise((done) => setTimeout(done, 20));
};

describe("hosts that block Docker monitoring", () => {
	it("names a blocked host, links to its policy tab and says how to fix it", async () => {
		hosts = [host(1), host(2, { agent_permissions: allowed })];
		withData = ["h1", "h2"];
		show();
		const notice = await screen.findByRole("status");
		expect(notice).toHaveTextContent("1 host no longer sends Docker data");
		expect(notice).toHaveTextContent(
			"The fix is one line in /etc/patchmon/policy.yaml on the host: allow_docker_socket: true.",
		);
		expect(notice).not.toHaveTextContent("report-only");
		expect(within(notice).getByRole("link", { name: "web-1" })).toHaveAttribute(
			"href",
			"/hosts/h1?tab=policy",
		);
		expect(within(notice).queryByText("web-2")).toBeNull();
		expect(
			within(notice).getByRole("link", {
				name: /How to allow Docker monitoring/,
			}),
		).toHaveAttribute(
			"href",
			"https://patchmon.net/docs/patchmon-operator-guide#docker-monitoring-after-2-2-0",
		);
	});

	it.each([
		["it allows Docker", { agent_permissions: allowed }, ["h1"], 1],
		["its agent reports no rules", { agent_permissions: null }, ["h1"], 1],
		["monitoring is switched off", { docker_enabled: false }, ["h1"], 1],
		["Docker never ran there", {}, ["h9"], 2],
	])("says nothing about a host when %s", async (_n, changes, data, calls) => {
		hosts = [host(1, changes)];
		withData = data;
		const container = show();
		await settled(calls);
		expect(container).toBeEmptyDOMElement();
	});

	it("asks nothing for somebody who may not see hosts", async () => {
		auth.canViewHosts = false;
		hosts = [host(1)];
		withData = ["h1"];
		const container = show();
		await settled(0);
		expect(container).toBeEmptyDOMElement();
	});

	it("says nothing when the server refuses the list", async () => {
		refusal = 403;
		const container = show();
		await settled(1);
		expect(container).toBeEmptyDOMElement();
	});

	it("says that it could not check when the server fails", async () => {
		refusal = 500;
		show();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			/Could not load the list of hosts that block Docker monitoring/,
		);
	});

	it("checks again when the page gets the focus back, and never on a timer", async () => {
		vi.useFakeTimers();
		try {
			hosts = [host(1)];
			withData = ["h1"];
			show();
			await act(() => vi.advanceTimersByTimeAsync(100));
			expect(screen.getByRole("status")).toBeInTheDocument();
			expect(api.get).toHaveBeenCalledTimes(2);
			await act(() => vi.advanceTimersByTimeAsync(60 * 60 * 1000));
			expect(api.get).toHaveBeenCalledTimes(2);
			window.dispatchEvent(new Event("visibilitychange"));
			await act(() => vi.advanceTimersByTimeAsync(100));
			expect(api.get).toHaveBeenCalledTimes(4);
		} finally {
			vi.useRealTimers();
		}
	});

	it("shows five of many hosts first, and all of them on request", async () => {
		hosts = Array.from({ length: 7 }, (_, i) => host(i + 1));
		withData = hosts.map((h) => h.id);
		show();
		const notice = await screen.findByRole("status");
		expect(notice).toHaveTextContent("7 hosts no longer send Docker data");
		expect(within(notice).getAllByRole("link", { name: /^web-/ })).toHaveLength(
			5,
		);
		fireEvent.click(within(notice).getByRole("button", { name: "Show all 7" }));
		expect(within(notice).getAllByRole("link", { name: /^web-/ })).toHaveLength(
			7,
		);
	});

	it("counts hosts beyond the first page of either list", async () => {
		hosts = Array.from({ length: 1201 }, (_, i) =>
			host(i, i < 1200 ? { agent_permissions: allowed } : {}),
		);
		withData = hosts.map((h) => h.id);
		show();
		const notice = await screen.findByRole("status");
		expect(
			within(notice).getByRole("link", { name: "web-1200" }),
		).toBeInTheDocument();
	});

	it("says when report-only mode blocks Docker as well", async () => {
		hosts = [
			host(1),
			host(2, {
				agent_permissions: { mode: "report-only", allow_docker_socket: false },
			}),
		];
		withData = ["h1", "h2"];
		show();
		expect(await screen.findByRole("status")).toHaveTextContent(
			"1 of these hosts is also in report-only mode, which blocks Docker as well.",
		);
	});
});
