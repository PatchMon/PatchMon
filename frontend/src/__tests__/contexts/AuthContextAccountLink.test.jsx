import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthProvider, useAuth } from "../../contexts/AuthContext";
import {
	keepWaitingClaim,
	readWaitingClaim,
} from "../../utils/licenceClaimHandoff";
import { SIGNUP_STATE_KEY, WIZARD_SIGNUP_KEY } from "../../utils/licenceSignup";
import { openInPortal } from "../../utils/portalOpen";
import { readDraft, writeDraft } from "../../utils/ticketDrafts";
import { memoryStorage } from "../memoryStorage";
import { blankTab } from "../portalTab";

const json = (status, body) =>
	Promise.resolve({
		ok: status < 400,
		status,
		json: () => Promise.resolve(body),
	});

const MARKER = "patchmon.account_link.state-1";
const PASSWORD_MARKER = "patchmon.portal_reauth";
const KEY = ["license", "account-link"];
let auth;
let profile;
let client;
let stored;

const Probe = () => {
	auth = useAuth();
	return <span data-testid="user">{auth.user?.id ?? "none"}</span>;
};

const cached = (id) => client.getQueryData([...KEY, id, "status"]);

beforeEach(async () => {
	profile = { id: "u1", username: "ana", role: "user" };
	global.fetch = vi.fn((url) => {
		if (url === "/api/v1/auth/profile") return json(200, { user: profile });
		return json(200, {});
	});
	client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(
		<QueryClientProvider client={client}>
			<AuthProvider>
				<Probe />
			</AuthProvider>
		</QueryClientProvider>,
	);
	await waitFor(() =>
		expect(screen.getByTestId("user")).toHaveTextContent("u1"),
	);
	client.setQueryData([...KEY, "u1", "status"], "u1 figures");
	stored = memoryStorage();
	stored.setItem(MARKER, "{}");
	stored.setItem(PASSWORD_MARKER, "{}");
	stored.setItem("theme", "dark");
});

afterEach(() => {
	localStorage.clear();
	sessionStorage.clear();
	vi.restoreAllMocks();
});

it("clears the markers for a return and the figures on sign-out", async () => {
	vi.stubGlobal("localStorage", stored);
	await act(() => auth.logout());
	vi.unstubAllGlobals();
	expect(stored.getItem(MARKER)).toBeNull();
	expect(stored.getItem(PASSWORD_MARKER)).toBeNull();
	expect(stored.getItem("theme")).toBe("dark");
	expect(cached("u1")).toBeUndefined();
});

it("forgets a portal code and a signup on sign-out, but not when the session expires", async () => {
	const claim = { code: "c".repeat(43), trusted: true };
	const keep = () => {
		keepWaitingClaim(claim, "u1");
		sessionStorage.setItem(SIGNUP_STATE_KEY, "s1");
		sessionStorage.setItem(WIZARD_SIGNUP_KEY, "1");
	};
	keep();
	act(() => {
		window.dispatchEvent(new CustomEvent("auth:session-expired"));
	});
	expect(readWaitingClaim("u1")?.code).toBe(claim.code);
	expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBe("s1");
	await act(() => auth.logout());
	expect(readWaitingClaim("u1")).toBeNull();
	expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toBeNull();
	expect(sessionStorage.getItem(WIZARD_SIGNUP_KEY)).toBeNull();
});

it("clears the figures when the session expires, and keeps the marker so that the return can explain itself", () => {
	vi.stubGlobal("localStorage", stored);
	act(() => {
		window.dispatchEvent(new CustomEvent("auth:session-expired"));
	});
	vi.unstubAllGlobals();
	expect(stored.getItem(MARKER)).toBe("{}");
	expect(cached("u1")).toBeUndefined();
});

it("keeps the cache for the same user and empties it when the user changes", async () => {
	client.setQueryData(["userPreferences"], "u1 favourites");
	await act(() => auth.refetchUser());
	expect(client.getQueryData(["userPreferences"])).toBe("u1 favourites");
	profile = { ...profile, id: "u2" };
	await act(() => auth.refetchUser());
	expect(screen.getByTestId("user")).toHaveTextContent("u2");
	expect(cached("u1")).toBeUndefined();
	expect(client.getQueryData(["userPreferences"])).toBeUndefined();
});

const storage = (oldValue, newValue) =>
	act(() => {
		window.dispatchEvent(
			new StorageEvent("storage", {
				key: "user",
				oldValue: JSON.stringify(oldValue),
				newValue: JSON.stringify(newValue),
			}),
		);
	});

it("drops the figures when another tab signs in as somebody else", () => {
	storage({ id: "u1" }, { id: "u1", first_name: "Ana" });
	expect(cached("u1")).toBe("u1 figures");
	storage({ id: "u1" }, { id: "u2" });
	expect(cached("u1")).toBeUndefined();
});

