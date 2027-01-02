import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const css = fs.readFileSync(path.resolve(__dirname, "../../index.css"), "utf8");

const rulesFor = (selectorPart) =>
	[...css.matchAll(/([^{}]+)\{([^}]*)\}/g)]
		.filter(([, selector]) => selector.includes(selectorPart))
		.map(([, selector, body]) => ({ selector: selector.trim(), body }));

describe("pinned header cells", () => {
	it("take the header row's own background in every theme", () => {
		const header = rulesFor("thead").filter(({ selector }) =>
			selector.includes("sticky-col"),
		);
		expect(header.length).toBeGreaterThan(0);
		for (const { selector, body } of header) {
			const bg = /background-color:\s*([^;]+);/.exec(body);
			if (bg) expect(bg[1].trim(), selector).toBe("inherit");
		}
	});
});

describe("pinned cells on a tinted row", () => {
	it("key on a row class that the hosts table really sets", () => {
		const rows = fs.readFileSync(
			path.resolve(__dirname, "../../components/hosts/HostRows.jsx"),
			"utf8",
		);
		const keyed = [
			...css.matchAll(/tr\[class~="([^"]+)"\]\s*>\s*\.sticky-col/g),
		];
		expect(keyed.length).toBeGreaterThan(0);
		for (const [, rowClass] of keyed) {
			expect(rowClass).not.toMatch(/^bg-red-/);
			expect(rows).toContain(`${rowClass} `);
		}
	});
});
