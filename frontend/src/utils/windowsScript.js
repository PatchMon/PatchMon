import { LOGGED_WORDS } from "./windowsLoggedWords";

// Not $env:TEMP: pasted into a SYSTEM shell or an RMM tool that is C:\Windows\Temp, where any
// local user can create files.
// $ok outlives Remove-Item, which resets $?. throw: Write-Error returns 0 with -File, exit closes the window this is pasted into.
const inPrivateFolder = (action, steps, cleanUp = "") =>
	`$ok = $false; $d = "$env:ProgramFiles\\PatchMon-setup-$([guid]::NewGuid())"; try { New-Item -ItemType Directory -Path $d -ErrorAction Stop | Out-Null; $global:LASTEXITCODE = 1; & "$env:SystemRoot\\System32\\icacls.exe" $d /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null; if ($LASTEXITCODE -ne 0) { throw "Could not restrict access to $d" }; ${steps} } finally { ${cleanUp}if (Test-Path -LiteralPath $d) { Remove-Item -LiteralPath $d -Recurse -Force } }; if (-not $ok) { throw "The PatchMon ${action} did not finish." }`;

const IGNORE_SSL =
	"[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; [Net.ServicePointManager]::ServerCertificateValidationCallback = { $true }; ";

const splitLoggedWords = (text) => {
	const lower = text.toLowerCase();
	const word = LOGGED_WORDS.find((w) => lower.includes(w));
	if (!word) return [text];
	const middle = lower.indexOf(word) + Math.floor(word.length / 2);
	return [
		...splitLoggedWords(text.slice(0, middle)),
		...splitLoggedWords(text.slice(middle)),
	];
};

const quoted = (text) => {
	const parts = splitLoggedWords(text).map((part) => `"${part}"`);
	return parts.length > 1 ? `(${parts.join(" + ")})` : parts[0];
};

// This command holds the host's key: keep it free of the words that make PowerShell log a command by itself. The
// installer holds some of them, so it gets the key in the environment, not in its text.
export const windowsInstallCommand = ({
	installUrl,
	apiId,
	apiKey,
	ignoreSsl = false,
	useCurl = false,
}) => {
	const script = '"$d\\patchmon-install.ps1"';
	const url = quoted(installUrl);
	// RemoteSigned refuses a script that a security product has marked as downloaded. Set-ExecutionPolicy fails under any
	// group policy, also one that allows the script; if the policy does not, running the script says so.
	const run = `Unblock-File -LiteralPath ${script}; try { Set-ExecutionPolicy -Scope Process -ExecutionPolicy RemoteSigned -Force } catch { }; & ${script}; $ok = $?`;
	// -OutFile writes the response bytes straight to disk. Reading $r.Content
	// instead makes Windows PowerShell 5.1 decode the body through the Windows
	// ANSI code page, which corrupts every non-ASCII character in the script.
	const steps = useCurl
		? `curl.exe${ignoreSsl ? " -k" : ""} -fsS -H "X-API-ID: $env:PATCHMON_API_ID" -H "X-API-KEY: $env:PATCHMON_API_KEY" -H "X-PatchMon-Credentials: env" -o ${script} ${url}; if ($LASTEXITCODE -eq 0) { ${run} } else { Write-Error "curl failed with exit code $LASTEXITCODE" }`
		: `Invoke-WebRequest -Uri ${url} -Headers @{"X-API-ID"=$env:PATCHMON_API_ID; "X-API-KEY"=$env:PATCHMON_API_KEY; "X-PatchMon-Credentials"="env"} -UseBasicParsing -OutFile ${script} -ErrorAction Stop; ${run}`;
	const setKey = `$env:PATCHMON_API_ID = "${apiId}"; $env:PATCHMON_API_KEY = "${apiKey}"; `;
	return `${ignoreSsl ? IGNORE_SSL : ""}${inPrivateFolder("install", setKey + steps, "$env:PATCHMON_API_KEY = $null; ")}`;
};

export const windowsRemoveCommand = (serverUrl, extraArgs = "") =>
	inPrivateFolder(
		"removal",
		`Invoke-WebRequest -Uri "${serverUrl}/api/v1/hosts/remove?os=windows" -UseBasicParsing -OutFile "$d\\patchmon-remove.ps1" -ErrorAction Stop; powershell.exe -ExecutionPolicy Bypass -File "$d\\patchmon-remove.ps1"${extraArgs}; $ok = $?`,
	);
