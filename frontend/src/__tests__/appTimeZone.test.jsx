import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const AT = "2027-01-03T12:00:00Z";
const ZONE = "Pacific/Kiritimati";

const session = vi.hoisted(() => ({ role: "admin" }));

vi.mock("../contexts/AuthContext", () => ({
	AuthProvider: ({ children }) => children,
	useAuth: () => ({
		authPhase: "READY",
		needsFirstTimeSetup: false,
		setupCheckError: null,
		firstTimeWizardActive: false,
		isLoading: false,
		user: { id: "u1", role: session.role },
		isAuthenticated: () => true,
		hasPermission: () => true,
		hasModule: () => true,
		canViewDashboard: () => true,
		canViewHosts: () => true,
		canViewReports: () => true,
		canViewCalendar: () => true,
	}),
}));
vi.mock("../contexts/ThemeContext", () => ({
	ThemeProvider: ({ children }) => children,
	useTheme: () => ({ isDark: false }),
	useThemeOptional: () => ({ isDark: false }),
}));
vi.mock("react-chartjs-2", () => ({
	Doughnut: () => null,
	Line: ({ data }) => <p>{data.labels.join(" ")}</p>,
}));
vi.mock("../hooks/useSessionHeartbeat", () => ({
	useSessionHeartbeat: () => {},
}));
vi.mock("../ee/msp/useClientAccess", () => ({
	useClientAccess: () => ({ refused: false }),
}));
vi.mock("../components/Layout", () => ({
	default: ({ children }) => <div>{children}</div>,
}));
vi.mock("../components/dashboard/DashboardTabs", async () => {
	const { formatDate } = await import("../utils/api");
	return { default: () => <p data-testid="date">{formatDate(AT)}</p> };
});
vi.mock("../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		settingsAPI: { ...actual.settingsAPI, getPublic: vi.fn(), get: vi.fn() },
	};
});
vi.mock("../utils/routePrefetch", async () => {
	const { formatDate } = await import("../utils/api");
	const Page = () => <p data-testid="date">{formatDate(AT)}</p>;
	return {
		pageLoaders: new Proxy(
			{},
			{ get: () => () => Promise.resolve({ default: Page }) },
		),
	};
});

const { AppRoutes } = await import("../App");
const { useDashboardTabs } = await import(
	"../components/dashboard/useDashboardTabs"
);
const { RiskTrend } = await import("../ee/vulnerabilities/widgets");
const { default: Logo } = await import("../components/Logo");
const { getUpdateStatusMeta } = await import("../utils/docker");
const { latestRebootNotice, rebootHoldText } = await import(
	"../utils/rebootApi"
);
const { SettingsProvider, useSettings } = await import(
	"../contexts/SettingsContext"
);
const { formatDate, getGlobalTimezone, setGlobalTimezone, settingsAPI } =
	await import("../utils/api");

const inZone = (timeZone) =>
	new Intl.DateTimeFormat(undefined, {
		timeZone,
		dateStyle: "short",
		timeStyle: "medium",
	}).format(new Date(AT));

const show = (ui, path = "/") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[path]}>
				<SettingsProvider>{ui}</SettingsProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);

beforeEach(() => {
	vi.clearAllMocks();
	session.role = "admin";
	setGlobalTimezone(null);
	settingsAPI.getPublic.mockResolvedValue({ data: { timezone: ZONE } });
});

it("keeps the dashboard's tab open while failed settings load again", async () => {
	settingsAPI.getPublic.mockRejectedValueOnce(new Error("500"));
	let retry;
	const Probe = () => {
		retry = useSettings().refetch;
		return <p>{useDashboardTabs().ready ? "ready" : "waiting"}</p>;
	};
	show(<Probe />);
	expect(await screen.findByText("ready")).toBeVisible();
	settingsAPI.getPublic.mockReturnValue(new Promise(() => {}));
	act(() => {
		retry();
	});
	await waitFor(() => expect(settingsAPI.getPublic).toHaveBeenCalledTimes(2));
	expect(screen.getByText("ready")).toBeVisible();
});

it("shows the days of the risk trend as the server counted them", () => {
	setGlobalTimezone("America/New_York");
	const days = ["2027-01-03", "2027-01-04"];
	show(<RiskTrend trend={days.map((date) => ({ date, score: 10 }))} />);
	const format = new Intl.DateTimeFormat(undefined, {
		timeZone: "UTC",
		dateStyle: "short",
	});
	expect(
		screen.getByText(days.map((d) => format.format(new Date(d))).join(" ")),
	).toBeVisible();
});

describe("the organisation's time zone", () => {
	it("is set when another component loads the settings first", async () => {
		show(<Logo />);
		await waitFor(() => expect(settingsAPI.getPublic).toHaveBeenCalled());
		await waitFor(() => expect(getGlobalTimezone()).toBe(ZONE));
		expect(formatDate(AT)).toBe(inZone(ZONE));
	});

	it("is used for reboots and for when an image was checked", () => {
		setGlobalTimezone(ZONE);
		const time = inZone(ZONE);
		expect(rebootHoldText({ until: AT, status: "timed_out" })).toMatch(
			/Kiritimati time \(.+ your time\) at the latest/,
		);
		expect(
			latestRebootNotice({ status: "queued", scheduled_at: AT }, 0).message,
		).toMatch(/Kiritimati time \(.+ your time\)\.$/);
		expect(getUpdateStatusMeta("up_to_date", { checkedAt: AT }).tooltip).toBe(
			`Checked ${time}`,
		);
	});

	it("is not passed over by a date in the browser's format", () => {
		const sources = import.meta.glob("../**/*.{js,jsx}", {
			query: "?raw",
			import: "default",
			eager: true,
		});
		const files = Object.keys(sources).filter(
			(file) =>
				!file.includes("test") &&
				/new Date\([^()]*\)\s*\.toLocaleString\(\)/.test(sources[file]),
		);
		expect(files).toEqual([]);
	});

	it("has one query that loads it", () => {
		const sources = import.meta.glob("../**/*.{js,jsx}", {
			query: "?raw",
			import: "default",
			eager: true,
		});
		const loaders = Object.keys(sources).filter(
			(file) =>
				!file.includes("test") &&
				/settingsAPI\s*\.getPublic/.test(sources[file]),
		);
		expect(loaders).toEqual(["../queries/pageQueries.js"]);
	});

	it.each([
		["the dashboard", "/", "admin"],
		["a run", "/patching/runs/r1", "admin"],
		["a page for MSP clients", "/", "patchmon_msp_client"],
	])(
		"reaches %s that was drawn before the settings came",
		async (_, path, role) => {
			session.role = role;
			let answer;
			settingsAPI.getPublic.mockReturnValue(
				new Promise((resolve) => {
					answer = resolve;
				}),
			);
			show(<AppRoutes />, path);
			expect(await screen.findByTestId("date")).not.toHaveTextContent(
				inZone(ZONE),
			);
			await act(async () => answer({ data: { timezone: ZONE } }));
			await waitFor(() =>
				expect(screen.getByTestId("date")).toHaveTextContent(inZone(ZONE)),
			);
		},
	);
});
