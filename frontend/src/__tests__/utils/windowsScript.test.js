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

	it("passes the options through", () => {
		expect(commands["install with curl"]).toContain(
			'curl.exe -s -H "X-API-ID: id1" -H "X-API-KEY: key1" -o "$d\\patchmon-install.ps1"',
		);
		expect(
			windowsInstallCommand({ ...host, useCurl: true, ignoreSsl: true }),
		).toContain("curl.exe -k -s");
		expect(commands["install ignoring SSL"]).toContain(
			"ServerCertificateValidationCallback = { $true }",
		);
		expect(commands["remove everything"]).toContain(
			'-File "$d\\patchmon-remove.ps1" -RemoveAll -Force }',
		);
	});
});
