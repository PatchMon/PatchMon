param([string]$Root, [string]$Pwsh, [string]$Installer, [string]$Remover, [string]$IntuneInstall, [string]$IntuneUninstall)
$ErrorActionPreference = "Stop"

$fail = 0
function Check([bool]$ok, [string]$what) { if ($ok) { "PASS $what" } else { "FAIL $what"; $script:fail++ } }

function Get-Functions([string]$Path) {
    $tokens = $null; $errors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile((Resolve-Path $Path), [ref]$tokens, [ref]$errors)
    if ($errors.Count) { throw "$Path does not parse: $($errors[0])" }
    $found = @{}
    foreach ($f in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) { $found[$f.Name] = $f.Extent }
    return $found
}

$PatchMonAclSource = "source"
$PrivateDirSddl = "sddl"
$env:TEMP = Join-Path $Root "users"
$env:TMP = $env:TEMP
$before = $env:TEMP
foreach ($script in $Installer, $Remover) {
    $fns = Get-Functions $script
    if (-not $fns.ContainsKey("Import-AclHelper")) { Check $false "$script has no Import-AclHelper"; continue }
    . ([scriptblock]::Create($fns["Import-AclHelper"].Text))
    function Add-Type { param($TypeDefinition, $Language) $script:built = "$TypeDefinition|$env:TEMP|$env:TMP" }
    Import-AclHelper -BuildDir "/admin"
    Check ($script:built -eq "source|/admin|/admin" -and $env:TEMP -eq $before -and $env:TMP -eq $before) "$script compiles its helper outside TEMP and restores TEMP"
    function Add-Type { throw "no compiler" }
    try { Import-AclHelper -BuildDir "/admin" } catch { }
    Check ($env:TEMP -eq $before -and $env:TMP -eq $before) "$script restores TEMP when the helper does not compile"
}

$fns = Get-Functions $Installer
if ($fns.ContainsKey("New-DownloadDirectory") -and $fns.ContainsKey("Remove-DownloadDirectory")) {
    . ([scriptblock]::Create($fns["New-DownloadDirectory"].Text))
    . ([scriptblock]::Create($fns["Remove-DownloadDirectory"].Text))
    function New-SecureDirectory { param([string]$Path, [string]$Sddl) $script:sddl = $Sddl; New-Item -ItemType Directory -Path $Path | Out-Null }
    $a = New-DownloadDirectory -Parent $Root
    $b = New-DownloadDirectory -Parent $Root
    Check ($a -is [string] -and $a -ne $b -and (Split-Path $a) -eq $Root -and (Test-Path $a) -and $script:sddl -eq "sddl") "each download gets its own private directory"
    Set-Content -Path (Join-Path $a "agent.exe") -Value "x"
    Remove-DownloadDirectory -Path $a
    Check (-not (Test-Path $a) -and (Test-Path $b)) "the download directory is removed with its contents"
    function Write-Warning { param([string]$Message) $script:warned = $Message }
    Remove-DownloadDirectory -Path $a
    Check ($script:warned -like "Could not delete the temporary folder*") "a directory that cannot be deleted is a warning, not a failed install"
    Remove-Item -Path function:Write-Warning
} else { Check $false "the installer has no download directory of its own" }

if ($fns.ContainsKey("Wait-AgentService")) {
    . ([scriptblock]::Create($fns["Wait-AgentService"].Text))
    function Get-Service {
        param([string]$Name)
        if ($script:svc -eq "Missing") { throw "no service" }
        $s = [pscustomobject]@{ Status = $script:svc }
        $s | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value { param($want, $limit) $script:waited = "$want $limit"; if ($script:svc -ne $want) { throw "timeout" }; $this.Status = $want }
        $s | Add-Member -MemberType ScriptMethod -Name Refresh -Value { $this.Status = $script:svc } -PassThru
    }
    function Start-Sleep { param([int]$Seconds) $script:slept += $Seconds; if ($script:dies) { $script:svc = "Stopped" } }
    function Start-Service { param([string]$Name) $script:starts++; if ($script:startThrows) { throw "marked for deletion" }; if (-not $script:slow) { $script:svc = "Running" } }
    foreach ($c in @(
        @{ What = "a service that is already running"; Svc = "Running"; Want = $true; Starts = 0 },
        @{ What = "a service that starts at the second attempt"; Svc = "Stopped"; Want = $true; Starts = 1 },
        @{ What = "a service that starts and stops again"; Svc = "Stopped"; Dies = $true; Want = $false; Starts = 1 },
        @{ What = "a service that does not reach Running in time"; Svc = "StartPending"; Slow = $true; Want = $false; Starts = 1 },
        @{ What = "a service that cannot start"; Svc = "Stopped"; Throws = $true; Want = $false; Starts = 1 },
        @{ What = "a service that was not created"; Svc = "Missing"; Want = $false; Starts = 0 })) {
        $script:svc = $c.Svc; $script:slow = [bool]$c.Slow; $script:startThrows = [bool]$c.Throws; $script:dies = [bool]$c.Dies; $script:starts = 0; $script:slept = 0; $script:waited = ""
        $r = Wait-AgentService -Name "PatchMonAgent"
        Check ($r -is [bool] -and $r -eq $c.Want -and $script:starts -eq $c.Starts -and (-not $r -or ($script:waited -eq "Running 00:00:30" -and $script:slept -ge 3))) "$($c.What): $($c.Want) (got: $r, starts: $($script:starts))"
    }
    foreach ($f in "Get-Service", "Start-Service", "Start-Sleep") { Remove-Item -Path "function:$f" }
} else { Check $false "the installer does not wait for its service" }
$itext = Get-Content -Path $Installer -Raw
$iWait = $itext.IndexOf('$serviceStarted = Wait-AgentService'); $iDone = $itext.IndexOf('installation completed successfully!')
Check ($iWait -gt $itext.IndexOf('New-Service -Name $serviceName `') -and $iDone -gt $iWait -and $itext.TrimEnd() -match '\n    exit 1\r?\n\}$' -and $itext.LastIndexOf('if ($serviceStarted) {') -gt $iDone) "the installer waits for its service and ends with 1 when it does not run"

