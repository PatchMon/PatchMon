# The key and secret stay out of this script, because PowerShell can log its text. Limiting their file comes first: Intune
# may have unpacked it where every user can read it.
$settingsFile = Join-Path $PSScriptRoot "patchmon-settings.txt"
$settingsNote = $null
if ([System.IO.File]::Exists($settingsFile)) {
    try {
        $acl = New-Object System.Security.AccessControl.FileSecurity
        $acl.SetSecurityDescriptorSddlForm("D:P(A;;FA;;;SY)(A;;FA;;;BA)")
        [System.IO.File]::SetAccessControl($settingsFile, $acl)
    } catch {
        $settingsNote = "Could not restrict ${settingsFile}: $($_.Exception.Message)"
    }
}

if ($env:PROCESSOR_ARCHITEW6432) {
    & "$env:SystemRoot\Sysnative\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath
    exit $LASTEXITCODE
}

$ErrorActionPreference = "Stop"
$svcName    = "PatchMonAgent"
$dataDir    = Join-Path $env:ProgramData "PatchMon"
$credsFile  = Join-Path $dataDir "credentials.yml"
$configFile = Join-Path $dataDir "config.yml"
$hostIdFile = Join-Path $dataDir "intune-host-id"
$stateKey   = "HKLM:\SOFTWARE\PatchMon"
$setupDir   = $null
$adminSids  = "S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
$logDir     = Join-Path $env:SystemRoot "Logs\PatchMon"
$logging    = $false
$retry      = 1618
$failed     = 1

function New-PrivateDirectory($path) {
    $acl = New-Object System.Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
    [System.IO.Directory]::CreateDirectory($path, $acl) | Out-Null
}

# Not $env:TEMP: as SYSTEM that is C:\Windows\Temp, where any local user can create files.
function New-SetupDirectory {
    $path = Join-Path ([Environment]::GetFolderPath("ProgramFiles")) ("PatchMon-setup-" + [guid]::NewGuid().ToString("N"))
    New-PrivateDirectory $path
    return $path
}

function ConvertTo-Security($acl) {
    $sid = [System.Security.Principal.SecurityIdentifier]
    $write = 0x500D0156
    $allowed = @($acl.GetAccessRules($true, $true, $sid) | Where-Object { $_.AccessControlType -eq "Allow" })
    return @{
        Owner    = $acl.GetOwner($sid).Value
        Accounts = @($allowed | ForEach-Object { $_.IdentityReference.Value })
        Writers  = @($allowed | Where-Object { [int]$_.FileSystemRights -band $write } | ForEach-Object { $_.IdentityReference.Value })
    }
}

function Get-FolderSecurity($path) { return (ConvertTo-Security (Get-Acl -LiteralPath $path)) }
function Get-StreamSecurity($stream) { return (ConvertTo-Security $stream.GetAccessControl()) }

function Test-AdminFolder($path, [switch]$NoOtherAccounts) {
    $attributes = [System.IO.File]::GetAttributes($path)
    if (-not ($attributes -band [System.IO.FileAttributes]::Directory) -or ($attributes -band [System.IO.FileAttributes]::ReparsePoint)) { return $false }
    $security = Get-FolderSecurity $path
    if ($NoOtherAccounts -and @($security.Accounts | Where-Object { $adminSids -notcontains $_ }).Count) { return $false }
    return $adminSids -contains $security.Owner
}

function Start-Log {
    try {
        New-PrivateDirectory $logDir
        if (-not (Test-AdminFolder $logDir -NoOtherAccounts)) { throw "an account other than SYSTEM or Administrators owns or can open the folder" }
        Start-Transcript -Path (Join-Path $logDir "PatchMonInstall.log") -Append | Out-Null
        $script:logging = $true
    } catch {
        Write-Host "Not writing a log to ${logDir}: $($_.Exception.Message)"
    }
}

function Test-DataDirTrusted {
    try {
        if (-not (Test-Path -LiteralPath $dataDir)) { return $false }
        if (Test-AdminFolder $dataDir) { return $true }
        $reason = "SYSTEM or Administrators do not own it"
    } catch {
        $reason = $_.Exception.Message
    }
    Write-Host "Ignoring ${dataDir}: $reason. Installing as on a new device."
    return $false
}

# The owner is checked on the open handle, so the file that is read is the file that was checked.
function Read-TrustedFile($path) {
    if (-not $dataDirTrusted) { return $null }
    try {
        $stream = [System.IO.File]::Open($path, "Open", "Read", "ReadWrite, Delete")
    } catch {
        if (Test-Path -LiteralPath $path) { Write-Host "Ignoring ${path}: $($_.Exception.Message)" }
        return $null
    }
    try {
        $security = Get-StreamSecurity $stream
        if ($adminSids -notcontains $security.Owner -or @($security.Writers | Where-Object { $adminSids -notcontains $_ }).Count) {
            Write-Host "Ignoring ${path}: an account other than SYSTEM or Administrators owns it or can change it."
            return $null
        }
        return (New-Object System.IO.StreamReader($stream)).ReadToEnd()
    } finally {
        $stream.Dispose()
    }
}

# Kept in the registry because the installer moves an existing data folder aside on a first install.
function Get-SavedHostId {
    $saved = (Get-ItemProperty -Path $stateKey -Name IntuneHostId -ErrorAction SilentlyContinue).IntuneHostId
    if (-not $saved) { $saved = Read-TrustedFile $hostIdFile }
    if ("$saved".Trim() -match '^[A-Za-z0-9-]+$') { return "$saved".Trim() }
}

function Save-HostId($id) {
    if (-not (Test-Path $stateKey)) { New-Item -Path $stateKey | Out-Null }
    Set-ItemProperty -Path $stateKey -Name IntuneHostId -Value $id
}

