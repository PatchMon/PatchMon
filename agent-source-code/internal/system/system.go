package system

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/sirupsen/logrus"

	"patchmon-agent/internal/constants"
	"patchmon-agent/internal/pkgmgr"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/proxmox"
	"patchmon-agent/pkg/models"
)

var agentMachineIDPath = privileged.MachineIDPath

// OSReleaseInfo holds parsed information from /etc/os-release
type OSReleaseInfo struct {
	Name            string
	PrettyName      string
	Version         string
	VersionID       string
	ID              string
	IDLike          string
	VersionCodename string
	BuildID         string
}

// Detector handles system information detection
type Detector struct {
	logger *logrus.Logger
}

// New creates a new system detector
func New(logger *logrus.Logger) *Detector {
	return &Detector{
		logger: logger,
	}
}

// parseOSRelease parses /etc/os-release file and returns OS information
func (d *Detector) parseOSRelease() (*OSReleaseInfo, error) {
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return nil, fmt.Errorf("failed to open /etc/os-release: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			// Log error but don't fail the function
			fmt.Printf("Warning: failed to close file: %v\n", err)
		}
	}()

	info := &OSReleaseInfo{}
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := strings.Trim(parts[1], "\"'")

		switch key {
		case "NAME":
			info.Name = value
		case "PRETTY_NAME":
			info.PrettyName = value
		case "VERSION":
			info.Version = value
		case "VERSION_ID":
			info.VersionID = value
		case "ID":
			info.ID = value
		case "ID_LIKE":
			info.IDLike = value
		case "VERSION_CODENAME":
			info.VersionCodename = value
		case "BUILD_ID":
			info.BuildID = value
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan /etc/os-release: %w", err)
	}

	return info, nil
}

// isFreeBSD checks if running on FreeBSD using uname -s
func (d *Detector) isFreeBSD() bool {
	cmd := exec.Command("uname", "-s")
	output, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(output)) == "FreeBSD"
}

// isPfSense checks if running on pfSense (FreeBSD-based firewall)
func (d *Detector) isPfSense() bool {
	// pfSense uses /cf/conf/config.xml for its config; vanilla FreeBSD does not
	_, err := os.Stat("/cf/conf/config.xml")
	return err == nil
}

// getPfSenseInfo gets pfSense OS type and version
func (d *Detector) getPfSenseInfo() (osType, osVersion string, err error) {
	osType = "pfSense"
	// pfSense stores its version in /etc/version (e.g. "2.5.2-RELEASE")
	data, err := os.ReadFile("/etc/version")
	if err != nil {
		d.logger.WithError(err).Debug("Failed to read /etc/version, using Unknown")
		return osType, "Unknown", nil
	}
	osVersion = strings.TrimSpace(string(data))
	if osVersion == "" {
		osVersion = "Unknown"
	}
	d.logger.WithFields(logrus.Fields{
		"os_type":    osType,
		"os_version": osVersion,
	}).Debug("Detected pfSense system")
	return osType, osVersion, nil
}

// getFreeBSDInfo gets FreeBSD OS type and version
func (d *Detector) getFreeBSDInfo() (osType, osVersion string, err error) {
	osType = "FreeBSD"

	// Use freebsd-version for accurate version info
	cmd := exec.Command("freebsd-version")
	output, err := cmd.Output()
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get FreeBSD version, falling back to uname -r")
		// Fallback to uname -r
		cmd = exec.Command("uname", "-r")
		output, err = cmd.Output()
		if err != nil {
			return osType, "Unknown", nil
		}
	}

	osVersion = strings.TrimSpace(string(output))

	d.logger.WithFields(logrus.Fields{
		"os_type":    osType,
		"os_version": osVersion,
	}).Debug("Detected FreeBSD system")

	return osType, osVersion, nil
}

var windowsServerYears = map[int]string{
	14393: "2016",
	17763: "2019",
	20348: "2022",
	26100: "2025",
}

// windowsBuild reads the build from gopsutil's KernelVersion, e.g. "10.0.20348.2762 Build 20348.2762".
func windowsBuild(kernelVersion string) int {
	version, _, _ := strings.Cut(kernelVersion, " ")
	fields := strings.Split(version, ".")
	if len(fields) < 3 {
		return 0
	}
	build, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0
	}
	return build
}

