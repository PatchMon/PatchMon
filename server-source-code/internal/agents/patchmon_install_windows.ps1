# PatchMon Agent Installation Script for Windows (Server-Provided Version)
# The server injects PATCHMON_SERVER_URL, PATCHMON_BOOTSTRAP_TOKEN, PATCHMON_IGNORE_SSL
# and PATCHMON_HOST_ID as env vars at the top of this script before serving it. The token is empty when the
# command that runs this script sets PATCHMON_API_ID and PATCHMON_API_KEY itself.

$ErrorActionPreference = "Stop"

# Launching a binary written to disk moments ago can fail with "Access is
# denied" before the process ever starts. Windows file sharing is mandatory
# rather than advisory, so an antivirus scanner holding the freshly written
# image locks out CreateProcess, and a large unsigned executable is exactly
# what real-time protection stops to inspect. The agent already rides out this
# error class on its own config file (internal/config/transient_windows.go);
# the installer is the first thing to execute a just-written image, so it needs
# the same tolerance. A launch failure raises an error rather than setting an
# exit code, so $LASTEXITCODE alone never sees it.
function Invoke-AgentBinary {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,

        [Parameter(Mandatory = $true)]
        [string[]]$AgentArgs
    )

    $attempts = 6
    $backoffSeconds = 2

    for ($attempt = 1; $attempt -le $attempts; $attempt++) {
        try {
            & $Path @AgentArgs
            return
        } catch {
            if ($attempt -eq $attempts) {
                throw
            }
            Write-Host "Windows would not start the agent yet (attempt $attempt of $attempts). Retrying in $backoffSeconds seconds..." -ForegroundColor Yellow
            Start-Sleep -Seconds $backoffSeconds
        }
    }
}

function Show-AgentLaunchFailure {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Path,

        [Parameter(Mandatory = $true)]
        [string]$InstallDir,

        [Parameter(Mandatory = $true)]
        [string]$ConfigFile,

        [Parameter(Mandatory = $true)]
        [string]$Reason
    )

    Write-Host ""
    Write-Warning "The agent was installed but Windows would not run it: $Reason"
    Write-Host ""
    Write-Host "This is nearly always antivirus or SmartScreen blocking an unsigned" -ForegroundColor Yellow
    Write-Host "executable. The PatchMon agent is not code-signed yet, so real-time" -ForegroundColor Yellow
    Write-Host "protection can quarantine it or hold it open as soon as it is written." -ForegroundColor Yellow
    Write-Host ""
    Write-Host "1. Check whether it was quarantined:" -ForegroundColor Cyan
    Write-Host "     Get-MpThreat | Select-Object -Last 5" -ForegroundColor Gray
    Write-Host "2. Clear the download marker:" -ForegroundColor Cyan
    Write-Host "     Unblock-File '$Path'" -ForegroundColor Gray
    Write-Host "3. If it is still blocked, exclude the install directory:" -ForegroundColor Cyan
    Write-Host "     Add-MpPreference -ExclusionPath '$InstallDir'" -ForegroundColor Gray
    Write-Host "4. Re-run this installer. Running it again is safe." -ForegroundColor Cyan
    Write-Host ""
    Write-Host "What is on this machine now:" -ForegroundColor Yellow
    Write-Host "   - Agent binary installed at $Path" -ForegroundColor Gray
    Write-Host "   - Configuration written to $ConfigFile" -ForegroundColor Gray
    Write-Host "   - System PATH updated" -ForegroundColor Gray
    Write-Host "   - No Windows service created, so nothing is running yet" -ForegroundColor Gray
}

$PrivateDirSddl = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
$DataDirSddl = $PrivateDirSddl + "S:(ML;;NW;;;HI)"
$PrivateFileSddl = "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)"
$PrivilegedSids = @("S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464")
$AgentDirs = @("keys", "update", "winget-tmp", "baseline-tmp")

$PatchMonAclSource = @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Security.Principal;

public static class PatchMonAcl
{
    const uint ReadControl = 0x00020000, WriteDac = 0x00040000, WriteOwner = 0x00080000, Delete = 0x00010000;
    const uint FileReadAttributes = 0x80, ShareReadWrite = 0x3, OpenExisting = 3;
    const uint NoFollow = 0x02000000 | 0x00200000;
    const uint AttrDirectory = 0x10, AttrReparse = 0x400;
    const uint OwnerInfo = 0x1, DaclInfo = 0x4, LabelInfo = 0x10;
    const int MandatoryLabelAce = 0x11, HighIntegrityRid = 0x3000;
    static readonly string[] Privileged = { "S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464" };

    [StructLayout(LayoutKind.Sequential)]
    struct SecurityAttributes { public int Length; public IntPtr Descriptor; public int Inherit; }

    [StructLayout(LayoutKind.Sequential)]
    struct FileInfo
    {
        public uint Attributes, CreatedLow, CreatedHigh, AccessedLow, AccessedHigh, WrittenLow, WrittenHigh;
        public uint Volume, SizeHigh, SizeLow, Links, IndexHigh, IndexLow;
    }

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool ConvertStringSecurityDescriptorToSecurityDescriptorW(string sddl, uint revision, out IntPtr sd, IntPtr size);
    [DllImport("advapi32.dll")]
    static extern uint GetSecurityDescriptorLength(IntPtr sd);
    [DllImport("advapi32.dll")]
    static extern uint GetSecurityInfo(IntPtr handle, int type, uint info, IntPtr owner, IntPtr group, IntPtr dacl, IntPtr sacl, out IntPtr sd);
    [DllImport("advapi32.dll", SetLastError = true)]
    static extern bool SetKernelObjectSecurity(IntPtr handle, uint info, IntPtr sd);
    [DllImport("kernel32.dll")]
    static extern IntPtr LocalFree(IntPtr p);
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateDirectoryW(string path, ref SecurityAttributes sa);
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern IntPtr CreateFileW(string name, uint access, uint share, IntPtr sa, uint disposition, uint flags, IntPtr template);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool CloseHandle(IntPtr handle);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetFileInformationByHandle(IntPtr handle, out FileInfo info);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool SetFileInformationByHandle(IntPtr handle, int infoClass, ref byte deleteFile, uint size);

