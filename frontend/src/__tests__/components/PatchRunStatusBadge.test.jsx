import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { PatchRunStatusBadge } from "../../components/PatchRunStatusBadge";

describe("PatchRunStatusBadge", () => {
	it("shows Approved as a decision in primary, apart from the green Completed", () => {
		render(
			<>
				<PatchRunStatusBadge run={{ status: "approved" }} />
				<PatchRunStatusBadge run={{ status: "completed" }} />
			</>,
		);
		const approved = screen.getByText("Approved");
		expect(approved.className).toContain("bg-primary-100");
		expect(approved.className).not.toMatch(/emerald|green/);
		expect(screen.getByText("Completed").className).toContain("bg-green-100");
	});

	it("does not call a dry run approved when a patch run used it without an approval", () => {
		render(
			<PatchRunStatusBadge
				run={{ status: "approved", dry_run: true, used_without_approval: true }}
			/>,
		);
		expect(screen.getByText("Used for a patch run")).toBeInTheDocument();
		expect(screen.queryByText("Approved")).toBeNull();
	});
});
