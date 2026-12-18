import { describe, expect, it } from "vitest";
import {
	formatReleaseDate,
	isIsoDate,
	nameRepeatsVersion,
	releaseExcerpt,
} from "../../utils/releaseExcerpt";

const BODY = [
	"A security hardening release: the agent turns off apt download retries while it patches apt-based hosts, with a switch in Settings.",
	"",
	"## Security",
	"",
	"**CVE-2026-109518 (apt): PatchMon patch runs no longer retry package downloads.** Run `apt-get upgrade`.",
].join("\n");

describe("releaseExcerpt", () => {
	it("keeps the intro and stops at the first heading", () => {
		expect(releaseExcerpt(BODY)).toBe(
			"A security hardening release: the agent turns off apt download retries while it patches apt-based hosts, with a switch in Settings.",
		);
	});

	it("never shows markdown syntax", () => {
		const out = releaseExcerpt(
			"## Highlights\n\n- **Bold** item with `code` and [a link](https://example.com)\n* _Emphasis_ here\n> quoted line",
		);
		expect(out).toBe(
			"Bold item with code and a link Emphasis here quoted line",
		);
		expect(out).not.toMatch(/[#*`[\]>]/);
	});

	it("keeps snake_case identifiers intact", () => {
		expect(releaseExcerpt("Adds the host_down alert threshold.")).toBe(
			"Adds the host_down alert threshold.",
		);
	});

	it("caps the excerpt at three lines and handles an empty body", () => {
		expect(releaseExcerpt("one\ntwo\nthree\nfour")).toBe("one two three");
		expect(releaseExcerpt("")).toBe("");
		expect(releaseExcerpt(null)).toBe("");
	});
});

describe("formatReleaseDate", () => {
	it("formats an ISO timestamp as a UK date", () => {
		expect(formatReleaseDate("2026-11-06T17:32:31Z", "UTC")).toBe(
			"6 November 2026",
		);
	});

	it("passes through text that is not a timestamp", () => {
		expect(formatReleaseDate("Recently")).toBe("Recently");
		expect(isIsoDate("November 6, 2026")).toBe(false);
	});
});

describe("nameRepeatsVersion", () => {
	it.each([
		["v2.1.8", "Version 2.1.8", true],
		["v2.1.8", "v2.1.8", true],
		["v2.1.8", "2.1.8", true],
		["v2.1.8", "Release 2.1.8", true],
		["v2.1.8", "2.1.8: security fixes", false],
		["v2.1.8", "", false],
	])("%s against %s", (version, name, expected) => {
		expect(nameRepeatsVersion(version, name)).toBe(expected);
	});
});
