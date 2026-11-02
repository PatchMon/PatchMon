import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import ProBadge from "../../components/ui/ProBadge";
import { EDITION_LABEL } from "../../utils/edition";

describe("ProBadge", () => {
	it("renders the edition label", () => {
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe(EDITION_LABEL);
	});

	it("exposes an accessible name", () => {
		render(<ProBadge />);
		expect(
			screen.getByRole("img", { name: `PatchMon ${EDITION_LABEL}` }),
		).toBeTruthy();
	});
});
