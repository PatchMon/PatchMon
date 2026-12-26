//go:build darwin

package homebrew

import (
	"errors"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"unsafe"
)

func TestProcessGroupsFitTheKernelLimit(t *testing.T) {
	ids := []string{"20", "12", "61", "79", "398", "702", "701", "33", "98", "100", "204", "250", "395", "399", "400", "401", "80", "x"}
	got := processGroups(20, ids)
	if len(got) != maxProcessGroups || got[0] != 20 || got[1] != adminGID {
		t.Errorf("groups = %v", got)
	}
	if sorted := slices.Compact(slices.Sorted(slices.Values(got))); len(sorted) != len(got) {
		t.Errorf("duplicate groups: %v", got)
	}
	if got := processGroups(20, []string{"20", "12"}); !slices.Equal(got, []uint32{20, 12}) {
		t.Errorf("standard user: %v", got)
	}
	if got := processGroups(20, nil); !slices.Equal(got, []uint32{20}) {
		t.Errorf("unknown groups: %v", got)
	}
}

func TestKernelGroupLimit(t *testing.T) {
	if syscall.Geteuid() == 0 {
		t.Skip("would change the groups of the test process")
	}
	var ids []string
	for i := range 40 {
		ids = append(ids, strconv.Itoa(200+i))
	}
	groups := processGroups(20, ids)
	setgroups := func(g []uint32) error {
		_, _, errno := syscall.RawSyscall(syscall.SYS_SETGROUPS, uintptr(len(g)), uintptr(unsafe.Pointer(&g[0])), 0)
		return errno
	}
	if err := setgroups(groups); !errors.Is(err, syscall.EPERM) {
		t.Errorf("%d groups: %v, want only the missing root rights to be refused", len(groups), err)
	}
	if err := setgroups(append(groups, 999)); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("%d groups: %v, want EINVAL", len(groups)+1, err)
	}
}
