// Not $env:TEMP: pasted into a SYSTEM shell or an RMM tool that is C:\Windows\Temp, where any
// local user can create files. The install script also carries a one-time enrolment token.
const inPrivateFolder = (steps) =>
	`$d = "$env:ProgramFiles\\PatchMon-setup-$([guid]::NewGuid())"; New-Item -ItemType Directory -Path $d -ErrorAction Stop | Out-Null; $global:LASTEXITCODE = 1; & "$env:SystemRoot\\System32\\icacls.exe" $d /inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null; try { if ($LASTEXITCODE -ne 0) { throw "Could not restrict access to $d" }; ${steps} } finally { Remove-Item -LiteralPath $d -Recurse -Force }`;

const IGNORE_SSL =
	"[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; [Net.ServicePointManager]::ServerCertificateValidationCallback = { $true }; ";

export const windowsInstallCommand = ({
	installUrl,
	apiId,
	apiKey,
	ignoreSsl = false,
	useCurl = false,
}) => {
	const script = '"$d\\patchmon-install.ps1"';
	const run = `Set-ExecutionPolicy -Scope Process -ExecutionPolicy Bypass -Force; & ${script}`;
	// -OutFile writes the response bytes straight to disk. Reading $r.Content
	// instead makes Windows PowerShell 5.1 decode the body through the Windows
	// ANSI code page, which corrupts every non-ASCII character in the script.
	const steps = useCurl
		? `curl.exe${ignoreSsl ? " -k" : ""} -s -H "X-API-ID: ${apiId}" -H "X-API-KEY: ${apiKey}" -o ${script} "${installUrl}"; if ($LASTEXITCODE -eq 0) { ${run} } else { Write-Error "curl failed with exit code $LASTEXITCODE" }`
		: `Invoke-WebRequest -Uri "${installUrl}" -Headers @{"X-API-ID"="${apiId}"; "X-API-KEY"="${apiKey}"} -UseBasicParsing -OutFile ${script} -ErrorAction Stop; ${run}`;
	return `${ignoreSsl ? IGNORE_SSL : ""}${inPrivateFolder(steps)}`;
};

export const windowsRemoveCommand = (serverUrl, extraArgs = "") =>
	inPrivateFolder(
		`Invoke-WebRequest -Uri "${serverUrl}/api/v1/hosts/remove?os=windows" -UseBasicParsing -OutFile "$d\\patchmon-remove.ps1" -ErrorAction Stop; powershell.exe -ExecutionPolicy Bypass -File "$d\\patchmon-remove.ps1"${extraArgs}`,
	);
