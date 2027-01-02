import { act, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({
	signedIn: false,
	navigate: vi.fn(),
	verifyTfa: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		login: vi.fn(),
		setAuthState: vi.fn(),
		isAuthenticated: () => mocks.signedIn,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
	useForcedDark: () => {},
}));
vi.mock("../../components/glass/useMotionAllowed", () => ({
	useMotionAllowed: () => false,
}));
vi.mock("../../utils/routePrefetch", () => ({ prefetchRoute: vi.fn() }));
vi.mock("../../utils/api", () => ({
	authAPI: { verifyTfa: mocks.verifyTfa, signup: vi.fn() },
	getGlobalTimezone: vi.fn(() => "UTC"),
	isCorsError: vi.fn(() => false),
}));
vi.mock("react-router-dom", async () => {
	const actual = await vi.importActual("react-router-dom");
	return { ...actual, useNavigate: () => mocks.navigate };
});

const STARTED = "discord_link_started_at";
const NOT_FINISHED =
	"/settings/profile?discord_linked=false&error=not_finished";
const ENDED =
	"Discord was not linked, because your session has ended. Sign in again, then link Discord from your profile.";

const open = async (path) => {
	window.history.replaceState({}, "", path);
	render(
		<MemoryRouter initialEntries={[path]}>
			<Login />
		</MemoryRouter>,
	);
	await act(async () => {});
};

beforeEach(() => {
	vi.clearAllMocks();
	sessionStorage.clear();
	mocks.signedIn = false;
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false }));
});

afterEach(() => {
	vi.unstubAllGlobals();
	window.history.replaceState({}, "", "/");
});

describe("Sign-in page after a Discord link attempt", () => {
	it("returns a signed-in user who cancelled at Discord to the profile", async () => {
		mocks.signedIn = true;
		sessionStorage.setItem(STARTED, String(Date.now()));
		await open("/login?error=Authentication+failed");
		expect(mocks.navigate).toHaveBeenCalledWith(NOT_FINISHED, {
			replace: true,
		});
		expect(sessionStorage.getItem(STARTED)).toBeNull();
	});

	it.each(["/login", "/login?error=Session+expired"])(
		"says the session ended at %s",
		async (path) => {
			sessionStorage.setItem(STARTED, String(Date.now()));
			await open(path);
			expect(screen.getByText(ENDED)).toBeInTheDocument();
			expect(window.location.search).toBe("");
			expect(mocks.navigate).not.toHaveBeenCalled();
			expect(sessionStorage.getItem(STARTED)).toBeNull();
		},
	);

	it.each([
		["no link was started", null],
		["the link is long past", Date.now() - 31 * 60 * 1000],
	])("keeps the usual sign-in error when %s", async (_name, at) => {
		if (at) sessionStorage.setItem(STARTED, String(at));
		await open("/login?error=Authentication+failed");
		expect(screen.getByText(/Authentication.failed/)).toBeInTheDocument();
		expect(screen.queryByText(ENDED)).toBeNull();
		expect(mocks.navigate).not.toHaveBeenCalled();
	});
});
