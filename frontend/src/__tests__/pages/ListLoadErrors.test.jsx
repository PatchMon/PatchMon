import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useCalendarPrefs } from "../../components/calendar/useCalendarPrefs";
import ComplianceSettings from "../../components/compliance/ComplianceSettings";
import InlineMultiGroupEdit from "../../components/InlineMultiGroupEdit";
import LoadError from "../../components/LoadError";
import AssignmentsPanel from "../../components/policies/AssignmentsPanel";
import RingsPanel from "../../components/policies/RingsPanel";
import { TargetPicker } from "../../components/policies/targets";
import AgentUpdatesTab from "../../components/settings/AgentUpdatesTab";
import ProtocolUrlTab from "../../components/settings/ProtocolUrlTab";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import AiSettings from "../../pages/settings/AiSettings";
import { NotificationPanel } from "../../pages/settings/AlertChannels";
import AlertSettings from "../../pages/settings/AlertSettings";
import DiscordSettings from "../../pages/settings/DiscordSettings";
import EnvironmentSettings from "../../pages/settings/EnvironmentSettings";
import Integrations from "../../pages/settings/Integrations";
import OidcSettings from "../../pages/settings/OidcSettings";
import SettingsHostGroups from "../../pages/settings/SettingsHostGroups";
import api, { userPreferencesAPI } from "../../utils/api";

const refused = vi.hoisted(() => ({ permission: null }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { ui: {} },
		canManageLicense: () => false,
		canManageNotifications: () => true,
		canViewNotificationLogs: () => true,
		canManagePatching: () => true,
		canManagePolicies: () => true,
		canViewHosts: () => true,
		hasModule: () => true,
		hasPermission: (permission) => permission !== refused.permission,
	}),
	useAuthOptional: () => null,
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => null,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));

const TOO_LARGE = "This list is too large to show at once";
const DESTINATION = {
	id: "d1",
	channel_type: "email",
	display_name: "Ops mail",
	enabled: true,
};
const RULE = {
	id: "r1",
	destination_id: "d1",
	destination_display_name: "Ops mail",
	event_types: ["host_down"],
	min_severity: "warning",
	host_group_ids: ["g1"],
	host_ids: ["h1"],
	enabled: true,
};

let answers;
const refuse = (status = 503, error = TOO_LARGE) =>
	Promise.reject(
		Object.assign(new Error("Request failed"), {
			response: { status, data: { error } },
		}),
	);

beforeEach(() => {
	answers = {};
	refused.permission = null;
	vi.spyOn(api, "get").mockImplementation((url) => {
		const path = url.split("?")[0];
		return path in answers
			? Promise.resolve({ data: answers[path] })
			: refuse();
	});
	vi.spyOn(api, "put").mockResolvedValue({ data: {} });
});

const show = (node, entry = "/") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<ConfirmProvider>{node}</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

