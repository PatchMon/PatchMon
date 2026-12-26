package commands

import (
	"errors"
	"testing"
)

func TestApplyConfigRestartsOnlyOnceNoPatchRunIsActive(t *testing.T) {
	restarts, _ := withRestartGuard(t)
	fakeOutputServer(t)
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch run refused")
	}
	if err := applyConfig(map[string]interface{}{"docker": true}); err != nil {
		t.Fatal(err)
	}
	if !cfgManager.IsIntegrationEnabled("docker") {
		t.Fatal("the settings must be saved at once")
	}
	if *restarts != 0 {
		t.Fatal("the agent restarted during a patch run")
	}
	end()
	if *restarts != 1 {
		t.Fatalf("restarts after the patch run = %d, want 1", *restarts)
	}
	if err := applyConfig(map[string]interface{}{"docker": false}); err != nil || *restarts != 2 {
		t.Fatalf("an idle agent restarts at once: err=%v restarts=%d", err, *restarts)
	}
}

func TestDeferredRestartFollowsAFailedUpdate(t *testing.T) {
	restarts, _ := withRestartGuard(t)
	stubAgentUpdater(t)
	agentUpdater = func() error { return errors.New("download failed") }
	end, _ := beginPatchRun()
	restartWhenIdle()
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("update not deferred")
	}
	end()
	if *restarts != 1 {
		t.Fatalf("restarts after the update failed = %d, want 1", *restarts)
	}
}

func TestDefaultRestarterRestartsTheServiceWithAndWithoutTheHelper(t *testing.T) {
	prevService, prevHelper := serviceRestarter, useHelper
	t.Cleanup(func() { serviceRestarter, useHelper = prevService, prevHelper })
	calls := 0
	serviceRestarter = func(string, string) error { calls++; return nil }
	for i, helper := range []bool{true, false} {
		useHelper = func() bool { return helper }
		agentRestarter()
		if calls != i+1 {
			t.Fatalf("helper=%v: the service was not restarted", helper)
		}
	}
}
