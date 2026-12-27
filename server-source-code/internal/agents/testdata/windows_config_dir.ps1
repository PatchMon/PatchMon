param([string]$Installer, [string]$Remover)
$ErrorActionPreference = "Stop"

function Get-ScriptDefinitions([string]$Path, [string[]]$Variables) {
    $tokens = $null; $errors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$errors)
    $blocks = [System.Collections.Generic.List[scriptblock]]::new()
    $functions = @{}
    foreach ($a in $ast.EndBlock.Statements) {
        if ($a -is [System.Management.Automation.Language.AssignmentStatementAst] -and $a.Left.VariablePath.UserPath -in $Variables) {
            $blocks.Add([scriptblock]::Create($a.Extent.Text))
        }
    }
    foreach ($f in $ast.FindAll({ $args[0] -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) {
        $blocks.Add([scriptblock]::Create($f.Extent.Text))
        $functions[$f.Name] = $f
    }
    return @{ Text = $ast.Extent.Text; Errors = $errors.Count; Blocks = $blocks; Functions = $functions }
}

function Set-Stub([hashtable]$Defs, [string]$Name, [scriptblock]$Body) {
    $f = $Defs.Functions[$Name]
    if (-not $f) { throw "the script defines no $Name to stub" }
    $param = if ($f.Body.ParamBlock) { $f.Body.ParamBlock.Extent.Text } else { "" }
    Set-Item -Path "function:script:$Name" -Value ([scriptblock]::Create("$param`n$($Body.ToString())"))
}

function Set-AclStub([hashtable]$Defs, [string]$Name, [scriptblock]$Body) {
    $f = $Defs.Functions[$Name]
    if (-not $f -or $f.Body.EndBlock.Statements.Count -ne 1 -or $f.Body.EndBlock.Extent.Text -notmatch '\[PatchMonAcl\]::') { throw "$Name is not a one-line wrapper around the C# helper, so it must not be stubbed" }
    Set-Stub $Defs $Name $Body
}

$fail = 0
function Check([bool]$ok, [string]$what) { if ($ok) { "PASS $what" } else { "FAIL $what"; $script:fail++ } }

$defs = Get-ScriptDefinitions $Installer @("PrivateDirSddl","DataDirSddl","PrivateFileSddl","PrivilegedSids","AgentDirs","PatchMonAclSource","UnlabelledVerdict","MovedThisRun")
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
$getPathStateStub = {
    try { $a = [System.IO.File]::GetAttributes($Path) } catch [System.IO.FileNotFoundException], [System.IO.DirectoryNotFoundException] { return $null }
    if ($a -band [System.IO.FileAttributes]::ReparsePoint) { return "reparse" }
    if (-not ($a -band [System.IO.FileAttributes]::Directory)) { return "file" }
    if ($script:owners.ContainsKey($Path)) { return $script:owners[$Path] }
    return "S-1-5-32-544"
}
Set-AclStub $defs Get-PathState $getPathStateStub
Set-AclStub $defs Test-HasAgentLabel { return -not $script:unlabelled.ContainsKey($Path) }
Set-AclStub $defs Set-PathSecurity {
    if (Test-IsLink -Path $Path) { throw "Set-PathSecurity was given a link: $Path" }
    $script:calls.Add("lock $Path $Sddl owner=$([bool]$RequirePrivilegedOwner)") }
Set-AclStub $defs Protect-PathEntry {
    if (Test-IsLink -Path $Path) { return "reparse" }
    if ($script:owners.ContainsKey($Path) -and $PrivilegedSids -notcontains $script:owners[$Path]) { return "foreign" }
    $isDir = [bool]([System.IO.File]::GetAttributes($Path) -band [System.IO.FileAttributes]::Directory)
    $sddl = if ($isDir) { $PrivateDirSddl } else { $PrivateFileSddl }
    $script:calls.Add("lock $Path $sddl")
    if ($isDir) { return "dir" } else { return "file" } }
Set-AclStub $defs New-SecureDirectory {
    [void][System.IO.Directory]::CreateDirectory($Path); $script:calls.Add("create $Path $Sddl") }
Set-AclStub $defs Remove-TreeIfPrivate { $script:calls.Add("remove $Path"); return $Path -notlike "*user*" }
Set-AclStub $defs Test-PrivilegedOwner {
    if ($script:owners.ContainsKey($Path)) { return $PrivilegedSids -contains $script:owners[$Path] }
    return $true }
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

foreach ($code in 5, 32) {
    Set-AclStub $defs Get-PathState ([scriptblock]::Create("throw [System.ComponentModel.Win32Exception]::new($code, `$Path)"))
    try { Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $true | Out-Null; $why = "no error" } catch { $why = Get-ConfigDirFailure -ErrorRecord $_ -Path $cfg }
    $how = $why -like "*denies access to SYSTEM and Administrators*takeown /F `"$cfg`" /A`n*icacls `"$cfg`" /reset /L`n*ren `"$cfg`" PatchMon.old*another free name*"
    Check ($why -like "Windows error $code at $cfg.*" -and $how -eq ($code -eq 5) -and $why -cnotmatch " /[RT]\b|-Recurse") "error $code is named, and only a denied folder comes with the way to move it (got: $why)"
    Check ($why -notmatch "link") "a folder is not called a link"
}
Remove-Item -Recurse -Force $cfg
New-Item -ItemType SymbolicLink -Path $cfg -Target $victim | Out-Null
Set-AclStub $defs Get-PathState { throw [System.ComponentModel.Win32Exception]::new(5, $Path) }
try { Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $true | Out-Null; $why = "no error" } catch { $why = Get-ConfigDirFailure -ErrorRecord $_ -Path $cfg }
Check ($why -like "Windows error 5 at $cfg.*It is a link*move the link out of the way, not the folder it points to*takeown /F `"$cfg`" /A`n*icacls `"$cfg`" /reset /L`n*ren `"$cfg`" PatchMon.old*another free name*" -and $why -cnotmatch " /[RT]\b|-Recurse") "a link that denies access is named as one, with commands for the link itself (got: $why)"
[System.IO.File]::Delete($cfg)
Check (-not (Test-IsLinkEntry -Path $cfg) -and -not (Test-IsLinkEntry -Path $victim)) "a missing entry and a folder are not links"
[void][System.IO.Directory]::CreateDirectory($cfg)
Set-AclStub $defs Get-PathState $getPathStateStub
try { throw "Could not move it aside" } catch { $why = Get-ConfigDirFailure -ErrorRecord $_ -Path $cfg }
Check ($why -eq "Could not move it aside") "other errors keep their text"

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
Set-Stub $defs Move-PathNoFollow { throw [System.IO.IOException]::new("The process cannot access the file because it is being used by another process.") }
$threw = $null
try { Initialize-ConfigDir -Path $cfg -FirstInstall $true -HaveCredentials $true | Out-Null } catch { $threw = $_.Exception.Message }
Check ($threw -like "Could not move $cfg aside*being used by another process*another local account*" -and (Test-Path (Join-Path $cfg "x"))) "a failed move aside names the likely cause and leaves the directory"
${function:Move-PathNoFollow} = $realMove
Remove-Item -LiteralPath (Join-Path $cfg "x")
$stubCreate = ${function:New-SecureDirectory}
Set-AclStub $defs New-SecureDirectory { throw [System.IO.IOException]::new("Cannot create a file when that file already exists.") }
$threw = $null
try { Initialize-ConfigDir -Path (Join-Path $root "absent") -FirstInstall $true -HaveCredentials $true | Out-Null } catch { $threw = $_.Exception.Message }
Check ($threw -like "*already exists*something recreated it*") "a failed create names the likely cause"
${function:New-SecureDirectory} = $stubCreate

foreach ($d in @("logs", "logs/deep", "keys", "update", "winget-tmp", "baseline-tmp", "keys.untrusted-1", "planted", "logs/planted2")) { [void][System.IO.Directory]::CreateDirectory((Join-Path $cfg $d)) }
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
Check (-not ($calls -match "lock .*(keys|update|winget-tmp|baseline-tmp|untrusted|linked|inner|victim|planted|user\.yml)")) "agent dirs, leftovers, links, link targets and user-owned entries are not locked"
Check ((@($calls -match "^warn Left .*linked") + @($calls -match "^warn Left .*inner")).Count -eq 2) "links are reported, not followed"
$lockLogs = $calls.IndexOf("lock $(Join-Path $cfg 'logs') $PrivateDirSddl")
$lockDeep = $calls.IndexOf("lock $(Join-Path $cfg 'logs/deep') $PrivateDirSddl")
Check ($lockLogs -ge 0 -and $lockDeep -gt $lockLogs) "a directory is locked before its entries are listed"
$movedNames = @([System.IO.Directory]::GetFileSystemEntries($cfg, "*.untrusted-*") | ForEach-Object { [System.IO.Path]::GetFileName($_) })
Check (-not (Test-Path (Join-Path $cfg "planted")) -and -not (Test-Path (Join-Path $cfg "user.yml")) -and -not (Test-Path (Join-Path $cfg "logs/planted2")) -and @($movedNames -like "planted.untrusted-*").Count -eq 1 -and @($movedNames -like "user.yml.untrusted-*").Count -eq 1 -and @($movedNames -like "planted2.untrusted-*").Count -eq 1) "user-owned entries are moved aside to the top of the config dir, not re-owned"
$plantedAside = Join-Path $cfg ($movedNames -like "planted.untrusted-*")[0]
Check ((Test-Path (Join-Path $plantedAside "inside")) -and -not ($calls -match "inside")) "a user-owned directory is moved whole and not entered"
$script:owners.Clear()
Check ($MovedThisRun.Count -eq 3) "entries moved aside in this run are recorded"

$keep = "$cfg.untrusted-keep"
[void][System.IO.Directory]::CreateDirectory($keep)
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-old")
[void][System.IO.Directory]::CreateDirectory("$cfg.untrusted-user")
$foreignLeftover = Join-Path $cfg "old.yml.untrusted-2"
Set-Content -LiteralPath $foreignLeftover -Value "x"
$script:owners[$foreignLeftover] = "S-1-5-21-1-2-3-1001"
$calls.Clear()
Remove-UntrustedLeftovers -Path $cfg -Keep $keep
Check (-not ($calls -contains "remove $keep") -and $calls -contains "remove $cfg.untrusted-old" -and $calls -contains "remove $(Join-Path $cfg 'keys.untrusted-1')") "leftovers from earlier runs are removed, this run's is kept"
Check ((@($calls -match "^warn Left .*untrusted-user")).Count -eq 1) "a leftover that cannot be deleted safely is reported"
Check (-not ($calls | Where-Object { $c = $_; @($MovedThisRun | Where-Object { $c -like "*$_*" }).Count -gt 0 })) "entries moved aside in this run are neither removed nor reported as left by an earlier install"
Check (-not ($calls -contains "remove $foreignLeftover") -and @($calls -match "^warn Left .*old\.yml\.untrusted-2.*do not own it").Count -eq 1 -and (Test-Path -LiteralPath $foreignLeftover)) "a leftover file SYSTEM or Administrators do not own is reported, not deleted"
$script:owners.Clear()

$pdir = Join-Path $root "policy"
[void][System.IO.Directory]::CreateDirectory($pdir)
$pcfg = Join-Path $pdir "PatchMon"
function Get-PolicyWarning([string]$MovedAside) { $calls.Clear(); Show-LostPolicyWarning -Path $pcfg -MovedAside $MovedAside; return ($calls -match "^warn") -join "`n" }
function Reset-PolicyDirs { Remove-Item -Recurse -Force $pdir; [void][System.IO.Directory]::CreateDirectory($pcfg); $script:owners.Clear(); $script:unlabelled.Clear() }
Reset-PolicyDirs
Check ((Get-PolicyWarning "") -eq "") "no policy.yaml before or after gives no warning"
Set-Content -LiteralPath (Join-Path $pcfg "policy.yaml") -Value "mode: report-only"
$script:unlabelled[$pcfg] = $true
$aside = Initialize-ConfigDir -Path $pcfg -FirstInstall $false -HaveCredentials $true
$script:unlabelled.Clear()
$old = Join-Path $aside "policy.yaml"
$why = Get-PolicyWarning $aside
Check ($why -like "*no policy.yaml now*$old*patch runs and reboots*Read the old file*another account may have changed it*copy it*$pcfg\policy.yaml*") "a policy.yaml that was moved aside is named, with what it means (got: $why)"
Check ((Test-Path -LiteralPath $old) -and -not (Test-Path -LiteralPath (Join-Path $pcfg "policy.yaml"))) "the old policy.yaml is not put back"
$calls.Clear(); Remove-UntrustedLeftovers -Path $pcfg -Keep ""
Check (-not ($calls -match "^remove") -and (Get-PolicyWarning "") -like "*$old*") "the next install keeps the only policy.yaml and warns again"
Set-Content -LiteralPath (Join-Path $pcfg "policy.yaml") -Value "mode: full"
$calls.Clear(); Remove-UntrustedLeftovers -Path $pcfg -Keep ""
Check ($calls -contains "remove $aside" -and (Get-PolicyWarning "") -eq "") "with a policy.yaml in place the old folder goes and nothing is warned about"

Reset-PolicyDirs
Set-Content -LiteralPath (Join-Path $pcfg "policy.yaml") -Value "x"
$script:owners[(Join-Path $pcfg "policy.yaml")] = "S-1-5-21-1-2-3-1001"
Set-AclStub $defs Protect-PathEntry { if ($script:owners.ContainsKey($Path)) { return "foreign" }; return "file" }
$aside = Initialize-ConfigDir -Path $pcfg -FirstInstall $false -HaveCredentials $true
Check ($null -eq $aside -and (Get-PolicyWarning "") -like "*no policy.yaml now*policy.yaml.untrusted-*") "a policy.yaml of another account that was moved aside inside the folder is named"

Reset-PolicyDirs
$foreign = "$pcfg.untrusted-planted"
[void][System.IO.Directory]::CreateDirectory($foreign)
Set-Content -LiteralPath (Join-Path $foreign "policy.yaml") -Value "mode: full"
$script:owners[$foreign] = "S-1-5-21-1-2-3-1001"
Check ((Get-PolicyWarning "") -eq "") "a folder another account made is never offered as an old policy"
$why = Get-PolicyWarning $foreign
Check ($why -like "*did not look for an old one in $foreign*" -and $why -notlike "*$(Join-Path $foreign 'policy.yaml')*") "a moved folder of another account is not looked into, and the warning says so"
$link = "$pcfg.untrusted-link"
New-Item -ItemType SymbolicLink -Path $link -Target $victim | Out-Null
Set-Content -LiteralPath (Join-Path $victim "policy.yaml") -Value "x"
Check ((Get-PolicyWarning "") -eq "" -and (Get-PolicyWarning $link) -like "*did not look for an old one in $link*") "a link is not followed to look for a policy.yaml"
[System.IO.File]::Delete($link)
Remove-Item -LiteralPath (Join-Path $victim "policy.yaml")
$script:owners.Clear()
$iDone = $text.LastIndexOf("Your system is now being monitored"); $iElse = $text.IndexOf("} else {", $iDone); $iExit = $text.LastIndexOf("exit 1")
Check ($text.IndexOf("Show-LostPolicyWarning -Path `$ConfigPath", $iDone) -lt $iElse -and $text.LastIndexOf("Show-LostPolicyWarning -Path `$ConfigPath") -gt $iElse -and $text.LastIndexOf("Show-LostPolicyWarning -Path `$ConfigPath") -lt $iExit) "the warning comes last, after success and after a service that did not start"

if ($Remover) {
    $rdefs = Get-ScriptDefinitions $Remover @("PatchMonAclSource", "PrivilegedSids")
    foreach ($b in $rdefs.Blocks) { . $b }
    Set-AclStub $rdefs Get-PathState $getPathStateStub
    $rtext = $rdefs.Text
    Check ($rdefs.Errors -eq 0) "the uninstaller parses"
    Check (-not ($rtext -match "Remove-Item[^\r\n]*-Recurse[^\r\n]*\`$ConfigPath")) "the uninstaller has no recursive Remove-Item of the config dir"
    $script:out = [System.Collections.Generic.List[string]]::new()
    Set-Stub $rdefs Write-Info { $script:out.Add("info $Message") }
    Set-Stub $rdefs Write-Success { $script:out.Add("ok $Message") }
    Set-Stub $rdefs Write-Warn { $script:out.Add("warn $Message") }
    function Write-Host { param([string]$Object) $script:out.Add("host $Object") }
    $script:removeResult = @{}
    Set-AclStub $rdefs Remove-TreeNoFollow {
        $script:out.Add("remove $Path")
        if ($script:removeResult.ContainsKey($Path)) { foreach ($l in $script:removeResult[$Path]) { $Left.Add($l) }; return $false }
        return $true }
    function Invoke-RemoveConfigDir([string]$Path) {
        $script:out.Clear()
        try { return Remove-ConfigDir -Path $Path } catch { return "threw: $($_.Exception.Message)" }
    }
    $rcfg = Join-Path $root "R"
    $r = Invoke-RemoveConfigDir $rcfg
    Check ($r -eq "Not found" -and $script:out -contains "info Configuration directory not found" -and -not ($script:out -match "^remove")) "an absent config dir is reported"
    New-Item -ItemType SymbolicLink -Path $rcfg -Target $victim | Out-Null
    $r = Invoke-RemoveConfigDir $rcfg
    Check ($r -like "Not the agent's directory:*" -and $script:out -contains "remove $rcfg" -and @($script:out -match "^ok Removed .*link").Count -eq 1) "a linked config dir is removed as a link through the no-follow helper, with an empty list for what is left"
    [System.IO.File]::Delete($rcfg)
    [void][System.IO.Directory]::CreateDirectory($rcfg)
    $script:owners[$rcfg] = "S-1-5-21-1-2-3-1001"
    $r = Invoke-RemoveConfigDir $rcfg
    Check ($r -like "Left in place:*do not own*" -and -not ($script:out -match "^remove") -and @($script:out -match "^warn Left .*do not own it").Count -eq 1) "a user-owned config dir is reported, not deleted"
    $script:owners.Clear()
    $script:removeResult[$rcfg] = @("$rcfg\keys.untrusted-1", $rcfg)
    $r = Invoke-RemoveConfigDir $rcfg
    Check ($r -like "Partly removed: 2 item(s)*" -and $script:out -contains "remove $rcfg" -and $script:out -contains "host    $rcfg\keys.untrusted-1" -and @($script:out -match "^warn Some of").Count -eq 1) "what could not be deleted safely is listed and the result says so"
    $script:removeResult.Clear()
    $r = Invoke-RemoveConfigDir $rcfg
    Check ($r -eq "Removed" -and $script:out -contains "ok Configuration directory removed") "a private config dir is removed through Remove-TreeNoFollow with an empty list for what is left (got: $r)"
    Check (-not ($rtext -match 'Configuration files: Removed"') -and -not ($rtext -match 'Log files: Removed"') -and $rtext -match 'Configuration files: \$configResult' -and $rtext -match 'Log files: \$logsResult') "the uninstaller summary reports what happened, not a fixed Removed"
    Check ((Test-ConfigDirTrusted -Path $rcfg) -and -not (Test-ConfigDirTrusted -Path (Join-Path $root "nope"))) "log and backup cleanup runs only in a privileged-owned real directory"

    $summaryFns = @("Remove-ConfigAndLogs", "Invoke-ConfigRemoval", "Remove-AgentService", "Remove-AgentBinaries", "Remove-FromMachinePath", "Get-MachinePath", "Set-MachinePath")
    $missing = @($summaryFns | Where-Object { -not $rdefs.Functions.ContainsKey($_) })
    Check ($missing.Count -eq 0) "the uninstaller derives its summary from functions the harness can drive (missing: $($missing -join ', '))"
    if ($missing.Count -eq 0) {
        Check ($rtext -match 'Windows Service: \$serviceResult' -and $rtext -match 'System PATH: \$pathResult' -and $rtext -match 'Agent binaries: \$binaryResult') "the service, PATH and binary summary lines print what happened"
        $script:keep = @{}
        $script:treeThrows = $null
        Set-AclStub $rdefs Remove-TreeNoFollow {
            $script:out.Add("remove $Path")
            if ($script:treeThrows) { throw [System.UnauthorizedAccessException]::new($script:treeThrows) }
            $all = $true
            foreach ($e in @([System.IO.Directory]::GetFileSystemEntries($Path))) {
                if ($script:keep.ContainsKey([System.IO.Path]::GetFileName($e))) { $Left.Add($e); $all = $false } else { [System.IO.File]::Delete($e) }
            }
            if ($all) { [System.IO.Directory]::Delete($Path) } else { $Left.Add($Path) }
            return $all }
        $script:locked = @{}
        function Remove-Item {
            param([string]$LiteralPath, [switch]$Force)
            if ($script:locked.ContainsKey([System.IO.Path]::GetFileName($LiteralPath))) { throw [System.IO.IOException]::new("The process cannot access the file because it is being used by another process.") }
            [System.IO.File]::Delete($LiteralPath)
        }
        function Start-Sleep { }
        $slog = Join-Path $rcfg "patchmon-agent.log"
        $sold1 = Join-Path $rcfg "patchmon-agent.log.old.1"
        $sold2 = Join-Path $rcfg "patchmon-agent.log.old.2"
        function Reset-SummaryCase {
            if (Test-Path -LiteralPath $rcfg) { [System.IO.Directory]::Delete($rcfg, $true) }
            [void][System.IO.Directory]::CreateDirectory($rcfg)
            foreach ($n in @("config.yml", "user.yml", "patchmon-agent.log", "patchmon-agent.log.old.1", "patchmon-agent.log.old.2")) { Set-Content -LiteralPath (Join-Path $rcfg $n) -Value "x" }
            $script:keep = @{}; $script:locked = @{}; $script:treeThrows = $null; $script:owners.Clear(); $script:out.Clear()
        }
        function Invoke-Summary([bool]$Config, [bool]$Logs, [bool]$HelperLoaded = $true) { return Remove-ConfigAndLogs -Path $rcfg -Config $Config -Logs $Logs -HelperLoaded $HelperLoaded }

        Reset-SummaryCase
        $script:treeThrows = "Access to the path is denied."
        try { $r = Invoke-Summary $true $false } catch { $r = @{ Config = "threw: $($_.Exception.Message)"; Logs = "" } }
        Check ($r.Config -eq "Left in place: Access to the path is denied." -and $r.Logs -like "Left in place: could not delete*$slog*") "a removal that throws reports the config dir left in place with the reason (got: $($r.Config) | $($r.Logs))"

        Reset-SummaryCase
        $r = Invoke-Summary $true $false
        Check ($r.Config -eq "Removed" -and $r.Logs -eq "Removed with the configuration directory") "-RemoveConfig alone reports the logs as removed with the directory (got: $($r.Logs))"

        Reset-SummaryCase
        $script:keep["user.yml"] = $true
        $r = Invoke-Summary $true $true
        Check ($r.Config -like "Partly removed:*" -and $r.Logs -eq "Removed with the configuration directory") "a partly removed trusted dir reports the logs the tree removal deleted (got: $($r.Logs))"

        Reset-SummaryCase
        $script:keep["user.yml"] = $true; $script:keep["patchmon-agent.log"] = $true
        $r = Invoke-Summary $true $false
        Check ($r.Logs -eq "Partly removed: could not delete $slog") "-RemoveConfig alone names a log the tree removal could not delete (got: $($r.Logs))"

        Reset-SummaryCase
        $script:locked["patchmon-agent.log"] = $true; $script:locked["patchmon-agent.log.old.1"] = $true
        $r = Invoke-Summary $false $true
        Check ($r.Config -eq "Preserved" -and $r.Logs -eq "Partly removed: could not delete $slog, $sold1" -and -not (Test-Path -LiteralPath $sold2)) "a locked log and a locked backup are both reported, neither overwrites the other (got: $($r.Logs))"

        Reset-SummaryCase
        $script:locked["patchmon-agent.log"] = $true; $script:locked["patchmon-agent.log.old.1"] = $true; $script:locked["patchmon-agent.log.old.2"] = $true
        $r = Invoke-Summary $false $true
        Check ($r.Logs -like "Left in place: could not delete*") "logs none of which could be deleted are left in place (got: $($r.Logs))"

        Reset-SummaryCase
        $r = Invoke-Summary $false $false
        Check ($r.Config -eq "Preserved" -and $r.Logs -eq "Preserved" -and (Test-Path -LiteralPath $slog)) "no flags preserves both"

        Reset-SummaryCase
        $script:owners[$rcfg] = "S-1-5-21-1-2-3-1001"
        $r = Invoke-Summary $false $true
        Check ($r.Logs -like "Left in place:*not a directory that only SYSTEM and Administrators own" -and (Test-Path -LiteralPath $slog)) "logs in a user-owned dir are left in place with the reason"
        [System.IO.Directory]::Delete($rcfg, $true)
        $r = Invoke-Summary $true $true
        Check ($r.Config -eq "Not found" -and $r.Logs -eq "Not found") "an absent config dir reports both as not found"
        $r = Invoke-Summary $true $true $false
        Check ($r.Config -eq "Not found" -and $r.Logs -eq "Not found") "an absent config dir is not left behind when the helper does not load (got: $($r.Config) | $($r.Logs))"
        Reset-SummaryCase
        $r = Invoke-Summary $true $true $false
        Check ((Test-LeftBehind @($r.Config)) -and (Test-LeftBehind @($r.Logs)) -and (Test-Path -LiteralPath $slog)) "a config dir is left in place when the helper does not load (got: $($r.Config) | $($r.Logs))"
        $script:owners.Clear()

        $serviceName = "PatchMonAgent"
        $script:svc = $null; $script:svcStuck = $false; $script:svcStopThrows = $false
        function Get-Service { param([string]$Name) return $script:svc }
        function Stop-Service { param([string]$Name, [switch]$Force) if ($script:svcStopThrows) { throw "Cannot stop service" }; $script:svc = [pscustomobject]@{ Status = "Stopped" } }
        function sc.exe { if ($args[0] -eq "delete" -and -not $script:svcStuck) { $script:svc = $null } }
        $r = Remove-AgentService
        Check ($r -eq "Not found") "a missing service is reported as not found"
        $script:svc = [pscustomobject]@{ Status = "Running" }
        $r = Remove-AgentService
        Check ($r -eq "Removed" -and $null -eq $script:svc) "a running service is stopped, deleted and reported removed"
        $script:svc = [pscustomobject]@{ Status = "Running" }; $script:svcStuck = $true
        $r = Remove-AgentService
        Check ($r -eq "Still present: PatchMonAgent was not deleted (status: Stopped)") "a service that survives deletion is reported still present (got: $r)"
        $script:svcStopThrows = $true; $script:svc = [pscustomobject]@{ Status = "Running" }
        $r = Remove-AgentService
        Check ($r -eq "Still present: Cannot stop service") "a service error is reported with the service still present (got: $r)"

        $idir = Join-Path $root "Program Files PatchMon"
        $script:machinePath = "C:\Windows;C:\Tools"
        Set-Stub $rdefs Get-MachinePath { return $script:machinePath }
        Set-Stub $rdefs Set-MachinePath { if ($script:pathSetThrows) { throw "Requested registry access is not allowed." }; if (-not $script:pathSetIgnored) { $script:machinePath = $Value } }
        $script:pathSetThrows = $false; $script:pathSetIgnored = $false
        $r = Remove-FromMachinePath -Dir $idir
        Check ($r -eq "Not found" -and $script:machinePath -eq "C:\Windows;C:\Tools") "PATH without the install dir is reported as not found"
        $script:machinePath = "C:\Windows;$idir\;C:\Tools"
        $r = Remove-FromMachinePath -Dir $idir
        Check ($r -eq "Removed" -and $script:machinePath -eq "C:\Windows;C:\Tools") "the install dir is removed from PATH, trailing separator included (got: $r, $($script:machinePath))"
        $script:machinePath = "C:\Windows;$idir"; $script:pathSetIgnored = $true
        $r = Remove-FromMachinePath -Dir $idir
        Check ($r -like "Still present:*") "a PATH write that did not take is reported still present"
        $script:pathSetIgnored = $false; $script:pathSetThrows = $true
        $r = Remove-FromMachinePath -Dir $idir
        Check ($r -eq "Still present: Requested registry access is not allowed.") "a PATH write that throws is reported with the reason (got: $r)"

        [void][System.IO.Directory]::CreateDirectory($idir)
        $r = Remove-AgentBinaries -Dir $idir
        Check ($r -eq "Not found") "no binaries is reported as not found"
        $exe = Join-Path $idir "patchmon-agent.exe"; $bak = Join-Path $idir "patchmon-agent.exe.backup.20261108"
        Set-Content -LiteralPath $exe -Value "x"; Set-Content -LiteralPath $bak -Value "x"
        $script:locked = @{ "patchmon-agent.exe.backup.20261108" = $true }
        $r = Remove-AgentBinaries -Dir $idir
        Check ($r -eq "Partly removed: could not delete $bak" -and -not (Test-Path -LiteralPath $exe)) "a backup binary that could not be deleted is reported, not ignored (got: $r)"
        Check ((Get-FinalResult -Result $r -StillThere (@(Get-AgentBinaries -Dir $idir).Count -gt 0)) -eq $r) "a backup binary that is still there at the end stays reported"
        $busy = $r
        $script:locked = @{}
        $r = Remove-AgentBinaries -Dir $idir
        Check ($r -eq "Removed" -and -not (Test-Path -LiteralPath $bak)) "binaries that were all deleted are reported removed"
        Check ((Get-FinalResult -Result $busy -StillThere (@(Get-AgentBinaries -Dir $idir).Count -gt 0)) -eq "Removed" -and (Get-FinalResult -Result "Not found" -StillThere $false) -eq "Not found") "a binary that was busy and is gone at the end counts as removed"
        $iService = $rtext.IndexOf('$serviceResult = Get-FinalResult'); $iBinary = $rtext.IndexOf('$binaryResult = Get-FinalResult')
        Check ($iService -gt $rtext.IndexOf('$removal = Remove-ConfigAndLogs') -and $iBinary -gt $iService -and $rtext.IndexOf('Windows Service: $serviceResult') -gt $iBinary) "the service and the binaries are looked at again before the summary"

        $done = "Removed", "Not found", "Preserved", "Removed with the configuration directory"
        Check (-not (Test-LeftBehind $done) -and -not (Test-LeftBehind @("Not the agent's directory: C:\x was a link", "Not present after an error: x"))) "a removal that left nothing behind succeeds"
        $unfinished = @("Still present: Cannot stop service", "Left in place: could not delete x", "Partly removed: 1 item(s)" | Where-Object { -not (Test-LeftBehind ($done + $_)) })
        Check ($unfinished.Count -eq 0) "a removal that left something behind fails (missed: $($unfinished -join '; '))"
        Check ($rtext.TrimEnd().EndsWith('if (Test-LeftBehind @($serviceResult, $binaryResult, $pathResult, $configResult, $logsResult)) { exit 1 }')) "the uninstaller ends with its result as the exit code"

        foreach ($f in @("Remove-Item", "Start-Sleep", "Get-Service", "Stop-Service", "sc.exe")) { Microsoft.PowerShell.Management\Remove-Item -LiteralPath "function:\$f" -ErrorAction SilentlyContinue }
    }

    $iSrc = $text.IndexOf("`$PatchMonAclSource = @'"); $rSrc = $rtext.IndexOf("`$PatchMonAclSource = @'")
    $iEnd = $text.IndexOf("'@", $iSrc); $rEnd = $rtext.IndexOf("'@", $rSrc)
    Check ($iSrc -ge 0 -and $rSrc -ge 0 -and $text.Substring($iSrc, $iEnd - $iSrc) -ceq $rtext.Substring($rSrc, $rEnd - $rSrc)) "installer and uninstaller carry the same C# helper"
}

Remove-Item -Recurse -Force $root
"failures: $fail"
if ($fail) { exit 1 }