describe("a list that could not be loaded", () => {
	it.each([
		[
			"event rules",
			<NotificationPanel key="1" panel="routes" />,
			"Could not load the event rules",
			/No event rules yet/,
		],
		[
			"destinations",
			<NotificationPanel key="2" panel="destinations" />,
			"Could not load the destinations",
			/No destinations yet/,
		],
		[
			"scheduled reports",
			<NotificationPanel key="3" panel="reports" />,
			"Could not load the scheduled reports",
			/No scheduled reports yet/,
		],
		[
			"enrolment tokens",
			<Integrations key="4" />,
			"Could not load the tokens and API keys",
			/created yet|Create a token/,
		],
		[
			"host groups",
			<SettingsHostGroups key="5" />,
			"Could not load the host groups",
			/No host groups found|first host group/,
		],
		[
			"assignments",
			<AssignmentsPanel key="6" policy={{ id: "p1" }} canWrite={false} />,
			"Could not load the assignments",
			/Not assigned yet/,
		],
	])(
		"%s: says so, and not that there are none",
		async (_n, page, title, none) => {
			const { container } = show(page);
			expect(await screen.findByText(title)).toBeVisible();
			expect(screen.getAllByText(TOO_LARGE)[0]).toBeVisible();
			expect(container.textContent).not.toMatch(none);
		},
	);

	it("comes back with Try again", async () => {
		show(<NotificationPanel panel="routes" />);
		const panel = (
			await screen.findByText("Could not load the event rules")
		).closest('[role="alert"]');
		answers["/notifications/routes"] = [RULE];
		answers["/notifications/destinations"] = [DESTINATION];
		fireEvent.click(within(panel).getByRole("button", { name: "Try again" }));
		expect(await screen.findByText("Ops mail")).toBeVisible();
		expect(screen.queryByText("Could not load the event rules")).toBeNull();
	});

	it.each([
		[
			"event rules",
			<NotificationPanel key="1" panel="routes" />,
			"/notifications/routes",
			"Delete route",
			/for the destination "Big one"/,
		],
		[
			"scheduled reports",
			<NotificationPanel key="2" panel="reports" />,
			"/notifications/scheduled-reports",
			"Delete report",
			/scheduled report "Big one"/,
		],
		[
			"tokens",
			<Integrations key="3" />,
			"/auto-enrollment/tokens",
			"Delete token",
			/the token "Big one"/,
		],
	])(
		"offers to delete the largest %s when there are too many to show",
		async (_n, page, path, button, question) => {
			const largest = [
				{ id: "x1", name: "Big one", size_bytes: 9 * 1024 * 1024 },
				{ id: "x2", name: "", size_bytes: 300 * 1024 },
			];
			api.get.mockImplementation((url) =>
				url.split("?")[0] !== path
					? Promise.resolve({ data: [] })
					: largest.length === 2
						? Promise.reject(
								Object.assign(new Error("x"), {
									response: {
										status: 413,
										data: {
											error: "There is too much to show",
											code: "list_too_large",
											largest: [...largest],
										},
									},
								}),
							)
						: Promise.resolve({ data: [] }),
			);
			const remove = vi.spyOn(api, "delete").mockImplementation(() => {
				largest.pop();
				return Promise.resolve({ data: {} });
			});
			show(page);
			expect(
				await screen.findByText("There is too much to show"),
			).toBeVisible();
			expect(
				screen.getByRole("button", { name: "Delete Without a name, 300 KB" }),
			).toBeEnabled();
			fireEvent.click(
				screen.getByRole("button", { name: "Delete Big one, 9.0 MB" }),
			);
			const dialog = await screen.findByRole("dialog");
			expect(dialog).toHaveTextContent(question);
			expect(remove).not.toHaveBeenCalled();
			fireEvent.click(within(dialog).getByRole("button", { name: button }));
			await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
			expect(remove.mock.calls[0][0]).toMatch(new RegExp(`${path}/x1$`));
			await waitFor(() =>
				expect(screen.queryByText("There is too much to show")).toBeNull(),
			);
			remove.mockRestore();
		},
	);

	it("keeps what was loaded before", () => {
		const refetch = vi.fn();
		render(
			<LoadError
				query={{ isError: true, data: [1], error: new Error("x"), refetch }}
				what="the rules"
			/>,
		);
		expect(screen.getByRole("status")).toHaveTextContent(
			"Could not refresh the rules. You see what was loaded before.",
		);
		fireEvent.click(screen.getByRole("button", { name: "Try again" }));
		expect(refetch).toHaveBeenCalledTimes(1);
	});
});

