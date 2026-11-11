import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const SRC_ROOT = path.resolve(__dirname, "../..");
const LAZY = [
	"MacOSPackageInstall",
	"MacOSProfileDownload",
	"MacSkippedNotice",
	"OptionToggle",
];

const sourceFiles = (dir) =>
	fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
		const p = path.join(dir, e.name);
		if (e.isDirectory()) return e.name === "__tests__" ? [] : sourceFiles(p);
		return /\.(js|jsx)$/.test(e.name) ? [p] : [];
	});

describe("macOS flow components", () => {
	it("are only reached through the lazy loader", () => {
		const offenders = [];
		for (const file of sourceFiles(SRC_ROOT)) {
			if (file.endsWith(path.join("components", "macos", "lazy.jsx"))) continue;
			const text = fs.readFileSync(file, "utf8");
			for (const name of LAZY) {
				const re = new RegExp(`from\\s+["'][^"']*macos/${name}["']`);
				if (re.test(text))
					offenders.push(`${path.relative(SRC_ROOT, file)} -> ${name}`);
			}
		}
		expect(offenders).toEqual([]);
	});
});
