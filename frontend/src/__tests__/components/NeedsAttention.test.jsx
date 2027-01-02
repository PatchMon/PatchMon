import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const get = vi.fn();
vi.mock("../../queries/pageQueries", () => ({
	dashboardAttentionQuery: {
		queryKey: ["dashboardAttention"],
		queryFn: () => get("/dashboard/attention").then((res) => res.data),
	},
}));

import NeedsAttention from "../../components/dashboard/NeedsAttention";

const renderCard = (cached) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	if (cached) client.setQueryData(["dashboardAttention"], cached);
	return render(
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<NeedsAttention />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const openDetails = () =>
	fireEvent.click(screen.getByRole("button", { name: /^Details/ }));

const oneItem = (code, severity) => ({
	total: 1,
	summary: { total_hosts: 3 },
	items: [
		{
			id: "host-h2",
			kind: "host",
			severity,
			title: "db-02",
			host_id: "h2",
			link: "/hosts/h2",
			reasons: [{ code, count: 2 }],
		},
	],
});

beforeEach(() => sessionStorage.clear());

describe("NeedsAttention", () => {
	it("starts closed, opens and closes, and remembers it for the session", async () => {
		get.mockResolvedValue({ data: oneItem("offline", "critical") });
		const first = renderCard();
		const button = await screen.findByRole("button", { name: /^Details/ });
		expect(button).toHaveAttribute("aria-expanded", "false");
		expect(screen.queryByRole("list")).toBeNull();
		fireEvent.click(button);
		expect(button).toHaveAttribute("aria-expanded", "true");
		expect(document.getElementById(button.getAttribute("aria-controls"))).toBe(
			screen.getByRole("list").parentElement,
		);
		first.unmount();
		renderCard();
		expect(await screen.findByRole("list")).toBeInTheDocument();
		openDetails();
		expect(screen.queryByRole("list")).toBeNull();
	});

	it.each([
		["offline", "critical", "danger"],
		["failed_run", "error", "danger"],
		["critical_alert", "critical", "danger"],
		["security_updates", "error", "warning"],
		["error_alert", "error", "warning"],
		["reboot_needed", "warning", "warning"],
		["approval_waiting", "info", "warning"],
	])("colours %s by reason", async (code, severity, tone) => {
		get.mockResolvedValue({ data: oneItem(code, severity) });
		const { container } = renderCard();
		await screen.findByRole("heading");
		expect(container.querySelector("svg").getAttribute("class")).toContain(
			`text-${tone}-600`,
		);
		openDetails();
		expect(
			container.querySelector("li [aria-hidden='true']").className,
		).toContain(`bg-${tone}-100`);
	});

	it("shows the sentence and links each ranked row", async () => {
		get.mockResolvedValue({
			data: {
				total: 2,
				summary: { total_hosts: 3 },
				items: [
					{
						id: "run-r1",
						kind: "failed_run",
						severity: "error",
						title: "web-01",
						host_id: "h1",
						run_id: "r1",
						link: "/patching/runs/r1",
						reasons: [{ code: "failed_run", status: "failed" }],
					},
					{
						id: "host-h2",
						kind: "host",
						severity: "critical",
						title: "db-02",
						host_id: "h2",
						link: "/hosts/h2",
						reasons: [{ code: "offline" }],
					},
				],
			},
		});
		renderCard();
		expect(
			await screen.findByRole("heading", {
				name: "2 hosts need you: web-01 failed to patch, db-02 is offline.",
			}),
		).toBeInTheDocument();
		expect(get).toHaveBeenCalledWith("/dashboard/attention");
		openDetails();
		const links = screen.getAllByRole("link");
		expect(links.map((l) => l.getAttribute("href"))).toEqual([
			"/patching/runs/r1",
			"/hosts/h2",
		]);
		expect(links[0]).toHaveTextContent("Patch run failed");
		expect(links[1]).toHaveTextContent("Offline");
	});

	it("says all hosts are up to date with no list", async () => {
		get.mockResolvedValue({
			data: {
				total: 0,
				items: [],
				summary: { total_hosts: 40, hosts_needing_updates: 0 },
			},
		});
		renderCard();
		expect(
			await screen.findByRole("heading", {
				name: "All 40 hosts are up to date.",
			}),
		).toBeInTheDocument();
		expect(screen.queryByRole("list")).not.toBeInTheDocument();
		expect(screen.queryByRole("button")).toBeNull();
	});

	it("says when no host is reporting yet", async () => {
		get.mockResolvedValue({
			data: { total: 0, items: [], summary: { total_hosts: 0 } },
		});
		renderCard();
		expect(
			await screen.findByRole("heading", {
				name: "No hosts are reporting yet.",
			}),
		).toBeInTheDocument();
	});

	it("offers a retry when the first load fails", async () => {
		get.mockRejectedValue({ response: { status: 500 } });
		renderCard();
		expect(
			await screen.findByText("Could not load what needs attention."),
		).toBeInTheDocument();
		expect(screen.getByRole("alert")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Try again" }),
		).toBeInTheDocument();
	});

	it("keeps the last list and says so when a refresh fails", async () => {
		get.mockRejectedValue({ response: { status: 503 } });
		renderCard({
			total: 1,
			summary: {},
			items: [
				{
					id: "host-h2",
					kind: "host",
					severity: "critical",
					title: "db-02",
					host_id: "h2",
					link: "/hosts/h2",
					reasons: [{ code: "offline" }],
				},
			],
		});
		expect(
			await screen.findByText(
				"Could not refresh. Showing what was loaded before.",
			),
		).toBeInTheDocument();
		openDetails();
		expect(screen.getByRole("link")).toHaveAttribute("href", "/hosts/h2");
	});
});
