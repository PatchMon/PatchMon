param([string]$Installer, [string]$Remover)
$ErrorActionPreference = "Stop"

function Get-ScriptDefinitions([string]$Path, [string[]]$Variables) {
    $tokens = $null; $errors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$errors)
    $blocks = [System.Collections.Generic.List[scriptblock]]::new()
    foreach ($a in $ast.EndBlock.Statements) {
        if ($a -is [System.Management.Automation.Language.AssignmentStatementAst] -and $a.Left.VariablePath.UserPath -in $Variables) {
            $blocks.Add([scriptblock]::Create($a.Extent.Text))
        }
    }
    foreach ($f in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) {
        $blocks.Add([scriptblock]::Create($f.Extent.Text))
    }
    return @{ Text = $ast.Extent.Text; Errors = $errors.Count; Blocks = $blocks }
}

$fail = 0
function Check([bool]$ok, [string]$what) { if ($ok) { "PASS $what" } else { "FAIL $what"; $script:fail++ } }

$defs = Get-ScriptDefinitions $Installer @("PrivateDirSddl","DataDirSddl","PrivateFileSddl","PrivilegedSids","AgentDirs","PatchMonAclSource","UnlabelledVerdict")
"installer parse errors: $($defs.Errors)"
foreach ($b in $defs.Blocks) { . $b }
Add-Type -TypeDefinition $PatchMonAclSource -Language CSharp
"C# helper compiled: $([bool]('PatchMonAcl' -as [type]))"

$text = $defs.Text
Check ($defs.Errors -eq 0) "the installer parses"
$iDownload = $text.IndexOf("Invoke-WebRequest -Uri `$downloadURL")
$iStop = $text.IndexOf("Stop-Service -Name `$serviceName")
$iInit = $text.IndexOf("`$movedAside = Initialize-ConfigDir")
$iCopy = $text.IndexOf("Copy-Item -Path `$tempPath")
Check ($iDownload -ge 0 -and $iStop -gt $iDownload -and $iInit -gt $iStop -and $iCopy -gt $iInit) "the service is stopped after the download and before the config dir is moved aside or locked"

function New-LabelDescriptor([byte]$AceFlags, [uint32]$Rid) {
    $sid = [byte[]](1, 1, 0, 0, 0, 0, 0, 16) + [BitConverter]::GetBytes($Rid)
    $ace = [byte[]](0x11, $AceFlags) + [BitConverter]::GetBytes([uint16](8 + $sid.Length)) + [BitConverter]::GetBytes([uint32]1) + $sid
    $acl = [byte[]](2, 0) + [BitConverter]::GetBytes([uint16](8 + $ace.Length)) + [byte[]](1, 0, 0, 0) + $ace
    return [byte[]](1, 0) + [BitConverter]::GetBytes([uint16](0x8000 -bor 0x10)) + [BitConverter]::GetBytes([uint32]0) + [BitConverter]::GetBytes([uint32]0) + [BitConverter]::GetBytes([uint32]20) + [BitConverter]::GetBytes([uint32]0) + $acl
}
Check ([PatchMonAcl]::LabelIsHigh((New-LabelDescriptor 0 0x3000))) "an explicit High label is recognised"
Check ([PatchMonAcl]::LabelIsHigh((New-LabelDescriptor 0 0x4000))) "an explicit System label is recognised"
Check (-not [PatchMonAcl]::LabelIsHigh((New-LabelDescriptor 0 0x2000))) "a Medium label is not enough"
Check (-not [PatchMonAcl]::LabelIsHigh((New-LabelDescriptor 0x10 0x3000))) "an inherited High label does not count"
Check (-not [PatchMonAcl]::LabelIsHigh((New-LabelDescriptor 0x08 0x3000))) "an inherit-only High label does not count"

function Test-IsLink { param([string]$Path) return [bool]([System.IO.File]::GetAttributes($Path) -band [System.IO.FileAttributes]::ReparsePoint) }
$script:calls = [System.Collections.Generic.List[string]]::new()
$script:owners = @{}
$script:unlabelled = @{}
function Get-PathState { param([string]$Path)
    try { $a = [System.IO.File]::GetAttributes($Path) } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] { return $null }
    if ($a -band [System.IO.FileAttributes]::ReparsePoint) { return "reparse" }
    if (-not ($a -band [System.IO.FileAttributes]::Directory)) { return "file" }
    if ($script:owners.ContainsKey($Path)) { return $script:owners[$Path] }
    return "S-1-5-32-544"
}
function Test-HasAgentLabel { param([string]$Path) return -not $script:unlabelled.ContainsKey($Path) }
function Set-PathSecurity { param([string]$Path, [string]$Sddl, [switch]$RequirePrivilegedOwner)
    if (Test-IsLink -Path $Path) { throw "Set-PathSecurity was given a link: $Path" }
    $script:calls.Add("lock $Path $Sddl owner=$([bool]$RequirePrivilegedOwner)") }
