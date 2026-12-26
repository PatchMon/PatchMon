import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { upgradeNotes, acknowledge } = vi.hoisted(() => ({
	upgradeNotes: vi.fn(),
	acknowledge: vi.fn(),
}));

vi.mock("../../utils/policiesApi", async (orig) => {
	const real = await orig();
	return {
		...real,
		policiesAPI: {
			...real.policiesAPI,
			upgradeNotes,
			acknowledgeUpgradeNotesOfKind: acknowledge,
		},
	};
});

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

import { UpgradeNotes } from "../../pages/Policies";

describe("upgrade notes", () => {
	beforeEach(() => {
		upgradeNotes.mockResolvedValue({
			notes: [
				{
					id: "n1",
					host_id: "h1",
					friendly_name: "prod-db-01",
					policy_name: "Nightly",
					kind: "patch_exclusion",
					outcome: "set_to_manual",
				},
				{
					id: "n2",
					host_id: "h2",
					friendly_name: "canary-01",
					policy_name: "Nightly",
					kind: "patch_exclusion",
					outcome: "ring",
				},
			],
			counts: { patch_exclusion: 2 },
		});
		acknowledge.mockResolvedValue({ acknowledged: 1 });
	});

	it("names the hosts that were excluded from a patch policy", async () => {
		const user = userEvent.setup();
		render(
			<QueryClientProvider client={new QueryClient()}>
				<MemoryRouter>
					<UpgradeNotes canWrite />
				</MemoryRouter>
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText(
				"2 hosts were excluded from a patch policy before the upgrade",
			),
		).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Show hosts" }));
		expect(screen.getByRole("link", { name: "prod-db-01" })).toHaveAttribute(
			"href",
			"/policies?tab=overrides&host=h1",
		);
		expect(
			screen.getByText("Was excluded from Nightly. Its trigger is now Manual."),
		).toBeInTheDocument();
		expect(
			screen.getByText(/a rollout ring names this host/),
		).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Acknowledge" }));
		expect(acknowledge).toHaveBeenCalledWith("patch_exclusion");
	});
});
