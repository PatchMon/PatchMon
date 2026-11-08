param([string]$Installer)
$ErrorActionPreference = "Stop"
$tokens = $null; $errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($Installer, [ref]$tokens, [ref]$errors)
"parse errors: $($errors.Count)"
foreach ($a in $ast.EndBlock.Statements) {
    if ($a -is [System.Management.Automation.Language.AssignmentStatementAst] -and $a.Left.VariablePath.UserPath -in @("PrivateDirSddl","DataDirSddl","PrivateFileSddl","PrivilegedSids","AgentDirs","PatchMonAclSource")) {
        . ([scriptblock]::Create($a.Extent.Text))
    }
}
foreach ($f in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) {
    . ([scriptblock]::Create($f.Extent.Text))
}
Add-Type -TypeDefinition $PatchMonAclSource -Language CSharp
"C# helper compiled: $([bool]('PatchMonAcl' -as [type]))"

$script:calls = [System.Collections.Generic.List[string]]::new()
$script:owners = @{}
function Get-PathState { param([string]$Path)
    try { $a = [System.IO.File]::GetAttributes($Path) } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] { return $null }
    if ($a -band [System.IO.FileAttributes]::ReparsePoint) { return "reparse" }
    if (-not ($a -band [System.IO.FileAttributes]::Directory)) { return "file" }
    if ($script:owners.ContainsKey($Path)) { return $script:owners[$Path] }
    return "S-1-5-32-544"
}
function Set-PathSecurity { param([string]$Path, [string]$Sddl, [switch]$RequirePrivilegedOwner)
    if (Test-IsLink -Path $Path) { throw "Set-PathSecurity was given a link: $Path" }
    $script:calls.Add("lock $Path $Sddl owner=$([bool]$RequirePrivilegedOwner)") }
function New-SecureDirectory { param([string]$Path, [string]$Sddl)
    [void][System.IO.Directory]::CreateDirectory($Path); $script:calls.Add("create $Path $Sddl") }
function Remove-TreeIfPrivate { param([string]$Path) $script:calls.Add("remove $Path"); return $Path -notlike "*user*" }
function Write-Warning { param([string]$Message) $script:calls.Add("warn $Message") }

$fail = 0
function Check([bool]$ok, [string]$what) { if ($ok) { "PASS $what" } else { "FAIL $what"; $script:fail++ } }

$root = Join-Path ([System.IO.Path]::GetTempPath()) ("pm-" + [guid]::NewGuid().ToString("N"))
[void][System.IO.Directory]::CreateDirectory($root)
$cfg = Join-Path $root "PatchMon"
$victim = Join-Path $root "victim"
[void][System.IO.Directory]::CreateDirectory($victim)
Set-Content -LiteralPath (Join-Path $victim "system.dll") -Value "x"

$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $true
Check ($null -eq $aside -and $calls[-1] -eq "create $cfg $DataDirSddl") "absent dir is created with the labelled SDDL"

Set-Content -LiteralPath (Join-Path $cfg "config.yml") -Value "planted"
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $true
Check ($aside -like "$cfg.untrusted-*" -and (Test-Path (Join-Path $aside "config.yml")) -and -not (Test-Path (Join-Path $cfg "config.yml"))) "first install moves an existing dir aside and starts empty"
Check ($calls -contains "create $cfg $DataDirSddl" -and -not ($calls -match "^lock")) "first install never re-owns what it found"
Remove-Item -Recurse -Force $cfg

New-Item -ItemType SymbolicLink -Path $cfg -Target $victim | Out-Null
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false
Check ((Test-IsLink -Path $aside) -and (Test-Path (Join-Path $victim "system.dll")) -and -not (Test-IsLink -Path $cfg)) "a link in place of the config dir is moved aside, its target untouched"
Check (-not ($calls -match "victim")) "nothing was done to the link's target"
[System.IO.File]::Delete($aside)
Remove-Item -Recurse -Force $cfg

[void][System.IO.Directory]::CreateDirectory($cfg)
$script:owners[$cfg] = "S-1-5-21-1-2-3-1001"
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false
Check ($aside -like "$cfg.untrusted-*" -and $calls -contains "create $cfg $DataDirSddl") "a user-owned config dir is moved aside on upgrade"
$script:owners.Clear()

foreach ($d in @("logs", "logs/deep", "keys", "update", "winget-tmp", "keys.untrusted-1")) { [void][System.IO.Directory]::CreateDirectory((Join-Path $cfg $d)) }
Set-Content -LiteralPath (Join-Path $cfg "config.yml") -Value "x"
Set-Content -LiteralPath (Join-Path $cfg "logs/deep/a.log") -Value "x"
New-Item -ItemType SymbolicLink -Path (Join-Path $cfg "linked") -Target $victim | Out-Null
New-Item -ItemType SymbolicLink -Path (Join-Path $cfg "logs/inner") -Target $victim | Out-Null
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false
Check ($null -eq $aside -and $calls[0] -eq "lock $cfg $DataDirSddl owner=True") "an upgrade locks the trusted config dir first, requiring a privileged owner on the handle"
Check ($calls -contains "lock $(Join-Path $cfg 'config.yml') $PrivateFileSddl owner=False" -and $calls -contains "lock $(Join-Path $cfg 'logs') $PrivateDirSddl owner=False" -and $calls -contains "lock $(Join-Path $cfg 'logs/deep/a.log') $PrivateFileSddl owner=False") "an upgrade locks the other entries recursively"
Check (-not ($calls -match "lock .*(keys|update|winget-tmp|untrusted|linked|inner|victim)")) "agent dirs, leftovers, links and link targets are not locked"
Check ((@($calls -match "^warn Left .*linked") + @($calls -match "^warn Left .*inner")).Count -eq 2) "links are reported, not followed"
$lockLogs = $calls.IndexOf("lock $(Join-Path $cfg 'logs') $PrivateDirSddl owner=False")
$lockDeep = $calls.IndexOf("lock $(Join-Path $cfg 'logs/deep') $PrivateDirSddl owner=False")
Check ($lockLogs -ge 0 -and $lockDeep -gt $lockLogs) "a directory is locked before its entries are listed"

$keep = "$cfg.untrusted-keep"
[void][System.IO.Directory]::CreateDirectory($keep)
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-old")
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-user")
$calls.Clear()
Remove-UntrustedLeftovers -Path $cfg -Keep $keep
Check (-not ($calls -contains "remove $keep") -and $calls -contains "remove $cfg.untrusted-old" -and $calls -contains "remove $(Join-Path $cfg 'keys.untrusted-1')") "leftovers from earlier runs are removed, this run's is kept"
Check ((@($calls -match "^warn Left .*untrusted-user")).Count -eq 1) "a leftover that cannot be deleted safely is reported"

Remove-Item -Recurse -Force $root
"failures: $fail"
if ($fail) { exit 1 }
