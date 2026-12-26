package policysched

import (
	"strings"
	"testing"
)

func TestARingOneThatLostItsLastHostIsCalledEmpty(t *testing.T) {
	if why := withoutSuccess(nil); !strings.HasPrefix(why, "ring 1 has no hosts") || !strings.Contains(why, "Add a host of this policy to ring 1") {
		t.Errorf("why = %q", why)
	}
}
