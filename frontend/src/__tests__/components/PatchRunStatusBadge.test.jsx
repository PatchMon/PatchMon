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
});
