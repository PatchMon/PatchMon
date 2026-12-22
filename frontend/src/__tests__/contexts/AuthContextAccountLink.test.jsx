import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AuthProvider, useAuth } from "../../contexts/AuthContext";

const json = (status, body) =>
	Promise.resolve({
		ok: status < 400,
		status,
		json: () => Promise.resolve(body),
	});

const MARKER = "account_link_started";
const KEY = ["license", "account-link"];
let auth;
let profile;
let client;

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
	sessionStorage.setItem(MARKER, "{}");
});

afterEach(() => {
	localStorage.clear();
	sessionStorage.clear();
	vi.restoreAllMocks();
});

it("clears the Connect marker and the figures on sign-out", async () => {
	await act(() => auth.logout());
	expect(sessionStorage.getItem(MARKER)).toBeNull();
	expect(cached("u1")).toBeUndefined();
});

it("clears the Connect marker and the figures when the session expires", () => {
	act(() => {
		window.dispatchEvent(new CustomEvent("auth:session-expired"));
	});
	expect(sessionStorage.getItem(MARKER)).toBeNull();
	expect(cached("u1")).toBeUndefined();
});

it("removes only the old user's entries when the user changes", async () => {
	client.setQueryData([...KEY, "u2", "status"], "u2 figures");
	profile = { ...profile, id: "u2" };
	await act(() => auth.refetchUser());
	expect(screen.getByTestId("user")).toHaveTextContent("u2");
	expect(cached("u1")).toBeUndefined();
	expect(cached("u2")).toBe("u2 figures");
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
