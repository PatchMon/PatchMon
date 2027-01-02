// Writes the THIRD-PARTY-NOTICES files. With --check it only compares them with the installed dependencies.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../..", import.meta.url));
const at = (...p) => path.join(root, ...p);
const extra = JSON.parse(
	fs.readFileSync(at("tools/licences/extra.json"), "utf8"),
);
const LICENCE_FILE =
	/^(licen[sc]e|copying|copyright|notice|patents|unlicen[sc]e)([-_.].*)?$/i;
const NOT_A_LICENCE = /\.(go|js|cjs|mjs|ts|docs)$/i;

const AGENT_TARGETS = [
	"linux/amd64",
	"linux/arm64",
	"linux/386",
	"linux/arm",
	"freebsd/amd64",
	"freebsd/arm64",
	"freebsd/386",
	"freebsd/arm",
	"windows/amd64",
	"windows/arm64",
	"darwin/amd64",
	"darwin/arm64",
];
const SERVER_TARGETS = ["linux/amd64", "linux/arm64", "linux/386", "linux/arm"];
// Build tools whose own code ends up in the built web interface.
const BUNDLED_BUILD_TOOLS = ["tailwindcss", "vite"];

const problems = [];
const found = new Map();

const clean = (text) =>
	text
		.replace(/^\uFEFF/, "")
		.replace(/\r\n?/g, "\n")
		.replace(/[ \t\f]+$/gm, "")
		.replace(/^\n+|\n+$/g, "");

function add(name, usedIn, texts) {
	const usable = texts.map(clean).filter(Boolean);
	if (!usable.length) problems.push(`${name} (${usedIn}) has no licence text`);
	const seen = found.get(name) ?? { usedIn: new Set(), texts: new Map() };
	seen.usedIn.add(usedIn);
	for (const text of usable) seen.texts.set(text.replace(/\s+/g, " "), text);
	found.set(name, seen);
}

function licenceTexts(dir) {
	return fs
		.readdirSync(dir, { withFileTypes: true })
		.filter(
			(f) =>
				f.isFile() && LICENCE_FILE.test(f.name) && !NOT_A_LICENCE.test(f.name),
		)
		.map((f) => f.name)
		.sort()
		.map((name) => fs.readFileSync(path.join(dir, name), "utf8"));
}

function go(dir, target, ...args) {
	const [GOOS, GOARCH] = target.split("/");
	return execFileSync("go", args, {
		cwd: at(dir),
		encoding: "utf8",
		maxBuffer: 1 << 28,
		env: {
			...process.env,
			GOOS,
			GOARCH,
			CGO_ENABLED: "0",
			GOFLAGS: "-mod=readonly",
			GOWORK: "off",
		},
	});
}

function goModules(dir, main, targets, usedIn) {
	const goroot = go(dir, targets[0], "env", "GOROOT").trim();
	add("Go standard library and runtime, go.dev", usedIn, licenceTexts(goroot));
	const format =
		'{{if .Error}}{{printf "%q" .Error.Err}}{{end}}\t{{with .Module}}{{if not .Main}}{{.Path}}\t{{with .Replace}}{{.Dir}}{{else}}{{.Dir}}{{end}}\t{{$.Dir}}{{end}}{{end}}';
	const dirs = new Map();
	for (const target of targets) {
		for (const line of go(
			dir,
			target,
			"list",
			"-e",
			"-deps",
			"-f",
			format,
			main,
		).split("\n")) {
			const [error, module, moduleDir, packageDir] = line.split("\t");
			if (error && !error.includes("no matching files found"))
				problems.push(`${dir} ${target}: ${error}`);
			if (!module) continue;
			if (!moduleDir) {
				problems.push(
					`${module} is not in the module cache, run "go mod download" in ${dir}`,
				);
				continue;
			}
			const set = dirs.get(module) ?? new Set([moduleDir]);
			for (let d = packageDir; d.length > moduleDir.length; d = path.dirname(d))
				set.add(d);
			dirs.set(module, set);
		}
	}
	for (const [module, set] of dirs)
		add(module, usedIn, [...set].sort().flatMap(licenceTexts));
}

function npmPackages() {
	const lock = JSON.parse(fs.readFileSync(at("package-lock.json"), "utf8"));
	for (const [key, entry] of Object.entries(lock.packages)) {
		if (!key.includes("node_modules/") || entry.link) continue;
		const name = key.slice(
			key.lastIndexOf("node_modules/") + "node_modules/".length,
		);
		const tool =
			BUNDLED_BUILD_TOOLS.includes(name) && key === `node_modules/${name}`;
		if (entry.dev && !tool) continue;
		const manifest = at(key, "package.json");
		if (
			!fs.existsSync(manifest) ||
			JSON.parse(fs.readFileSync(manifest, "utf8")).version !== entry.version
		) {
			problems.push(
				`${key} is not installed as in package-lock.json, run "npm ci"`,
			);
			continue;
		}
		let texts = licenceTexts(at(key));
		if (name === "vite")
			texts = texts.map(
				(t) => t.split("\n# Licenses of bundled dependencies")[0],
			);
		if (!texts.length) {
			const known = extra.npmWithoutLicenceFile.find(
				(e) => e.name === name && e.version === entry.version,
			);
			texts = (known?.files ?? []).map((f) => fs.readFileSync(at(f), "utf8"));
		}
		add(name, "web interface", texts);
	}
}

