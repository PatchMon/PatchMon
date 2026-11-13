import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const SRC_ROOT = path.resolve(__dirname, "../..");
const ACRONYMS = new Set([
	"OS",
	"IP",
	"CPU",
	"RAM",
	"ID",
	"URL",
	"SSH",
	"RDP",
	"TLS",
	"WS",
	"WSS",
	"CVE",
	"CIS",
	"UUID",
	"OIDC",
	"IdP",
	"API",
	"UI",
	"DNS",
	"SSO",
	"MFA",
	"TOTP",
	"JSON",
	"SCAP",
	"SSG",
	"PID",
	"GID",
	"UID",
	"MAC",
	"MTU",
	"SQL",
	"TTL",
	"CVSS",
	"EPSS",
	"KEV",
]);

const PENDING_FILES = [];

const EXCEPTIONS = [];

const collectSources = (dir) =>
	fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const full = path.join(dir, entry.name);
		if (entry.isDirectory()) {
			return entry.name === "__tests__" ? [] : collectSources(full);
		}
		return /\.(jsx?|tsx?)$/.test(entry.name) ? [full] : [];
	});

const readTag = (source, start) => {
	let depth = 0;
	for (let i = start; i < source.length; i++) {
		const c = source[i];
		if (c === "{") depth++;
		else if (c === "}") depth--;
		else if (c === ">" && depth === 0) return i;
	}
	return -1;
};

const isShouting = (word) => /^[A-Z]{2,}$/.test(word) && !ACRONYMS.has(word);

const findOffenders = () => {
	const offenders = [];
	for (const file of collectSources(SRC_ROOT)) {
		const rel = path.relative(SRC_ROOT, file).split(path.sep).join("/");
		if (PENDING_FILES.includes(rel)) continue;
		if (EXCEPTIONS.some((e) => e.file === rel)) continue;
		const source = fs.readFileSync(file, "utf8");
		const re = /<th(?=[\s>])/g;
		let match = re.exec(source);
		while (match) {
			const end = readTag(source, match.index);
			if (end === -1) break;
			const line = source.slice(0, match.index).split("\n").length;
			const tag = source.slice(match.index, end + 1);
			if (/\buppercase\b|\btext-transform\b|\btextTransform\b/.test(tag)) {
				offenders.push(`${rel}:${line} transforms case`);
			}
			if (source[end - 1] !== "/") {
				const close = source.indexOf("</th>", end);
				if (close !== -1) {
					const text = source
						.slice(end + 1, close)
						.replace(/\{[^}]*\}/g, " ")
						.replace(/<[^>]*>/g, " ");
					const shouting = text.split(/[^A-Za-z]+/).filter(isShouting);
					if (shouting.length > 0) {
						offenders.push(`${rel}:${line} all caps text ${shouting[0]}`);
					}
				}
			}
			match = re.exec(source);
		}
	}
	return offenders;
};

describe("table header case", () => {
	it("keeps every table header in normal case", () => {
		expect(findOffenders()).toEqual([]);
	});

	it("documents a reason for every exception", () => {
		for (const e of EXCEPTIONS) {
			expect(e.reason.length).toBeGreaterThan(10);
		}
	});
});
