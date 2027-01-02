# Intune unpacks the settings file of install.ps1 here too, and nothing below needs it.
Remove-Item -LiteralPath (Join-Path $PSScriptRoot "patchmon-settings.txt") -Force -ErrorAction SilentlyContinue

if ($env:PROCESSOR_ARCHITEW6432) {
    & "$env:SystemRoot\Sysnative\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath
    exit $LASTEXITCODE
}

$ErrorActionPreference = "Stop"
$Server = "https://patchmon.example.com"

$Server = $Server.TrimEnd("/")
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
# Not $env:TEMP: as SYSTEM that is C:\Windows\Temp, where any local user can create files.
function New-SetupDirectory {
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
    $path = Join-Path ([Environment]::GetFolderPath("ProgramFiles")) ("PatchMon-setup-" + [guid]::NewGuid().ToString("N"))
    [System.IO.Directory]::CreateDirectory($path, $acl) | Out-Null
    return $path
}

$setupDir = New-SetupDirectory
$remover  = Join-Path $setupDir "patchmon-remove.ps1"
try {
    Invoke-WebRequest -Uri "$Server/api/v1/hosts/remove?os=windows" -UseBasicParsing -OutFile $remover
    & "$PSHOME\powershell.exe" -NoProfile -ExecutionPolicy Bypass -File $remover -RemoveAll -Force | Out-Host
    $code = $LASTEXITCODE
    Remove-Item -Path "HKLM:\SOFTWARE\PatchMon" -Force -ErrorAction SilentlyContinue
} finally {
    Remove-Item -LiteralPath $setupDir -Recurse -Force -ErrorAction SilentlyContinue
}
exit $code
