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

$prelude = @'
function Get-Service {
    if (-not (Test-Path "$env:PM_ROOT/running")) { return $null }
    $s = [pscustomobject]@{ Status = "Running" }
    $s | Add-Member -MemberType ScriptMethod -Name WaitForStatus -Value { } -PassThru
}
function Invoke-WebRequest {
    param($Uri, [switch]$UseBasicParsing, $OutFile, $Headers)
    Add-Content -Path "$env:PM_ROOT/log" -Value "download $OutFile"
    if ($env:PM_FAIL -eq "download") { throw "no server" }
    Set-Content -Path $OutFile -Value "Add-Content -Path '$env:PM_ROOT/log' -Value `"ran `$PSCommandPath`"; if ('$env:PM_FAIL' -eq 'run') { exit 5 }; Set-Content -Path '$env:PM_ROOT/running' -Value x"
}

'@
$stub = 'function New-SetupDirectory { $p = Join-Path $env:PM_ROOT ("setup-" + [guid]::NewGuid()); New-Item -ItemType Directory -Path $p | Out-Null; return $p }'

function Invoke-Intune([string]$Path, [string]$Failure) {
    $fns = Get-Functions $Path
    $case = Join-Path $Root ([guid]::NewGuid())
    New-Item -ItemType Directory -Path "$case/data/PatchMon", "$case/temp" | Out-Null
    Set-Content -Path "$case/data/PatchMon/credentials.yml" -Value "api_id: a", "api_key: b"
    $text = Get-Content -Path $Path -Raw
    if ($fns.ContainsKey("New-SetupDirectory")) { $text = $text.Replace($fns["New-SetupDirectory"].Text, $stub) }
    $text = $text.Replace('"$PSHOME\powershell.exe"', '$env:PM_PWSH')
    Set-Content -Path "$case/script.ps1" -Value ($prelude + $text)
    $env:PM_ROOT = $case; $env:PM_PWSH = $Pwsh; $env:PM_FAIL = $Failure; $env:ProgramData = "$case/data"; $env:TEMP = "$case/temp"
    $out = & $Pwsh -NoProfile -NonInteractive -File "$case/script.ps1" 2>&1 | Out-String
    return @{ Code = $LASTEXITCODE; Out = $out; Log = @(Get-Content -Path "$case/log" -ErrorAction SilentlyContinue); Left = @(Get-ChildItem -Path $case -Filter "setup-*").Count; Case = $case }
}

foreach ($c in @(
    @{ Path = $IntuneInstall; Failure = ""; Code = 0 }, @{ Path = $IntuneInstall; Failure = "run"; Code = 1618 }, @{ Path = $IntuneInstall; Failure = "download"; Code = 1618 },
    @{ Path = $IntuneUninstall; Failure = ""; Code = 0 }, @{ Path = $IntuneUninstall; Failure = "run"; Code = 5 }, @{ Path = $IntuneUninstall; Failure = "download"; Code = 1 })) {
    $r = Invoke-Intune $c.Path $c.Failure
    $name = "$(Split-Path $c.Path -Leaf) (failure: '$($c.Failure)')"
    $inSetup = $r.Log.Count -gt 0 -and @($r.Log | Where-Object { $_ -notlike "*$($r.Case)/setup-*" }).Count -eq 0
    $ranIt = [bool]($r.Log -like "ran *") -eq ($c.Failure -ne "download")
    # Unix keeps only the low byte of an exit code.
    Check ($r.Code -eq ($c.Code -band 255) -and $inSetup -and $ranIt -and $r.Left -eq 0) "$name downloads to and runs from its own directory, then removes it (exit $($r.Code), left $($r.Left), log: $($r.Log -join '; ')) $(if ($r.Code -ne ($c.Code -band 255)) { $r.Out })"
}
if ($fail) { exit 1 }