function otherComponents() {
	for (const { name, usedIn, files, pin } of extra.components) {
		const pinned =
			!pin ||
			fs
				.readFileSync(at(pin.file), "utf8")
				.split("\n")
				.some((l) => l.split(" //")[0].trim() === pin.line);
		if (!pinned)
			problems.push(
				`${name}: ${pin.file} has changed, renew its texts and extra.json`,
			);
		add(
			name,
			usedIn,
			files.map((f) => fs.readFileSync(at(f), "utf8")),
		);
	}
}

const byName = (a, b) =>
	a.toLowerCase() < b.toLowerCase()
		? -1
		: a.toLowerCase() > b.toLowerCase()
			? 1
			: a < b
				? -1
				: a > b
					? 1
					: 0;

const LINE = "=".repeat(80);
const RULE = "-".repeat(80);

function render(intro, wanted) {
	const blocks = new Map();
	for (const name of [...found.keys()].sort(byName)) {
		const { usedIn, texts } = found.get(name);
		const places = [...usedIn].filter((p) => wanted.includes(p));
		if (!places.length) continue;
		for (const key of [...texts.keys()].sort()) {
			const block = blocks.get(key) ?? { names: [], text: texts.get(key) };
			block.names.push(`${name} (${places.join(", ")})`);
			blocks.set(key, block);
		}
	}
	const parts = [...blocks.values()].map(
		(b) => `${LINE}\n${b.names.join("\n")}\n${RULE}\n\n${b.text}\n`,
	);
	return `${intro}\n${parts.join("\n")}`;
}

const GENERATED =
	"tools/licences/notices.mjs writes this file. Do not edit it.\n";

goModules("agent-source-code", "./cmd/patchmon-agent", AGENT_TARGETS, "agent");
goModules("server-source-code", "./cmd/server", SERVER_TARGETS, "server");
npmPackages();
otherComponents();

const outputs = {
	"THIRD-PARTY-NOTICES": render(
		`THIRD-PARTY NOTICES

PatchMon contains software made by other people. It is listed here with its
licence texts and keeps those licences. PatchMon's own licence is in LICENSE.

This file covers the server, the web interface, the agents, the macOS package
and what PatchMon adds to its server image. The operating system files of the
image come from its base image and are not listed.

The names of Go modules start with a host name: their source code is at
https://pkg.go.dev/<name>. The source code of an npm package is at
https://www.npmjs.com/package/<name>. The versions are in the go.mod files and
in package-lock.json of the PatchMon source code.

${GENERATED}`,
		[
			"agent",
			"macOS agent",
			"Windows agent",
			"macOS package",
			"server",
			"web interface",
			"server image",
		],
	),
	"agent-source-code/THIRD-PARTY-NOTICES": render(
		`THIRD-PARTY NOTICES

The PatchMon agent contains software made by other people. It is listed here
with its licence texts and keeps those licences. The agent's own licence is in
LICENSE.

This file covers the agents for every operating system and the macOS package.

The source code of a Go module is at https://pkg.go.dev/<name>. The versions are
in go.mod of the agent's source code.

${GENERATED}`,
		["agent", "macOS agent", "Windows agent", "macOS package"],
	),
};

if (problems.length) {
	console.error([...new Set(problems)].map((p) => `licences: ${p}`).join("\n"));
	process.exit(1);
}
const components = (text) =>
	text
		.split(`${LINE}\n`)
		.slice(1)
		.flatMap((block) => {
			const [names, body = ""] = block.split(`\n${RULE}\n`);
			return names.split("\n").map((name) => `${name}\0${body.trim()}`);
		});

function changedComponents(a, b) {
	const [was, is] = [new Set(components(a)), new Set(components(b))];
	const changed = [
		...[...was].filter((c) => !is.has(c)),
		...[...is].filter((c) => !was.has(c)),
	];
	return [...new Set(changed.map((c) => c.split("\0")[0]))].sort();
}

const check = process.argv.includes("--check");
let stale = false;
for (const [file, text] of Object.entries(outputs)) {
	const current = fs.existsSync(at(file))
		? fs.readFileSync(at(file), "utf8").replace(/\r\n/g, "\n")
		: "";
	if (current === text) continue;
	if (check) {
		stale = true;
		console.error(
			`licences: ${file} is out of date, run "node tools/licences/notices.mjs". Changed: ${changedComponents(current, text).join(", ") || "the introduction"}`,
		);
	} else fs.writeFileSync(at(file), text);
}
if (stale) process.exit(1);
console.log(
	`licences: ${found.size} components, every one with a licence text`,
);