describe("a list the role may not read", () => {
	it("is named without an offer to try again", () => {
		render(
			<LoadError
				query={{
					isError: true,
					error: {
						response: {
							status: 403,
							data: { error: "Insufficient permissions" },
						},
					},
				}}
				what="the hosts"
			/>,
		);
		expect(screen.getByRole("alert")).toHaveTextContent(
			"Could not load the hostsInsufficient permissions",
		);
		expect(screen.queryByRole("button")).toBeNull();
	});

	it("is left out where it is optional", () => {
		const { container } = render(
			<LoadError
				query={{ isError: true, error: { response: { status: 403 } } }}
				what="the hosts"
				compact
			/>,
		);
		expect(container).toBeEmptyDOMElement();
	});

	it("does not stop a new event rule when the server refuses it", async () => {
		answers["/notifications/routes"] = [];
		answers["/notifications/destinations"] = [DESTINATION];
		answers["/host-groups"] = [{ id: "g1", name: "Web" }];
		const read = api.get.getMockImplementation();
		api.get.mockImplementation((url) =>
			url.startsWith("/hosts/admin/list")
				? refuse(403, "Insufficient permissions")
				: read(url),
		);
		show(<NotificationPanel panel="routes" />);
		const button = await screen.findByRole("button", {
			name: /Add event rule/,
		});
		await waitFor(() => expect(button).toBeEnabled());
		fireEvent.click(button);
		const dialog = await screen.findByRole("dialog");
		await waitFor(() =>
			expect(within(dialog).getAllByRole("button").at(-1)).toBeEnabled(),
		);
		expect(dialog).not.toHaveTextContent("Could not load");
	});

	it("is not asked for in a new event rule, which can then be saved", async () => {
		refused.permission = "can_manage_hosts";
		api.get.mockClear();
		answers["/notifications/routes"] = [];
		answers["/notifications/destinations"] = [DESTINATION];
		answers["/host-groups"] = [{ id: "g1", name: "Web" }];
		show(<NotificationPanel panel="routes" />);
		const button = await screen.findByRole("button", {
			name: /Add event rule/,
		});
		await waitFor(() => expect(button).toBeEnabled());
		fireEvent.click(button);
		const dialog = await screen.findByRole("dialog");
		await within(dialog).findByText("Web");
		expect(dialog).not.toHaveTextContent("Could not load");
		expect(within(dialog).getAllByRole("button").at(-1)).toBeEnabled();
		expect(api.get.mock.calls.flat()).not.toContain("/hosts/admin/list");
	});
});

