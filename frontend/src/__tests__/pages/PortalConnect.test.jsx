import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PortalSignIn from "../../pages/PortalSignIn";
import { openAccountLink } from "../../utils/accountLink";
import { memoryStorage } from "../memoryStorage";

const mocks = vi.hoisted(() => ({
	callback: vi.fn(),
	complete: vi.fn(),
	start: vi.fn(),
	replace: vi.fn(),
	assign: vi.fn(),
	user: null,
}));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useForcedDark: () => {},
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: mocks.user }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: { client_portal_url: "https://portal.example.invalid" },
		isLoading: false,
	}),
}));
vi.mock("../../utils/api", () => ({
	portalAPI: { callback: mocks.callback },
	accountLinkAPI: { cloudComplete: mocks.complete, cloudStart: mocks.start },
}));

const markerKey = (state) => `patchmon.account_link.${state}`;
const MINUTE = 60 * 1000;
const assertionFor = (nonce) =>
	`e30.${btoa(JSON.stringify({ nonce, email: "ana@example.com" }))
		.replace(/\+/g, "-")
		.replace(/\//g, "_")
		.replace(/=+$/, "")}.sig`;
const CONNECT_ASSERTION = assertionFor("state-1");

const mark = (state = "state-1", returnPath = "/settings/billing", over = {}) =>
	localStorage.setItem(
		markerKey(state),
		JSON.stringify({ userId: "u1", returnPath, at: Date.now(), ...over }),
	);

const arrive = (assertion) => {
	window.history.replaceState(null, "", `/login/portal#assertion=${assertion}`);
	const { pathname, search } = window.location;
	vi.stubGlobal("location", {
		pathname,
		search,
		hash: `#assertion=${assertion}`,
		replace: mocks.replace,
		assign: mocks.assign,
	});
	return render(
		<StrictMode>
			<QueryClientProvider client={new QueryClient()}>
				<MemoryRouter initialEntries={["/login/portal"]}>
					<Routes>
						<Route path="/login/portal" element={<PortalSignIn />} />
						<Route path="/" element={<div>page:home</div>} />
						<Route path="/login" element={<div>page:login</div>} />
						<Route path="/settings/billing" element={<div>page:billing</div>} />
						<Route path="/settings/support" element={<div>page:support</div>} />
					</Routes>
				</MemoryRouter>
			</QueryClientProvider>
		</StrictMode>,
	);
};

const httpError = (status, data = {}, headers = {}) =>
	Object.assign(new Error(String(status)), {
		response: { status, data, headers },
	});

beforeEach(() => {
	vi.resetAllMocks();
	mocks.user = { id: "u1", email: "me@acme.example" };
	sessionStorage.clear();
	vi.stubGlobal("localStorage", memoryStorage());
});
afterEach(() => {
	vi.unstubAllGlobals();
	sessionStorage.clear();
	window.history.replaceState(null, "", "/");
});