    static IntPtr Descriptor(string sddl)
    {
        IntPtr sd;
        if (!ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl, 1, out sd, IntPtr.Zero)) throw new Win32Exception(Marshal.GetLastWin32Error());
        return sd;
    }

    static IntPtr Open(string path, uint access)
    {
        IntPtr h = CreateFileW(path, access, ShareReadWrite, IntPtr.Zero, OpenExisting, NoFollow, IntPtr.Zero);
        if (h == new IntPtr(-1)) throw new Win32Exception(Marshal.GetLastWin32Error(), path);
        return h;
    }

    static uint Attributes(IntPtr h)
    {
        FileInfo info;
        if (!GetFileInformationByHandle(h, out info)) throw new Win32Exception(Marshal.GetLastWin32Error());
        return info.Attributes;
    }

    static RawSecurityDescriptor Read(IntPtr h)
    {
        IntPtr sd;
        uint rc = GetSecurityInfo(h, 1, OwnerInfo | DaclInfo, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, out sd);
        if (rc != 0) throw new Win32Exception((int)rc);
        try
        {
            byte[] raw = new byte[GetSecurityDescriptorLength(sd)];
            Marshal.Copy(sd, raw, 0, raw.Length);
            return new RawSecurityDescriptor(raw, 0);
        }
        finally { LocalFree(sd); }
    }

    static bool IsPrivileged(SecurityIdentifier sid)
    {
        return sid != null && Array.IndexOf(Privileged, sid.Value) >= 0;
    }

    static bool IsPrivate(RawSecurityDescriptor sd)
    {
        if (!IsPrivileged(sd.Owner) || sd.DiscretionaryAcl == null) return false;
        foreach (GenericAce ace in sd.DiscretionaryAcl)
        {
            switch (ace.AceType)
            {
                case AceType.AccessDenied:
                case AceType.AccessDeniedObject:
                case AceType.AccessDeniedCallback:
                case AceType.AccessDeniedCallbackObject:
                    continue;
                case AceType.AccessAllowed:
                case AceType.AccessAllowedCallback:
                    if (IsPrivileged(((KnownAce)ace).SecurityIdentifier)) continue;
                    return false;
                default:
                    return false;
            }
        }
        return true;
    }

    public static string Inspect(string path)
    {
        IntPtr h;
        try { h = Open(path, FileReadAttributes); }
        catch (Win32Exception e)
        {
            if (e.NativeErrorCode == 2 || e.NativeErrorCode == 3) return null;
            throw;
        }
        try
        {
            uint a = Attributes(h);
            if ((a & AttrReparse) != 0) return "reparse";
            if ((a & AttrDirectory) == 0) return "file";
        }
        finally { CloseHandle(h); }
        try { h = Open(path, ReadControl | FileReadAttributes); }
        catch (Win32Exception e)
        {
            if (e.NativeErrorCode == 5) return "unreadable";
            throw;
        }
        try
        {
            if ((Attributes(h) & AttrReparse) != 0) return "reparse";
            return Read(h).Owner.Value;
        }
        finally { CloseHandle(h); }
    }

    public static bool OwnedByPrivileged(string path)
    {
        IntPtr h = Open(path, ReadControl | FileReadAttributes);
        try { return IsPrivileged(Read(h).Owner); }
        finally { CloseHandle(h); }
    }

    public static bool LabelIsHigh(byte[] sd)
    {
        if (sd == null || sd.Length < 20 || (BitConverter.ToUInt16(sd, 2) & 0x8010) != 0x8010) return false;
        int acl = (int)BitConverter.ToUInt32(sd, 12);
        if (acl < 20 || acl + 8 > sd.Length) return false;
        int count = BitConverter.ToUInt16(sd, acl + 4), ace = acl + 8;
        for (int i = 0; i < count; i++)
        {
            if (ace + 4 > sd.Length) return false;
            int type = sd[ace], flags = sd[ace + 1], size = BitConverter.ToUInt16(sd, ace + 2);
            if (size < 4 || ace + size > sd.Length) return false;
            int sid = ace + 8;
            if (type == MandatoryLabelAce && (flags & 0x18) == 0 && size >= 20 && sd[sid + 1] == 1 &&
                sd[sid + 2] == 0 && sd[sid + 3] == 0 && sd[sid + 4] == 0 && sd[sid + 5] == 0 && sd[sid + 6] == 0 && sd[sid + 7] == 16 &&
                BitConverter.ToUInt32(sd, sid + 8) >= HighIntegrityRid) return true;
            ace += size;
        }
        return false;
    }

    public static bool HasAgentLabel(string path)
    {
        IntPtr h = Open(path, ReadControl | FileReadAttributes);
        try
        {
            if ((Attributes(h) & AttrReparse) != 0) return false;
            IntPtr sd;
            uint rc = GetSecurityInfo(h, 1, LabelInfo, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, out sd);
            if (rc != 0) throw new Win32Exception((int)rc);
            try
            {
                byte[] raw = new byte[GetSecurityDescriptorLength(sd)];
                Marshal.Copy(sd, raw, 0, raw.Length);
                return LabelIsHigh(raw);
            }
            finally { LocalFree(sd); }
        }
        finally { CloseHandle(h); }
    }

    public static void CreateDirectory(string path, string sddl)
    {
        IntPtr sd = Descriptor(sddl);
        try
        {
            SecurityAttributes sa = new SecurityAttributes();
            sa.Length = Marshal.SizeOf(typeof(SecurityAttributes));
            sa.Descriptor = sd;
            if (!CreateDirectoryW(path, ref sa)) throw new Win32Exception(Marshal.GetLastWin32Error(), path);
        }
        finally { LocalFree(sd); }
    }

    public static void Lock(string path, string sddl, bool requirePrivilegedOwner)
    {
        IntPtr h = Open(path, ReadControl | WriteDac | WriteOwner | FileReadAttributes);
        try
        {
            if ((Attributes(h) & AttrReparse) != 0) throw new IOException(path + " is a link");
            if (requirePrivilegedOwner && !IsPrivileged(Read(h).Owner)) throw new IOException(path + " is not owned by SYSTEM or Administrators");
            IntPtr sd = Descriptor(sddl);
            try
            {
                uint info = OwnerInfo | DaclInfo | (sddl.Contains("S:") ? LabelInfo : 0);
                if (!SetKernelObjectSecurity(h, info, sd)) throw new Win32Exception(Marshal.GetLastWin32Error(), path);
            }
            finally { LocalFree(sd); }
        }
        finally { CloseHandle(h); }
    }

    public static string LockEntry(string path, string dirSddl, string fileSddl)
    {
        IntPtr h;
        try { h = Open(path, ReadControl | WriteDac | WriteOwner | FileReadAttributes); }
        catch (Win32Exception e)
        {
            if (e.NativeErrorCode == 5) return "foreign";
            throw;
        }
        try
        {
            uint a = Attributes(h);
            if ((a & AttrReparse) != 0) return "reparse";
            if (!IsPrivileged(Read(h).Owner)) return "foreign";
            bool dir = (a & AttrDirectory) != 0;
            IntPtr sd = Descriptor(dir ? dirSddl : fileSddl);
            try
            {
                if (!SetKernelObjectSecurity(h, OwnerInfo | DaclInfo, sd)) throw new Win32Exception(Marshal.GetLastWin32Error(), path);
            }
            finally { LocalFree(sd); }
            return dir ? "dir" : "file";
        }
        finally { CloseHandle(h); }
    }

    public static bool RemovePrivateTree(string path)
    {
        return RemovePrivateTree(path, null);
    }

    public static bool RemovePrivateTree(string path, List<string> left)
    {
        IntPtr h;
        try { h = Open(path, Delete | ReadControl | FileReadAttributes); }
        catch (Win32Exception e)
        {
            if (e.NativeErrorCode == 2 || e.NativeErrorCode == 3) return true;
            if (left != null) left.Add(path);
            return false;
        }
        try
        {
            uint a = Attributes(h);
            bool removed;
            if ((a & AttrReparse) != 0 || (a & AttrDirectory) == 0)
            {
                removed = MarkDeleted(h);
            }
            else if (!IsPrivate(Read(h)))
            {
                removed = false;
            }
            else
            {
                bool all = true;
                foreach (string child in Directory.GetFileSystemEntries(path))
                {
                    if (!RemovePrivateTree(child, left)) all = false;
                }
                if (!all) return false;
                removed = MarkDeleted(h);
            }
            if (!removed && left != null) left.Add(path);
            return removed;
        }
        finally { CloseHandle(h); }
    }

    static bool MarkDeleted(IntPtr h)
    {
        byte deleteFile = 1;
        return SetFileInformationByHandle(h, 4, ref deleteFile, 1);
    }
}
'@