function Protect-PathEntry { param([string]$Path)
    if (Test-IsLink -Path $Path) { return "reparse" }
    if ($script:owners.ContainsKey($Path) -and $PrivilegedSids -notcontains $script:owners[$Path]) { return "foreign" }
    $isDir = [bool]([System.IO.File]::GetAttributes($Path) -band [System.IO.FileAttributes]::Directory)
    $sddl = if ($isDir) { $PrivateDirSddl } else { $PrivateFileSddl }
    $script:calls.Add("lock $Path $sddl")
    if ($isDir) { return "dir" } else { return "file" } }
function New-SecureDirectory { param([string]$Path, [string]$Sddl)
    [void][System.IO.Directory]::CreateDirectory($Path); $script:calls.Add("create $Path $Sddl") }
function Remove-TreeIfPrivate { param([string]$Path) $script:calls.Add("remove $Path"); return $Path -notlike "*user*" }
function Write-Warning { param([string]$Message) $script:calls.Add("warn $Message") }

$root = Join-Path ([System.IO.Path]::GetTempPath()) ("pm-" + [guid]::NewGuid().ToString("N"))
[void][System.IO.Directory]::CreateDirectory($root)
$cfg = Join-Path $root "PatchMon"
$victim = Join-Path $root "victim"
[void][System.IO.Directory]::CreateDirectory($victim)
Set-Content -LiteralPath (Join-Path $victim "system.dll") -Value "x"

$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $true
Check ($null -eq $aside -and $calls[-1] -eq "create $cfg $DataDirSddl") "absent dir is created with the labelled SDDL"

Set-Content -LiteralPath (Join-Path $cfg "config.yml") -Value "planted"
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $false
Check ($aside -like "$cfg.untrusted-*" -and (Test-Path (Join-Path $aside "config.yml")) -and -not (Test-Path (Join-Path $cfg "config.yml"))) "first install moves an existing dir aside and starts empty"
Check ($calls -contains "create $cfg $DataDirSddl" -and -not ($calls -match "^lock")) "first install never re-owns what it found"
Remove-Item -Recurse -Force $cfg

New-Item -ItemType SymbolicLink -Path $cfg -Target $victim | Out-Null
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false -HaveCredentials $true
Check ((Test-IsLink -Path $aside) -and (Test-Path (Join-Path $victim "system.dll")) -and -not (Test-IsLink -Path $cfg)) "a link in place of the config dir is moved aside, its target untouched"
Check (-not ($calls -match "victim")) "nothing was done to the link's target"
[System.IO.File]::Delete($aside)
Remove-Item -Recurse -Force $cfg

[void][System.IO.Directory]::CreateDirectory($cfg)
$script:owners[$cfg] = "S-1-5-21-1-2-3-1001"
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false -HaveCredentials $true
Check ($aside -like "$cfg.untrusted-*" -and $calls -contains "create $cfg $DataDirSddl") "a user-owned config dir is moved aside on upgrade"
$script:owners.Clear()

Set-Content -LiteralPath (Join-Path $cfg "config.yml") -Value "old"
Set-Content -LiteralPath (Join-Path $cfg "credentials.yml") -Value "old"
$script:unlabelled[$cfg] = $true
$calls.Clear()
$threw = $null
try { Initialize-ConfigDir -Path $cfg -FirstInstall $false -HaveCredentials $false | Out-Null } catch { $threw = $_.Exception.Message }
Check ($threw -like "*no API credentials*" -and (Test-Path (Join-Path $cfg "credentials.yml")) -and $calls.Count -eq 0) "an unlabelled config dir is left untouched and the install stops when this run has no credentials"
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false -HaveCredentials $true
Check ($aside -like "$cfg.untrusted-*" -and (Test-Path (Join-Path $aside "credentials.yml")) -and -not (Test-Path (Join-Path $cfg "config.yml")) -and -not (Test-Path (Join-Path $cfg "credentials.yml"))) "an unlabelled config dir is moved aside on upgrade and nothing is carried over"
Check ($calls -contains "create $cfg $DataDirSddl" -and -not ($calls -match "^lock")) "an unlabelled config dir is rebuilt, not re-permissioned"
$script:unlabelled.Clear()

