package macpackages

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestRefresherReplacesBrewUpdate(t *testing.T) {
	prevRun, prevStamp := brewRun, brewUpdateStampPath
	t.Cleanup(func() { brewRun, brewUpdateStampPath = prevRun, prevStamp })
	brewUpdateStampPath = filepath.Join(t.TempDir(), "stamp")
	ran := false
	brewRun = func(time.Duration, ...string) ([]byte, error) { ran = true; return nil, nil }

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	m := NewMacOSManager(logger)
	asked := 0
	m.SetRefresher(func(context.Context, string) error { asked++; return errors.New("refused") })
	m.maybeBrewUpdate()
	if asked != 1 || ran {
		t.Fatalf("refresher asked %d times, brew ran: %v", asked, ran)
	}
}
