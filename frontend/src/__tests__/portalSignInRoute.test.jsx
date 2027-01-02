import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ needsFirstTimeSetup: true }));

vi.mock("../contexts/AuthContext", () => ({
	AuthProvider: ({ children }) => children,
	useAuth: () => ({
		authPhase: "READY",
		needsFirstTimeSetup: auth.needsFirstTimeSetup,
		setupCheckError: null,
		firstTimeWizardActive: false,
		isLoading: false,
		isAuthenticated: () => false,
		hasPermission: () => false,
	}),
}));
vi.mock("../contexts/SettingsContext", () => ({
	SettingsProvider: ({ children }) => children,
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../hooks/useSessionHeartbeat", () => ({
	useSessionHeartbeat: () => {},
}));
vi.mock("../components/FirstTimeWizard", () => ({
	default: () => <div>page:FirstTimeWizard</div>,
}));
vi.mock("../pages/Login", () => ({
	default: () => <div>page:Login</div>,
}));
vi.mock("../pages/PortalSignIn", () => ({
	default: () => <div>page:PortalSignIn</div>,
}));

const { AppRoutes } = await import("../App");

const renderAt = (path) =>
	render(
		<MemoryRouter initialEntries={[path]}>
			<AppRoutes />
		</MemoryRouter>,
	);

describe("client portal sign-in route", () => {
	beforeEach(() => {
		auth.needsFirstTimeSetup = true;
	});

	it.each(["/login/portal", "/login/portal/"])(
		"opens %s even while first-run setup is pending",
		async (path) => {
			renderAt(path);
			expect(await screen.findByText("page:PortalSignIn")).toBeTruthy();
			expect(screen.queryByText("page:FirstTimeWizard")).toBeNull();
		},
	);

	it("keeps the setup wizard on every other page", async () => {
		renderAt("/login");
		expect(await screen.findByText("page:FirstTimeWizard")).toBeTruthy();
	});

	it("opens the page once setup is done", async () => {
		auth.needsFirstTimeSetup = false;
		renderAt("/login/portal");
		expect(await screen.findByText("page:PortalSignIn")).toBeTruthy();
	});
});
