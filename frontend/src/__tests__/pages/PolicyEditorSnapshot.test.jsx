import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/AuthContext", () => {
	const auth = {
		canViewHosts: () => true,
		canManageSettings: () => true,
		canViewReports: () => true,
		canManagePolicies: () => true,
		canManageHosts: () => true,
		canManageApprovalRules: () => true,
		canManagePatching: () => true,
	};
	return { useAuth: () => auth, useAuthOptional: () => auth };
});
vi.mock("../../components/policies/CoordinationRules", () => ({
	default: () => null,
}));
vi.mock("../../components/policies/RingsPanel", () => ({
	default: () => null,
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: {
		get: vi.fn(),
		put: vi.fn(),
		post: vi.fn(),
		delete: vi.fn(),
	},
}));

import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import PolicyEditor from "../../pages/policies/PolicyEditor";
import api from "../../utils/api";
import { REPORT, refused } from "../fixtures/hypervisor/readiness";

let policy;
const show = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter initialEntries={["/policies/p1"]}>
					<ConfirmProvider>
						<Routes>
							<Route path="/policies/:id" element={<PolicyEditor />} />
						</Routes>
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const turnOn = async () => {
	const group = await screen.findByRole("radiogroup", {
		name: "Take a snapshot first",
	});
	await userEvent.click(within(group).getByRole("radio", { name: "On" }));
	const save = screen.getByRole("button", { name: "Save" });
	await waitFor(() => expect(save).toBeEnabled());
	await userEvent.click(save);
};

beforeEach(() => {
	vi.clearAllMocks();
	window.scrollTo = vi.fn();
	policy = {
		id: "p1",
		name: "Servers",
		priority: 10,
		is_default: false,
		settings: { version: 1 },
		not_ready_count: 0,
	};
	api.get.mockImplementation((url) => {
		if (url === "/policies/p1") return Promise.resolve({ data: policy });
		if (url === "/policies")
			return Promise.resolve({
				data: {
					policies: [
						{ id: "d", is_default: true, name: "Default", settings: {} },
						policy,
					],
				},
			});
		return Promise.resolve({ data: url === "/host-groups" ? [] : {} });
	});
	api.post.mockResolvedValue({ data: REPORT });
});

describe("saving a policy that takes a snapshot first", () => {
	it("saves only after the choice, and says what follows", async () => {
		api.put.mockRejectedValueOnce(refused()).mockResolvedValue({
			data: policy,
		});
		show();
		await turnOn();
		const dialog = await screen.findByRole("dialog", {
			name: "2 hosts are not ready for a snapshot",
		});
		expect(api.put).toHaveBeenCalledTimes(1);
		expect(api.put.mock.calls[0][1]).not.toHaveProperty("acknowledge");
		await userEvent.click(
			within(dialog).getByRole("button", {
				name: "Patch web-02 without a snapshot",
			}),
		);
		await userEvent.click(
			within(dialog).getByRole("button", { name: "Save with these choices" }),
		);
		await waitFor(() => expect(api.put).toHaveBeenCalledTimes(2));
		expect(api.put.mock.calls[1][1]).toMatchObject({
			acknowledge: "9f3c",
			without_snapshot: ["h2"],
			settings: {
				actions: [
					{
						phase: "pre",
						kind: "guest_snapshot",
						on_failure: "block",
						keep_days: 3,
					},
				],
			},
		});
		expect(
			await screen.findByText(
				/1 host will not be patched until it is ready\. 1 host will be patched without a snapshot\./,
			),
		).toBeVisible();
	});

	it("keeps the unsaved change when the window is cancelled", async () => {
		api.put.mockRejectedValue(refused());
		show();
		await turnOn();
		const dialog = await screen.findByRole("dialog");
		await userEvent.click(
			within(dialog).getByRole("button", { name: "Cancel" }),
		);
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(api.put).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
		expect(screen.getByRole("button", { name: "Discard" })).toBeVisible();
	});

	it("keeps a standing list of hosts that will not be patched", async () => {
		policy = { ...policy, not_ready_count: 2 };
		show();
		expect(
			await screen.findByRole("heading", {
				name: "2 hosts will not be patched until they are ready.",
			}),
		).toBeVisible();
		expect(api.post).toHaveBeenCalledWith("/policies/readiness", {
			policy_id: "p1",
		});
		expect(
			screen.getByText("db-01 is not linked to a hypervisor."),
		).toBeVisible();
	});
});