# Windows PowerShell compiles this through TEMP and then loads the result, so only administrators may write there.
function Import-AclHelper {
    param([Parameter(Mandatory = $true)] [string]$BuildDir)
    if ("PatchMonAcl" -as [type]) { return }
    $savedTemp = $env:TEMP
    $savedTmp = $env:TMP
    $env:TEMP = $BuildDir
    $env:TMP = $BuildDir
    try {
        Add-Type -TypeDefinition $PatchMonAclSource -Language CSharp
    } finally {
        $env:TEMP = $savedTemp
        $env:TMP = $savedTmp
    }
}

function Get-PathState {
    param([Parameter(Mandatory = $true)] [string]$Path)
    return [PatchMonAcl]::Inspect($Path)
}

function Test-HasAgentLabel {
    param([Parameter(Mandatory = $true)] [string]$Path)
    return [PatchMonAcl]::HasAgentLabel($Path)
}

function Set-PathSecurity {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [string]$Sddl, [switch]$RequirePrivilegedOwner)
    [PatchMonAcl]::Lock($Path, $Sddl, [bool]$RequirePrivilegedOwner)
}

function Protect-PathEntry {
    param([Parameter(Mandatory = $true)] [string]$Path)
    return [PatchMonAcl]::LockEntry($Path, $PrivateDirSddl, $PrivateFileSddl)
}

function New-SecureDirectory {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [string]$Sddl)
    [PatchMonAcl]::CreateDirectory($Path, $Sddl)
}

function Test-PrivilegedOwner {
    param([Parameter(Mandatory = $true)] [string]$Path)
    return [PatchMonAcl]::OwnedByPrivileged($Path)
}

function Remove-TreeIfPrivate {
    param([Parameter(Mandatory = $true)] [string]$Path)
    return [PatchMonAcl]::RemovePrivateTree($Path)
}

# Never $env:TEMP: any local user can create files in C:\Windows\Temp, which is TEMP when this runs as SYSTEM.
function New-DownloadDirectory {
    param([Parameter(Mandatory = $true)] [string]$Parent)
    $path = Join-Path $Parent ("download-" + [guid]::NewGuid().ToString("N"))
    New-SecureDirectory -Path $path -Sddl $PrivateDirSddl
    return $path
}

# A slow first start is not a failed install. The agent reports Running before its start checks finish, so look again.
function Wait-AgentService {
    param([Parameter(Mandatory = $true)] [string]$Name)
    try {
        $svc = Get-Service -Name $Name -ErrorAction Stop
        if ($svc.Status -ne "Running") { Start-Service -Name $Name -ErrorAction Stop }
        $svc.WaitForStatus("Running", "00:00:30")
        Start-Sleep -Seconds 3
        $svc.Refresh()
        return $svc.Status -eq "Running"
    } catch {
        return $false
    }
}

