package hardware

import (
	"io"
	"testing"

	"github.com/sirupsen/logrus"

	"patchmon-agent/internal/constants"
)

func TestCPUModelFreeBSD(t *testing.T) {
	if cpuModelFallback() == "" {
		t.Fatal("hw.model sysctl returned nothing")
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	m := New(logger)
	if got := m.getCPUModel(); got == "" || got == constants.ErrUnknownValue {
		t.Fatalf("getCPUModel() = %q", got)
	}
}