describe("coming back from Connect", () => {
	it("connects once, says so and returns to the page that asked, in any tab", async () => {
		mark("state-1", "/settings/support");
		let finish;
		mocks.complete.mockReturnValue(
			new Promise((resolve) => {
				finish = resolve;
			}),
		);
		arrive(CONNECT_ASSERTION);
		expect(screen.getByRole("heading")).toHaveTextContent(
			"Checking your PatchMon account",
		);
		expect(mocks.complete).toHaveBeenCalledTimes(1);
		expect(mocks.complete).toHaveBeenCalledWith(CONNECT_ASSERTION);
		expect(localStorage.length).toBe(0);
		finish({ data: { return_path: "/settings/support" } });
		expect(await screen.findByText("page:support")).toBeInTheDocument();
		expect(mocks.callback).not.toHaveBeenCalled();
	});

	it.each(["https://evil.example", "//evil.example", "/hosts", null])(
		"goes to Billing instead of the return path %s",
		async (return_path) => {
			mark();
			mocks.complete.mockResolvedValue({ data: { return_path } });
			arrive(CONNECT_ASSERTION);
			expect(await screen.findByText("page:billing")).toBeInTheDocument();
		},
	);

	it("asks before connecting a different email, then starts again with it", async () => {
		mark();
		mocks.complete.mockRejectedValue(
			httpError(409, { code: "confirm_person", email: "ana@example.com" }),
		);
		const url =
			"https://portal.example.invalid/patchmon/sign-in?ctx=a&state=state-2";
		mocks.start.mockResolvedValue({ data: { url } });
		arrive(CONNECT_ASSERTION);
		await screen.findByRole("button", { name: "Connect" });
		expect(screen.getByRole("heading").textContent).toBe(
			"Connect as ana@example.com?",
		);
		expect(screen.getByText("ana@example.com").tagName).toBe("BDI");
		expect(screen.getByText("me@acme.example").tagName).toBe("BDI");
		expect(screen.getByRole("alert")).toHaveTextContent(
			"You are signed in to PatchMon as me@acme.example.",
		);
		expect(mocks.start).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("button", { name: "Connect" }));
		await waitFor(() => expect(mocks.assign).toHaveBeenCalledWith(url));
		expect(mocks.start).toHaveBeenCalledWith(
			"/settings/billing",
			"ana@example.com",
		);
		expect(
			JSON.parse(localStorage.getItem(markerKey("state-2"))),
		).toMatchObject({ userId: "u1", returnPath: "/settings/billing" });
		expect(localStorage.getItem(markerKey("state-1"))).toBeNull();
	});

	it.each([
		["a right-to-left override", "ana\u202e@example.com"],
		["an isolate", "ana\u2067@example.com"],
		["a zero-width space", "ana\u200b@example.com"],
		["a control character", "ana\n@example.com"],
		["a line separator", "ana\u2028@example.com"],
		["nothing", ""],
		["no string", { a: 1 }],
		["no value", undefined],
	])("refuses an email with %s", async (_name, email) => {
		mark();
		mocks.complete.mockRejectedValue(
			httpError(409, { code: "confirm_person", email }),
		);
		arrive(CONNECT_ASSERTION);
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"cannot be shown safely",
		);
		expect(screen.queryByRole("button")).toBeNull();
		expect(document.body.textContent).not.toContain("example.com");
		expect(mocks.start).not.toHaveBeenCalled();
	});

	it("can be cancelled at the question", async () => {
		mark();
		mocks.complete.mockRejectedValue(
			httpError(409, { code: "confirm_person", email: "ana@example.com" }),
		);
		arrive(CONNECT_ASSERTION);
		fireEvent.click(await screen.findByRole("link", { name: "Cancel" }));
		expect(await screen.findByText("page:billing")).toBeInTheDocument();
		expect(mocks.start).not.toHaveBeenCalled();
	});

	it("shows why starting again failed", async () => {
		mark();
		mocks.complete.mockRejectedValue(
			httpError(409, { code: "confirm_person", email: "ana@example.com" }),
		);
		mocks.start.mockRejectedValue(httpError(429, {}, { "retry-after": "60" }));
		arrive(CONNECT_ASSERTION);
		fireEvent.click(await screen.findByRole("button", { name: "Connect" }));
		expect(await screen.findByText(/Try again in 1 minute\./)).toBeVisible();
		expect(
			screen.getByRole("link", { name: "Back to Billing" }),
		).toBeInTheDocument();
	});

	it.each([
		[409, { code: "different_person" }, /belongs to a different person/],
		[
			409,
			{ code: "different_person", error: "Your PatchMon user changed." },
			/user changed/,
		],
		[400, { code: "state_invalid" }, /expired/],
		[400, { code: "assertion_invalid" }, /expired/],
		[403, { code: "access_denied" }, /did not allow/],
		[409, { code: "weak_key" }, /cannot store the connection safely/],
		[409, { code: "copied" }, /copy of another/],
		[409, { code: "portal_off" }, /not available/],
		[429, { code: "rate_limited", retry_after: 90 }, /in 2 minutes/],
		[503, { code: "temporarily_unavailable" }, /cannot be reached/],
	])("explains a %i %j and leads back", async (status, data, text) => {
		mark();
		mocks.complete.mockRejectedValue(httpError(status, data));
		arrive(CONNECT_ASSERTION);
		expect(await screen.findByRole("alert")).toHaveTextContent(text);
		expect(screen.getByRole("heading")).toHaveTextContent(
			"Your PatchMon account could not be confirmed",
		);
		fireEvent.click(screen.getByRole("link", { name: "Back to Billing" }));
		expect(await screen.findByText("page:billing")).toBeInTheDocument();
		expect(mocks.callback).not.toHaveBeenCalled();
	});

	it("sends an ended session to the sign-in page", async () => {
		mark();
		mocks.complete.mockRejectedValue(httpError(401, { code: "session_ended" }));
		arrive(CONNECT_ASSERTION);
		fireEvent.click(await screen.findByRole("link", { name: "Sign in" }));
		expect(await screen.findByText("page:login")).toBeInTheDocument();
	});

	it("keeps the assertion out of storage, the page and the console", async () => {
		const spies = ["log", "info", "warn", "error", "debug"].map((m) =>
			vi.spyOn(console, m),
		);
		mark();
		mocks.complete.mockRejectedValue(httpError(400, { code: "state_invalid" }));
		arrive(CONNECT_ASSERTION);
		await screen.findByRole("alert");
		const kept = [
			JSON.stringify({ ...sessionStorage }),
			...Array.from({ length: localStorage.length }, (_, i) =>
				localStorage.getItem(localStorage.key(i)),
			),
			document.documentElement.outerHTML,
			JSON.stringify(spies.map((s) => s.mock.calls)),
		].join();
		expect(kept).not.toContain(CONNECT_ASSERTION);
		for (const s of spies) s.mockRestore();
	});
});

