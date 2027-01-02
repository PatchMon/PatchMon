import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { userPreferencesAPI } from "../../utils/api";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	const host = (id, name, autoUpdate) => ({
		id,
		api_id: `api-${id}`,
		hostname: `${name}.example.com`,
		friendly_name: name,
		os_type: "Ubuntu",
		os_version: "22.04",
		status: "active",
		auto_update: autoUpdate,
		agent_version: "2.1.4",
		host_group_memberships: [],
		updatesCount: 3,
		securityUpdatesCount: 1,
		last_update: new Date().toISOString(),
	});
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [host("h1", "alpha", true), host("h2", "bravo", false)],
				total: 2,
				limit: 50,
				offset: 0,
			}),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 2 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

const renderHosts = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={["/hosts"]}>
					<Hosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const rows = (container) =>
	Array.from(container.querySelectorAll("tr[data-host-row]"));

const headerLabel = (th) => {
	const clone = th.cloneNode(true);
	for (const node of clone.querySelectorAll(".sr-only")) node.remove();
	return clone.textContent.trim();
};

const headerTexts = (container) =>
	Array.from(container.querySelectorAll("thead th")).map(headerLabel);

// Saved columns load apart from the hosts, so rows can show under the default columns first.
const savedColumns = (container) =>
	waitFor(() => expect(headerTexts(container)).toContain("Hostname"));

const wsPayload = {
	"api-h1": { connected: true, secure: true },
	"api-h2": { connected: false, secure: false, disconnected_seconds_ago: 900 },
};

const stubWsStatus = (data) => {
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data }) }),
		),
	);
};

const isSelected = (row) => row.classList.contains("row-selected");

const withColumns = (hosts_column_config) =>
	userPreferencesAPI.get.mockImplementation(() =>
		Promise.resolve({ data: { hosts_column_config } }),
	);

const showDetailColumns = () =>
	withColumns([
		{ id: "hostname", visible: true, order: 2 },
		{ id: "auto_update", visible: true, order: 9 },
	]);

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	userPreferencesAPI.get.mockImplementation(() =>
		Promise.resolve({ data: {} }),
	);
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Hosts table row selection", () => {
	it("ignores plain row clicks until something is selected", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first] = rows(container);
		fireEvent.click(within(first).getAllByRole("cell")[3]);
		expect(isSelected(first)).toBe(false);
		expect(first.closest("[data-selecting]")).toHaveAttribute(
			"data-selecting",
			"false",
		);
	});

	it("toggles a row from its whitespace once selection mode is on", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(
			within(first).getByRole("button", { name: "Select alpha" }),
		);
		expect(isSelected(first)).toBe(true);
		expect(second.closest("[data-selecting]")).toHaveAttribute(
			"data-selecting",
			"true",
		);
		expect(second.className).toContain("cursor-pointer");

		fireEvent.click(within(second).getAllByRole("cell")[3]);
		expect(isSelected(second)).toBe(true);

		fireEvent.click(within(second).getAllByRole("cell")[3]);
		expect(isSelected(second)).toBe(false);
	});

	it("does not toggle when the click lands on a link, button or switch", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const [first, second] = rows(container);
		fireEvent.click(
			within(first).getByRole("button", { name: "Select alpha" }),
		);

		fireEvent.click(within(second).getByRole("link", { name: "bravo" }));
		fireEvent.click(within(second).getByRole("button", { name: /^3$/ }));
		fireEvent.click(within(second).getByRole("switch"));
		expect(isSelected(second)).toBe(false);
	});

	it("does not toggle while text is selected", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(
			within(first).getByRole("button", { name: "Select alpha" }),
		);
		const spy = vi
			.spyOn(window, "getSelection")
			.mockReturnValue({ toString: () => "bravo" });
		fireEvent.click(within(second).getAllByRole("cell")[3]);
		spy.mockRestore();
		expect(isSelected(second)).toBe(false);
	});

	it("ctrl and cmd click select a row when nothing is selected", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(within(first).getAllByRole("cell")[3], { ctrlKey: true });
		expect(isSelected(first)).toBe(true);
		fireEvent.click(within(second).getAllByRole("cell")[3], { metaKey: true });
		expect(isSelected(second)).toBe(true);
	});

	it("ignores alt clicks", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(first, { ctrlKey: true });
		fireEvent.click(within(second).getAllByRole("cell")[3], { altKey: true });
		expect(isSelected(second)).toBe(false);
	});

	it("does not toggle from inside an open group dropdown", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(first, { ctrlKey: true });
		fireEvent.click(
			within(second).getByRole("button", { name: "Edit groups" }),
		);
		fireEvent.click(within(second).getByRole("button", { name: /ungrouped/i }));
		const panel = second.querySelector(".fixed");
		expect(panel).not.toBeNull();
		fireEvent.click(panel);
		expect(isSelected(second)).toBe(false);
	});

	it("ignores shift clicks", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		fireEvent.click(first, { ctrlKey: true });
		fireEvent.click(within(second).getAllByRole("cell")[3], {
			shiftKey: true,
		});
		expect(isSelected(second)).toBe(false);
	});
});