function Remove-DownloadDirectory {
    param([Parameter(Mandatory = $true)] [string]$Path)
    try {
        Remove-Item -LiteralPath $Path -Recurse -Force
    } catch {
        Write-Warning "Could not delete the temporary folder $Path. It is safe to delete it by hand."
    }
}

$UnlabelledVerdict = "it has no integrity label, so an earlier installer may have adopted a folder a local user created"
$MovedThisRun = [System.Collections.Generic.List[string]]::new()

function Get-ConfigDirVerdict {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [bool]$FirstInstall)
    $state = Get-PathState -Path $Path
    if ($null -eq $state) { return "absent" }
    if ($FirstInstall) { return "it existed before the agent was installed" }
    if ($state -eq "reparse") { return "it is a link" }
    if ($state -eq "file") { return "it is not a directory" }
    if ($PrivilegedSids -notcontains $state) { return "it is not owned by SYSTEM or Administrators" }
    if (-not (Test-HasAgentLabel -Path $Path)) { return $UnlabelledVerdict }
    return "trusted"
}

function Move-PathNoFollow {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [string]$Destination)
    if ([System.IO.File]::GetAttributes($Path) -band [System.IO.FileAttributes]::Directory) {
        [System.IO.Directory]::Move($Path, $Destination)
    } else {
        [System.IO.File]::Move($Path, $Destination)
    }
}

function Protect-ConfigEntry {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [string]$Root)
    try {
        $state = Protect-PathEntry -Path $Path
    } catch {
        Write-Warning "Could not secure $Path. It may be readable by other local users until its permissions are corrected."
        return
    }
    if ($state -eq "reparse") {
        Write-Warning "Left $Path unchanged because it is a link."
        return
    }
    if ($state -eq "foreign") {
        $aside = Join-Path $Root ([System.IO.Path]::GetFileName($Path) + ".untrusted-" + [guid]::NewGuid().ToString("N"))
        try {
            Move-PathNoFollow -Path $Path -Destination $aside
            $script:MovedThisRun.Add($aside)
            Write-Warning "Moved $Path to $aside because SYSTEM or Administrators do not own it."
        } catch {
            Write-Warning "Could not move $Path aside, and SYSTEM or Administrators do not own it: $($_.Exception.Message)"
        }
        return
    }
    if ($state -eq "dir") {
        foreach ($child in [System.IO.Directory]::GetFileSystemEntries($Path)) {
            if ([System.IO.Path]::GetFileName($child) -like "*.untrusted-*") { continue }
            Protect-ConfigEntry -Path $child -Root $Root
        }
    }
}

function Initialize-ConfigDir {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [bool]$FirstInstall, [Parameter(Mandatory = $true)] [bool]$HaveCredentials)
    $verdict = Get-ConfigDirVerdict -Path $Path -FirstInstall $FirstInstall
    if ($verdict -eq $UnlabelledVerdict -and -not $HaveCredentials) {
        throw "$Path must be rebuilt because $verdict, and this run has no API credentials to configure the new one with. Nothing was changed. Run the install command from PatchMon, which carries an enrolment token."
    }
    $aside = $null
    if ($verdict -ne "absent" -and $verdict -ne "trusted") {
        $aside = "$Path.untrusted-" + [guid]::NewGuid().ToString("N")
        Write-Host "Moving $Path aside to $aside because $verdict." -ForegroundColor Yellow
        try {
            Move-PathNoFollow -Path $Path -Destination $aside
        } catch {
            throw "Could not move $Path aside: $($_.Exception.Message) A process has something inside it open. With the PatchMon service stopped, that may be another local account holding it to block the install. Find the process holding it (Resource Monitor, Associated Handles), end it and run the installer again."
        }
    }
    if ($verdict -eq "trusted") {
        Set-PathSecurity -Path $Path -Sddl $DataDirSddl -RequirePrivilegedOwner
        foreach ($entry in [System.IO.Directory]::GetFileSystemEntries($Path)) {
            $name = [System.IO.Path]::GetFileName($entry)
            if ($AgentDirs -contains $name -or $name -like "*.untrusted-*") { continue }
            Protect-ConfigEntry -Path $entry -Root $Path
        }
    } else {
        try {
            New-SecureDirectory -Path $Path -Sddl $DataDirSddl
        } catch {
            throw "Could not create ${Path}: $($_.Exception.Message) If it exists again, something recreated it after it was moved aside, possibly another local account blocking the install. Find what creates it and run the installer again."
        }
    }
    return $aside
}

# Read from the listing of the parent folder, because the entry itself may deny access.
function Test-IsLinkEntry {
    param([Parameter(Mandatory = $true)] [string]$Path)
    $name = [System.IO.Path]::GetFileName($Path)
    $parent = New-Object System.IO.DirectoryInfo ([System.IO.Path]::GetDirectoryName($Path))
    foreach ($entry in $parent.GetFileSystemInfos($name)) {
        if ($entry.Name -eq $name -and ($entry.Attributes -band [System.IO.FileAttributes]::ReparsePoint)) { return $true }
    }
    return $false
}

# Never /R or /T here, and always /L: without that the commands could act on what a link points to.
function Get-ConfigDirFailure {
    param([Parameter(Mandatory = $true)] $ErrorRecord, [Parameter(Mandatory = $true)] [string]$Path)
    $cause = $ErrorRecord.Exception.GetBaseException()
    if ($cause -isnot [System.ComponentModel.Win32Exception]) { return $ErrorRecord.Exception.Message }
    $text = "Windows error $($cause.NativeErrorCode) at $($cause.Message)."
    if ($cause.NativeErrorCode -ne 5) { return $text }
    try { $isLink = Test-IsLinkEntry -Path $Path } catch { return $text }
    $what = "The folder"
    $move = "move it out of the way"
    if ($isLink) {
        $what = "It is a link (a junction or a symbolic link) that"
        $move = "move the link out of the way, not the folder it points to"
    }
    return "$text $what denies access to SYSTEM and Administrators, so another account probably created it. To $move, run these three commands as administrator, then run the installer again:`n  takeown /F `"$Path`" /A`n  icacls `"$Path`" /reset /L`n  ren `"$Path`" PatchMon.old`nIf PatchMon.old already exists, use another free name."
}