function Exit-Install($code) {
    # Kept after a failure: Intune tries again from the same folder.
    if ($code -eq 0) { Remove-Item -LiteralPath $settingsFile -Force -ErrorAction SilentlyContinue }
    if ($setupDir) { Remove-Item -LiteralPath $setupDir -Recurse -Force -ErrorAction SilentlyContinue }
    if ($logging) { Stop-Transcript | Out-Null }
    exit $code
}

function Wait-Running {
    $svc = Get-Service -Name $svcName -ErrorAction SilentlyContinue
    if (-not $svc) { return $false }
    try {
        if ($svc.Status -ne "Running") { Start-Service -Name $svcName }
        $svc.WaitForStatus("Running", "00:00:30")
        return $true
    } catch {
        Write-Host "Service $svcName did not reach Running: $($_.Exception.Message)"
        return $false
    }
}

# Read without cmdlets, which record their input when module logging is on.
function Read-Settings {
    $values = @{}
    foreach ($line in [System.IO.File]::ReadAllLines($settingsFile)) {
        if ($line -match '^\s*(Server|Key|Secret)\s*=\s*["'']?([^\s"'']+)["'']?\s*$') { $values[$Matches[1]] = $Matches[2] }
    }
    return $values
}

function Get-StatusCode($err) {
    if ($err.Exception.Response) { return [int]$err.Exception.Response.StatusCode }
    return 0
}

function Get-Installer($apiId, $apiKey) {
    try {
        Invoke-WebRequest -Uri "$Server/api/v1/hosts/install?os=windows" -UseBasicParsing -OutFile $installer `
            -Headers @{ "X-API-ID" = $apiId; "X-API-KEY" = $apiKey; "X-PatchMon-Credentials" = "env" }
        $env:PATCHMON_API_ID = $apiId
        $env:PATCHMON_API_KEY = $apiKey
        return 200
    } catch {
        Write-Host "Installer download failed: $($_.Exception.Message)"
        return (Get-StatusCode $_)
    }
}

trap {
    Write-Host "Install stopped: $($_.Exception.Message)"
    Exit-Install $retry
}

Start-Log
if ($settingsNote) { Write-Host $settingsNote }
if (Wait-Running) { Exit-Install 0 }

$settings = if ([System.IO.File]::Exists($settingsFile)) { Read-Settings } else { @{} }
$Server, $Key, $Secret = $settings["Server"], $settings["Key"], $settings["Secret"]
if (-not ($Server -and $Key -and $Secret)) {
    Write-Host "$settingsFile must be there and set Server, Key and Secret."
    Exit-Install $failed
}
$Server = $Server.TrimEnd("/")

[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$setupDir  = New-SetupDirectory
$installer = Join-Path $setupDir "patchmon-install.ps1"
$haveInstaller = $false
$dataDirTrusted = Test-DataDirTrusted
$yaml = Read-TrustedFile $credsFile
if ($yaml) {
    if ($yaml -match '(?m)^api_id:\s*(\S+)') { $savedId = $Matches[1].Trim("'`"") }
    if ($yaml -match '(?m)^api_key:\s*(\S+)') { $savedKey = $Matches[1].Trim("'`"") }
    if ($savedId -and $savedKey) {
        $status = Get-Installer $savedId $savedKey
        if ($status -eq 200) { $haveInstaller = $true }
        elseif ($status -ne 401) { Exit-Install $retry }
    }
}

if (-not $haveInstaller) {
    $hklm = [Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::LocalMachine, [Microsoft.Win32.RegistryView]::Registry64)
    $machineId = $hklm.OpenSubKey("SOFTWARE\Microsoft\Cryptography").GetValue("MachineGuid").ToLower()

    $enrol = @{ friendly_name = $env:COMPUTERNAME; machine_id = $machineId }
    $savedHostId = Get-SavedHostId
    if ($savedHostId) {
        $enrol.host_id = $savedHostId
    } elseif ((Read-TrustedFile $configFile) -match "(?m)^host_id:\s*[`"']?([A-Za-z0-9-]+)") {
        $enrol.host_id = $Matches[1]
    }

    try {
        $r = Invoke-RestMethod -Method Post -Uri "$Server/api/v1/auto-enrollment/enroll" -UseBasicParsing `
            -Headers @{ "X-Auto-Enrollment-Key" = $Key; "X-Auto-Enrollment-Secret" = $Secret } `
            -ContentType "application/json" -Body ($enrol | ConvertTo-Json)
    } catch {
        $status = Get-StatusCode $_
        $detail = if ($_.ErrorDetails -and $_.ErrorDetails.Message) { $_.ErrorDetails.Message } else { $_.Exception.Message }
        Write-Host "PatchMon enrolment failed (HTTP $status): $detail"
        if ($status -in 400, 401, 403, 409) { Exit-Install $failed }
        Exit-Install $retry
    }

    Save-HostId $r.host.id

    if ((Get-Installer $r.host.api_id $r.host.api_key) -ne 200) { Exit-Install $retry }
}

$ErrorActionPreference = "Continue"
& "$PSHOME\powershell.exe" -NoProfile -ExecutionPolicy Bypass -File $installer 2>&1 | ForEach-Object { "$_" } | Out-Host
$code = $LASTEXITCODE
$ErrorActionPreference = "Stop"
if ($code -ne 0) {
    Write-Host "PatchMon installer exited with $code"
    Exit-Install $retry
}

if (-not (Wait-Running)) { Exit-Install $retry }

Remove-Item -Path $stateKey -Force -ErrorAction SilentlyContinue
if ($dataDirTrusted) { Remove-Item -LiteralPath $hostIdFile -Force -ErrorAction SilentlyContinue }
Exit-Install 0