Set-Content -LiteralPath (Join-Path $cfg "x") -Value "x"
$realMove = ${function:Move-PathNoFollow}
function Move-PathNoFollow { param([string]$Path, [string]$Destination) throw [System.IO.IOException]::new("The process cannot access the file because it is being used by another process.") }
$threw = $null
try { Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $true | Out-Null } catch { $threw = $_.Exception.Message }
Check ($threw -like "Could not move $cfg aside*being used by another process*another local account*" -and (Test-Path (Join-Path $cfg "x"))) "a failed move aside names the likely cause and leaves the directory"
${function:Move-PathNoFollow} = $realMove
Remove-Item -LiteralPath (Join-Path $cfg "x")
$stubCreate = ${function:New-SecureDirectory}
function New-SecureDirectory { param([string]$Path, [string]$Sddl) throw [System.IO.IOException]::new("Cannot create a file when that file already exists.") }
$threw = $null
try { Initialize-ConfigDir -Path (Join-Path $root "absent") -FirstInstall $true -HaveCredentials $true | Out-Null } catch { $threw = $_.Exception.Message }
Check ($threw -like "*already exists*something recreated it*") "a failed create names the likely cause"
${function:New-SecureDirectory} = $stubCreate

foreach ($d in @("logs", "logs/deep", "keys", "update", "winget-tmp", "keys.untrusted-1", "planted", "logs/planted2")) { [void][System.IO.Directory]::CreateDirectory((Join-Path $cfg $d)) }
Set-Content -LiteralPath (Join-Path $cfg "config.yml") -Value "x"
Set-Content -LiteralPath (Join-Path $cfg "logs/deep/a.log") -Value "x"
Set-Content -LiteralPath (Join-Path $cfg "planted/inside") -Value "x"
Set-Content -LiteralPath (Join-Path $cfg "user.yml") -Value "x"
New-Item -ItemType SymbolicLink -Path (Join-Path $cfg "linked") -Target $victim | Out-Null
New-Item -ItemType SymbolicLink -Path (Join-Path $cfg "logs/inner") -Target $victim | Out-Null
foreach ($p in @("planted", "user.yml", "logs/planted2")) { $script:owners[(Join-Path $cfg $p)] = "S-1-5-21-1-2-3-1001" }
$calls.Clear()
$aside = Initialize-ConfigDir -Path $cfg -FirstInstall $false -HaveCredentials $false
Check ($null -eq $aside -and $calls[0] -eq "lock $cfg $DataDirSddl owner=True") "an upgrade locks the trusted, labelled config dir first, requiring a privileged owner on the handle"
Check ($calls -contains "lock $(Join-Path $cfg 'config.yml') $PrivateFileSddl" -and $calls -contains "lock $(Join-Path $cfg 'logs') $PrivateDirSddl" -and $calls -contains "lock $(Join-Path $cfg 'logs/deep/a.log') $PrivateFileSddl") "an upgrade locks the other entries recursively"
Check (-not ($calls -match "lock .*(keys|update|winget-tmp|untrusted|linked|inner|victim|planted|user\.yml)")) "agent dirs, leftovers, links, link targets and user-owned entries are not locked"
Check ((@($calls -match "^warn Left .*linked") + @($calls -match "^warn Left .*inner")).Count -eq 2) "links are reported, not followed"
$lockLogs = $calls.IndexOf("lock $(Join-Path $cfg 'logs') $PrivateDirSddl")
$lockDeep = $calls.IndexOf("lock $(Join-Path $cfg 'logs/deep') $PrivateDirSddl")
Check ($lockLogs -ge 0 -and $lockDeep -gt $lockLogs) "a directory is locked before its entries are listed"
$movedNames = @([System.IO.Directory]::GetFileSystemEntries($cfg, "*.untrusted-*") | ForEach-Object { [System.IO.Path]::GetFileName($_) })
Check (-not (Test-Path (Join-Path $cfg "planted")) -and -not (Test-Path (Join-Path $cfg "user.yml")) -and -not (Test-Path (Join-Path $cfg "logs/planted2")) -and @($movedNames -like "planted.untrusted-*").Count -eq 1 -and @($movedNames -like "user.yml.untrusted-*").Count -eq 1 -and @($movedNames -like "planted2.untrusted-*").Count -eq 1) "user-owned entries are moved aside to the top of the config dir, not re-owned"
$plantedAside = Join-Path $cfg ($movedNames -like "planted.untrusted-*")[0]
Check ((Test-Path (Join-Path $plantedAside "inside")) -and -not ($calls -match "inside")) "a user-owned directory is moved whole and not entered"
$script:owners.Clear()