# Looks only into a folder that SYSTEM or Administrators own: in any other, a link could lead anywhere.
function Test-HoldsPolicy {
    param([Parameter(Mandatory = $true)] [string]$Path)
    try {
        if ($PrivilegedSids -notcontains (Get-PathState -Path $Path)) { return $false }
        return @([System.IO.Directory]::GetFileSystemEntries($Path, "policy.yaml")).Count -gt 0
    } catch {
        return $false
    }
}

function Get-LostPolicies {
    param([Parameter(Mandatory = $true)] [string]$Path)
    if (Test-HoldsPolicy -Path $Path) { return }
    foreach ($entry in [System.IO.Directory]::GetFileSystemEntries($Path, "policy.yaml.untrusted-*")) { $entry }
    $leaf = [System.IO.Path]::GetFileName($Path)
    foreach ($folder in [System.IO.Directory]::GetFileSystemEntries([System.IO.Path]::GetDirectoryName($Path), "$leaf.untrusted-*")) {
        if (Test-HoldsPolicy -Path $folder) { Join-Path $folder "policy.yaml" }
    }
}

function Show-LostPolicyWarning {
    param([Parameter(Mandatory = $true)] [string]$Path, [string]$MovedAside)
    $meaning = "Without that file PatchMon may start patch runs and reboots on this host."
    $restore = "Read the old file before you use it, because another account may have changed it. If it is right, copy it (do not move it) to $Path\policy.yaml as administrator, then check the Host Policy section of: patchmon-agent diagnostics. If this host needs no policy.yaml, delete the old file."
    try {
        $lost = @(Get-LostPolicies -Path $Path)
        if ($lost.Count -gt 0) {
            Write-Warning "This host has no policy.yaml now. The installer did not put the old one back: $($lost -join ', '). $meaning $restore"
        } elseif ($MovedAside -and -not (Test-HoldsPolicy -Path $Path) -and $PrivilegedSids -notcontains (Get-PathState -Path $MovedAside)) {
            Write-Warning "This host has no policy.yaml now. The installer did not look for an old one in $MovedAside, because it is a link or belongs to another account. $meaning If this host had a policy.yaml, write it again as administrator."
        }
    } catch {
        Write-Warning "Could not check whether this host lost its policy.yaml: $($_.Exception.Message) $meaning"
    }
}

function Remove-UntrustedLeftovers {
    param([Parameter(Mandatory = $true)] [string]$Path, [string]$Keep)
    $parent = [System.IO.Path]::GetDirectoryName($Path)
    $leaf = [System.IO.Path]::GetFileName($Path)
    $leftovers = @([System.IO.Directory]::GetFileSystemEntries($parent, "$leaf.untrusted-*"))
    $leftovers += @([System.IO.Directory]::GetFileSystemEntries($Path, "*.untrusted-*"))
    $hasPolicy = Test-HoldsPolicy -Path $Path
    foreach ($leftover in $leftovers) {
        if ($leftover -eq $Keep -or $script:MovedThisRun -contains $leftover) { continue }
        $privileged = $false
        try { $privileged = Test-PrivilegedOwner -Path $leftover } catch { $privileged = $false }
        if (-not $privileged) {
            Write-Warning "Left $leftover in place: SYSTEM or Administrators do not own it, so it is not deleted. Check its contents and delete it by hand."
            continue
        }
        if (-not $hasPolicy -and ([System.IO.Path]::GetFileName($leftover) -like "policy.yaml.untrusted-*" -or (Test-HoldsPolicy -Path $leftover))) {
            Write-Host "Kept $leftover, because it holds a policy.yaml and this host has none." -ForegroundColor Yellow
            continue
        }
        if (Remove-TreeIfPrivate -Path $leftover) {
            Write-Host "Removed $leftover, left by an earlier install." -ForegroundColor Gray
        } else {
            Write-Warning "Left $leftover in place: another account can change what is inside it, so it cannot be deleted safely. Check its contents and delete it by hand."
        }
    }
}

# Read server-injected values from environment variables
$ServerURL     = $env:PATCHMON_SERVER_URL
$BootstrapToken = $env:PATCHMON_BOOTSTRAP_TOKEN
$APIID         = $env:PATCHMON_API_ID
$APIKey        = $env:PATCHMON_API_KEY
$env:PATCHMON_API_KEY = $null
$InstallPath   = "C:\Program Files\PatchMon"
$ConfigPath    = "C:\ProgramData\PatchMon"
$SkipSslVerify = ($env:PATCHMON_IGNORE_SSL -eq "true" -or $env:PATCHMON_IGNORE_SSL -eq "1")
$HostId        = if ($env:PATCHMON_HOST_ID -match '^[A-Za-z0-9-]{1,64}$') { $env:PATCHMON_HOST_ID } else { "" }

# Check if running as Administrator
$isAdmin = ([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    Write-Error "This script must be run as Administrator. Right-click PowerShell and select 'Run as Administrator'."
    exit 1
}

# Honor server's ignore SSL setting (injected when Settings > Agent Updates > Ignore SSL is enabled)
if ($SkipSslVerify) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    [Net.ServicePointManager]::ServerCertificateValidationCallback = { $true }
}