// Desktop builds share the Server build numbers, so only a Server product type gets a year.
func resolveWindowsOSVersion(platformFamily, platformVersion, releaseID, kernelVersion string) string {
	feature := platformVersion
	if feature == "" {
		feature = releaseID
	}
	if strings.HasPrefix(platformFamily, "Server") {
		if year, ok := windowsServerYears[windowsBuild(kernelVersion)]; ok {
			if feature == "" {
				return "Server " + year
			}
			return "Server " + year + " (" + feature + ")"
		}
		if feature != "" {
			return "Server " + feature
		}
	}
	for _, v := range []string{feature, kernelVersion} {
		if v != "" {
			return v
		}
	}
	return "Unknown"
}

// Alpine has no VERSION, only VERSION_ID. Arch has BUILD_ID=rolling, and its container
// images add a VERSION_ID that is only the image build date.
func resolveLinuxOSVersion(info *OSReleaseInfo, alpineRelease string) string {
	rolling := ""
	if info.BuildID == "rolling" {
		rolling = info.BuildID
	}
	for _, v := range []string{info.Version, rolling, info.VersionID, alpineRelease, info.BuildID} {
		if v != "" {
			return v
		}
	}
	return "Unknown"
}

// DetectOS detects the operating system and version using /etc/os-release
func (d *Detector) DetectOS() (osType, osVersion string, err error) {
	// Check for Windows first (uses gopsutil)
	if runtime.GOOS == "windows" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		info, infoErr := host.InfoWithContext(ctx)
		if infoErr != nil {
			return "Windows", "Unknown", nil
		}
		return "Windows", resolveWindowsOSVersion(info.PlatformFamily, info.PlatformVersion, windowsReleaseID(), info.KernelVersion), nil
	}
	if runtime.GOOS == "darwin" {
		return d.getMacOSInfo()
	}
	// Check for FreeBSD first (doesn't have /etc/os-release)
	if d.isFreeBSD() {
		if d.isPfSense() {
			return d.getPfSenseInfo()
		}
		return d.getFreeBSDInfo()
	}

	// Try to parse /etc/os-release first
	osReleaseInfo, err := d.parseOSRelease()
	if err != nil {
		d.logger.WithError(err).Warn("Failed to parse /etc/os-release, falling back to gopsutil")

		// Fallback to gopsutil
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		info, err := host.InfoWithContext(ctx)
		if err != nil {
			d.logger.WithError(err).Warn("Failed to get host info")
			return "", "", err
		}

		osType = info.Platform
		osVersion = info.PlatformVersion

		return osType, osVersion, nil
	}

	// Use NAME for OS type (e.g., "Pop!_OS", "Debian GNU/Linux", "Rocky Linux")
	osType = osReleaseInfo.Name
	if osType == "" {
		osType = "Unknown"
	}

	alpineRelease := ""
	if osReleaseInfo.Version == "" && osReleaseInfo.VersionID == "" {
		if data, err := os.ReadFile(alpineReleaseFile); err == nil {
			alpineRelease = strings.TrimSpace(string(data))
		}
	}
	osVersion = resolveLinuxOSVersion(osReleaseInfo, alpineRelease)
	if release := ucsRelease(lsbReleaseFile); release != "" {
		osType, osVersion = ucsOSType, release
	} else if p, ok, err := proxmox.Detect(); err != nil {
		if pkgmgr.Detect() == "apt" {
			return "", "", err
		}
		d.logger.WithError(err).Debug("Ignoring dpkg-query: this host does not use apt")
	} else if ok {
		osType, osVersion = p.Name, p.Version
	}

	d.logger.WithFields(logrus.Fields{
		"name":          osReleaseInfo.Name,
		"version":       osReleaseInfo.Version,
		"version_id":    osReleaseInfo.VersionID,
		"id":            osReleaseInfo.ID,
		"id_like":       osReleaseInfo.IDLike,
		"final_type":    osType,
		"final_version": osVersion,
	}).Debug("Parsed OS release information")

	return osType, osVersion, nil
}

