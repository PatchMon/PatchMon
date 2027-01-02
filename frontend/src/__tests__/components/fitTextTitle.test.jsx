import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import FitText from "../../components/ui/FitText";

describe("FitText title", () => {
	it("defaults the tooltip to the full text", () => {
		render(<FitText text={["31 Oct 2026, 12:09", "31 Oct, 12:09"]} />);
		expect(screen.getByTitle("31 Oct 2026, 12:09")).toBeInTheDocument();
	});

	it("uses the title prop when given", () => {
		render(
			<FitText
				text={["31 Oct 2026, 12:09", "31 Oct, 12:09"]}
				title="31 Oct 2026, 12:09:41"
			/>,
		);
		expect(screen.getByTitle("31 Oct 2026, 12:09:41")).toBeInTheDocument();
	});
});
