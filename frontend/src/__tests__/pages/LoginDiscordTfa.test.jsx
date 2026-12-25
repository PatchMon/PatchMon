import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({
	navigate: vi.fn(),
	setAuthState: vi.fn(),
	verifyTfa: vi.fn(),
	leave: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		login: vi.fn(),
		setAuthState: mocks.setAuthState,
		isAuthenticated: () => false,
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
vi.mock("../../utils/returnTo", async () => ({
	...(await vi.importActual("../../utils/returnTo")),
	leaveForReturnTo: mocks.leave,
}));
vi.mock("react-router-dom", async () => ({
	...(await vi.importActual("react-router-dom")),
	useNavigate: () => mocks.navigate,
}));

const CONSENT = "/oauth/authorize?client_id=x&state=y";
const EXPIRED = "Your sign-in attempt expired. Please sign in again.";

const Address = () => {
	const { pathname, search } = useLocation();
	return <output data-testid="address">{pathname + search}</output>;
};

const open = async (path) => {
	window.history.replaceState({}, "", path);
	render(
		<MemoryRouter initialEntries={[path]}>
			<Login />
			<Address />
		</MemoryRouter>,
	);
	await act(async () => {});
};

const enterCode = async () => {
	fireEvent.change(screen.getByLabelText("Verification Code"), {
		target: { name: "token", value: "123456" },
	});
	await act(async () => {
		fireEvent.submit(
			screen.getByRole("button", { name: "Verify Code" }).closest("form"),
		);
	});
};

beforeEach(() => {
	for (const fn of Object.values(mocks)) fn.mockReset();
	sessionStorage.clear();
	vi.spyOn(console, "error").mockImplementation(() => {});
	vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false }));
});

afterEach(() => {
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	window.history.replaceState({}, "", "/");
});

describe("Two-factor step after Discord", () => {
	it("asks for the code and signs in without a ticket of its own", async () => {
		mocks.verifyTfa.mockResolvedValue({ data: { token: "jwt", user: {} } });
		await open("/login?tfa=discord");
		await enterCode();
		expect(mocks.verifyTfa).toHaveBeenCalledWith("", "123456", false, "");
		expect(mocks.setAuthState).toHaveBeenCalledWith("jwt", {});
		expect(mocks.navigate).toHaveBeenCalledWith("/", { replace: true });
	});

	it("goes back to the consent page it came from", async () => {
		mocks.verifyTfa.mockResolvedValue({ data: { token: "jwt", user: {} } });
		await open(`/login?tfa=discord&return_to=${encodeURIComponent(CONSENT)}`);
		await enterCode();
		expect(mocks.leave).toHaveBeenCalledWith(CONSENT, { replace: true });
	});

	it("returns to the sign-in form when the attempt is refused or expired", async () => {
		mocks.verifyTfa.mockRejectedValue({ response: { status: 401, data: {} } });
		await open(`/login?tfa=discord&return_to=${encodeURIComponent(CONSENT)}`);
		await enterCode();
		expect(screen.getByText(EXPIRED)).toBeInTheDocument();
		expect(screen.queryByLabelText("Verification Code")).toBeNull();
		expect(screen.getByTestId("address")).toHaveTextContent(
			`/login?return_to=${encodeURIComponent(CONSENT)}`,
		);
	});

	it.each([
		[429, "Too many failed TFA attempts. Please try again later."],
		[403, "Discord sign-in is disabled. Please use SSO."],
	])("shows what the server says on a %i", async (status, message) => {
		mocks.verifyTfa.mockRejectedValue({
			response: { status, data: { error: message } },
		});
		await open("/login?tfa=discord");
		await enterCode();
		expect(screen.getByText(message)).toBeInTheDocument();
		expect(screen.queryByText(EXPIRED)).toBeNull();
		expect(screen.queryByLabelText("Verification Code")).toBeNull();
	});

	it("keeps the step after a network failure", async () => {
		mocks.verifyTfa.mockRejectedValue(new Error("Network Error"));
		await open("/login?tfa=discord");
		await enterCode();
		expect(screen.getByText("Network Error")).toBeInTheDocument();
		expect(screen.getByLabelText("Verification Code")).toBeInTheDocument();
	});

	it("leaves the step with Back to Login", async () => {
		await open("/login?tfa=discord");
		fireEvent.click(screen.getByRole("button", { name: "Back to Login" }));
		expect(screen.queryByLabelText("Verification Code")).toBeNull();
		expect(screen.getByTestId("address")).toHaveTextContent(/^\/login$/);
	});

	it("is not mistaken for an earlier Discord link attempt", async () => {
		sessionStorage.setItem("discord_link_started_at", String(Date.now()));
		await open("/login?tfa=discord");
		expect(screen.getByLabelText("Verification Code")).toBeInTheDocument();
		expect(screen.queryByText(/Discord was not linked/)).toBeNull();
		expect(sessionStorage.getItem("discord_link_started_at")).toBeNull();
	});

	it("ignores any other value", async () => {
		await open("/login?tfa=1");
		expect(screen.queryByLabelText("Verification Code")).toBeNull();
	});
});
