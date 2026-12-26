import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import Licences from "../../pages/Licences";
import { LICENCE_TEXTS } from "../../utils/licenceTexts";

describe("Licences and source code", () => {
	it("has one line per text and one for the source code", () => {
		render(<Licences />);
		const lines = screen
			.getAllByRole("link")
			.map((a) => a.getAttribute("href"));
		expect(lines).toEqual([
			...LICENCE_TEXTS.map((text) => text.url),
			"https://github.com/PatchMon/PatchMon",
		]);
		expect(LICENCE_TEXTS.map((text) => text.file)).toEqual(
			expect.arrayContaining(["LICENSE", "THIRD-PARTY-NOTICES"]),
		);
	});
});