$prelude = @'
function Get-Service {
    if (-not (Test-Path "$env:PM_ROOT/running")) { return $null }
    $s = [pscustomobject]@{ Status = "Running" }
    $s | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value { } -PassThru
}
function Invoke-WebRequest {
    param($Uri, [switch]$UseBasicParsing, $OutFile, $Headers)
    if ($Headers) { Add-Content -Path "$env:PM_ROOT/calls" -Value "download as $($Headers['X-API-ID'])" }
    Add-Content -Path "$env:PM_ROOT/log" -Value "download $OutFile"
    if ($env:PM_FAIL -eq "download") { throw "no server" }
    Set-Content -Path $OutFile -Value "Add-Content -Path '$env:PM_ROOT/log' -Value `"ran `$PSCommandPath`"; if ('$env:PM_FAIL' -eq 'run') { exit 5 }; Set-Content -Path '$env:PM_ROOT/running' -Value x"
}
function Invoke-RestMethod {
    param($Method, $Uri, [switch]$UseBasicParsing, $Headers, $ContentType, $Body)
    Add-Content -Path "$env:PM_ROOT/calls" -Value "enrol host_id=$(($Body | ConvertFrom-Json).host_id)"
    return [pscustomobject]@{ host = [pscustomobject]@{ id = "h-new"; api_id = "new"; api_key = "k" } }
}
function Get-ItemProperty { if ($env:PM_SAVED) { return [pscustomobject]@{ IntuneHostId = $env:PM_SAVED } } }

'@
$stubs = @{
    "New-SetupDirectory" = 'function New-SetupDirectory { $p = Join-Path $env:PM_ROOT ("setup-" + [guid]::NewGuid()); New-Item -ItemType Directory -Path $p | Out-Null; return $p }'
    "New-PrivateDirectory" = 'function New-PrivateDirectory($path) { New-Item -ItemType Directory -Force -Path $path | Out-Null }'
    "Get-FolderSecurity" = 'function Get-FolderSecurity($path) { if ($path -eq $logDir) { return @{ Owner = "S-1-5-18"; Accounts = @($env:PM_LOG_ACCOUNTS -split ",") } }; if ($env:PM_DIR_OWNER -eq "denied") { throw "Attempted to perform an unauthorized operation." }; return @{ Owner = $env:PM_DIR_OWNER; Writers = @() } }'
    "Get-StreamSecurity" = 'function Get-StreamSecurity($stream) { return @{ Owner = $env:PM_FILE_OWNER; Writers = @($env:PM_WRITERS -split ",") } }'
    "Save-HostId" = 'function Save-HostId($id) { Add-Content -Path "$env:PM_ROOT/calls" -Value "saved $id" }'
}
$admins = "S-1-5-32-544"
$user = "S-1-5-21-1-2-3-1001"
$env:PM_DIR_OWNER = $admins; $env:PM_FILE_OWNER = "S-1-5-18"; $env:PM_WRITERS = "S-1-5-18,$admins"; $env:PM_LOG_ACCOUNTS = "S-1-5-18,$admins"