describe("Hosts table presentation", () => {
	it("shows only the switch for agent auto-update, with an accessible name", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const [first, second] = rows(container);
		const cellText = (row) =>
			within(row).getByRole("switch").closest("td").textContent.trim();
		expect(cellText(first)).toBe("");
		expect(cellText(second)).toBe("");
		expect(
			within(first).getByRole("switch", {
				name: "Agent auto-update for alpha",
			}),
		).toBeInTheDocument();
		expect(
			within(second).getByRole("switch", {
				name: "Agent auto-update for bravo",
			}),
		).toBeInTheDocument();
	});

	it("left-aligns text columns and centres switch, badge and number columns", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const headers = Array.from(container.querySelectorAll("thead th"));
		const byText = (text) => headers.find((th) => headerLabel(th) === text);
		for (const text of ["Name", "Hostname", "Group", "OS", "Agent"]) {
			expect(byText(text), text).toHaveClass("text-left");
		}
		for (const text of ["Auto-update", "WebSocket", "Updates", "Security"]) {
			expect(byText(text), text).toHaveClass("text-center");
		}
		const [first] = rows(container);
		const cells = within(first).getAllByRole("cell");
		expect(cells[1]).toHaveClass("text-left");
		expect(cells[0]).toHaveClass("text-center");
	});

	it("adds hairline dividers after the pinned select and Name pair and a shell outline", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const ths = container.querySelectorAll("thead th");
		expect(ths[0].className).not.toContain("border-l");
		expect(ths[1].className).not.toContain("border-l");
		expect(ths[2].className).toContain("border-l");
		const [first] = rows(container);
		const cells = within(first).getAllByRole("cell");
		expect(cells[1].className).not.toContain("border-l");
		expect(cells[2].className).toContain("border-l");
		expect(container.querySelector(".table-shell").className).toContain(
			"border-secondary-200/70",
		);
	});

	it("exposes the full name of shortened headers to assistive tech", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const sr = container.querySelector('th[title="Agent version"] .sr-only');
		expect(sr).toHaveTextContent("Agent version");
		expect(
			container.querySelector('th[title="Agent auto-update"] .sr-only'),
		).not.toBeNull();
	});

	it("gives shortened headers a full-name tooltip", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		expect(
			container.querySelector('th[title="System hostname"]'),
		).toHaveTextContent("Hostname");
		expect(
			container.querySelector('th[title="Agent auto-update"]'),
		).toHaveTextContent("Auto-update");
	});

	it("renders current default labels even when a saved config holds old ones", async () => {
		userPreferencesAPI.get.mockImplementation(() =>
			Promise.resolve({
				data: {
					hosts_column_config: [
						{
							id: "hostname",
							label: "System Hostname",
							visible: true,
							order: 2,
						},
						{
							id: "auto_update",
							label: "Agent Auto-Update",
							visible: true,
							order: 9,
						},
					],
				},
			}),
		);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const texts = Array.from(container.querySelectorAll("thead th")).map(
			headerLabel,
		);
		expect(texts).toContain("Hostname");
		expect(texts).toContain("Auto-update");
		expect(texts).not.toContain("System Hostname");
		expect(texts).not.toContain("Agent Auto-Update");
	});
});