// GetSystemInfo gets additional system information
func (d *Detector) GetSystemInfo() models.SystemInfo {
	d.logger.Debug("Beginning system information collection")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Probed once so the uptime string and the boot time cannot disagree.
	uptime, containerised := containerUptime()

	info := models.SystemInfo{
		KernelVersion: d.GetKernelVersion(),
		SELinuxStatus: d.getSELinuxStatus(),
		SystemUptime:  d.getSystemUptime(ctx, uptime, containerised),
		BootTime:      d.getBootTime(ctx, uptime, containerised),
		LoadAverage:   d.getLoadAverage(ctx),
	}

	d.logger.WithFields(logrus.Fields{
		"kernel":  info.KernelVersion,
		"selinux": info.SELinuxStatus,
		"uptime":  info.SystemUptime,
	}).Debug("Collected kernel, SELinux, and uptime information")

	return info
}

// GetArchitecture returns the system architecture
func (d *Detector) GetArchitecture() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	info, err := host.InfoWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get architecture")
		return constants.ArchUnknown
	}

	return info.KernelArch
}

// GetHostname returns the system hostname
func (d *Detector) GetHostname() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	info, err := host.InfoWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get hostname")
		// Fallback to os.Hostname
		return os.Hostname()
	}

	return info.Hostname, nil
}

func selectPrimaryIPAddress(ips []net.IP) string {
	var ipv6Fallback string
	for _, ip := range ips {
		if !ip.IsGlobalUnicast() {
			continue
		}
		if ip.To4() != nil {
			return ip.String()
		}
		if ipv6Fallback == "" {
			ipv6Fallback = ip.String()
		}
	}
	return ipv6Fallback
}

// GetIPAddress gets the primary IP address using network interfaces
func (d *Detector) GetIPAddress() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get network interfaces")
		return ""
	}

	var ips []net.IP

	for _, iface := range interfaces {
		// Skip loopback and down interfaces
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok {
				ips = append(ips, ipnet.IP)
			}
		}
	}

	return selectPrimaryIPAddress(ips)
}

// GetKernelVersion gets the kernel version
func (d *Detector) GetKernelVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	info, err := host.InfoWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get kernel version")
		return constants.ErrUnknownValue
	}

	return info.KernelVersion
}

// getSELinuxStatus gets SELinux status using file reading
func (d *Detector) getSELinuxStatus() string {
	// Windows, macOS and FreeBSD don't use SELinux
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" || d.isFreeBSD() {
		return constants.SELinuxDisabled
	}

	// Try getenforce command first
	if cmd := exec.Command("getenforce"); cmd != nil {
		if output, err := cmd.Output(); err == nil {
			status := strings.ToLower(strings.TrimSpace(string(output)))
			// Map "enforcing" to "enabled" for server validation
			if status == constants.SELinuxEnforcing {
				return constants.SELinuxEnabled
			}
			if status == constants.SELinuxPermissive {
				return constants.SELinuxPermissive
			}
			return status
		}
	}

	// Fallback to reading config file
	if data, err := os.ReadFile("/etc/selinux/config"); err == nil {
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if value, found := strings.CutPrefix(line, "SELINUX="); found {
				status := strings.ToLower(strings.Trim(value, "\"'"))
				// Map "enforcing" to "enabled" for server validation
				if status == constants.SELinuxEnforcing {
					return constants.SELinuxEnabled
				}
				if status == constants.SELinuxPermissive {
					return constants.SELinuxPermissive
				}
				return status
			}
		}
	}

	return constants.SELinuxDisabled
}

