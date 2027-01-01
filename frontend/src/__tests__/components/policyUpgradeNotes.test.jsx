import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	upgradeNotes: vi.fn(),
	upgradeNoteGroups: vi.fn(),
	upgradeNoteHosts: vi.fn(),
	upgradeNotesCSV: vi.fn(),
	acknowledgeUpgradeNotesOfKind: vi.fn(),
}));
const saveBlobResponse = vi.hoisted(() => vi.fn());

vi.mock("../../utils/policiesApi", async (orig) => {
	const real = await orig();
	return { ...real, policiesAPI: { ...real.policiesAPI, ...api } };
});

vi.mock("../../utils/saveBlob", async (orig) => ({
	...(await orig()),
	saveBlobResponse,
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

import { UpgradeNotes } from "../../pages/Policies";

const group = (key, over) => ({
	key,
	policy_name: "",
	outcome: null,
	old_start: null,
	new_start: null,
	hosts: 1,
	...over,
});

const show = (counts, groups, canWrite = true) => {
	api.upgradeNotes.mockResolvedValue({ notes: [], counts });
	api.upgradeNoteGroups.mockImplementation(async ({ kind }) => ({
		groups: groups[kind] ?? [],
		total: groups[kind]?.length ?? 0,
	}));
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	client.setQueryData(["settings", "public"], { timezone: "Europe/London" });
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<UpgradeNotes canWrite={canWrite} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	return userEvent.setup();
};

describe("upgrade notes", () => {
	beforeEach(() => {
		for (const fn of Object.values(api)) fn.mockReset();
		api.acknowledgeUpgradeNotesOfKind.mockResolvedValue({ acknowledged: 1 });
		api.upgradeNoteHosts.mockResolvedValue({
			hosts: [{ id: "n1", host_id: "h1", friendly_name: "prod-db-01" }],
			total: 1,
		});
	});

	it("names the hosts that were excluded from a patch policy", async () => {
		const user = show(
			{ patch_exclusion: 2 },
			{
				patch_exclusion: [
					group("a", { policy_name: "Nightly", outcome: "set_to_manual" }),
					group("b", { policy_name: "Nightly", outcome: "ring" }),
				],
			},
		);
		expect(
			await screen.findByText(
				"2 hosts were excluded from a patch policy before the upgrade",
			),
		).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Show hosts" }));
		expect(
			await screen.findByText(/a rollout ring names this host/),
		).toBeInTheDocument();
		await user.click(
			screen.getByRole("button", { name: /Its trigger is now Manual/ }),
		);
		expect(
			await screen.findByRole("link", { name: "prod-db-01" }),
		).toHaveAttribute("href", "/policies?tab=overrides&host=h1");
		await user.click(
			screen.getByRole("button", { name: "Acknowledge for all 2 hosts" }),
		);
		expect(api.acknowledgeUpgradeNotesOfKind).toHaveBeenCalledWith(
			"patch_exclusion",
		);
	});

	it("shows the old and the new start of manual runs", async () => {
		const user = show(
			{ start_changed: 2, delay_missing: 1 },
			{
				start_changed: [
					group("a", {
						policy_name: "Nightly",
						old_start: { start: "fixed_time", time: "02:00" },
						new_start: {
							start: "fixed_time",
							time: "02:00",
							timezone: "Asia/Tokyo",
						},
					}),
					group("b", {
						policy_name: "Web",
						outcome: "ambiguous",
						old_start: { start: "delayed", minutes: 30 },
						new_start: { start: "immediate" },
					}),
				],
				delay_missing: [
					group("c", {
						old_start: { start: "delayed", minutes: 1440 },
						new_start: { start: "refused" },
					}),
				],
			},
		);
		await screen.findByText(
			"Manual patch runs start at another time on 2 hosts",
		);
		for (const b of screen.getAllByRole("button", { name: "Show hosts" }))
			await user.click(b);
		for (const text of [
			"Before: at 02:00 (organisation time zone, Europe/London). Now: at 02:00 (Asia/Tokyo), set in Nightly.",
			"Before: it depended on which of its groups came first. Now: immediately, set in Web.",
			"Before: 1 day after someone starts them. Now: refused, because its host override sets no start time.",
		])
			expect(await screen.findByText(text)).toBeInTheDocument();
	});

	it("reaches every host of a large group by paging, search and CSV", async () => {
		const user = show(
			{ start_changed: 1234 },
			{ start_changed: [group("big", { hosts: 1234, policy_name: "Web" })] },
		);
		api.upgradeNoteHosts.mockImplementation(async ({ offset, search }) => ({
			hosts: [
				{ id: "x", host_id: "x", friendly_name: `host-${search}-${offset}` },
			],
			total: search ? 1 : 1234,
		}));
		await user.click(await screen.findByRole("button", { name: "Show hosts" }));
		await user.click(
			await screen.findByRole("button", {
				name: /1,234 hosts$/,
				expanded: false,
			}),
		);
		expect(await screen.findByText("1 to 25 of 1,234")).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Next hosts" }));
		expect(
			await screen.findByRole("link", { name: "host--25" }),
		).toBeInTheDocument();
		await new Promise((resolve) => setTimeout(resolve, 600));
		expect(screen.getByRole("link", { name: "host--25" })).toBeInTheDocument();
		await user.type(
			screen.getByRole("searchbox", { name: "Search these hosts" }),
			"db",
		);
		expect(
			await screen.findByRole("link", { name: "host-db-0" }),
		).toBeInTheDocument();
		api.upgradeNotesCSV.mockResolvedValue({ data: "csv" });
		await user.click(screen.getByRole("button", { name: "Download CSV" }));
		await waitFor(() => expect(saveBlobResponse).toHaveBeenCalled());
		expect(api.upgradeNotesCSV).toHaveBeenCalledWith("start_changed");
		expect(
			screen.getByRole("button", { name: "Acknowledge for all 1,234 hosts" }),
		).toBeInTheDocument();
	});

	it("shows nothing when every note is acknowledged", async () => {
		show({}, {}, false);
		await waitFor(() => expect(api.upgradeNotes).toHaveBeenCalled());
		expect(screen.queryByRole("button")).toBeNull();
	});
});