describe("a form whose list could not be loaded", () => {
	it("keeps the hosts and groups an event rule has", async () => {
		answers["/notifications/routes"] = [RULE];
		answers["/notifications/destinations"] = [DESTINATION];
		show(<NotificationPanel panel="routes" />);
		fireEvent.click(await screen.findByRole("button", { name: /Edit/ }));
		const dialog = await screen.findByRole("dialog");
		await waitFor(() =>
			expect(dialog).toHaveTextContent(
				/Could not load the host groups and the hosts.*of this rule stay as they are/,
			),
		);
		fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
		await waitFor(() => expect(api.put).toHaveBeenCalledTimes(1));
		expect(api.put.mock.calls[0][1]).toMatchObject({
			host_group_ids: ["g1"],
			host_ids: ["h1"],
		});
	});

	it.each([
		["routes", "/notifications/routes", /Add event rule/],
		["reports", "/notifications/scheduled-reports", /New report/],
	])(
		"does not save a new entry of %s that would cover every host unseen",
		async (panel, path, open) => {
			answers[path] = [];
			answers["/notifications/destinations"] = [DESTINATION];
			show(<NotificationPanel panel={panel} />);
			const button = await screen.findByRole("button", { name: open });
			await waitFor(() => expect(button).toBeEnabled());
			fireEvent.click(button);
			const dialog = await screen.findByRole("dialog");
			await waitFor(() =>
				expect(dialog).toHaveTextContent(
					/would cover all hosts, so it cannot be saved now/,
				),
			);
			const save = within(dialog).getAllByRole("button").at(-1);
			expect(save).toBeDisabled();
			answers["/host-groups"] = [];
			answers["/hosts/admin/list"] = { data: [] };
			fireEvent.click(
				within(dialog).getByRole("button", { name: "Try again" }),
			);
			await waitFor(() =>
				expect(within(dialog).getAllByRole("button").at(-1)).toBeEnabled(),
			);
		},
	);

	it("does not open a destination whose stored settings did not load", async () => {
		answers["/notifications/destinations"] = [
			{ ...DESTINATION, has_secret: true },
		];
		show(<NotificationPanel panel="destinations" />);
		fireEvent.click(await screen.findByRole("button", { name: /Edit/ }));
		expect(
			await screen.findByText(/Could not load the settings of "Ops mail"/),
		).toBeVisible();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("does not offer to write rings over rings it does not know", async () => {
		show(<RingsPanel policy={{ id: "p1" }} canWrite />);
		expect(await screen.findByText("Could not load the rings")).toBeVisible();
		expect(screen.queryByRole("button", { name: "Add ring" })).toBeNull();
		expect(screen.queryByText(/No rings\./)).toBeNull();
		expect(
			await screen.findByText("Could not load the rollouts"),
		).toBeVisible();
		expect(screen.queryByText(/No rollouts yet/)).toBeNull();
	});

	it("says in a picker that the groups could not be loaded", async () => {
		show(<TargetPicker picked={[]} onPick={vi.fn()} />);
		expect(await screen.findByText(/Could not load the groups/)).toBeVisible();
		expect(screen.queryByText("No groups match")).toBeNull();
	});

	it("does not call a host ungrouped before its groups are loaded", () => {
		show(<InlineMultiGroupEdit value={["g1"]} onSave={vi.fn()} />);
		expect(screen.getByText("1 group")).toBeVisible();
		expect(screen.queryByText("Ungrouped")).toBeNull();
		fireEvent.click(screen.getByTitle("Edit groups"));
		fireEvent.click(screen.getByRole("button", { name: "1 group selected" }));
		expect(screen.getByText(/The host keeps the ones it has/)).toBeVisible();
	});
});

describe("settings that could not be loaded", () => {
	it.each([
		["AI assistant", <AiSettings key="1" />, /AI assistant settings/],
		["Discord", <DiscordSettings key="2" />, /Discord settings/],
		["SSO", <OidcSettings key="3" />, /SSO settings/],
		["compliance", <ComplianceSettings key="4" />, /compliance settings/],
		["server URL", <ProtocolUrlTab key="5" />, /the settings/],
		["agent updates", <AgentUpdatesTab key="6" />, /the settings/],
		["environment", <EnvironmentSettings key="7" />, /environment settings/],
		["alerts", <AlertSettings key="8" />, /alert settings/],
	])("%s: shows no values and nothing to save", async (_n, page, what) => {
		const { container } = show(page);
		expect(
			await screen.findByText(
				(text) => text.startsWith("Could not load") && what.test(text),
			),
		).toBeVisible();
		expect(container.querySelector("input, select, textarea")).toBeNull();
		for (const button of screen.getAllByRole("button")) {
			expect(button).toHaveTextContent("Try again");
		}
	});

	it("does not write calendar preferences over ones it does not know", async () => {
		const save = vi.spyOn(userPreferencesAPI, "update").mockResolvedValue({});
		const Probe = () => {
			const prefs = useCalendarPrefs();
			return prefs.ready ? (
				<>
					<button type="button" onClick={() => prefs.saveFilters({ a: 1 })}>
						filters
					</button>
					<button
						type="button"
						onClick={() => prefs.updateHidden((old) => [...old, "x"])}
					>
						hide
					</button>
				</>
			) : null;
		};
		show(<Probe />);
		fireEvent.click(await screen.findByRole("button", { name: "filters" }));
		fireEvent.click(screen.getByRole("button", { name: "hide" }));
		expect(await screen.findByText(/nothing was saved/)).toBeVisible();
		expect(save).not.toHaveBeenCalled();
	});
});
