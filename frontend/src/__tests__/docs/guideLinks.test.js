import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const BOOKS = [
	"patchmon-operator-guide",
	"patchmon-admin-guide",
	"patchmon-api-integrations-guide",
];

const slug = (heading) =>
	heading
		.replace(/\*\*?|`/g, "")
		.replace(/\[(.+?)\]\(.+?\)/g, "$1")
		.trim()
		.toLowerCase()
		.replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, "")
		.replace(/ /g, "-");

function readBook(name) {
	const file = resolve(__dirname, `../../../../docs/${name}.md`);
	const anchors = new Set();
	const seen = new Map();
	const links = [];
	let fenced = false;
	for (const [i, line] of readFileSync(file, "utf8").split("\n").entries()) {
		if (/^[\s>]*(```|~~~)/.test(line)) {
			fenced = !fenced;
			continue;
		}
		if (fenced) continue;
		const heading = line.match(/^#{1,6}\s+(.+?)(?:\s+\{#([\w-]+)\})?\s*$/);
		if (heading) {
			const base = heading[2] ?? slug(heading[1]);
			const count = heading[2] ? 0 : (seen.get(base) ?? 0);
			if (!heading[2]) seen.set(base, count + 1);
			anchors.add(count ? `${base}-${count}` : base);
		}
		for (const [, href] of line.matchAll(/\]\(([^)\s]+)\)/g)) {
			const target = href.match(
				/^(?:https:\/\/patchmon\.net\/docs\/)?(patchmon-[\w-]+-guide)?(?:\.md)?#(.+)$/,
			);
			if (target) {
				links.push({
					line: i + 1,
					book: target[1] ?? name,
					anchor: target[2],
				});
			}
		}
	}
	return { anchors, links };
}

const books = Object.fromEntries(BOOKS.map((name) => [name, readBook(name)]));

describe("links inside the guides", () => {
	it.each(BOOKS)("%s links only to headings that exist", (name) => {
		expect(books[name].links.length).toBeGreaterThan(0);
		const broken = books[name].links
			.filter(({ book, anchor }) => !books[book]?.anchors.has(anchor))
			.map(({ line, book, anchor }) => `${line}: ${book}#${anchor}`);
		expect(broken).toEqual([]);
	});
});