# If BootstrapToken is provided, fetch credentials from server (secure one-time exchange)
if ($BootstrapToken -and $ServerURL) {
    Write-Host "Fetching credentials from PatchMon server..." -ForegroundColor Cyan
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        $body = @{ token = $BootstrapToken } | ConvertTo-Json
        $response = Invoke-RestMethod -Uri "$ServerURL/api/v1/hosts/bootstrap/exchange" -Method Post -Body $body -ContentType "application/json" -UseBasicParsing
        $APIID = $response.apiId
        $APIKey = $response.apiKey
        if (-not $APIID -or -not $APIKey) {
            Write-Error "Failed to fetch credentials. Bootstrap token may have expired. Please request a new installation script."
            exit 1
        }
        Write-Host "Credentials received successfully." -ForegroundColor Green
    } catch {
        $serverResponse = $_.ErrorDetails.Message
        if ($serverResponse -match '"code"\s*:\s*"(cors_mismatch|host_mismatch)"') {
            Write-Host "Server response: $serverResponse"
            Write-Error "The PatchMon server rejected the URL this host used ($($Matches[1])). The hostname in Settings > Server URL must be listed in CORS_ORIGIN."
            exit 1
        }
        Write-Error "Failed to fetch credentials: $($_.Exception.Message). Bootstrap token may have expired. Please request a new installation script."
        exit 1
    }
}

Write-Host "PatchMon Agent Installation for Windows" -ForegroundColor Green
Write-Host "=======================================" -ForegroundColor Green

# Determine architecture. PROCESSOR_ARCHITECTURE reports the current process's
# arch; PROCESSOR_ARCHITEW6432 is set when a 32-bit process runs on a 64-bit OS
# and holds the real OS arch. Prefer the latter when present so 32-bit
# PowerShell launched on 64-bit (or ARM64) Windows still picks the native binary.
$procArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
switch ($procArch) {
    "AMD64" { $arch = "amd64" }
    "ARM64" { $arch = "arm64" }
    "x86" {
        Write-Error "32-bit Windows (x86) is not supported by PatchMon. All Microsoft-supported Windows versions as of 2026 are 64-bit only (Windows 10 32-bit reached EOL on 14 October 2025)."
        exit 1
    }
    default {
        Write-Error "Unrecognised PROCESSOR_ARCHITECTURE '$procArch'. PatchMon supports amd64 (Intel/AMD 64-bit) and arm64 (Surface Pro X, Copilot+ PCs) only."
        exit 1
    }
}

# Download URL - always from the PatchMon server
if (-not $ServerURL) {
    Write-Error "PATCHMON_SERVER_URL is not set. Cannot download agent binary."
    exit 1
}
$downloadURL = "$ServerURL/api/v1/hosts/agent/download?arch=$arch&os=windows"
Write-Host "Downloading agent from PatchMon server: $downloadURL" -ForegroundColor Cyan

$binaryName = "patchmon-agent.exe"
$targetPath = Join-Path $InstallPath $binaryName

Write-Host "Architecture: $arch" -ForegroundColor Cyan
Write-Host "Install Path: $InstallPath" -ForegroundColor Cyan
Write-Host "Config Path: $ConfigPath" -ForegroundColor Cyan
Write-Host ""

# Create installation directory
Write-Host "Creating installation directory..." -ForegroundColor Yellow
New-Item -ItemType Directory -Force -Path $InstallPath | Out-Null
try {
    Import-AclHelper -BuildDir $InstallPath
    $downloadDir = New-DownloadDirectory -Parent $InstallPath
} catch {
    Write-Error "Could not create a download folder only SYSTEM and Administrators control in ${InstallPath}: $($_.Exception.Message)"
    exit 1
}
$tempPath = Join-Path $downloadDir "patchmon-agent-windows-${arch}.exe"

# Download the binary from the server
Write-Host "Downloading PatchMon agent..." -ForegroundColor Yellow
try {
    $headers = @{}
    if ($APIID -and $APIKey) {
        $headers["X-API-ID"] = $APIID
        $headers["X-API-KEY"] = $APIKey
    }
    Invoke-WebRequest -Uri $downloadURL -OutFile $tempPath -Headers $headers -UseBasicParsing -TimeoutSec 300
    Write-Host "Download completed." -ForegroundColor Green
} catch {
    Remove-DownloadDirectory -Path $downloadDir
    if ($APIID -and $APIKey) {
        Write-Error "Failed to download agent binary from server: $_"
    } else {
        Write-Error "Failed to download agent binary from server: $_ API credentials are required. Run the install command from PatchMon, which carries an enrolment token."
    }
    exit 1
}

# Stop existing agent if running (so we can replace the binary and it holds nothing open in the config directory)
$serviceName = "PatchMonAgent"
if (Get-Service -Name $serviceName -ErrorAction SilentlyContinue) {
    Write-Host "Stopping existing PatchMon Agent service..." -ForegroundColor Yellow
    Stop-Service -Name $serviceName -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2
}
Get-Process -Name "patchmon-agent" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Seconds 1

# A config dir found on a first install, owned by a user, replaced by a link or without the installer's label is moved
# aside, never adopted. keys, update, winget-tmp and baseline-tmp are never re-owned here: the agent trusts them only by their label.
Write-Host "Securing configuration directory..." -ForegroundColor Yellow
$firstInstall = -not (Get-Service -Name $serviceName -ErrorAction SilentlyContinue)
try {
    $movedAside = Initialize-ConfigDir -Path $ConfigPath -FirstInstall $firstInstall -HaveCredentials ([bool]($APIID -and $APIKey))
} catch {
    Remove-DownloadDirectory -Path $downloadDir
    Write-Error "Could not create a configuration directory only SYSTEM and Administrators control at ${ConfigPath}: $(Get-ConfigDirFailure -ErrorRecord $_ -Path $ConfigPath) The PatchMon service, if installed, is stopped."
    exit 1
}
try {
    Remove-UntrustedLeftovers -Path $ConfigPath -Keep $movedAside
} catch {
    Write-Warning "Could not check for directories left by an earlier install: $($_.Exception.Message)"
}
if ($movedAside) {
    Write-Host "The previous contents of $ConfigPath are in $movedAside, including any old credentials.yml. Nothing from it is reused: configuration and credentials are written from this install command, and settings changed by hand in config.yml have to be made again. The next install removes the folder if only SYSTEM and Administrators can change it and no policy.yaml in it is still missing here." -ForegroundColor Yellow
}
Show-LostPolicyWarning -Path $ConfigPath -MovedAside $movedAside