$keep = "$cfg.untrusted-keep"
[void][System.IO.Directory]::CreateDirectory($keep)
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-old")
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-user")
$calls.Clear()
Remove-UntrustedLeftovers -Path $cfg -Keep $keep
Check (-not ($calls -contains "remove $keep") -and $calls -contains "remove $cfg.untrusted-old" -and $calls -contains "remove $(Join-Path $cfg 'keys.untrusted-1')") "leftovers from earlier runs are removed, this run's is kept"
Check ((@($calls -match "^warn Left .*untrusted-user")).Count -eq 1) "a leftover that cannot be deleted safely is reported"

if ($Remover) {
    $stubState = ${function:Get-PathState}
    $rdefs = Get-ScriptDefinitions $Remover @("PatchMonAclSource", "PrivilegedSids")
    foreach ($b in $rdefs.Blocks) { . $b }
    ${function:Get-PathState} = $stubState
    $rtext = $rdefs.Text
    Check ($rdefs.Errors -eq 0) "the uninstaller parses"
    Check (-not ($rtext -match "Remove-Item[^\r\n]*-Recurse[^\r\n]*\`$ConfigPath")) "the uninstaller has no recursive Remove-Item of the config dir"
    $script:out = [System.Collections.Generic.List[string]]::new()
    function Write-Info { param([string]$Message) $script:out.Add("info $Message") }
    function Write-Success { param([string]$Message) $script:out.Add("ok $Message") }
    function Write-Warn { param([string]$Message) $script:out.Add("warn $Message") }
    function Write-Host { param([string]$Object) $script:out.Add("host $Object") }
    $script:removeResult = @{}
    function Remove-TreeNoFollow { param([string]$Path, [System.Collections.Generic.List[string]]$Left)
        $script:out.Add("remove $Path")
        if ($script:removeResult.ContainsKey($Path)) { foreach ($l in $script:removeResult[$Path]) { $Left.Add($l) }; return $false }
        return $true }
    $rcfg = Join-Path $root "R"
    $script:out.Clear(); Remove-ConfigDir -Path $rcfg
    Check ($script:out -contains "info Configuration directory not found" -and -not ($script:out -match "^remove")) "an absent config dir is reported"
    New-Item -ItemType SymbolicLink -Path $rcfg -Target $victim | Out-Null
    $script:out.Clear(); Remove-ConfigDir -Path $rcfg
    Check ($script:out -contains "remove $rcfg" -and @($script:out -match "^ok Removed .*link").Count -eq 1) "a linked config dir is removed as a link through the no-follow helper"
    [System.IO.File]::Delete($rcfg)
    [void][System.IO.Directory]::CreateDirectory($rcfg)
    $script:owners[$rcfg] = "S-1-5-21-1-2-3-1001"
    $script:out.Clear(); Remove-ConfigDir -Path $rcfg
    Check (-not ($script:out -match "^remove") -and @($script:out -match "^warn Left .*do not own it").Count -eq 1) "a user-owned config dir is reported, not deleted"
    $script:owners.Clear()
    $script:removeResult[$rcfg] = @("$rcfg\keys.untrusted-1", $rcfg)
    $script:out.Clear(); Remove-ConfigDir -Path $rcfg
    Check ($script:out -contains "remove $rcfg" -and $script:out -contains "host    $rcfg\keys.untrusted-1" -and @($script:out -match "^warn Some of").Count -eq 1) "what could not be deleted safely is listed"
    $script:removeResult.Clear()
    $script:out.Clear(); Remove-ConfigDir -Path $rcfg
    Check ($script:out -contains "ok Configuration directory removed") "a private config dir is removed"
    Check ((Test-ConfigDirTrusted -Path $rcfg) -and -not (Test-ConfigDirTrusted -Path (Join-Path $root "nope"))) "log and backup cleanup runs only in a privileged-owned real directory"

    $iSrc = $text.IndexOf("`$PatchMonAclSource = @'"); $rSrc = $rtext.IndexOf("`$PatchMonAclSource = @'")
    $iEnd = $text.IndexOf("'@", $iSrc); $rEnd = $rtext.IndexOf("'@", $rSrc)
    Check ($iSrc -ge 0 -and $rSrc -ge 0 -and $text.Substring($iSrc, $iEnd - $iSrc) -ceq $rtext.Substring($rSrc, $rEnd - $rSrc)) "installer and uninstaller carry the same C# helper"
}

Remove-Item -Recurse -Force $root
"failures: $fail"
if ($fail) { exit 1 }
