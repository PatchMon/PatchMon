import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "../..");
const ALLOWED = new Set([
	"components/host/HypervisorLogo.jsx",
	"utils/hypervisorText.js",
	"utils/osIcons.jsx",
	"pages/settings/Integrations.jsx",
]);

const sources = (dir) =>
	readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name);
		if (entry.isDirectory()) {
			return entry.name === "__tests__" ? [] : sources(path);
		}
		return /\.[jt]sx?$/.test(entry.name) ? [path] : [];
	});

describe("hypervisor platforms", () => {
	it("are named only in the logo, label and enrolment files", () => {
		const files = sources(SRC);
		expect(files.length).toBeGreaterThan(300);
		const named = files
			.filter((path) => /proxmox/i.test(readFileSync(path, "utf8")))
			.map((path) => relative(SRC, path))
			.filter((path) => !ALLOWED.has(path));
		expect(named).toEqual([]);
	});
});