it("clears drafts and reads the user again only for a different user", async () => {
	writeDraft("d", { content: "mine" });
	const reads = () =>
		global.fetch.mock.calls.filter(([url]) => url === "/api/v1/auth/profile")
			.length;
	const before = reads();
	storage({ id: "u1" }, null);
	storage(null, { id: "u1" });
	expect(readDraft("d")).toEqual({ content: "mine" });
	expect(reads()).toBe(before);
	profile = { ...profile, id: "u2" };
	storage(null, { id: "u2" });
	expect(readDraft("d")).toEqual({});
	await waitFor(() =>
		expect(screen.getByTestId("user")).toHaveTextContent("u2"),
	);
});

it("clears text typed while the sign-out call runs", async () => {
	const answer = global.fetch;
	let finish;
	global.fetch = vi.fn((url) =>
		url === "/api/v1/auth/logout"
			? new Promise((resolve) => {
					finish = resolve;
				})
			: answer(url),
	);
	let done;
	act(() => {
		done = auth.logout();
	});
	writeDraft("d", { content: "typed late" });
	await act(async () => {
		finish({ ok: true });
		await done;
	});
	expect(readDraft("d")).toEqual({});
});

it("clears drafts on sign-out when session storage is blocked", async () => {
	writeDraft("d", { content: "mine" });
	const blocked = vi
		.spyOn(Storage.prototype, "setItem")
		.mockImplementation(() => {
			throw new Error("blocked");
		});
	vi.spyOn(console, "error").mockImplementation(() => {});
	await act(() => auth.logout());
	blocked.mockRestore();
	expect(readDraft("d")).toEqual({});
});

const expire = () =>
	act(() => {
		window.dispatchEvent(new CustomEvent("auth:session-expired"));
	});

it("stops a running send on expiry and keeps its draft for the same user", async () => {
	const abort = new AbortController();
	writeDraft("d", { content: "mine", sending: true, abort });
	expire();
	expect(abort.signal.aborted).toBe(true);
	expect(readDraft("d").content).toBe("mine");
	await act(() => auth.refetchUser());
	expect(readDraft("d").content).toBe("mine");
});

it("clears the last user's drafts when somebody else signs in after an expiry", async () => {
	writeDraft("d", { content: "mine" });
	expire();
	profile = { ...profile, id: "u2" };
	await act(() => auth.refetchUser());
	expect(readDraft("d")).toEqual({});
});

it("does so too when that sign-in happens in another tab", () => {
	writeDraft("d", { content: "mine" });
	expire();
	storage(null, { id: "u1" });
	expect(readDraft("d").content).toBe("mine");
	storage(null, { id: "u2" });
	expect(readDraft("d")).toEqual({});
});

it("checks a page brought back by the back button", async () => {
	const back = (persisted) =>
		act(() => {
			window.dispatchEvent(Object.assign(new Event("pageshow"), { persisted }));
		});
	writeDraft("d", { content: "mine" });
	localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u1" }));
	back(false);
	expect(cached("u1")).toBe("u1 figures");
	back(true);
	expect(cached("u1")).toBeUndefined();
	expect(readDraft("d").content).toBe("mine");
	profile = { ...profile, id: "u2" };
	localStorage.getItem.mockReturnValue(JSON.stringify({ id: "u2" }));
	back(true);
	expect(readDraft("d")).toEqual({});
	await waitFor(() =>
		expect(screen.getByTestId("user")).toHaveTextContent("u2"),
	);
	localStorage.getItem.mockReset();
});

describe("a tab that waits for the portal", () => {
	const PLAIN = "https://portal.example.com/patchmon/go/invoices";
	let tab;
	const wait = () => {
		tab = blankTab();
		vi.spyOn(window, "open").mockReturnValue(tab);
		let signal;
		const done = openInPortal({
			href: PLAIN,
			portalUrl: "https://portal.example.com",
			request: (s) => {
				signal = s;
				return new Promise(() => {});
			},
		});
		return { done, stopped: () => signal.aborted };
	};
	const goesPlain = async ({ done, stopped }) => {
		expect(stopped()).toBe(true);
		await done;
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
	};

	it("is sent to the plain page as soon as sign-out starts", async () => {
		const waiting = wait();
		let finish;
		global.fetch = vi.fn(
			() =>
				new Promise((resolve) => {
					finish = resolve;
				}),
		);
		let out;
		act(() => {
			out = auth.logout();
		});
		await goesPlain(waiting);
		finish({ ok: true });
		await act(() => out);
	});

	it("is sent to the plain page when the session expires", async () => {
		const waiting = wait();
		act(() => {
			window.dispatchEvent(new CustomEvent("auth:session-expired"));
		});
		await goesPlain(waiting);
	});

	it("is sent to the plain page when the user changes", async () => {
		const waiting = wait();
		profile = { ...profile, id: "u2" };
		await act(() => auth.refetchUser());
		await goesPlain(waiting);
	});

	it.each([
		["signs out", null],
		["signs in as somebody else", { id: "u2" }],
	])("is sent to the plain page when another tab %s", async (_, next) => {
		const waiting = wait();
		storage({ id: "u1" }, next);
		await goesPlain(waiting);
	});

	it("goes on when nothing about the sign-in has changed", async () => {
		const waiting = wait();
		await act(() => auth.refetchUser());
		storage({ id: "u1" }, { id: "u1", first_name: "Ana" });
		expect(waiting.stopped()).toBe(false);
	});
});