function Invoke-Intune([string]$Path, [string]$Failure, [scriptblock]$Prepare) {
    $fns = Get-Functions $Path
    $case = Join-Path $Root ([guid]::NewGuid())
    New-Item -ItemType Directory -Path "$case/data/PatchMon", "$case/temp" | Out-Null
    Set-Content -Path "$case/data/PatchMon/credentials.yml" -Value "api_id: a", "api_key: b"
    Set-Content -Path "$case/patchmon-settings.txt" -Value "Server = https://pm.example.com/", "Key=enrol-key", 'Secret = "enrol-secret"'
    if ($Prepare) { & $Prepare "$case/data/PatchMon" }
    $text = Get-Content -Path $Path -Raw
    foreach ($f in $stubs.Keys) { if ($fns.ContainsKey($f)) { $text = $text.Replace($fns[$f].Text, $stubs[$f]) } }
    $text = $text -replace '(?m)^\s*\$hklm = .*$', '' -replace '(?m)^\s*\$machineId = .*$', '$machineId = "m"'
    $text = $text.Replace('"$PSHOME\powershell.exe"', '$env:PM_PWSH')
    Set-Content -Path "$case/script.ps1" -Value ($prelude + $text)
    $env:PM_ROOT = $case; $env:PM_PWSH = $Pwsh; $env:PM_FAIL = $Failure; $env:ProgramData = "$case/data"; $env:SystemRoot = "$case/windows"; $env:TEMP = "$case/temp"
    $out = & $Pwsh -NoProfile -NonInteractive -File "$case/script.ps1" 2>&1 | Out-String
    return @{ Code = $LASTEXITCODE; Out = $out; Log = @(Get-Content -Path "$case/log" -ErrorAction SilentlyContinue); Calls = @(Get-Content -Path "$case/calls" -ErrorAction SilentlyContinue) -join "; "; Left = @(Get-ChildItem -Path $case -Filter "setup-*").Count; Settings = Test-Path "$case/patchmon-settings.txt"; Case = $case }
}

foreach ($c in @(
    @{ Path = $IntuneInstall; Failure = ""; Code = 0 }, @{ Path = $IntuneInstall; Failure = "run"; Code = 1618 }, @{ Path = $IntuneInstall; Failure = "download"; Code = 1618 },
    @{ Path = $IntuneUninstall; Failure = ""; Code = 0 }, @{ Path = $IntuneUninstall; Failure = "run"; Code = 5 }, @{ Path = $IntuneUninstall; Failure = "download"; Code = 1 })) {
    $r = Invoke-Intune $c.Path $c.Failure
    $name = "$(Split-Path $c.Path -Leaf) (failure: '$($c.Failure)')"
    $inSetup = $r.Log.Count -gt 0 -and @($r.Log | Where-Object { $_ -notlike "*$($r.Case)/setup-*" }).Count -eq 0
    $ranIt = [bool]($r.Log -like "ran *") -eq ($c.Failure -ne "download")
    $keeps = $c.Path -eq $IntuneInstall -and $c.Code -ne 0
    Check ($r.Settings -eq $keeps) "$name leaves the settings file only for another try (there: $($r.Settings))"
    # Unix keeps only the low byte of an exit code.
    Check ($r.Code -eq ($c.Code -band 255) -and $inSetup -and $ranIt -and $r.Left -eq 0) "$name downloads to and runs from its own directory, then removes it (exit $($r.Code), left $($r.Left), log: $($r.Log -join '; ')) $(if ($r.Code -ne ($c.Code -band 255)) { $r.Out })"
}

$kept = "download as a"
$fresh = "enrol host_id=; saved h-new; download as new"
foreach ($c in @(
    @{ What = "a folder and credentials SYSTEM or Administrators own keep the host"; Want = $kept },
    @{ What = "a folder a user owns counts as a new device"; Dir = $user; Want = $fresh },
    @{ What = "a folder that denies access counts as a new device"; Dir = "denied"; Want = $fresh },
    @{ What = "a linked folder counts as a new device"; Want = $fresh; Prepare = { param($d) Move-Item $d "$d-real"; New-Item -ItemType SymbolicLink -Path $d -Target "$d-real" | Out-Null } },
    @{ What = "files a user owns are not read"; File = $user; Want = $fresh; Prepare = { param($d) Set-Content "$d/intune-host-id" "planted"; Set-Content "$d/config.yml" "host_id: 'planted'" } },
    @{ What = "files a user can change are not read"; Writers = "$admins,S-1-5-32-545"; Want = $fresh; Prepare = { param($d) Set-Content "$d/intune-host-id" "planted" } },
    @{ What = "a host ID saved by an earlier attempt is sent"; Want = "enrol host_id=h-saved; saved h-new; download as new"; Saved = "h-saved"; Prepare = { param($d) Remove-Item "$d/credentials.yml" } },
    @{ What = "a trusted intune-host-id file from an earlier script is sent"; Want = "enrol host_id=h-file; saved h-new; download as new"; Prepare = { param($d) Remove-Item "$d/credentials.yml"; Set-Content "$d/intune-host-id" "h-file" } },
    @{ What = "a trusted config.yml gives the host ID"; Want = "enrol host_id=h-cfg; saved h-new; download as new"; Prepare = { param($d) Remove-Item "$d/credentials.yml"; Set-Content "$d/config.yml" "host_id: 'h-cfg'" } })) {
    $env:PM_DIR_OWNER = if ($c.Dir) { $c.Dir } else { $admins }
    $env:PM_FILE_OWNER = if ($c.File) { $c.File } else { "S-1-5-18" }
    $env:PM_WRITERS = if ($c.Writers) { $c.Writers } else { "S-1-5-18,$admins" }
    $env:PM_SAVED = $c.Saved
    $r = Invoke-Intune $IntuneInstall "" $c.Prepare
    Check ($r.Code -eq 0 -and $r.Left -eq 0 -and (Test-Path "$($r.Case)/windows/Logs/PatchMon/PatchMonInstall.log") -and $r.Calls -eq $c.Want) "$($c.What) (exit $($r.Code), calls: $($r.Calls)) $(if ($r.Code) { $r.Out })"
}

