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

    $iSrc = $text.IndexOf("`$PatchMonAclSource = @'"); $rSrc = $rtext.IndexOf("`$PatchMonAclSource = @'")
    $iEnd = $text.IndexOf("'@", $iSrc); $rEnd = $rtext.IndexOf("'@", $rSrc)
    Check ($iSrc -ge 0 -and $rSrc -ge 0 -and $text.Substring($iSrc, $iEnd - $iSrc) -ceq $rtext.Substring($rSrc, $rEnd - $rSrc)) "installer and uninstaller carry the same C# helper"
}

Remove-Item -Recurse -Force $root
"failures: $fail"
if ($fail) { exit 1 }
