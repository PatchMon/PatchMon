package packages

import "testing"

const virtioUpgradeOutput = `Found Virtio-win-guest-tools [RedHat.VirtIO] Version 0.1.285-1
This application is licensed to you by its owner.
Microsoft is not responsible for, nor does it grant any licenses to, third-party packages.
Downloading https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.285-1/virtio-win-guest-tools.exe
Successfully verified installer hash
Starting package install...
Restart your PC to finish installation.
`

func TestWingetUpgradeExitZeroWithRestartToFinish(t *testing.T) {
	cases := []struct {
		name   string
		output string
		reboot bool
	}{
		{"en-US", virtioUpgradeOutput, true},
		{"de-DE", "Starten des Paketinstallationsvorgangs...\nStarten Sie den PC neu, um die Installation abzuschließen.\n", true},
		{"it-IT doubled full stop", "Riavvia il PC per completare l'installazione..\n", true},
		{"indented", "  Restart your PC to finish installation.\r\n", true},
		{"raw resource name", "InstallFlowInstallSuccess\r\nInstallFlowReturnCodeRebootRequiredToFinish\r\n", true},
		{"raw no restart", "InstallFlowStartingPackageInstall\r\nInstallFlowInstallSuccess\r\n", false},
		{"no restart", "Starting package install...\nSuccessfully installed\n", false},
		{"mentioned mid-line", "Note: Restart your PC to finish installation. is not printed here\n", false},
	}
	for _, c := range cases {
		oc := classifyWingetUpgradeExit(0, false, c.output, "RedHat.VirtIO")
		if oc.Status != itemInstalled || oc.RebootRequired != c.reboot {
			t.Errorf("%s: %+v, want installed with reboot=%v", c.name, oc, c.reboot)
		}
	}
	if oc := classifyWingetUpgradeExit(0, true, virtioUpgradeOutput, "RedHat.VirtIO"); oc.RebootRequired {
		t.Errorf("dry run must not request a restart: %+v", oc)
	}
}

func TestRunWingetRestartToFinishReachesRun(t *testing.T) {
	g := &fakeWinget{codes: map[string]uint32{"RedHat.VirtIO": 0}, output: virtioUpgradeOutput}
	res := runFake(WindowsPatchRequest{Targets: []WindowsPatchTarget{{Kind: WindowsTargetWinget, ID: "RedHat.VirtIO"}}}, &recorder{}, &fakeWUA{}, g)
	it := itemByID(res, "RedHat.VirtIO")
	if it.Status != itemInstalled || !it.RebootRequired {
		t.Errorf("item = %+v", it)
	}
	if !res.RebootRequired {
		t.Error("an app that asks for a restart must mark the run as needing one")
	}
}
