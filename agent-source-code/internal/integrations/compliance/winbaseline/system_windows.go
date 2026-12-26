//go:build windows

package winbaseline

import (
	"bytes"
	"embed"
	"fmt"
	"sync"
	"time"

	"patchmon-agent/internal/procgroup"

	"github.com/sirupsen/logrus"
	"golang.org/x/sys/windows"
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
		logger: logger, bundle: b, host: host, now: time.Now, stopping: procgroup.Stopping,
		newReader: func() Reader { return &hostReader{} },
	}
}

// The name buffer Windows returns is never freed, so this runs once per process.
var joinStatus = sync.OnceValues(func() (uint32, error) {
	var name *uint16
	var status uint32
	err := windows.NetGetJoinInformation(nil, &name, &status)
	return status, err
})

func detectHost() (Host, error) {
	v := windows.RtlGetVersion()
	h := Host{OSVersion: fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)}
	if v.ProductType == productWorkstation {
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
