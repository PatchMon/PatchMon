package packages

import (
	"reflect"
	"strings"
	"testing"
)

func rowIDs(rows []wingetRow) []string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.id)
	}
	return ids
}

// Rows observed on a Windows 11 VM: the service (LocalSystem) saw only the
// machine rows, while an administrator's shell added their MSIX registrations
// and per-user installs, which winget lists under --scope user.
func TestWithoutUserScopedKeepsMachineRows(t *testing.T) {
	rows := []wingetRow{
		{id: `ARP\Machine\X86\Microsoft Copilot`},
		{id: "Microsoft.Edge"},
		{id: "Microsoft.WindowsTerminal"},
		{id: `MSIX\Microsoft.Paint_11.2609.441.0_arm64__8wekyb3d8bbwe`},
		{id: "Microsoft.OneDrive"},
		{id: `ARP\User\X64\SomeApp`},
		{id: ""},
	}
	user := []wingetEntry{
		{ID: "Microsoft.WindowsTerminal"},
		{ID: `MSIX\Microsoft.Paint_11.2609.441.0_arm64__8wekyb3d8bbwe`},
		{ID: "Microsoft.OneDrive"},
		{ID: `ARP\User\X64\SomeApp`},
		{ID: ""},
	}
	got := rowIDs(withoutUserScoped(rows, user))
	want := []string{`ARP\Machine\X86\Microsoft Copilot`, "Microsoft.Edge", ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

// An ID that is a strict prefix of a user-scope ID is a different package
// unless one of the two was cut short by winget.
func TestWithoutUserScopedPrefixesNeedTruncation(t *testing.T) {
	rows := []wingetRow{
		{id: "Microsoft.WindowsAppRuntime.1"},
		{id: "Microsoft.WindowsAppRuntime.1.7"},
	}
	got := rowIDs(withoutUserScoped(rows, []wingetEntry{{ID: "Microsoft.WindowsAppRuntime.1.7"}}))
	if want := []string{"Microsoft.WindowsAppRuntime.1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

func TestWithoutUserScopedMatchesTruncatedIDs(t *testing.T) {
	const full = `MSIX\Microsoft.ApplicationCompatibilityEnhancements_1.2511.9.0_arm64__8wekyb3d8bbwe`
	t.Run("truncated in the user listing", func(t *testing.T) {
		rows := []wingetRow{{id: full}, {id: "Microsoft.Edge"}}
		got := rowIDs(withoutUserScoped(rows, []wingetEntry{{ID: full[:30] + "…"}}))
		if want := []string{"Microsoft.Edge"}; !reflect.DeepEqual(got, want) {
			t.Errorf("kept %q, want %q", got, want)
		}
	})
	t.Run("truncated in the full listing", func(t *testing.T) {
		rows := wingetEntriesToRows([]wingetEntry{{Name: "Compat", ID: full[:30] + "…", Version: "1.0"}}, nil)
		if !rows[0].idTruncated {
			t.Fatal("row ID should be flagged as truncated")
		}
		if got := withoutUserScoped(rows, []wingetEntry{{ID: full}}); len(got) != 0 {
			t.Errorf("kept %q, want none", rowIDs(got))
		}
	})
	t.Run("untruncated row is not a prefix match", func(t *testing.T) {
		rows := wingetEntriesToRows([]wingetEntry{{Name: "Compat", ID: full[:30], Version: "1.0"}}, nil)
		if got := withoutUserScoped(rows, []wingetEntry{{ID: full}}); len(got) != 1 {
			t.Errorf("kept %q, want the row", rowIDs(got))
		}
	})
}

func TestWithoutUserScopedNoUserEntries(t *testing.T) {
	rows := []wingetRow{{id: "Microsoft.Edge"}}
	if got := withoutUserScoped(rows, nil); len(got) != 1 {
		t.Errorf("kept %q, want the row", rowIDs(got))
	}
}

func TestRegistryUninstallPaths(t *testing.T) {
	service := registryUninstallPaths(false)
	if !strings.Contains(service, `HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*`) {
		t.Errorf("service collection must keep HKCU:\n%s", service)
	}
	machine := registryUninstallPaths(true)
	if strings.Contains(machine, "HKCU:") {
		t.Errorf("machine-scope collection must leave out HKCU:\n%s", machine)
	}
	for _, p := range []string{service, machine} {
		if !strings.HasPrefix(p, "$paths = @(") || !strings.HasSuffix(p, ")") ||
			strings.Count(p, `HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*`) != 1 ||
			strings.Count(p, `HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*`) != 1 {
			t.Errorf("malformed path list:\n%s", p)
		}
	}
}