$env:PM_SAVED = ""; $env:PM_LOG_ACCOUNTS = "S-1-5-18,S-1-5-32-545"
$r = Invoke-Intune $IntuneInstall "" $null
Check ($r.Code -eq 0 -and $r.Out -like "*Not writing a log to*" -and -not (Test-Path "$($r.Case)/windows/Logs/PatchMon/PatchMonInstall.log")) "no log is written to a folder others can open, and the install goes on"
$env:PM_LOG_ACCOUNTS = "S-1-5-18"
$stubs["Save-HostId"] = 'function Save-HostId($id) { throw "registry is read-only" }'
$r = Invoke-Intune $IntuneInstall "" { param($d) Remove-Item "$d/credentials.yml" }
Check ($r.Code -eq (1618 -band 255) -and $r.Left -eq 0 -and $r.Out -like "*Install stopped: registry is read-only*") "an unexpected error removes the setup folder and asks Intune to retry (exit $($r.Code), left $($r.Left))"

foreach ($c in @(
    @{ What = "without its settings file"; Prepare = { param($d) Remove-Item "$d/../../patchmon-settings.txt" } },
    @{ What = "without a secret in its settings file"; Prepare = { param($d) Set-Content "$d/../../patchmon-settings.txt" "Server=https://pm.example.com", "Key=k" } })) {
    $r = Invoke-Intune $IntuneInstall "" $c.Prepare
    Check ($r.Code -eq 1 -and -not $r.Calls -and $r.Out -like "*patchmon-settings.txt must be there and set Server, Key and Secret*") "the install stops $($c.What) (exit $($r.Code), calls: $($r.Calls))"
}

$fns = Get-Functions $IntuneInstall
if ($fns.ContainsKey("Read-Settings")) {
    Invoke-Expression $fns["Read-Settings"].Text
    $settingsFile = Join-Path $Root "settings.txt"
    [System.IO.File]::WriteAllText($settingsFile, "# comment`r`nServer = https://pm.example.com/`r`nKey=enrol-key`r`n Secret = `"enrol-secret`" `r`n", (New-Object System.Text.UTF8Encoding $true))
    $got = Read-Settings
    Check ($got["Server"] -eq "https://pm.example.com/" -and $got["Key"] -eq "enrol-key" -and $got["Secret"] -eq "enrol-secret") "the settings file is read with a BOM, CRLF, spaces and quotes"
} else { Check $false "the Intune script does not read a settings file" }

if ($fns.ContainsKey("ConvertTo-Security")) {
    . ([scriptblock]::Create($fns["ConvertTo-Security"].Text))
    $rules = @(@("modify", "Allow", 0x301BF), @("read", "Allow", 0x1200A9), @("genericall", "Allow", 0x10000000), @("genericread", "Allow", -2147483648), @("denied", "Deny", 0x301BF), @("append", "Allow", 0x4)) |
        ForEach-Object { [pscustomobject]@{ IdentityReference = [pscustomobject]@{ Value = $_[0] }; AccessControlType = $_[1]; FileSystemRights = $_[2] } }
    $acl = [pscustomobject]@{ Rules = $rules }
    $acl | Add-Member -MemberType ScriptMethod -Name GetOwner -Value { [pscustomobject]@{ Value = "owner" } }
    $acl | Add-Member -MemberType ScriptMethod -Name GetAccessRules -Value { $this.Rules }
    $s = ConvertTo-Security $acl
    Check (($s.Accounts -join ",") -eq "modify,read,genericall,genericread,append") "every account with access is listed (got: $($s.Accounts -join ','))"
    Check ($s.Owner -eq "owner" -and ($s.Writers -join ",") -eq "modify,genericall,append") "only accounts allowed to change a file count as writers (got: $($s.Writers -join ','))"
} else { Check $false "the Intune script does not read file security" }
if ($fail) { exit 1 }
