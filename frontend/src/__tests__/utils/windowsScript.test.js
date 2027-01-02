import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { LOGGED_WORDS } from "../../utils/windowsLoggedWords";
import {
	windowsInstallCommand,
	windowsRemoveCommand,
} from "../../utils/windowsScript";

const host = {
	installUrl: "https://pm.example.com/api/v1/hosts/install?os=windows",
	apiId: "id1",
	apiKey: "key1",
};
const commands = {
	install: windowsInstallCommand(host),
	"install with curl": windowsInstallCommand({ ...host, useCurl: true }),
	"install ignoring SSL": windowsInstallCommand({ ...host, ignoreSsl: true }),
	"install with curl ignoring SSL": windowsInstallCommand({
		...host,
		useCurl: true,
		ignoreSsl: true,
	}),
	remove: windowsRemoveCommand("https://pm.example.com"),
	"remove everything": windowsRemoveCommand(
		"https://pm.example.com",
		" -RemoveAll -Force",
	),
};

const loggedBy = (command) =>
	LOGGED_WORDS.filter((word) =>
		word === "type"
			? /(?<![a-z-])type(?![a-z-])/i.test(command)
			: command.toLowerCase().includes(word),
	);

describe("Windows commands", () => {
	it.each(
		Object.entries(commands).filter(([name]) => name.startsWith("install")),
	)(
		"%s holds the key and nothing that makes PowerShell log it",
		(_name, command) => {
			expect(command.match(/key1/g)).toHaveLength(1);
			expect(LOGGED_WORDS.length).toBeGreaterThan(110);
			expect(loggedBy(command)).toEqual([]);
			expect(command).not.toMatch(/(\.|::)["(]?\$/);
		},
	);

	it.each(LOGGED_WORDS)(
		"breaks %s when the server's address holds it",
		(word) => {
			for (const name of [word, word.toUpperCase(), `x${word}y`, word + word]) {
				for (const useCurl of [false, true]) {
					const installUrl = `https://${name}.example.com/api/v1/hosts/install?os=windows`;
					const command = windowsInstallCommand({
						...host,
						installUrl,
						useCurl,
					});
					expect(loggedBy(command)).toEqual([]);
					expect(command.replaceAll('" + "', "")).toContain(
						`("${installUrl}")`,
					);
				}
			}
		},
	);

	it("survives cmd.exe, which reads the text inside the inner quotes as its own", () => {
		for (const command of Object.values(commands)) {
			const inside = command.split('"').filter((_, i) => i % 2 === 1);
			expect(inside.join("")).not.toMatch(/[&|<>^%]/);
		}
	});

	it("takes the key back also when the folder cannot be created", () => {
		for (const command of Object.values(commands)) {
			expect(command.indexOf("try { New-Item")).toBeGreaterThan(0);
			const key = command.indexOf('$env:PATCHMON_API_KEY = "key1"');
			expect(key === -1 || key > command.indexOf("try { New-Item")).toBe(true);
		}
	});

	it("hands the key to the installer in the environment and takes it back", () => {
		const { install } = commands;
		expect(install).toContain('$env:PATCHMON_API_KEY = "key1"; ');
		expect(install).toContain(
			'-Uri "https://pm.example.com/api/v1/hosts/install?os=windows"',
		);
		expect(install).toContain("finally { $env:PATCHMON_API_KEY = $null; ");
		expect(install).toContain('"X-PatchMon-Credentials"="env"}');
		expect(commands["install with curl"]).toContain(
			'-H "X-PatchMon-Credentials: env"',
		);
	});

	it.each(Object.entries(commands))(
		"%s runs its script from a new folder only SYSTEM and Administrators can open",
		(_name, command) => {
			expect(command).not.toMatch(/\$env:TE?MP/i);
			expect(command).not.toContain("\n");
			const order = [
				"PatchMon-setup-$([guid]::NewGuid())",
				"New-Item -ItemType Directory -Path $d -ErrorAction Stop",
				'$global:LASTEXITCODE = 1; & "$env:SystemRoot\\System32\\icacls.exe" $d',
				"/inheritance:r",
				"if ($LASTEXITCODE -ne 0) { throw",
				"https://pm.example.com/api/v1/hosts/",
				"Remove-Item -LiteralPath $d -Recurse -Force }",
			].map((step) => command.indexOf(step));
			expect(order).not.toContain(-1);
			expect(order).toEqual([...order].sort((a, b) => a - b));
		},
	);

	it.each(Object.entries(commands))(
		"%s keeps the result of its script past the clean-up",
		(name, command) => {
			const action = name.startsWith("install") ? "install" : "removal";
			const start = command.indexOf("$ok = $false; $d = ");
			const script = command.search(
				/(; & "\$d\\patchmon-install\.ps1"|-File "\$d\\patchmon-remove\.ps1"( -RemoveAll -Force)?); \$ok = \$\? /,
			);
			const cleanUp = command.indexOf("} finally {");
			expect(start).toBeGreaterThanOrEqual(0);
			expect(script).toBeGreaterThan(start);
			expect(cleanUp).toBeGreaterThan(script);
			expect(command.match(/\$ok = /g)).toHaveLength(2);
			expect(command.slice(cleanUp)).toBe(
				`} finally { ${action === "install" ? "$env:PATCHMON_API_KEY = $null; " : ""}if (Test-Path -LiteralPath $d) { Remove-Item -LiteralPath $d -Recurse -Force } }; if (-not $ok) { throw "The PatchMon ${action} did not finish." }`,
			);
			expect(command).not.toMatch(/\bexit\b(?! code)/i);
		},
	);

	it("takes no result from curl when the download fails", () => {
		expect(commands["install with curl"]).toMatch(
			/if \(\$LASTEXITCODE -eq 0\) \{ Unblock-File .*; & "\$d\\patchmon-install\.ps1"; \$ok = \$\? \} else \{ Write-Error "curl failed with exit code \$LASTEXITCODE" \} \} finally/,
		);
	});

	it("matches the command in the operator guide", () => {
		const guide = readFileSync(
			resolve(__dirname, "../../../../docs/patchmon-operator-guide.md"),
			"utf8",
		);
		expect(guide.split("\n")).toContain(
			windowsInstallCommand({
				installUrl:
					"https://patchmon.example.com/api/v1/hosts/install?os=windows",
				apiId: "patchmon_a1b2c3d4",
				apiKey: "<64-char-key>",
			}),
		);
	});

	it("passes the options through", () => {
		expect(commands["install with curl"]).toContain(
			'curl.exe -fsS -H "X-API-ID: $env:PATCHMON_API_ID" -H "X-API-KEY: $env:PATCHMON_API_KEY" -H "X-PatchMon-Credentials: env" -o "$d\\patchmon-install.ps1"',
		);
		expect(commands["install with curl ignoring SSL"]).toContain(
			"curl.exe -k -fsS",
		);
		expect(commands["install ignoring SSL"]).toContain(
			"ServerCertificateValidationCallback = { $true }",
		);
		expect(commands["remove everything"]).toContain(
			'-File "$d\\patchmon-remove.ps1" -RemoveAll -Force; $ok = $? }',
		);
	});
});
