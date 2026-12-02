package hardware

import "golang.org/x/sys/unix"

// cpuModelFallback reads the CPU model straight from sysctl. gopsutil's
// cpu.Info also needs hw.clockrate, which FreeBSD only has on x86, so it
// fails on arm64.
func cpuModelFallback() string {
	model, err := unix.Sysctl("hw.model")
	if err != nil {
		return ""
	}
	return model
}
