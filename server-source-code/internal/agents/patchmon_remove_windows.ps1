# PatchMon Agent Removal Script for Windows
# This script completely removes PatchMon from the Windows system
# Usage: Run PowerShell as Administrator, then:
#        .\patchmon_remove_windows.ps1
#        .\patchmon_remove_windows.ps1 -RemoveAll
#        .\patchmon_remove_windows.ps1 -RemoveConfig -RemoveLogs -Force

# Script parameters
param(
    [switch]$RemoveConfig = $false,    # Remove configuration and credentials files
    [switch]$RemoveLogs = $false,      # Remove log files
    [switch]$RemoveAll = $false,       # Shortcut: Remove all files (config + logs)
    [switch]$Force = $false,           # Skip confirmation prompts
    [string]$InstallPath = "C:\Program Files\PatchMon",
    [string]$ConfigPath = "C:\ProgramData\PatchMon"
)

# If RemoveAll is specified, set both RemoveConfig and RemoveLogs
if ($RemoveAll) {
    $RemoveConfig = $true
    $RemoveLogs = $true
}

# Check if running as Administrator
$isAdmin = ([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    Write-Error "This script must be run as Administrator. Right-click PowerShell and select 'Run as Administrator'."
    exit 1
}

# Service name
$serviceName = "PatchMonAgent"

# Functions
function Write-Info {
    param([string]$Message)
    Write-Host "[i] $Message" -ForegroundColor Cyan
}

function Write-Success {
    param([string]$Message)
    Write-Host "[OK] $Message" -ForegroundColor Green
}

function Write-Warn {
    param([string]$Message)
    Write-Host "[!] $Message" -ForegroundColor Yellow
}

function Write-Error-Msg {
    param([string]$Message)
    Write-Host "[X] ERROR: $Message" -ForegroundColor Red
}

$PrivilegedSids = @("S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464")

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

function Remove-TreeNoFollow {
    param([Parameter(Mandatory = $true)] [string]$Path, [Parameter(Mandatory = $true)] [AllowEmptyCollection()] [System.Collections.Generic.List[string]]$Left)
    return [PatchMonAcl]::RemovePrivateTree($Path, $Left)
}

function Remove-ConfigDir {
    param([Parameter(Mandatory = $true)] [string]$Path)
    $state = Get-PathState -Path $Path
    if ($null -eq $state) {
        Write-Info "Configuration directory not found"
        return "Not found"
    }
    if ($state -eq "reparse" -or $state -eq "file") {
        $left = [System.Collections.Generic.List[string]]::new()
        if (Remove-TreeNoFollow -Path $Path -Left $left) {
            Write-Success "Removed $Path, which was a link or a file and not the agent's directory; nothing it pointed to was touched"
            return "Not the agent's directory: $Path was a link or file, removed without touching what it pointed to"
        }
        Write-Warn "Could not remove $Path, which is a link or a file and not the agent's directory. Delete it by hand"
        return "Left in place: $Path is a link or file that could not be removed"
    }
    if ($PrivilegedSids -notcontains $state) {
        Write-Warn "Left $Path in place: SYSTEM or Administrators do not own it, so another account may have created it. Check its contents and delete it by hand"
        return "Left in place: SYSTEM or Administrators do not own $Path"
    }
    Write-Warn "Removing configuration directory: $Path"
    $left = [System.Collections.Generic.List[string]]::new()
    if (Remove-TreeNoFollow -Path $Path -Left $left) {
        Write-Success "Configuration directory removed"
        return "Removed"
    }
    Write-Warn "Some of $Path was left in place because another account can change it, so it cannot be deleted safely. Links inside were removed without following them. Check these and delete them by hand:"
    foreach ($item in $left) {
        Write-Host "   $item" -ForegroundColor Gray
    }
    return "Partly removed: $($left.Count) item(s) another account can change were left in place (listed above)"
}

function Test-ConfigDirTrusted {
    param([Parameter(Mandatory = $true)] [string]$Path)
    $state = Get-PathState -Path $Path
    return $null -ne $state -and $PrivilegedSids -contains $state
}

function Get-RemovalResult {
    param([int]$Total, [Parameter(Mandatory = $true)] [AllowEmptyCollection()] [string[]]$Left)
    if ($Total -eq 0) { return "Not found" }
    if ($Left.Count -eq 0) { return "Removed" }
    $names = $Left -join ", "
    if ($Left.Count -ge $Total) { return "Left in place: could not delete $names" }
    return "Partly removed: could not delete $names"
}

function Test-LeftBehind {
    param([string[]]$Results)
    return @($Results -match "^(Still present|Left in place|Partly removed):").Count -gt 0
}

function Get-FinalResult {
    param([string]$Result, [bool]$StillThere)
    if (-not $StillThere -and (Test-LeftBehind @($Result))) { return "Removed" }
    return $Result
}

function Remove-AgentService {
    try {
        $service = Get-Service -Name $serviceName -ErrorAction SilentlyContinue
        if (-not $service) {
            Write-Info "Windows Service not found"
            return "Not found"
        }
        if ($service.Status -eq "Running") {
            Write-Warn "Service is running. Stopping it now..."
            Stop-Service -Name $serviceName -Force -ErrorAction Stop
            Start-Sleep -Seconds 2
            $service = Get-Service -Name $serviceName -ErrorAction SilentlyContinue
            if ($service.Status -eq "Running") {
                Write-Warn "Service is STILL RUNNING after stop command! Attempting force stop..."
                & sc.exe stop $serviceName | Out-Null
                Start-Sleep -Seconds 2
            } else {
                Write-Success "Service stopped successfully"
            }
        } else {
            Write-Info "Service exists but is not running (Status: $($service.Status))"
        }
        Write-Info "Removing Windows Service..."
        & sc.exe delete $serviceName 2>&1 | Out-Null
        Start-Sleep -Seconds 2
        $service = Get-Service -Name $serviceName -ErrorAction SilentlyContinue
        if (-not $service) {
            Write-Success "Service removed successfully"
            return "Removed"
        }
        Write-Warn "Service still exists after deletion attempt"
        return "Still present: $serviceName was not deleted (status: $($service.Status))"
    } catch {
        $reason = $_.Exception.Message
        Write-Warn "Error managing service: $reason"
        if (Get-Service -Name $serviceName -ErrorAction SilentlyContinue) {
            return "Still present: $reason"
        }
        return "Not present after an error: $reason"
    }
}

function Get-AgentBinaries {
    param([Parameter(Mandatory = $true)] [string]$Dir)
    $binaryPath = Join-Path $Dir "patchmon-agent.exe"
    if (Test-Path -LiteralPath $binaryPath) { $binaryPath }
    foreach ($f in @(Get-ChildItem -LiteralPath $Dir -Filter "patchmon-agent*.backup.*" -ErrorAction SilentlyContinue)) { $f.FullName }
}

function Remove-AgentBinaries {
    param([Parameter(Mandatory = $true)] [string]$Dir)
    $targets = @(Get-AgentBinaries -Dir $Dir)
    $binaryPath = Join-Path $Dir "patchmon-agent.exe"
    if ($targets -notcontains $binaryPath) { Write-Info "Agent binary not found at: $binaryPath" }
    if ($targets.Count -eq 0) {
        Write-Info "No agent binaries found to remove"
        return "Not found"
    }
    if (Get-Process -Name "patchmon-agent" -ErrorAction SilentlyContinue) {
        Write-Warn "Binary is in use by a process, waiting..."
        Start-Sleep -Seconds 3
    }
    $left = [System.Collections.Generic.List[string]]::new()
    foreach ($t in $targets) {
        Write-Warn "Removing: $t"
        try {
            Remove-Item -LiteralPath $t -Force -ErrorAction Stop
        } catch {
            Write-Warn "Failed to remove ${t}: $($_.Exception.Message)"
        }
        if (Test-Path -LiteralPath $t) { $left.Add($t) }
    }
    if ($left.Count -gt 0) {
        Write-Warn "You may need to manually delete: $($left -join ', ')"
    } else {
        Write-Success "Agent binaries removed"
    }
    return Get-RemovalResult -Total $targets.Count -Left $left
}

function Get-MachinePath {
    return [Environment]::GetEnvironmentVariable("Path", [EnvironmentVariableTarget]::Machine)
}

function Set-MachinePath {
    param([string]$Value)
    [Environment]::SetEnvironmentVariable("Path", $Value, [EnvironmentVariableTarget]::Machine)
}

function Test-PathEntry {
    param([string]$Entry, [string]$Dir)
    return $Entry.Trim().TrimEnd('\') -eq $Dir.TrimEnd('\')
}

function Remove-FromMachinePath {
    param([Parameter(Mandatory = $true)] [string]$Dir)
    try {
        $entries = @("$(Get-MachinePath)" -split ';')
        if (-not @($entries | Where-Object { Test-PathEntry -Entry $_ -Dir $Dir })) {
            Write-Info "PatchMon not found in system PATH"
            return "Not found"
        }
        Write-Warn "Removing PatchMon from system PATH..."
        Set-MachinePath -Value (@($entries | Where-Object { -not (Test-PathEntry -Entry $_ -Dir $Dir) }) -join ';')
        if (@("$(Get-MachinePath)" -split ';' | Where-Object { Test-PathEntry -Entry $_ -Dir $Dir })) {
            Write-Warn "$Dir is still in the system PATH"
            return "Still present: $Dir is still in the system PATH"
        }
        Write-Success "Removed from PATH"
        return "Removed"
    } catch {
        $reason = $_.Exception.Message
        Write-Warn "Failed to remove from PATH: $reason"
        return "Still present: $reason"
    }
}

function Invoke-ConfigRemoval {
    param([Parameter(Mandatory = $true)] [string]$Path)
    try {
        return Remove-ConfigDir -Path $Path
    } catch {
        $reason = $_.Exception.Message
        Write-Warn "Could not remove ${Path}: $reason"
        return "Left in place: $reason"
    }
}

function Get-AgentLogFiles {
    param([Parameter(Mandatory = $true)] [string]$Path)
    $found = [System.Collections.Generic.List[string]]::new()
    $log = Join-Path $Path "patchmon-agent.log"
    if (Test-Path -LiteralPath $log -PathType Leaf) { $found.Add($log) }
    foreach ($f in @(Get-ChildItem -LiteralPath $Path -Filter "patchmon-agent.log.old.*" -File -ErrorAction SilentlyContinue)) { $found.Add($f.FullName) }
    return $found
}

function Get-LogsResult {
    param(
        [Parameter(Mandatory = $true)] [AllowEmptyCollection()] [string[]]$Before,
        [Parameter(Mandatory = $true)] [AllowEmptyCollection()] [string[]]$AfterConfig,
        [Parameter(Mandatory = $true)] [AllowEmptyCollection()] [string[]]$Now,
        [bool]$Requested,
        [string]$Untrusted
    )
    if (-not $Requested) { return "Preserved" }
    if ($Untrusted) { return "Left in place: $Untrusted" }
    $all = @(@($Before) + @($AfterConfig) | Select-Object -Unique)
    if ($all.Count -eq 0) { return "Not found" }
    if ($Now.Count -eq 0 -and $AfterConfig.Count -eq 0) { return "Removed with the configuration directory" }
    return Get-RemovalResult -Total $all.Count -Left $Now
}

function Remove-ConfigAndLogs {
    param([Parameter(Mandatory = $true)] [string]$Path, [bool]$Config, [bool]$Logs, [bool]$HelperLoaded)
    $before = @()
    if ($HelperLoaded -and (Test-ConfigDirTrusted -Path $Path)) { $before = @(Get-AgentLogFiles -Path $Path) }

    $configResult = "Preserved"
    if ($Config) {
        Write-Info "Removing configuration files..."
        if ($HelperLoaded) {
            $configResult = Invoke-ConfigRemoval -Path $Path
        } elseif (Test-Path -LiteralPath $Path) {
            $configResult = "Left in place: the helper that deletes without following links could not be loaded"
        } else {
            $configResult = "Not found"
        }
    } else {
        Write-Info "Configuration files preserved (use -RemoveConfig to remove)"
        if (Test-Path -LiteralPath $Path) {
            Write-Host "   Location: $Path" -ForegroundColor Gray
        }
    }

    $trusted = $HelperLoaded -and (Test-ConfigDirTrusted -Path $Path)
    $afterConfig = @()
    if ($trusted) { $afterConfig = @(Get-AgentLogFiles -Path $Path) }
    if ($Logs -and $trusted) {
        Write-Info "Removing log files..."
        foreach ($f in $afterConfig) {
            try {
                Remove-Item -LiteralPath $f -Force -ErrorAction Stop
                Write-Success "Removed log file: $f"
            } catch {
                Write-Warn "Failed to remove log file ${f}: $($_.Exception.Message)"
            }
        }
    } elseif (-not $Logs) {
        Write-Info "Log files preserved (use -RemoveLogs to remove)"
    }
    $now = @()
    if ($trusted) { $now = @(Get-AgentLogFiles -Path $Path) }

    $untrusted = ""
    if (-not $trusted -and (Test-Path -LiteralPath $Path)) {
        if ($HelperLoaded) {
            $untrusted = "$Path is not a directory that only SYSTEM and Administrators own"
        } else {
            $untrusted = "the helper that deletes without following links could not be loaded"
        }
        if ($Logs) { Write-Warn "Log files left in place: $untrusted" }
    }
    $logsResult = Get-LogsResult -Before $before -AfterConfig $afterConfig -Now $now -Requested ($Config -or $Logs) -Untrusted $untrusted
    return @{ Config = $configResult; Logs = $logsResult; Trusted = $trusted }
}

Write-Host ""
Write-Info "Starting PatchMon Agent Removal..."
Write-Host ""

# Step 1: Stop and remove Windows Service
Write-Info "Stopping PatchMon service..."
$serviceResult = Remove-AgentService

# Step 2: Stop any running agent processes
Write-Info "Stopping any running PatchMon processes..."
$processes = Get-Process -Name "patchmon-agent" -ErrorAction SilentlyContinue
if ($processes) {
    Write-Warn "Found $($processes.Count) running PatchMon process(es), stopping them..."
    $processes | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2

    # Verify they stopped
    $remaining = Get-Process -Name "patchmon-agent" -ErrorAction SilentlyContinue
    if ($remaining) {
        Write-Warn "Some processes are still running after stop command"
    } else {
        Write-Success "All processes stopped"
    }
} else {
    Write-Info "No running PatchMon processes found"
}

# Step 3: Remove agent binaries
Write-Info "Removing agent binaries..."
$binaryResult = Remove-AgentBinaries -Dir $InstallPath

# Step 4: Remove from PATH
Write-Info "Removing PatchMon from system PATH..."
$pathResult = Remove-FromMachinePath -Dir $InstallPath

# Step 5: Remove installation directory (if empty or RemoveAll)
Write-Info "Checking installation directory..."
if (Test-Path $InstallPath) {
    $items = Get-ChildItem -Path $InstallPath -ErrorAction SilentlyContinue
    if ($items.Count -eq 0 -or $RemoveAll) {
        Write-Warn "Removing installation directory: $InstallPath"
        try {
            Remove-Item -Path $InstallPath -Recurse -Force -ErrorAction Stop
            Write-Success "Installation directory removed"
        } catch {
            Write-Warn "Failed to remove installation directory: $_"
            Write-Warn "You may need to manually delete: $InstallPath"
        }
    } else {
        Write-Info "Installation directory contains files, leaving it (use -RemoveAll to force removal)"
    }
} else {
    Write-Info "Installation directory not found"
}

# Step 6: Remove configuration files (optional)
# Nothing under the config directory is deleted through a path that could be a link, or out of a tree another account can change.
$helperLoaded = $false
try {
    Import-AclHelper -BuildDir ([Environment]::GetFolderPath("ProgramFiles"))
    $helperLoaded = $true
} catch {
    Write-Warn "Could not load the helper that deletes without following links: $($_.Exception.Message)"
    Write-Warn "Leaving $ConfigPath in place. Check its contents and delete it by hand"
}

$removal = Remove-ConfigAndLogs -Path $ConfigPath -Config ([bool]$RemoveConfig) -Logs ([bool]$RemoveLogs) -HelperLoaded $helperLoaded
$configResult = $removal.Config
$logsResult = $removal.Logs
$configDirTrusted = $removal.Trusted

# Step 8: Clean up backup files in config directory (if RemoveConfig or RemoveAll)
if (($RemoveConfig -or $RemoveAll) -and $configDirTrusted) {
    Write-Info "Checking for backup files..."
    $backupFiles = @(Get-ChildItem -LiteralPath $ConfigPath -Filter "*.backup.*" -ErrorAction SilentlyContinue)
    if ($backupFiles.Count -gt 0) {
        Write-Warn "Removing $($backupFiles.Count) backup file(s)..."
        $backupFiles | Remove-Item -Force -ErrorAction SilentlyContinue
        $remaining = @(Get-ChildItem -LiteralPath $ConfigPath -Filter "*.backup.*" -ErrorAction SilentlyContinue)
        if ($remaining.Count -gt 0) {
            Write-Warn "$($remaining.Count) backup file(s) could not be deleted from $ConfigPath"
        } else {
            Write-Success "Backup files removed"
        }
    } else {
        Write-Info "No backup files found"
    }
}

# A later step can finish what an earlier one could not
$serviceResult = Get-FinalResult -Result $serviceResult -StillThere ([bool](Get-Service -Name $serviceName -ErrorAction SilentlyContinue))
$binaryResult = Get-FinalResult -Result $binaryResult -StillThere (@(Get-AgentBinaries -Dir $InstallPath).Count -gt 0)

# Final summary
Write-Host ""
Write-Success "Removal process complete!"
Write-Host ""
Write-Info "Summary of actions taken:"
Write-Host "  - Windows Service: $serviceResult" -ForegroundColor Gray
Write-Host "  - Agent binaries: $binaryResult" -ForegroundColor Gray
Write-Host "  - System PATH: $pathResult" -ForegroundColor Gray
Write-Host "  - Configuration files: $configResult" -ForegroundColor Gray
Write-Host "  - Log files: $logsResult" -ForegroundColor Gray

if (-not $RemoveAll) {
    Write-Host ""
    Write-Info "To completely remove config and logs, run with -RemoveAll"
    Write-Host "  .\patchmon_remove_windows.ps1 -RemoveAll -Force" -ForegroundColor Cyan
}

Write-Host ""
if (Test-LeftBehind @($serviceResult, $binaryResult, $pathResult, $configResult, $logsResult)) { exit 1 }
