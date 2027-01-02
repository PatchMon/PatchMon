import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AddHostWizard from "../../components/AddHostWizard";
import { adminHostsAPI } from "../../utils/api";
import { policiesAPI } from "../../utils/policiesApi";

vi.setConfig({ testTimeout: 15000 });
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageLicense: () => false }),
}));
vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../utils/policiesApi", () => ({
	policiesAPI: { newHost: vi.fn() },
}));
vi.mock("../../utils/api", () => ({
	adminHostsAPI: { create: vi.fn() },
	dashboardAPI: { getHostDetail: vi.fn() },
	hostGroupsAPI: {
		list: vi.fn(() => Promise.resolve({ data: [{ id: "g1", name: "Web" }] })),
	},
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://patchmon.example.com" } }),
		),
		checkServerUrlCors: vi.fn(() => Promise.resolve({ data: {} })),
	},
}));

const details = async () => {
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<AddHostWizard isOpen onClose={vi.fn()} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	await userEvent.click(screen.getByRole("button", { name: /^Next/ }));
	await userEvent.type(await screen.findByRole("textbox"), "web-01");
	return screen.findByRole("switch", { name: /Compliance/ });
};
const submit = async () => {
	await userEvent.click(screen.getByRole("button", { name: /^(Next|Create)/ }));
	await waitFor(() => expect(adminHostsAPI.create).toHaveBeenCalled());
	return JSON.parse(JSON.stringify(adminHostsAPI.create.mock.calls[0][0]));
};

beforeEach(() => {
	vi.clearAllMocks();
	adminHostsAPI.create.mockResolvedValue({ data: {} });
	policiesAPI.newHost.mockImplementation(async (groups) => ({
		compliance_mode: groups.length ? "scheduled" : "off",
		from_group_policy: groups.length > 0,
	}));
});

describe("the compliance switch of Add Host", () => {
	it("is locked while the policy of a chosen group decides, whatever was chosen before", async () => {
		const toggle = await details();
		expect(await screen.findByText("From its policy: Off")).toBeVisible();
		await userEvent.click(toggle);
		await userEvent.click(toggle);
		expect(toggle).not.toBeChecked();
		await userEvent.click(screen.getByRole("checkbox", { name: "Web" }));
		expect(
			await screen.findByText(
				"Scheduled. The policy of the group you picked decides this.",
			),
		).toBeVisible();
		expect(toggle).toBeChecked();
		expect(toggle).toBeDisabled();
		const body = await submit();
		expect(body).not.toHaveProperty("compliance_enabled");
		expect(body.hostGroupIds).toEqual(["g1"]);
	});

	it("shows the Default policy and sends nothing untouched", async () => {
		const toggle = await details();
		expect(await screen.findByText("From its policy: Off")).toBeVisible();
		expect(toggle).toBeEnabled();
		expect(await submit()).not.toHaveProperty("compliance_enabled");
	});

	it("sends the choice once someone makes one", async () => {
		const toggle = await details();
		await screen.findByText("From its policy: Off");
		await userEvent.click(toggle);
		expect(toggle).toBeChecked();
		expect((await submit()).compliance_enabled).toBe(true);
	});
});
