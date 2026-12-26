import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ getRoles: vi.fn(), updateRole: vi.fn() }));

vi.mock("../../utils/api", () => ({ default: {}, permissionsAPI: api }));
vi.mock("../../utils/calendarApi", async (orig) => ({
	...(await orig()),
	calendarAPI: {
		roleFeedCount: () => Promise.resolve({ feeds: 0, users: 0 }),
	},
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ refreshPermissions: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

import RolesTab from "../../components/settings/RolesTab";

beforeEach(() => {
	vi.stubGlobal(
		"fetch",
		vi.fn(() => Promise.resolve({ ok: false })),
	);
	api.updateRole.mockResolvedValue({ data: {} });
	api.getRoles.mockResolvedValue({
		data: [{ role: "ops", can_view_hosts: true }],
	});
});
afterEach(() => vi.unstubAllGlobals());

it("does not give an existing role the fleet permissions when it is saved", async () => {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<RolesTab />
		</QueryClientProvider>,
	);
	fireEvent.click(await screen.findByTitle("Edit role permissions"));
	for (const key of ["can_view_fleet", "can_manage_fleet"]) {
		expect(document.getElementById(`ops-${key}`)).toHaveAttribute(
			"aria-pressed",
			"false",
		);
	}
	fireEvent.click(screen.getByText("Save", { selector: "button" }));
	await waitFor(() => expect(api.updateRole).toHaveBeenCalledTimes(1));
	const [, sent] = api.updateRole.mock.calls[0];
	expect(sent.can_view_hosts).toBe(true);
	expect(sent.can_view_fleet ?? false).toBe(false);
	expect(sent.can_manage_fleet ?? false).toBe(false);
});
