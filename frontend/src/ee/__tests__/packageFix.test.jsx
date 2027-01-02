import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import PackagesTab from "../vulnerabilities/PackagesTab";
import { vulnAPI } from "../vulnerabilities/vulnApi";

vi.mock("../vulnerabilities/useVulnCoverage", () => ({
	useVulnCoverage: () => null,
	useNothingChecked: () => false,
	useCountsIncomplete: () => false,
}));

const pkg = (name, counts) => ({
	name,
	binaries: [name],
	cves: 3,
	hosts: 1,
	max_severity: "high",
	...counts,
});

const show = async (packages) => {
	vi.spyOn(vulnAPI, "getPackages").mockResolvedValue(packages);
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<PackagesTab
					todo={{ canPatch: true, patchPackages: vi.fn() }}
					onViewCves={vi.fn()}
				/>
			</MemoryRouter>
		</QueryClientProvider>,
	);
	const table = await screen.findByRole("table");
	return (name) =>
		within(within(table).getByRole("button", { name }).closest("tr"));
};

describe("the fix of a package", () => {
	it("is a version and a Patch button only where the host is offered it", async () => {
		const row = await show([
			pkg("curl", {
				fixable: 3,
				can_patch: true,
				fix_version: "7.76.1-44.el9",
				offered_fix_version: "7.76.1-40.el9_8.7",
			}),
			pkg("openssh", { not_offered: 3, fix_version: "9.9p1-17.el9" }),
			pkg("Google Chrome", { fixable: 3, can_patch: false }),
			pkg("stdlib", { no_fix: 3 }),
			pkg("zlib", { fix_unknown: 3, fix_version: "1.2-2" }),
			pkg("gawk", { unconfirmed: 3 }),
			pkg("kernel", { reboot: 3, fix_version: "5.14.0-741.el9" }),
			pkg("glibc", {
				fixable: 1,
				can_patch: true,
				not_offered: 2,
				fix_version: "2.34-290.el9",
				offered_fix_version: "2.34-231.el9",
			}),
		]);
		for (const [name, texts, patch] of [
			["curl", ["7.76.1-40.el9_8.7", "Fix available"], true],
			["openssh", ["Fix not in your repos", "9.9p1-17.el9"], false],
			["Google Chrome", ["Fix available"], false],
			["stdlib", ["No fix yet"], false],
			["zlib", ["Not known yet"], false],
			["gawk", ["Not known yet"], false],
			["kernel", ["Restart to apply"], false],
			["glibc", ["2.34-231.el9", "Fix available"], true],
		]) {
			for (const text of texts) {
				expect(row(name).getByText(text)).toBeInTheDocument();
			}
			expect(
				row(name).queryAllByRole("button", { name: `Patch ${name}` }),
			).toHaveLength(patch ? 1 : 0);
		}
	});
});