describe("when the answer cannot be used", () => {
	const stops = async (title, text, action, page) => {
		arrive(CONNECT_ASSERTION);
		expect(screen.getByRole("heading")).toHaveTextContent(title);
		expect(screen.getByRole("alert")).toHaveTextContent(text);
		expect(mocks.complete).not.toHaveBeenCalled();
		expect(mocks.callback).not.toHaveBeenCalled();
		expect(localStorage.getItem(markerKey("state-1"))).toBeNull();
		fireEvent.click(screen.getByRole("link", { name: action }));
		expect(await screen.findByText(page)).toBeInTheDocument();
	};

	it("says to sign in first when the session is gone", async () => {
		mark("state-1", "/settings/support");
		mocks.user = null;
		await stops(
			"Sign in to PatchMon first",
			"so your account was not connected. Sign in, then press Connect again on the Support page.",
			"Sign in",
			"page:login",
		);
	});

	it("connects nothing for another person who is signed in now", async () => {
		mark();
		mocks.user = { id: "u2", email: "ben@acme.example" };
		await stops(
			"Your PatchMon account was not connected",
			"Somebody else is signed in to PatchMon in this browser now.",
			"Open PatchMon",
			"page:home",
		);
		expect(document.body.textContent).not.toContain("me@acme.example");
	});

	it.each([
		["20 minutes old", () => -20 * MINUTE],
		["from the future", () => MINUTE],
	])("says that an attempt has expired when it is %s", async (_name, age) => {
		mark("state-1", "/settings/billing", { at: Date.now() + age() });
		await stops(
			"Your PatchMon account could not be confirmed",
			"This attempt has expired. Press Connect again on the Billing page.",
			"Back to Billing",
			"page:billing",
		);
	});

	it("still connects after 19 minutes", async () => {
		mark("state-1", "/settings/billing", { at: Date.now() - 19 * MINUTE });
		mocks.complete.mockResolvedValue({ data: {} });
		arrive(CONNECT_ASSERTION);
		expect(await screen.findByText("page:billing")).toBeInTheDocument();
	});
});

describe("two tabs that press Connect", () => {
	const PORTAL = "https://portal.example.invalid";
	const press = (state, returnPath) => {
		const here = window.location;
		vi.stubGlobal("location", { assign: mocks.assign });
		openAccountLink(
			`${PORTAL}/patchmon/handoff?ctx=a&state=${state}`,
			PORTAL,
			returnPath,
			"u1",
		);
		vi.stubGlobal("location", here);
	};

	it("each finish on their own, in any order and in a new tab", async () => {
		press("state-1", "/settings/billing");
		press("state-2", "/settings/support");
		sessionStorage.clear();
		mocks.complete.mockImplementation(() => Promise.resolve({ data: {} }));

		const first = arrive(CONNECT_ASSERTION);
		await screen.findByText("page:billing");
		expect(localStorage.getItem(markerKey("state-2"))).not.toBeNull();
		first.unmount();

		arrive(assertionFor("state-2"));
		await screen.findByText("page:billing");
		expect(mocks.complete.mock.calls).toEqual([
			[CONNECT_ASSERTION],
			[assertionFor("state-2")],
		]);
		expect(mocks.callback).not.toHaveBeenCalled();
		expect(localStorage.length).toBe(0);
	});

	it("clear away only markers that are too old or damaged", () => {
		mark("old", "/settings/billing", { at: Date.now() - 21 * MINUTE });
		mark("young");
		localStorage.setItem(markerKey("damaged"), "{");
		localStorage.setItem("theme", "dark");
		press("state-2", "/settings/billing");
		const left = Array.from({ length: localStorage.length }, (_, i) =>
			localStorage.key(i),
		);
		expect(left.sort()).toEqual(
			[markerKey("state-2"), markerKey("young"), "theme"].sort(),
		);
	});
});

describe("a normal sign-in", () => {
	it.each([
		["no marker", () => {}],
		["a marker from an abandoned Connect", () => mark("another-state")],
		["a damaged marker", () => localStorage.setItem(markerKey("state-1"), "{")],
		[
			"a marker that names nobody",
			() => mark("state-1", "/settings/billing", { userId: undefined }),
		],
		[
			"nobody signed in",
			() => {
				mocks.user = null;
			},
		],
	])("signs in with %s", async (_name, setUp) => {
		setUp();
		mocks.callback.mockResolvedValue({
			data: { redirect: "/?portal=success" },
		});
		arrive(CONNECT_ASSERTION);
		expect(screen.getByRole("heading")).toHaveTextContent("Signing you in");
		await waitFor(() =>
			expect(mocks.replace).toHaveBeenCalledWith("/?portal=success"),
		);
		expect(mocks.callback).toHaveBeenCalledWith(CONNECT_ASSERTION);
		expect(mocks.complete).not.toHaveBeenCalled();
		expect(localStorage.getItem(markerKey("state-1"))).toBeNull();
	});

	it("signs in with an assertion it cannot read, marker or not", async () => {
		mark();
		mocks.callback.mockResolvedValue({ data: {} });
		arrive("not-a-token");
		await waitFor(() => expect(mocks.replace).toHaveBeenCalledWith("/"));
		expect(mocks.complete).not.toHaveBeenCalled();
	});
});
