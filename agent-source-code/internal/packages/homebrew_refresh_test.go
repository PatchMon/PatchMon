package packages

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestTheRefresherAlsoDecidesAboutHomebrew(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	var asked []string
	m := New(logger, CacheRefreshConfig{Refresher: func(_ context.Context, manager string) error {
		asked = append(asked, manager)
		return errors.New("host policy is report-only")
	}})
	m.macosManager.RefreshHomebrew()
	if len(asked) != 1 || asked[0] != "brew" {
		t.Fatalf("asked about %v, want brew", asked)
	}
}
