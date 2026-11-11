import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const SRC_ROOT = path.resolve(__dirname, "../..");
const LOOKBACK_LINES = 4;
const SHELL_MARKERS = ["table-shell", "rounded-xl", "<TableShell"];

const EXCEPTIONS = [];

const collectSources = (dir) =>
	fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const full = path.join(dir, entry.name);
		if (entry.isDirectory()) {
			return entry.name === "__tests__" ? [] : collectSources(full);
		}
		return /\.(jsx?|tsx?)$/.test(entry.name) ? [full] : [];
	});

const findUnwrappedTables = () => {
	const offenders = [];
	for (const file of collectSources(SRC_ROOT)) {
		const rel = path.relative(SRC_ROOT, file).split(path.sep).join("/");
		if (EXCEPTIONS.some((e) => e.file === rel)) continue;
		const lines = fs.readFileSync(file, "utf8").split("\n");
		lines.forEach((line, idx) => {
			if (!/<table[\s>]|<table$/.test(line)) return;
			const window = lines.slice(Math.max(0, idx - LOOKBACK_LINES), idx);
			const wrapped = window.some(
				(l) =>
					(/<\w/.test(l) || /className=/.test(l)) &&
					SHELL_MARKERS.some((m) => l.includes(m)),
			);
			if (!wrapped) offenders.push(`${rel}:${idx + 1}`);
		});
	}
	return offenders;
};

describe("table shells", () => {
	it("wraps every table in a rounded, clipping container", () => {
		expect(findUnwrappedTables()).toEqual([]);
	});

	it("documents a reason for every exception", () => {
		for (const e of EXCEPTIONS) {
			expect(e.reason.length).toBeGreaterThan(10);
		}
	});
});
