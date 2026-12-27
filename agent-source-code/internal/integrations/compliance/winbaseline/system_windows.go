//go:build windows

package winbaseline

import (
	"bytes"
	"embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed data/*.json
var content embed.FS

var serverBuilds = map[uint32]int{14393: 2016, 17763: 2019, 20348: 2022, 26100: 2025}

const (
	productWorkstation      = 1
	productDomainController = 2
)

// New loads the baseline for the running Windows Server version.
func New(logger *logrus.Logger) *Scanner {
	host, err := detectHost()
	if err != nil {
		return unavailable(logger, err.Error())
	}
	data, err := content.ReadFile(fmt.Sprintf("data/windows-%d.json", host.OSYear))
	if err != nil {
		return unavailable(logger, err.Error())
	}
	b, err := DecodeBundle(bytes.NewReader(data))
	if err != nil {
		return unavailable(logger, err.Error())
	}
	return &Scanner{
		logger: logger, bundle: b, host: host, now: time.Now, stopping: exports.Stopping,
		newReader: func() Reader { return &hostReader{} },
	}
}

var join struct {
	sync.Mutex
	known  bool
	status uint32
}

// The name buffer Windows returns is never freed, so a successful answer is kept for the life of the process.
func joinStatus() (uint32, error) {
	join.Lock()
	defer join.Unlock()
	if join.known {
		return join.status, nil
	}
	var name *uint16
	if err := windows.NetGetJoinInformation(nil, &name, &join.status); err != nil {
		return 0, err
	}
	join.known = true
	return join.status, nil
}

// Windows 11 multi-session reports itself as a server and shares its build number with Windows Server 2025.
func serverEdition() (bool, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false, err
	}
	defer func() { _ = k.Close() }()
	edition, _, err := k.GetStringValue("EditionID")
	if err != nil {
		return false, err
	}
	installation, _, err := k.GetStringValue("InstallationType")
	if err != nil {
		return false, err
	}
	return strings.HasPrefix(installation, "Server") && !strings.EqualFold(edition, "ServerRdsh"), nil
}

func detectHost() (Host, error) {
	v := windows.RtlGetVersion()
	h := Host{OSVersion: fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)}
	server, err := serverEdition()
	if err != nil {
		return h, fmt.Errorf("cannot read the Windows edition: %w", err)
	}
	if v.ProductType == productWorkstation || !server {
		return h, fmt.Errorf("the baseline covers Windows Server, not Windows desktop")
	}
	year, ok := serverBuilds[v.BuildNumber]
	if !ok {
		return h, fmt.Errorf("there is no baseline for Windows build %d", v.BuildNumber)
	}
	h.OSYear = year
	if v.ProductType == productDomainController {
		h.Role = RoleDomainController
		return h, nil
	}
	status, err := joinStatus()
	if err != nil {
		return h, fmt.Errorf("cannot tell whether the server is in a domain: %w", err)
	}
	h.Role = RoleWorkgroup
	if status == windows.NetSetupDomainName {
		h.Role = RoleMember
	}
	return h, nil
}
