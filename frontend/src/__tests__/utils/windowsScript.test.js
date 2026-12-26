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

// The words that make PowerShell log a script block by itself: CheckSuspiciousContent in PowerShell's CompiledScriptBlock.cs.
// Version 5.1 looks for whole words, version 7 also inside longer ones.
const LOGGED_WORDS =
	`add-type addsecuritypackage adjusttokenprivileges allochglobal bindingflags bypass closehandle createdecryptor createencryptor createprocesswithtoken createremotethread createthread createtype createuserthread cryptography cryptoserviceprovider cryptostream dangerousgethandle declaringmethod declaringtype defineconstructor definedynamicassembly definedynamicmodule defineenum definefield defineliteral definepinvokemethod definetype deflatestream deviceiocontrol dllimport duplicatetokenex emit enablescriptblockinvocationlogging enablescriptblocklogging encodedcommand enumeratesecuritypackages expandstring freehglobal freelibrary frombase64string getassemblies getasynckeystate getconstructor getconstructors getdefaultmembers getdelegateforfunctionpointer getevent getevents getfield getfields getforegroundwindow getinterface getinterfacemap getinterfaces getkeyboardstate getlogonsessiondata getmember getmembers getmethod getmethods getmodulehandle getnestedtype getnestedtypes getpowershell getprocaddress getprocesshandle getproperties getproperty gettokeninformation gettypes ilgenerator impersonateloggedonuser interopservices intptr invokemember kernel32 loadlibrary logpipelineexecutiondetails makearraytype makebyreftype makegenerictype makepointertype marshal memcpy memorystream methods minidumpwritedump nonpublic opendesktop openprocess openprocesstoken openthreadtoken openwindowstation passwordderivebytes properties protectedeventlogging ptrtostring ptrtostructure readprocessmemory reflectedtype reverttoself rijndaelmanaged scriptblocklogging setinformationprocess setthreadtoken sha1managed structuretoptr tobase64string transformfinalblock typehandle typeinitializer underlyingsystemtype unverifiablecodeattribute virtualalloc virtualfree virtualprotect writebyte writeint32 writeprocessmemory zerofreeglobalallocunicode`.split(
		" ",
	);

describe("Windows commands", () => {
	it.each(
		Object.entries(commands).filter(([name]) => name.startsWith("install")),
	)(
		"%s holds the key and nothing that makes PowerShell log it",
		(_name, command) => {
			expect(command.match(/key1/g)).toHaveLength(1);
			expect(LOGGED_WORDS.length).toBeGreaterThan(110);
			expect(
				LOGGED_WORDS.filter((word) => command.toLowerCase().includes(word)),
			).toEqual([]);
			expect(command).not.toMatch(/(?<![a-z-])type(?![a-z-])/i);
			expect(command).not.toMatch(/(\.|::)["(]?\$/);
		},
	);

	it("hands the key to the installer in the environment and takes it back", () => {
		const { install } = commands;
		expect(install).toContain('$env:PATCHMON_API_KEY = "key1"; ');
		expect(install).toContain(
			'-Uri "https://pm.example.com/api/v1/hosts/install?os=windows&credentials=env"',
		);
		expect(install).toContain("finally { $env:PATCHMON_API_KEY = $null; ");
		expect(
			windowsInstallCommand({ ...host, installUrl: "https://pm/install" }),
		).toContain('"https://pm/install?credentials=env"');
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
				`} finally { ${action === "install" ? "$env:PATCHMON_API_KEY = $null; " : ""}Remove-Item -LiteralPath $d -Recurse -Force }; if (-not $ok) { throw "The PatchMon ${action} did not finish." }`,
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
			'curl.exe -fsS -H "X-API-ID: $env:PATCHMON_API_ID" -H "X-API-KEY: $env:PATCHMON_API_KEY" -o "$d\\patchmon-install.ps1"',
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
