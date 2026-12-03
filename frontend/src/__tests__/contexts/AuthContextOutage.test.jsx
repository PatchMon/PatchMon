import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, waitFor as rtlWaitFor, screen } from "@testing-library/react";
import axios from "axios";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AUTH_PHASES } from "../../constants/authPhases";
import { AuthProvider, useAuth } from "../../contexts/AuthContext";
import api from "../../utils/api";

vi.mock("../../queries/pageQueries", () => ({
	licenseEntitlementsQuery: {
		queryKey: ["license", "entitlements"],
		queryFn: () => Promise.resolve({ state: "unlicensed", modules: {} }),
	},
}));

const waitFor = (assertion) => rtlWaitFor(assertion, { timeout: 5000 });

const json = (status, body) =>
	Promise.resolve({
		ok: status < 400,
		status,
		json: () => Promise.resolve(body),
	});

const Probe = () => {
	const auth = useAuth();
	return (
		<div>
			<span data-testid="phase">{auth.authPhase}</span>
			<span data-testid="error">{String(auth.setupCheckError)}</span>
		</div>
	);
};

const user = { id: "u1", username: "alice", role: "user" };

describe("session check during a server outage", () => {
	afterEach(() => {
		localStorage.clear();
		vi.restoreAllMocks();
	});

	it("reports the outage and keeps the stored user on a 503", async () => {
		localStorage.setItem("user", JSON.stringify(user));
		const expired = vi.fn();
		window.addEventListener("auth:session-expired", expired);
		global.fetch = vi.fn((url) =>
			url === "/api/v1/auth/profile"
				? json(503, { error: "Temporarily unavailable, try again shortly" })
				: json(200, { hasAdminUsers: true }),
		);
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AuthProvider>
					<Probe />
				</AuthProvider>
			</QueryClientProvider>,
		);
		await waitFor(() =>
			expect(screen.getByTestId("error")).toHaveTextContent(
				"session_unavailable",
			),
		);
		expect(screen.getByTestId("phase")).toHaveTextContent(AUTH_PHASES.READY);
		expect(localStorage.getItem("user")).not.toBeNull();
		expect(global.fetch).toHaveBeenCalledTimes(1);
		expect(expired).not.toHaveBeenCalled();
		window.removeEventListener("auth:session-expired", expired);
	});
});

describe("session check with an expired access token during an outage", () => {
	afterEach(() => {
		localStorage.clear();
		vi.restoreAllMocks();
	});

	it("reports the outage when the refresh answers 503", async () => {
		localStorage.setItem("user", JSON.stringify(user));
		vi.spyOn(axios, "post").mockRejectedValue({
			response: {
				status: 503,
				data: { error: "Temporarily unavailable, try again shortly" },
			},
		});
		global.fetch = vi.fn((url) =>
			url === "/api/v1/auth/profile"
				? json(401, { error: "Invalid token" })
				: json(200, { hasAdminUsers: true }),
		);
		render(
			<QueryClientProvider client={new QueryClient()}>
				<AuthProvider>
					<Probe />
				</AuthProvider>
			</QueryClientProvider>,
		);
		await waitFor(() =>
			expect(screen.getByTestId("error")).toHaveTextContent(
				"session_unavailable",
			),
		);
		expect(localStorage.getItem("user")).not.toBeNull();
	});
});

describe("API client on a 503", () => {
	it("rejects without refreshing or ending the session", async () => {
		const original = api.defaults.adapter;
		const calls = [];
		api.defaults.adapter = (config) => {
			calls.push(config.url);
			return Promise.reject(
				Object.assign(new Error("status 503"), {
					config,
					response: {
						status: 503,
						data: { error: "Temporarily unavailable, try again shortly" },
						headers: { "retry-after": "5" },
						config,
					},
				}),
			);
		};
		const refresh = vi.spyOn(
			await import("../../utils/sessionRefresh"),
			"requestTokenRefresh",
		);
		const expired = vi.fn();
		window.addEventListener("auth:session-expired", expired);
		try {
			await expect(api.get("/hosts")).rejects.toMatchObject({
				response: { status: 503 },
			});
			expect(calls).toEqual(["/hosts"]);
			expect(refresh).not.toHaveBeenCalled();
			expect(expired).not.toHaveBeenCalled();
		} finally {
			api.defaults.adapter = original;
			window.removeEventListener("auth:session-expired", expired);
		}
	});
});
