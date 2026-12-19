import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UpgradeRequiredContent from "../../components/UpgradeRequiredContent";

const state = vi.hoisted(() => ({
	perms: {},
	manageLicense: false,
	adminMode: false,
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		hasPermission: (p) => Boolean(state.perms[p]),
		canManageLicense: () => state.manageLicense,
		entitlements: {
			catalogue: [{ key: "eeone", label: "Server label", ee: true }],
		},
	}),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: state.adminMode } }),
}));

const renderIt = () =>
	render(
		<MemoryRouter>
			<UpgradeRequiredContent module="eeone" />
		</MemoryRouter>,
	);

describe("UpgradeRequiredContent", () => {
	beforeEach(() => {
		state.perms = {};
		state.manageLicense = false;
		state.adminMode = false;
	});

	it("names the module from the server catalogue and links licence managers to Licence settings", () => {
		state.manageLicense = true;
		renderIt();
		expect(screen.getByText("Server label")).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: /Open Licence settings/ }),
		).toHaveAttribute("href", "/settings/licence");
		expect(screen.queryByText(/tier|Plus|Max|Starter/)).toBeNull();
	});

	it("links licence managers to Licence settings in Cloud, never to Billing", () => {
		state.adminMode = true;
		state.manageLicense = true;
		state.perms = { can_manage_billing: true };
		renderIt();
		expect(
			screen.getByRole("link", { name: /Open Licence settings/ }),
		).toHaveAttribute("href", "/settings/licence");
		expect(screen.queryByRole("link", { name: /Billing/ })).toBeNull();
	});

	it("tells everyone else to ask an administrator", () => {
		renderIt();
		expect(screen.getByText("Ask an administrator.")).toBeInTheDocument();
		expect(screen.queryByRole("link")).toBeNull();
	});
});
