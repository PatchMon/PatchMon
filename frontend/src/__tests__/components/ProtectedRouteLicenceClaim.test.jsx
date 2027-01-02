import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ProtectedRoute from "../../components/ProtectedRoute";
import { markDiscordReauth } from "../../utils/discordLink";
import {
	clearLicenceClaim,
	peekLicenceClaim,
	stashLicenceClaim,
} from "../../utils/licenceClaimHandoff";
import {
	expectPortalReauth,
	markPortalReauth,
} from "../../utils/portalAssertion";
import { memoryStorage } from "../memoryStorage";

const auth = vi.hoisted(() => ({ signedIn: false }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		isAuthenticated: () => auth.signedIn,
		isLoading: false,
		hasPermission: () => true,
	}),
}));

const Where = () => {
	const location = useLocation();
	return (
		<span data-testid="where">
			{`${location.pathname}${location.search}${location.hash}`}
		</span>
	);
};

const renderAt = (url) =>
	render(
		<MemoryRouter initialEntries={[url]}>
			<Routes>
				<Route path="/login" element={<Where />} />
				<Route
					path="/settings/licence"
					element={
						<ProtectedRoute>
							<Where />
						</ProtectedRoute>
					}
				/>
				<Route
					path="/settings/profile"
					element={
						<ProtectedRoute>
							<Where />
						</ProtectedRoute>
					}
				/>
				<Route
					path="/"
					element={
						<ProtectedRoute>
							<Where />
						</ProtectedRoute>
					}
				/>
			</Routes>
		</MemoryRouter>,
	);

const CODE = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB";

describe("licence claim through sign-in", () => {
	beforeEach(() => {
		sessionStorage.clear();
		auth.signedIn = false;
	});

	it("keeps the claim fragment when a signed-out admin is sent to sign in", () => {
		renderAt(`/settings/licence#claim=${CODE}&state=s1`);
		expect(screen.getByTestId("where")).toHaveTextContent("/login");
		expect(peekLicenceClaim()).toBe(`#claim=${CODE}&state=s1`);
	});

	it("keeps nothing for other pages or fragments", () => {
		renderAt(`/#claim=${CODE}`);
		expect(peekLicenceClaim()).toBeNull();
		renderAt("/settings/licence#top");
		expect(peekLicenceClaim()).toBeNull();
	});

	it("returns to the licence page with the claim once signed in, once", async () => {
		stashLicenceClaim("/settings/licence", `#claim=${CODE}`);
		auth.signedIn = true;
		renderAt("/");
		await waitFor(() =>
			expect(screen.getByTestId("where")).toHaveTextContent(
				`/settings/licence#claim=${CODE}`,
			),
		);
		expect(peekLicenceClaim()).toBeNull();
	});

	it("drops a stale stored claim", () => {
		stashLicenceClaim(
			"/settings/licence",
			`#claim=${CODE}`,
			Date.now() - 11 * 60 * 1000,
		);
		expect(peekLicenceClaim()).toBeNull();
		clearLicenceClaim();
	});
});

describe("coming back after a new sign-in", () => {
	beforeEach(() => {
		sessionStorage.clear();
		auth.signedIn = false;
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("returns to Set a Password after a new sign-in for it, once, also in a new tab", async () => {
		vi.stubGlobal("localStorage", memoryStorage());
		markPortalReauth("u1");
		sessionStorage.clear();
		expectPortalReauth();
		auth.signedIn = true;
		const first = renderAt("/");
		await waitFor(() =>
			expect(screen.getByTestId("where")).toHaveTextContent(
				"/settings/profile?tab=password",
			),
		);
		first.unmount();
		renderAt("/");
		expect(screen.getByTestId("where")).not.toHaveTextContent("tab=password");
	});

	it("does not send somebody else to Set a Password", () => {
		vi.stubGlobal("localStorage", memoryStorage());
		markPortalReauth("u2");
		auth.signedIn = true;
		renderAt("/");
		expect(screen.getByTestId("where")).not.toHaveTextContent("tab=password");
	});

	it("returns to Connected Accounts once signed in, once", async () => {
		markDiscordReauth();
		const first = renderAt("/");
		expect(screen.getByTestId("where")).toHaveTextContent("/login");
		first.unmount();
		auth.signedIn = true;
		const second = renderAt("/");
		await waitFor(() =>
			expect(screen.getByTestId("where")).toHaveTextContent(
				"/settings/profile?tab=connections",
			),
		);
		second.unmount();
		renderAt("/");
		expect(screen.getByTestId("where")).toHaveTextContent(/^\/$/);
	});
});