describe("Hosts table default layout", () => {
	it("puts status, updates, security and reboot before group and OS", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const texts = headerTexts(container);
		expect(texts.slice(1, 10)).toEqual([
			"Name",
			"WebSocket",
			"Reporting",
			"Updates",
			"Security",
			"Reboot",
			"Last patched",
			"Last patch status",
			"Group",
		]);
		for (const hidden of ["Hostname", "Auto-update", "Uptime"]) {
			expect(texts).not.toContain(hidden);
		}
	});

	it("keeps a layout the user saved under the previous default", async () => {
		const hidden = new Set([
			"ip",
			"os_version",
			"config_version",
			"ssg_version",
			"notes",
		]);
		withColumns(
			[
				"select",
				"host",
				"hostname",
				"ip",
				"group",
				"os",
				"os_version",
				"agent_version",
				"config_version",
				"auto_update",
				"ws_status",
				"integrations",
				"status",
				"needs_reboot",
				"uptime",
				"updates",
				"security_updates",
				"ssg_version",
				"notes",
				"last_update",
				"actions",
			].map((id, order) => ({ id, order, visible: !hidden.has(id) })),
		);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		expect(headerTexts(container).slice(1, 6)).toEqual([
			"Name",
			"Hostname",
			"Group",
			"OS",
			"Agent",
		]);
	});

	it("pins the select and Name columns on horizontal scroll", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [selectTh, nameTh, thirdTh] = container.querySelectorAll("thead th");
		expect(selectTh).toHaveClass("sticky-col");
		expect(selectTh.style.left).toBe("0px");
		expect(nameTh).toHaveClass("sticky-col", "sticky-col-edge");
		expect(nameTh.style.left).toBe("48px");
		expect(thirdTh).not.toHaveClass("sticky-col");
		const [selectTd, nameTd, thirdTd] = within(rows(container)[0]).getAllByRole(
			"cell",
		);
		expect(selectTd).toHaveClass("sticky-col");
		expect(nameTd).toHaveClass("sticky-col", "sticky-col-edge");
		expect(nameTd.style.left).toBe("48px");
		expect(thirdTd).not.toHaveClass("sticky-col");
	});

	it("does not pin Name once the user has moved it away from the start", async () => {
		withColumns([
			{ id: "select", visible: true, order: 0 },
			{ id: "os", visible: true, order: 1 },
			{ id: "host", visible: true, order: 2 },
		]);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await waitFor(() => expect(headerTexts(container)[2]).toBe("Name"));
		const [selectTh, osTh, nameTh] = container.querySelectorAll("thead th");
		expect(headerLabel(nameTh)).toBe("Name");
		expect(selectTh).toHaveClass("sticky-col", "sticky-col-edge");
		expect(osTh).not.toHaveClass("sticky-col");
		expect(nameTh).not.toHaveClass("sticky-col");
	});
});

describe("Hosts table WebSocket column and links", () => {
	it("labels the header WebSocket without icons", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const th = container.querySelector(
			'th[title="WebSocket connection status"]',
		);
		expect(headerLabel(th)).toBe("WebSocket");
		expect(th.querySelector("svg:not([data-column-filter] svg)")).toBeNull();
	});

	it("shows a green WSS pill when connected securely and a red WS pill when not", async () => {
		stubWsStatus(wsPayload);
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const [first, second] = rows(container);
		const on = await within(first).findByRole("button", {
			name: "WebSocket connected, secure",
		});
		expect(on).toHaveTextContent(/^WSS$/);
		expect(on.className).toContain("bg-success-100");
		expect(on).toHaveAttribute("data-ws-state", "connected");
		const off = await within(second).findByRole("button", {
			name: "WebSocket disconnected, not secure",
		});
		expect(off).toHaveTextContent(/^WS$/);
		expect(off.className).toContain("bg-danger-100");
		expect(off).toHaveAttribute("data-ws-state", "disconnected");
	});

	it("keeps the last known protocol when offline", async () => {
		stubWsStatus({
			"api-h1": {
				connected: false,
				secure: true,
				disconnected_seconds_ago: 900,
			},
		});
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		const pill = await within(rows(container)[0]).findByRole("button", {
			name: "WebSocket disconnected, secure",
		});
		expect(pill).toHaveTextContent(/^WSS$/);
		expect(pill.className).toContain("bg-danger-100");
	});

	it("links the hostname to the host detail page like the name", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const [first] = rows(container);
		const name = within(first).getByRole("link", { name: "alpha" });
		const hostname = within(first).getByRole("link", {
			name: "alpha.example.com",
		});
		expect(hostname).toHaveAttribute("href", name.getAttribute("href"));
		expect(hostname.getAttribute("href")).toBe("/hosts/h1");
		expect(hostname.className).toContain("hover:underline");
	});

	it("does not toggle selection when the hostname link is clicked", async () => {
		showDetailColumns();
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		await savedColumns(container);
		const [first, second] = rows(container);
		fireEvent.click(
			within(first).getByRole("button", { name: "Select alpha" }),
		);
		fireEvent.click(
			within(second).getByRole("link", { name: "bravo.example.com" }),
		);
		expect(isSelected(second)).toBe(false);
	});

	it("renders headers in normal case", async () => {
		const { container } = renderHosts();
		await screen.findAllByText("alpha");
		for (const th of container.querySelectorAll("thead th")) {
			expect(th.className).not.toContain("uppercase");
			expect(th.className).not.toContain("tracking-wider");
		}
	});
});

describe("Hosts mobile cards", () => {
	it("gives the host name its own line, with the actions below it", async () => {
		setViewport(MOBILE_WIDTH);
		renderHosts();
		const name = (await screen.findAllByText("alpha")).find(
			(el) => el.tagName === "A",
		);
		expect(name.className).not.toContain("truncate");
		const view = screen.getAllByRole("link", { name: /View/ })[0];
		const nameRow = name.closest(".flex.items-center.gap-2");
		expect(nameRow.contains(view)).toBe(false);
		expect(view.className).toContain("min-h-[44px]");
	});
});