# Copy to installation directory
Write-Host "Installing agent to $targetPath..." -ForegroundColor Yellow
try {
    Copy-Item -Path $tempPath -Destination $targetPath -Force
} finally {
    Remove-DownloadDirectory -Path $downloadDir
}

# Clear the download marker if one was attached. Invoke-WebRequest does not
# normally write a Zone.Identifier stream, but some endpoint protection products
# do, and it survives an NTFS to NTFS copy, so it would follow the binary into
# Program Files and SmartScreen would refuse to start it.
Unblock-File -Path $targetPath -ErrorAction SilentlyContinue

# Create or update config file - ensure skip_ssl_verify reflects server settings
$configFile = Join-Path $ConfigPath "config.yml"
if (-not (Test-Path $configFile)) {
    Write-Host "Creating default configuration file..." -ForegroundColor Yellow
    # Single-quoted YAML scalars. A double-quoted scalar processes backslash
    # escapes, so a Windows path either fails to parse ("\c" in \credentials.yml)
    # or is silently mangled ("\P" is a valid escape for U+2029).
    $configContent = @"
patchmon_server: '$($ServerURL -replace "'", "''")'
api_version: 'v1'
credentials_file: '$($ConfigPath -replace "'", "''")\credentials.yml'
log_file: '$($ConfigPath -replace "'", "''")\patchmon-agent.log'
log_level: 'info'
skip_ssl_verify: $($SkipSslVerify.ToString().ToLower())
host_id: '$HostId'
"@
    Set-Content -Path $configFile -Value $configContent -Encoding UTF8
} else {
    # Config exists - update skip_ssl_verify to match server settings
    $content = Get-Content -Path $configFile -Raw -ErrorAction SilentlyContinue
    if ($content) {
        # Repair paths written double-quoted by an earlier installer, which left
        # the file unparseable and the agent running on defaults.
        $doubleQuotedPath = '(?m)^([ \t]*)(patchmon_server|api_version|credentials_file|log_file|log_level)[ \t]*:[ \t]*"([^"]*\\[^"]*)"([ \t]*(?:#[^\r\n]*)?)(\r?)$'
        $content = [regex]::Replace($content, $doubleQuotedPath, {
            param($m)
            "$($m.Groups[1].Value)$($m.Groups[2].Value): '$($m.Groups[3].Value -replace "'", "''")'$($m.Groups[4].Value)$($m.Groups[5].Value)"
        })

        if ($content -match "skip_ssl_verify\s*:\s*(true|false)") {
            $content = $content -replace "skip_ssl_verify\s*:\s*(true|false)", "skip_ssl_verify: $($SkipSslVerify.ToString().ToLower())"
        } else {
            $content = $content.TrimEnd() + "`nskip_ssl_verify: $($SkipSslVerify.ToString().ToLower())`n"
        }
        Set-Content -Path $configFile -Value $content -Encoding UTF8
    }
}

# Add to PATH (optional - users can run with full path)
$currentPath = [Environment]::GetEnvironmentVariable("Path", [EnvironmentVariableTarget]::Machine)
if ($currentPath -notlike "*$InstallPath*") {
    Write-Host "Adding PatchMon to system PATH..." -ForegroundColor Yellow
    [Environment]::SetEnvironmentVariable("Path", "$currentPath;$InstallPath", [EnvironmentVariableTarget]::Machine)
    $env:Path = "$env:Path;$InstallPath"
}

# Configure credentials if provided
if ($ServerURL -and $APIID -and $APIKey) {
    Write-Host "Configuring API credentials..." -ForegroundColor Yellow
    if ($SkipSslVerify) {
        $env:PATCHMON_SKIP_SSL_VERIFY = "true"
    }
    $setApiArgs = @("--config", $configFile, "config", "set-api", $APIID, $APIKey, $ServerURL)
    try {
        if ($HostId) {
            Invoke-AgentBinary -Path $targetPath -AgentArgs ($setApiArgs + @("--host-id", $HostId))
        }
        # An agent older than 2.1.4 rejects --host-id; it learns the host ID later instead.
        if (-not $HostId -or $LASTEXITCODE -ne 0) {
            Invoke-AgentBinary -Path $targetPath -AgentArgs $setApiArgs
        }
    } catch {
        Show-AgentLaunchFailure -Path $targetPath -InstallDir $InstallPath -ConfigFile $configFile -Reason $_.Exception.Message
        exit 1
    }
    if ($LASTEXITCODE -eq 0) {
        Write-Host "Credentials configured successfully." -ForegroundColor Green
    } else {
        Write-Warning "Failed to configure credentials. You can configure them manually later with:"
        Write-Warning "  patchmon-agent.exe config set-api <API_ID> <API_KEY> <SERVER_URL>"
    }
} else {
    Write-Host "" -ForegroundColor Yellow
    Write-Host "No credentials provided. Configure them manually with:" -ForegroundColor Yellow
    Write-Host "  patchmon-agent.exe config set-api <API_ID> <API_KEY> <SERVER_URL>" -ForegroundColor Cyan
}

# Test the installation
Write-Host ""
Write-Host "Testing installation..." -ForegroundColor Yellow
if ($SkipSslVerify) {
    $env:PATCHMON_SKIP_SSL_VERIFY = "true"
}
try {
    Invoke-AgentBinary -Path $targetPath -AgentArgs @("--config", $configFile, "ping")
} catch {
    Show-AgentLaunchFailure -Path $targetPath -InstallDir $InstallPath -ConfigFile $configFile -Reason $_.Exception.Message
    exit 1
}
if ($LASTEXITCODE -ne 0) {
    Write-Error "Installation test failed. Please check the installation manually."
    exit 1
}

Write-Host "Installation test successful!" -ForegroundColor Green

# Create and start Windows Service
Write-Host ""
Write-Host "Setting up Windows Service..." -ForegroundColor Yellow

