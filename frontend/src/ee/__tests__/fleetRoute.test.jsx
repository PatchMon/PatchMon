import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	NEW_ROLE_PERMISSIONS,
	PERMISSION_GROUPS,
	ROLE_PRESETS,
	withPermissionDefaults,
} from "../../constants/permissionGroups";

const auth = vi.hoisted(() => ({ permissions: [] }));

vi.mock("../../contexts/SettingsContext", () => ({
	SettingsProvider: ({ children }) => children,
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/AuthContext", () => ({
	AuthProvider: ({ children }) => children,
	useAuth: () => ({
		authPhase: "READY",
		isLoading: false,
		isAuthenticated: () => true,
		hasPermission: (p) => auth.permissions.includes(p),
	}),
}));
vi.mock("../../hooks/useSessionHeartbeat", () => ({
	useSessionHeartbeat: () => {},
}));
vi.mock("../../components/Layout", () => ({
	default: ({ children }) => <div>{children}</div>,
}));
vi.mock("../msp/fleet/Fleet", () => ({ default: () => <div>fleet page</div> }));

const { AppRoutes } = await import("../../App");
const { prefetchRoute, registerPrefetchClient, registerPrefetchPermissions } =
	await import("../../utils/routePrefetch");

const open = () =>
	render(
		<MemoryRouter initialEntries={["/fleet"]}>
			<AppRoutes />
		</MemoryRouter>,
	);

describe("the fleet route", () => {
	it.each(["can_view_fleet", "can_manage_fleet"])(
		"opens with %s alone",
		async (permission) => {
			auth.permissions = [permission];
			open();
			expect(await screen.findByText("fleet page")).toBeInTheDocument();
		},
	);

	it("is refused without either", async () => {
		auth.permissions = ["can_view_hosts", "can_manage_license"];
		open();
		expect(await screen.findByText("Access Denied")).toBeInTheDocument();
		expect(screen.queryByText("fleet page")).toBeNull();
	});
});

describe("loading the fleet on hover", () => {
	const prefetchQuery = vi.fn(() => Promise.resolve());
	const hover = (msp) => {
		registerPrefetchPermissions({ can_view_fleet: true });
		registerPrefetchClient({
			prefetchQuery,
			getQueryData: () => ({ modules: { msp } }),
		});
		prefetchRoute("/fleet");
		return prefetchQuery.mock.calls.map(([query]) => query.queryKey);
	};
	beforeEach(() => prefetchQuery.mockClear());

	it("asks for the list with the module", () => {
		expect(hover("active")).toEqual([["fleet", "clients"]]);
	});

	it("asks for nothing without it", () => {
		expect(hover("absent")).toEqual([]);
	});
});

describe("the fleet permissions in the role editor", () => {
	it.each([
		["can_view_fleet", "administration"],
		["can_manage_fleet", "administration"],
	])("lists %s once, under %s", (key, group) => {
		const groups = PERMISSION_GROUPS.filter((g) =>
			g.permissions.some((p) => p.key === key),
		);
		expect(groups.map((g) => g.id)).toEqual([group]);
	});

	it.each(["can_view_fleet", "can_manage_fleet"])(
		"%s comes only with the Admin preset, never by itself",
		(key) => {
			expect(NEW_ROLE_PERMISSIONS[key]).toBe(false);
			expect(ROLE_PRESETS.readonly[key]).toBe(false);
			expect(ROLE_PRESETS.operator[key]).toBe(false);
			expect(ROLE_PRESETS.admin[key]).toBe(true);
			expect(withPermissionDefaults({ role: "ops" })).not.toHaveProperty(key);
		},
	);
});