// getSystemUptime gets system uptime. When containerised is set, uptime is the
// container's own figure from containerUptime and is used in preference to the
// host's, which is all gopsutil can report.
func (d *Detector) getSystemUptime(ctx context.Context, uptime time.Duration, containerised bool) string {
	if !containerised {
		info, err := host.InfoWithContext(ctx)
		if err != nil {
			d.logger.WithError(err).Warn("Failed to get uptime")
			return "Unknown"
		}
		uptime = time.Duration(info.Uptime) * time.Second
	}

	days := int(uptime.Hours() / 24)
	hours := int(uptime.Hours()) % 24
	minutes := int(uptime.Minutes()) % 60

	if days > 0 {
		return fmt.Sprintf("%d days, %d hours, %d minutes", days, hours, minutes)
	}
	if hours > 0 {
		return fmt.Sprintf("%d hours, %d minutes", hours, minutes)
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// getBootTime returns the host's boot instant (UTC) using gopsutil's
// host.Info().BootTime (Unix seconds since epoch). Returns nil on any
// collection error so the server's COALESCE preserves the previous value
// instead of clobbering it with a sentinel. Companion to getSystemUptime,
// which keeps shipping its pre-formatted string for back-compat with
// pre-boot_time servers.
//
// Inside a container the boot instant is derived from the container's own
// uptime, because gopsutil reports the host's.
func (d *Detector) getBootTime(ctx context.Context, uptime time.Duration, containerised bool) *time.Time {
	if containerised {
		t := time.Now().Add(-uptime).UTC()
		return &t
	}

	info, err := host.InfoWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get boot time")
		return nil
	}
	if info.BootTime == 0 {
		return nil
	}
	t := time.Unix(int64(info.BootTime), 0).UTC()
	return &t
}

// BootTime returns when this host, or the container the agent runs in, started. It is nil when unknown.
func (d *Detector) BootTime() *time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	uptime, containerised := containerUptime()
	return d.getBootTime(ctx, uptime, containerised)
}

// getLoadAverage gets system load average
func (d *Detector) getLoadAverage(ctx context.Context) []float64 {
	loadAvg, err := load.AvgWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get load average")
		return []float64{0, 0, 0}
	}

	return []float64{loadAvg.Load1, loadAvg.Load5, loadAvg.Load15}
}

// GetMachineID returns the system's machine ID using gopsutil
func (d *Detector) GetMachineID() string {
	src := machineIDSource.Load()
	if src == nil {
		return d.hostMachineID()
	}
	machineIDMu.Lock()
	defer machineIDMu.Unlock()
	if machineIDCached != "" {
		return machineIDCached
	}
	if id, err := (*src)(); err == nil && strings.TrimSpace(id) != "" {
		machineIDCached = strings.TrimSpace(id)
		return machineIDCached
	} else if err != nil {
		d.logger.WithError(err).Warn("Privileged helper did not return the machine ID; using the copy recorded at conversion")
	}
	if id, ok := agentMachineID(); ok {
		return id
	}
	return d.hostMachineID()
}

var (
	machineIDSource atomic.Pointer[func() (string, error)]
	machineIDMu     sync.Mutex
	machineIDCached string
)

// SetMachineIDSource makes GetMachineID ask src (the helper, for the agent user) and cache the answer.
func SetMachineIDSource(src func() (string, error)) {
	machineIDMu.Lock()
	defer machineIDMu.Unlock()
	machineIDCached = ""
	if src == nil {
		machineIDSource.Store(nil)
		return
	}
	machineIDSource.Store(&src)
}

func agentMachineID() (string, bool) {
	if runtime.GOOS != "linux" {
		return "", false
	}
	f, err := os.Open(agentMachineIDPath)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !privileged.OwnedByRoot(info) {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || len(data) > 256 {
		return "", false
	}
	id := strings.TrimSpace(string(data))
	if id == "" || strings.ContainsAny(id, "\r\n") {
		return "", false
	}
	return id, true
}

// HostMachineID returns the machine ID from the host, ignoring the copy captured at conversion.
func (d *Detector) HostMachineID() string {
	return d.hostMachineID()
}

func (d *Detector) hostMachineID() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Use gopsutil's HostID which reads from standard locations
	// (/etc/machine-id, /var/lib/dbus/machine-id, etc.)
	hostID, err := host.HostIDWithContext(ctx)
	if err != nil {
		d.logger.WithError(err).Warn("Failed to get host ID, using hostname as fallback")
		// Fallback to hostname if we can't get machine ID
		if hostname, err := os.Hostname(); err == nil {
			return hostname
		}
		return "unknown"
	}

	return hostID
}