$serviceName = "PatchMonAgent"
$serviceDisplayName = "PatchMon Agent"
$serviceDescription = "PatchMon Agent - Monitors system packages and sends updates to PatchMon server"

# Check if service already exists
$existingService = Get-Service -Name $serviceName -ErrorAction SilentlyContinue

if ($existingService) {
    Write-Host "Service already exists, stopping it..." -ForegroundColor Yellow
    Stop-Service -Name $serviceName -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2
    sc.exe delete $serviceName | Out-Null
    Start-Sleep -Seconds 2
}

# Create the service (agent uses Windows default paths: C:\ProgramData\PatchMon\)
Write-Host "Creating Windows Service..." -ForegroundColor Cyan
$servicePath = $targetPath
$serviceArgs = "serve"
$serviceStarted = $false

try {
    # Use New-Service cmdlet (more reliable than sc.exe in PowerShell)
    $binPathValue = "`"$servicePath`" $serviceArgs"

    New-Service -Name $serviceName `
        -BinaryPathName $binPathValue `
        -DisplayName $serviceDisplayName `
        -Description $serviceDescription `
        -StartupType Automatic `
        -ErrorAction Stop | Out-Null

    Write-Host "Service created successfully." -ForegroundColor Green

    # Start the service
    Write-Host "Starting service..." -ForegroundColor Cyan
    Start-Service -Name $serviceName -ErrorAction Stop

    # Wait a moment for service to start
    Start-Sleep -Seconds 3

    # Check service status
    $service = Get-Service -Name $serviceName
    if ($service.Status -eq "Running") {
        Write-Host "Service started successfully!" -ForegroundColor Green
        $serviceStarted = $true
    } else {
        Write-Warning "Service was created but is not running. Status: $($service.Status)"
        Write-Host "You can start it manually with: Start-Service -Name $serviceName" -ForegroundColor Yellow
    }
} catch {
    Write-Warning "Failed to create/start Windows Service: $_"
    Write-Host ""
    Write-Host "If this says access is denied, antivirus is likely blocking the unsigned" -ForegroundColor Yellow
    Write-Host "binary. Try: Unblock-File '$servicePath'   or exclude '$InstallPath'." -ForegroundColor Yellow
    Write-Host ""
    Write-Host "The agent is installed and configured, but you'll need to run it manually:" -ForegroundColor Yellow
    Write-Host "  patchmon-agent.exe serve" -ForegroundColor Cyan
    Write-Host ""
    Write-Host "To create the service manually later, run as Administrator:" -ForegroundColor Yellow
    Write-Host "  New-Service -Name $serviceName -BinaryPathName '`"$servicePath`" serve' -DisplayName '$serviceDisplayName' -StartupType Automatic" -ForegroundColor Cyan
    Write-Host "  Start-Service -Name $serviceName" -ForegroundColor Cyan
}
if (-not $serviceStarted) {
    Write-Host "Waiting up to 30 seconds for the service..." -ForegroundColor Yellow
    $serviceStarted = Wait-AgentService -Name $serviceName
}

Write-Host ""
if ($serviceStarted) {
    Write-Host "PatchMon Agent installation completed successfully!" -ForegroundColor Green
} else {
    Write-Host "PatchMon Agent installation did not finish." -ForegroundColor Yellow
    Write-Host "The agent binary and credentials are installed, but the Windows Service could not be started." -ForegroundColor Yellow
}
Write-Host ""
Write-Host "Installation Summary:" -ForegroundColor Green
Write-Host "   - Configuration directory: $ConfigPath" -ForegroundColor Gray
Write-Host "   - Agent binary installed: $InstallPath\patchmon-agent.exe" -ForegroundColor Gray
Write-Host "   - Architecture: $arch" -ForegroundColor Gray
$svc = Get-Service -Name $serviceName -ErrorAction SilentlyContinue
if ($svc -and $svc.Status -eq "Running") {
    Write-Host "   - Windows Service: configured and running" -ForegroundColor Gray
} elseif ($svc) {
    Write-Host "   - Windows Service: configured (Status: $($svc.Status))" -ForegroundColor Gray
} else {
    Write-Host "   - Windows Service: not configured (run manually: patchmon-agent.exe serve)" -ForegroundColor Gray
}
Write-Host "   - API credentials configured and tested" -ForegroundColor Gray
Write-Host "   - Logs: $ConfigPath\patchmon-agent.log" -ForegroundColor Gray

Write-Host ""
Write-Host "Management Commands:" -ForegroundColor Cyan
Write-Host "   - Test connection: patchmon-agent ping" -ForegroundColor Gray
Write-Host "   - Manual report: patchmon-agent report" -ForegroundColor Gray
Write-Host "   - Check status: patchmon-agent diagnostics" -ForegroundColor Gray
Write-Host "   - Service status: Get-Service -Name $serviceName" -ForegroundColor Gray
Write-Host "   - Service logs: Get-Content `"$ConfigPath\patchmon-agent.log`" -Tail 50 -Wait" -ForegroundColor Gray
Write-Host "   - Restart service: Restart-Service -Name $serviceName" -ForegroundColor Gray

Write-Host ""
if ($serviceStarted) {
    Write-Host "Your system is now being monitored by PatchMon!" -ForegroundColor Green
    Show-LostPolicyWarning -Path $ConfigPath -MovedAside $movedAside
} else {
    Write-Host "To start monitoring, run the agent manually:" -ForegroundColor Yellow
    Write-Host "  cd `"$InstallPath`"; .\patchmon-agent.exe serve" -ForegroundColor Cyan
    Write-Host ""
    Write-Host "Or run as a background task:" -ForegroundColor Yellow
    Write-Host "  Start-Process -FilePath `"$targetPath`" -ArgumentList 'serve' -WindowStyle Hidden" -ForegroundColor Cyan
    Show-LostPolicyWarning -Path $ConfigPath -MovedAside $movedAside
    exit 1
}
