//go:build !freebsd

package hardware

func cpuModelFallback() string { return "" }
