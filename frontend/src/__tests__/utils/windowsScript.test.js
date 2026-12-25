import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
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

describe("Windows commands", () => {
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
				"finally { Remove-Item -LiteralPath $d -Recurse -Force }",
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
				`} finally { Remove-Item -LiteralPath $d -Recurse -Force }; if (-not $ok) { Write-Error "The PatchMon ${action} did not finish." }`,
			);
			expect(command).not.toMatch(/\bexit\b(?! code)/i);
		},
	);

	it("takes no result from curl when the download fails", () => {
		expect(commands["install with curl"]).toMatch(
			/if \(\$LASTEXITCODE -eq 0\) \{ [^}]*; \$ok = \$\? \} else \{ Write-Error "curl failed with exit code \$LASTEXITCODE" \} \} finally/,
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
			'curl.exe -s -H "X-API-ID: id1" -H "X-API-KEY: key1" -o "$d\\patchmon-install.ps1"',
		);
		expect(commands["install with curl ignoring SSL"]).toContain(
			"curl.exe -k -s",
		);
		expect(commands["install ignoring SSL"]).toContain(
			"ServerCertificateValidationCallback = { $true }",
		);
		expect(commands["remove everything"]).toContain(
			'-File "$d\\patchmon-remove.ps1" -RemoveAll -Force; $ok = $? }',
		);
	});
});
