import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	refresh: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
}));
vi.mock("../../utils/sessionRefresh", () => ({
	requestTokenRefresh: mocks.refresh,
	fetchWithSessionRefresh: (...args) => fetch(...args),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({
		settings: {
			admin_mode: true,
			client_portal_url: "https://portal.example.invalid",
		},
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => mocks.toast }));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));

import { AuthProvider, useAuth } from "../../contexts/AuthContext";
import SettingsSupport from "../../pages/settings/SettingsSupport";
import api from "../../utils/api";
import { clearTicketDrafts } from "../../utils/ticketDrafts";

const original = api.defaults.adapter;
const people = {
	u1: { id: "u1", username: "ana", as: "ana@example.com" },
	u2: { id: "u2", username: "ben", as: "ben@example.com" },
};

// One browser: every tab sends whatever cookie it holds at that moment.
let cookie;
let posts;
let answerPost;

const reply = (config, status, data) => {
	const response = { config, status, data, headers: {} };
	return status < 400
		? Promise.resolve(response)
		: Promise.reject(
				Object.assign(new Error(String(status)), { config, response }),
			);
};
const server = (config) => {
	if (config.method === "post" && config.url.startsWith("/support/tickets")) {
		posts.push({ cookie, config });
		return new Promise((resolve, reject) => {
			answerPost = (status, data) =>
				reply(config, status, data).then(resolve, reject);
		});
	}
	const person = people[cookie];
	if (!person) return reply(config, 401, { error: "Unauthorized" });
	const answers = {
		"/license/entitlements": {
			state: "active",
			cloud: true,
			plan: "cloud_free",
		},
		"/license/support": { support_tier: "community" },
		"/account-link/status": {
			available: true,
			server: { status: "active" },
			me: {
				status: "linked",
				browser: "known",
				as: person.as,
				scopes: ["plan", "tickets"],
				can_connect: false,
				missing: [],
			},
		},
		"/support/cover": { unknown: true },
		"/support/tickets": { tickets: [], page: 1, per_page: 20, total: 0 },
		"/auth/profile": { user: person },
	};
	return reply(config, 200, answers[config.url] ?? {});
};

const Page = () => {
	const { user } = useAuth();
	return user ? <SettingsSupport /> : <p>signed out</p>;
};
const settle = () => act(() => new Promise((r) => setTimeout(r, 40)));
const storage = (from, to) =>
	act(() => {
		window.dispatchEvent(
			new StorageEvent("storage", {
				key: "user",
				oldValue: from && JSON.stringify({ id: from }),
				newValue: to && JSON.stringify({ id: to }),
			}),
		);
	});

beforeEach(async () => {
	vi.clearAllMocks();
	clearTicketDrafts();
	cookie = "u1";
	posts = [];
	api.defaults.adapter = server;
	mocks.refresh.mockImplementation(() =>
		cookie
			? Promise.resolve({})
			: Promise.reject(
					Object.assign(new Error("401"), { response: { status: 401 } }),
				),
	);
	global.fetch = vi.fn((url) => {
		const user = people[cookie];
		return Promise.resolve({
			ok: Boolean(user),
			status: user ? 200 : 401,
			json: () =>
				Promise.resolve(
					url === "/api/v1/auth/profile" ? { user } : { can_use_support: true },
				),
		});
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter initialEntries={["/settings/support?new=1"]}>
				<AuthProvider>
					<Page />
				</AuthProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	fireEvent.change(await screen.findByLabelText("Subject"), {
		target: { value: "Ana private" },
	});
	fireEvent.change(screen.getByLabelText("Description"), {
		target: { value: "Ana text" },
	});
	fireEvent.click(screen.getByRole("button", { name: "Send ticket" }));
	await waitFor(() => expect(posts).toHaveLength(1));
});
afterEach(() => {
	api.defaults.adapter = original;
	clearTicketDrafts();
});

const expectOnlyAnasPost = () => {
	expect(posts.map((post) => post.cookie)).toEqual(["u1"]);
	expect(posts[0].config.headers["X-Expected-User"]).toBe("u1");
};
const expire = async () => {
	cookie = null;
	storage("u1", null);
	await act(() => api.get("/anything").catch(() => {}));
	expect(await screen.findByText("signed out")).toBeInTheDocument();
	expect(posts[0].config.signal.aborted).toBe(true);
};

it("never sends one user's ticket as the next: sign-out elsewhere, expiry here, another sign-in, late 401", async () => {
	await expire();
	mocks.refresh.mockClear();
	cookie = "u2";
	storage(null, "u2");
	await act(async () => answerPost(401, { error: "Unauthorized" }));
	await settle();
	expectOnlyAnasPost();
	expect(mocks.refresh).not.toHaveBeenCalled();
	expect(mocks.toast.success).not.toHaveBeenCalled();
	expect(mocks.toast.error).not.toHaveBeenCalled();
});

it("does not replay when the cookie changes with no other sign", async () => {
	cookie = "u2";
	await act(async () => answerPost(401, { error: "Unauthorized" }));
	await settle();
	expectOnlyAnasPost();
	expect(mocks.refresh).not.toHaveBeenCalled();
});

it("clears the view and never retries when the server says the user changed", async () => {
	cookie = "u2";
	await act(async () => answerPost(409, { code: "user_changed" }));
	await settle();
	expectOnlyAnasPost();
	expect(screen.queryByDisplayValue("Ana private")).toBeNull();
	expect(document.body.textContent).not.toContain("Ana");
	expect(await screen.findByLabelText("Subject")).toHaveValue("");
});

it("keeps the draft after a 401 and lets the same user try again", async () => {
	await act(async () => answerPost(401, { error: "Unauthorized" }));
	expect(
		await screen.findByText(/could not confirm your session. Try again/),
	).toBeInTheDocument();
	expect(screen.getByLabelText("Subject")).toHaveValue("Ana private");
	expect(mocks.refresh).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Try again" }));
	await waitFor(() => expect(posts).toHaveLength(2));
});
