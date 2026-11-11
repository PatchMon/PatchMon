package macos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const slackID = "com.tinyspeck.slackmacgap"

type appStoreEnv struct {
	root, apps, staging string
	codesignErr         func(path string) error
	codesignCalls       int
	running             bool
	pkg                 *fakePkg
	steps               []string
}

func stubAppStoreEnv(t *testing.T) *appStoreEnv {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &appStoreEnv{root: root, apps: filepath.Join(root, "Applications"), staging: filepath.Join(root, "db", "patchmon", "appstore")}
	for _, d := range []string{e.apps, filepath.Join(root, "db")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldStaging, oldApps, oldOwners, oldTool, oldLines, oldPs, oldChown, oldACLs, oldWait, oldPoll, oldStep, oldSwap :=
		appStoreStagingDir, applicationsDir, appStoreOwners, appStoreTool, appStoreToolLines, appStorePs, appStoreChown, listMasACLs, appStoreQuitWait, appStoreQuitPoll, appStoreStep, appStoreAfterSwap
	t.Cleanup(func() {
		appStoreStagingDir, applicationsDir, appStoreOwners, appStoreTool, appStoreToolLines, appStorePs, appStoreChown, listMasACLs, appStoreQuitWait, appStoreQuitPoll, appStoreStep, appStoreAfterSwap =
			oldStaging, oldApps, oldOwners, oldTool, oldLines, oldPs, oldChown, oldACLs, oldWait, oldPoll, oldStep, oldSwap
	})
	appStoreStagingDir, applicationsDir = e.staging, e.apps
	appStoreOwners = []uint32{0, uint32(os.Getuid())}
	appStoreChown = func(string, int, int) error { return nil }
	listMasACLs = func(context.Context, []string) (string, error) { return "", nil }
	appStoreQuitWait, appStoreQuitPoll = 50*time.Millisecond, 5*time.Millisecond
	appStorePs = func(context.Context) (string, error) {
		if e.running {
			return "/Applications/Other.app/Contents/MacOS/Other\n" + e.apps + "/Slack.app/Contents/MacOS/Slack\n", nil
		}
		return "/usr/libexec/logd\n" + e.apps + "/Slack.app/Contents/Library/LoginItems/Helper.app/Contents/MacOS/Helper\n", nil
	}
	appStoreStep = func(_ context.Context, _ ConsoleUser, _ string, step string, args []string, _ time.Duration) (string, error) {
		e.steps = append(e.steps, step+" "+strings.Join(args, " "))
		return "", nil
	}
	appStoreTool = e.tool(t)
	appStoreToolLines = func(ctx context.Context, consume func(io.Reader) error, name string, args ...string) error {
		out, _, err := e.tool(t)(ctx, name, args...)
		if err != nil {
			return err
		}
		return consume(strings.NewReader(out))
	}
	return e
}

type fakePkg struct {
	sigOut, spctlErr                              string
	plistVersion                                  string
	receipt                                       []byte
	scripts, setuid, extraComponent, extraPayload bool
	existingReceipt, groupWritable                bool
	bom                                           string
}

func (e *appStoreEnv) tool(t *testing.T) func(context.Context, string, ...string) (string, string, error) {
	return func(_ context.Context, name string, args ...string) (string, string, error) {
		p := e.pkg
		switch {
		case name == CodesignPath:
			e.codesignCalls++
			if e.codesignErr != nil {
				return "", "", e.codesignErr(args[len(args)-1])
			}
			return "", "", nil
		case p == nil:
		case name == PkgutilPath && args[0] == "--check-signature":
			return p.sigOut, "", nil
		case name == SpctlPath:
			if p.spctlErr != "" {
				return "", p.spctlErr, errors.New("exit status 3")
			}
			return "", readAppStoreFixture(t, "appstore_spctl.txt"), nil
		case name == xarPath && args[0] == "-tf":
			list := "com.tinyspeck.slackmacgap.pkg\ncom.tinyspeck.slackmacgap.pkg/Bom\ncom.tinyspeck.slackmacgap.pkg/Payload\ncom.tinyspeck.slackmacgap.pkg/PackageInfo\nDistribution\n"
			if p.scripts {
				list += "com.tinyspeck.slackmacgap.pkg/Scripts\n"
			}
			if p.extraComponent {
				list += "other.pkg\n"
			}
			return list, "", nil
		case name == xarPath && args[0] == "-xf":
			return "", "", extractMeta(t, args[3], args[4:])
		case name == lsbomPath:
			if p.bom != "" {
				return p.bom, "", nil
			}
			return readAppStoreFixture(t, "appstore_slack_lsbom.txt"), "", nil
		case name == PkgutilPath && args[0] == "--expand-full":
			return "", "", buildExpanded(t, args[2], p)
		}
		return "", "", fmt.Errorf("unexpected tool %s %v", name, args)
	}
}

func extractMeta(t *testing.T, dir string, members []string) error {
	files := map[string]string{
		"Distribution": readAppStoreFixture(t, "appstore_slack.dist"),
		"com.tinyspeck.slackmacgap.pkg/PackageInfo": readAppStoreFixture(t, "appstore_slack_packageinfo.xml"),
		"com.tinyspeck.slackmacgap.pkg/Bom":         "bom",
	}
	for _, m := range members {
		body, ok := files[m]
		if !ok {
			return fmt.Errorf("no member %s", m)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, m)), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, m), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func buildExpanded(t *testing.T, dir string, p *fakePkg) error {
	comp := filepath.Join(dir, "com.tinyspeck.slackmacgap.pkg")
	app := filepath.Join(comp, "Payload", "Slack.app")
	writeInfoPlist(t, app, slackID, p.plistVersion)
	bin := filepath.Join(app, "Contents", "MacOS", "Slack")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		return err
	}
	if p.extraPayload {
		if err := os.MkdirAll(filepath.Join(comp, "Payload", "Other.app"), 0o755); err != nil {
			return err
		}
	}
	if p.existingReceipt {
		if err := os.MkdirAll(filepath.Join(app, "Contents", "_MASReceipt"), 0o755); err != nil {
			return err
		}
	}
	if p.groupWritable {
		if err := os.Chmod(bin, 0o777); err != nil {
			return err
		}
		if err := os.Symlink("MacOS/Slack", filepath.Join(app, "Contents", "link")); err != nil {
			return err
		}
	}
	if p.setuid {
		return os.Chmod(bin, os.ModeSetuid|0o755)
	}
	return nil
}

func writeInfoPlist(t *testing.T, app, id, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleShortVersionString</key><string>` + version + `</string><key>CFBundleExecutable</key><string>Slack</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *appStoreEnv) installed(t *testing.T, name, version string) string {
	t.Helper()
	app := filepath.Join(e.apps, name+".app")
	writeInfoPlist(t, app, slackID, version)
	return app
}

func (e *appStoreEnv) target(t *testing.T) appStoreTarget {
	t.Helper()
	app := e.installed(t, "Slack", "4.52.182")
	tg, err := resolveAppStoreTarget("803453959", []AppStoreApp{{Path: app, AdamID: "803453959"}})
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func TestRootOnlyDirChain(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	me := uint32(os.Getuid())
	leaf := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rootOnlyDirChain(leaf, 0, me); err != nil {
		t.Fatalf("private chain refused: %v", err)
	}
	if err := rootOnlyDirChain(leaf, 0); err == nil || !strings.Contains(err.Error(), "not owned by root") {
		t.Errorf("user-owned chain: %v", err)
	}
	if err := os.Symlink(leaf, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() (string, func()){
		"symlink leaf": func() (string, func()) { return filepath.Join(root, "link"), func() {} },
		"group writable parent": func() (string, func()) {
			_ = os.Chmod(filepath.Join(root, "a"), 0o775)
			return leaf, func() { _ = os.Chmod(filepath.Join(root, "a"), 0o755) }
		},
		"readable leaf": func() (string, func()) {
			_ = os.Chmod(leaf, 0o755)
			return leaf, func() { _ = os.Chmod(leaf, 0o700) }
		},
		"relative": func() (string, func()) { return "a/b", func() {} },
		"unclean":  func() (string, func()) { return leaf + "/../b", func() {} },
	}
	for label, setup := range cases {
		p, undo := setup()
		if err := rootOnlyDirChain(p, 0, me); err == nil {
			t.Errorf("%s: accepted", label)
		}
		undo()
	}
}

func TestStagingRunIsPrivateAndExclusive(t *testing.T) {
	e := stubAppStoreEnv(t)
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(run.dir) != e.staging {
		t.Fatalf("run dir %s", run.dir)
	}
	f, err := run.create(stagedPkgName)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := f.Stat(); info.Mode().Perm() != 0o600 {
		t.Errorf("staged file mode %v", info.Mode())
	}
	if _, err := run.create(stagedPkgName); err == nil {
		t.Error("an existing file was reused")
	}
	target := filepath.Join(e.root, "elsewhere")
	if err := os.Symlink(target, run.path(stagedReceiptName)); err != nil {
		t.Fatal(err)
	}
	if _, err := run.create(stagedReceiptName); err == nil {
		t.Error("a symlink was followed")
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Error("the symlink target was created")
	}
	if err := run.checkFree(maxAppStorePkgBytes * 1024); err == nil {
		t.Error("free space check passed for an impossible size")
	}
	run.remove()
	if _, err := os.Stat(run.dir); !errors.Is(err, os.ErrNotExist) {
		t.Error("run dir not removed")
	}
}

func TestStaleAndKeptRuns(t *testing.T) {
	e := stubAppStoreEnv(t)
	if _, err := newStagingRun(context.Background()); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * staleRunAge)
	mk := func(name string, app bool) string {
		dir := filepath.Join(e.staging, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if app {
			writeInfoPlist(t, filepath.Join(dir, "Slack.app"), slackID, "1")
		}
		_ = os.Chtimes(dir, past, past)
		return dir
	}
	empty := mk("run-empty", false)
	withApp := mk("run-withapp", true)
	kept := mk("kept-old", true)
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(empty); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale empty run not removed")
	}
	if _, err := os.Stat(withApp); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale run holding an app was not renamed")
	}
	for _, d := range []string{filepath.Join(e.staging, "kept-withapp"), kept} {
		if _, err := os.Stat(filepath.Join(d, "Slack.app", "Contents", "Info.plist")); err != nil {
			t.Errorf("%s: app not kept: %v", d, err)
		}
	}
	writeInfoPlist(t, run.path("Stranger.app"), "com.stranger", "1")
	run.remove()
	if _, err := os.Stat(filepath.Join(keptPath(run.dir), "Stranger.app")); err != nil {
		t.Errorf("an app the run did not trust was deleted: %v", err)
	}
	got := KeptAppStoreRuns()
	if len(got) != 3 {
		t.Errorf("kept runs %v", got)
	}
}

func TestStagingRootRefusesAnUnsafeChain(t *testing.T) {
	e := stubAppStoreEnv(t)
	if err := os.Chmod(filepath.Join(e.root, "db"), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := newStagingRun(context.Background()); err == nil || !strings.Contains(err.Error(), "writable by a group or by others") {
		t.Errorf("group-writable parent: %v", err)
	}
	_ = os.Chmod(filepath.Join(e.root, "db"), 0o755)
	listMasACLs = func(context.Context, []string) (string, error) {
		return "drwx------  2 root  wheel  64 x " + e.staging + "\n 0: group:staff allow add_file\n", nil
	}
	if _, err := newStagingRun(context.Background()); err == nil || !strings.Contains(err.Error(), "access control list") {
		t.Errorf("allow ACL: %v", err)
	}
	appStoreOwners = []uint32{0}
	listMasACLs = func(context.Context, []string) (string, error) { return "", nil }
	if _, err := newStagingRun(context.Background()); err == nil || !strings.Contains(err.Error(), "not owned by root") {
		t.Errorf("user-owned staging: %v", err)
	}
}

func fakeCollector(t *testing.T, stream []byte, hold bool) *AppStoreInstall {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	s := &AppStoreInstall{cmd: &exec.Cmd{}, in: inW, out: outR, done: make(chan error, 1)}
	go func() {
		defer func() { _, _ = inR.Close(), outW.Close() }()
		line := make([]byte, 5)
		if _, err := io.ReadFull(inR, line); err != nil || string(line) != "send\n" {
			s.done <- errors.New("no send")
			return
		}
		_, _ = outW.Write(stream)
		if hold {
			_, _ = io.Copy(io.Discard, inR)
		}
		s.done <- nil
	}()
	return s
}

func TestReceiveWritesTheHandoverIntoStaging(t *testing.T) {
	stubAppStoreEnv(t)
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer run.remove()
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "package"}, [2]string{"R", "receipt"}), false)
	if err := s.receive(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{stagedPkgName: "package", stagedReceiptName: "receipt"} {
		data, err := os.ReadFile(run.path(name))
		info, _ := os.Stat(run.path(name))
		if err != nil || string(data) != want || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %q %v %v", name, data, info.Mode(), err)
		}
	}
	if !s.stopped {
		t.Error("collector not stopped after the handover")
	}
}

func TestReceiveRefusesABadHandover(t *testing.T) {
	stubAppStoreEnv(t)
	cases := map[string]struct {
		stream []byte
		want   string
	}{
		"nothing": {handoverStream(t, [2]string{"Z", ""}), "did not capture"},
		"short":   {handoverStream(t, [2]string{"P", "package"})[:30], "could not be handed"},
		"garbage": {[]byte("Error: something\n"), "could not be handed"},
	}
	for label, c := range cases {
		run, err := newStagingRun(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		err = fakeCollector(t, c.stream, false).receive(context.Background(), run)
		var ie *AppStoreInstallError
		if !errors.As(err, &ie) || ie.Failed || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", label, err)
		}
		run.remove()
	}
}

func TestReceiveStopsOnCancelAndStall(t *testing.T) {
	stubAppStoreEnv(t)
	old := handoverIdle
	t.Cleanup(func() { handoverIdle = old })
	partial := handoverStream(t, [2]string{"P", "package"})[:35]

	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer run.remove()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	if err := fakeCollector(t, partial, true).receive(ctx, run); err == nil || err.Error() != "the run was stopped before the update was put in place" || time.Since(start) > 5*time.Second {
		t.Errorf("cancel: %v after %v", err, time.Since(start))
	}

	handoverIdle = 50 * time.Millisecond
	run2, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer run2.remove()
	start = time.Now()
	if err := fakeCollector(t, partial, true).receive(context.Background(), run2); err == nil || !strings.Contains(err.Error(), "could not be handed") || time.Since(start) > 5*time.Second {
		t.Errorf("stall: %v after %v", err, time.Since(start))
	}
}

func TestResolveAppStoreTarget(t *testing.T) {
	e := stubAppStoreEnv(t)
	app := e.installed(t, "Slack", "4.52.182")
	apps := []AppStoreApp{{Path: app, BundleID: slackID, AdamID: "803453959"}, {Path: "/Applications/Other.app", AdamID: "1"}}
	tg, err := resolveAppStoreTarget("803453959", apps)
	if err != nil || tg.Path != app || tg.Name != "Slack" || tg.BundleID != slackID || tg.Version != "4.52.182" || tg.Executable != "Slack" || tg.ino == 0 {
		t.Fatalf("got %+v %v", tg, err)
	}
	if _, err := resolveAppStoreTarget("2", apps); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("unknown app: %v", err)
	}
	wrongID := []AppStoreApp{{Path: app, BundleID: "com.other", AdamID: "803453959"}}
	if _, err := resolveAppStoreTarget("803453959", wrongID); err == nil || !strings.Contains(err.Error(), "bundle id Spotlight reports") {
		t.Errorf("spotlight mismatch: %v", err)
	}
	nested := filepath.Join(e.apps, "Utilities", "Slack.app")
	writeInfoPlist(t, nested, slackID, "1.0")
	if _, err := resolveAppStoreTarget("803453959", []AppStoreApp{{Path: nested, AdamID: "803453959"}}); err == nil || !strings.Contains(err.Error(), "not an app directly in") {
		t.Errorf("nested app: %v", err)
	}
	second := e.installed(t, "Slack 2", "4.52.182")
	both := append(apps, AppStoreApp{Path: second, AdamID: "803453959"})
	if _, err := resolveAppStoreTarget("803453959", both); err == nil || !strings.Contains(err.Error(), "more than one copy") {
		t.Errorf("two copies: %v", err)
	}
	link := filepath.Join(e.apps, "Linked.app")
	if err := os.Symlink(app, link); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveAppStoreTarget("803453959", []AppStoreApp{{Path: link, AdamID: "803453959"}}); err == nil {
		t.Error("symlinked app accepted")
	}
	if err := os.Chmod(app, 0o775); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveAppStoreTarget("803453959", apps); err == nil || !strings.Contains(err.Error(), "writable by a group") {
		t.Errorf("group-writable app: %v", err)
	}
	_ = os.Chmod(app, 0o755)
	if err := os.Chmod(filepath.Join(app, "Contents", "Info.plist"), 0o664); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveAppStoreTarget("803453959", apps); err == nil || !strings.Contains(err.Error(), "Info.plist: writable by a group") {
		t.Errorf("group-writable Info.plist: %v", err)
	}
	if _, err := readAppInfo(filepath.Join(app)); err == nil {
		t.Error("a group-writable Info.plist was read for the inventory")
	}
	_ = os.Chmod(filepath.Join(app, "Contents", "Info.plist"), 0o644)
	if info, err := readAppInfo(app); err != nil || info.(map[string]any)["CFBundleIdentifier"] != slackID {
		t.Errorf("inventory read of a root-owned app in Applications: %v %v", info, err)
	}
	if _, err := readAppInfo(nested); err == nil {
		t.Error("the inventory read an Info.plist outside Applications")
	}
	plist := filepath.Join(app, "Contents", "Info.plist")
	if err := os.Rename(plist, plist+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plist+".real", plist); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveAppStoreTarget("803453959", apps); err == nil || !strings.Contains(err.Error(), "Info.plist") {
		t.Errorf("symlinked Info.plist: %v", err)
	}
}

func stagedNewApp(t *testing.T, run *stagingRun, version string) {
	t.Helper()
	writeInfoPlist(t, run.path("Slack.app"), slackID, version)
}

func inspectTargetIn(dir, name string) (appStoreTarget, error) {
	saved := applicationsDir
	defer func() { applicationsDir = saved }()
	applicationsDir = dir
	return inspectTarget(filepath.Join(dir, name+".app"))
}

func newPlacement(t *testing.T, e *appStoreEnv, newVersion string) (appStoreTarget, *stagingRun, *AppStoreInstall) {
	t.Helper()
	tg := e.target(t)
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	run.trust(tg.dev, tg.ino)
	stagedNewApp(t, run, newVersion)
	return tg, run, &AppStoreInstall{target: tg}
}

func TestPlaceAppStoreAppSwapsAndDeletesOnlyThePinnedCopy(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg, run, s := newPlacement(t, e, "4.53.287")
	if err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", s.stillOpen); err != nil {
		t.Fatal(err)
	}
	placed, err := inspectTarget(tg.Path)
	if err != nil || placed.Version != "4.53.287" {
		t.Fatalf("placed %+v %v", placed, err)
	}
	if old, err := inspectTargetIn(run.dir, "Slack"); err != nil || old.Version != "4.52.182" {
		t.Fatalf("old copy %+v %v", old, err)
	}
	if e.codesignCalls != 0 {
		t.Error("root must not run codesign on the admin-writable path")
	}
	run.remove()
	if _, err := os.Stat(run.dir); !errors.Is(err, os.ErrNotExist) {
		t.Error("the pinned old copy was not deleted")
	}
	if len(KeptAppStoreRuns()) != 0 {
		t.Error("nothing should be kept")
	}
}

func TestPlaceAppStoreAppRollsBack(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg, run, s := newPlacement(t, e, "4.53.286")
	err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", s.stillOpen)
	var ie *AppStoreInstallError
	if !errors.As(err, &ie) || !ie.Failed || !strings.Contains(err.Error(), "previous version was restored") {
		t.Fatalf("got %v", err)
	}
	if cur, err := inspectTarget(tg.Path); err != nil || cur.Version != "4.52.182" {
		t.Fatalf("after rollback %+v %v", cur, err)
	}
}

func TestPlaceAppStoreAppKeepsTheOldCopyWhenRollbackFails(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg, run, s := newPlacement(t, e, "4.53.286")
	appStoreAfterSwap = func() {
		if err := os.Rename(tg.Path, filepath.Join(e.apps, "Elsewhere.app")); err != nil {
			t.Error(err)
		}
	}
	err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", s.stillOpen)
	var ie *AppStoreInstallError
	if !errors.As(err, &ie) || !ie.Failed || !strings.Contains(err.Error(), "kept in "+keptPath(run.dir)) {
		t.Fatalf("got %v", err)
	}
	run.remove()
	if old, err := inspectTargetIn(keptPath(run.dir), "Slack"); err != nil || old.Version != "4.52.182" {
		t.Fatalf("the previous version was not kept: %+v %v", old, err)
	}
}

func TestPlaceAppStoreAppReturnsASwappedInStranger(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg, run, s := newPlacement(t, e, "4.53.287")
	victim := filepath.Join(e.apps, "Victim.app")
	writeInfoPlist(t, victim, "com.victim", "1.0")
	plantVictim := func(context.Context) (bool, error) {
		if err := os.Rename(tg.Path, filepath.Join(e.apps, "Real.app")); err != nil {
			t.Error(err)
		}
		if err := os.Rename(victim, tg.Path); err != nil {
			t.Error(err)
		}
		return false, nil
	}
	err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", plantVictim)
	if err == nil || !strings.Contains(err.Error(), "changed while it was being replaced; nothing was changed") {
		t.Fatalf("swap back: %v", err)
	}
	if v, err := inspectTarget(tg.Path); err != nil || v.BundleID != "com.victim" {
		t.Fatalf("the victim was not put back: %+v %v", v, err)
	}

	tg2, run2, s2 := newPlacement(t, stubAppStoreEnv(t), "4.53.287")
	victim2 := filepath.Join(applicationsDir, "Victim.app")
	writeInfoPlist(t, victim2, "com.victim", "1.0")
	appStoreAfterSwap = func() {
		if err := os.Rename(tg2.Path, filepath.Join(applicationsDir, "Moved.app")); err != nil {
			t.Error(err)
		}
	}
	plant2 := func(context.Context) (bool, error) {
		_ = os.Rename(tg2.Path, filepath.Join(applicationsDir, "Real.app"))
		_ = os.Rename(victim2, tg2.Path)
		return false, nil
	}
	err = placeAppStoreApp(context.Background(), run2, tg2, "4.53.287", plant2)
	var ie *AppStoreInstallError
	if !errors.As(err, &ie) || !ie.Failed || !strings.Contains(err.Error(), "was moved back to "+applicationsDir+"/Slack (moved by PatchMon ") {
		t.Fatalf("move back: %v", err)
	}
	moved, _ := filepath.Glob(filepath.Join(applicationsDir, "Slack (moved by PatchMon *).app"))
	if len(moved) != 1 {
		t.Fatalf("moved copies %v", moved)
	}
	if v, err := inspectTargetIn(applicationsDir, strings.TrimSuffix(filepath.Base(moved[0]), ".app")); err != nil || v.BundleID != "com.victim" {
		t.Fatalf("victim %+v %v", v, err)
	}
	run.remove()
	run2.remove()
	_ = s
	_ = s2
}

func TestPlaceAppStoreAppRefusesAChangedTargetOrAnOpenApp(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg, run, s := newPlacement(t, e, "4.53.287")
	defer run.remove()
	e.running = true
	if err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", s.stillOpen); err == nil || !strings.Contains(err.Error(), "opened again") {
		t.Errorf("open app: %v", err)
	}
	e.running = false
	if err := os.Rename(tg.Path, filepath.Join(e.apps, "Moved.app")); err != nil {
		t.Fatal(err)
	}
	e.installed(t, "Slack", "4.52.182")
	err := placeAppStoreApp(context.Background(), run, tg, "4.53.287", s.stillOpen)
	if err == nil || !strings.Contains(err.Error(), "changed after the update started") {
		t.Errorf("replaced target: %v", err)
	}
	if cur, _ := inspectTarget(tg.Path); cur.Version != "4.52.182" {
		t.Error("a changed target was replaced")
	}
}

func stubSteps(t *testing.T, step func(step, arg string) (string, error)) *[]string {
	t.Helper()
	old := appStoreStep
	t.Cleanup(func() { appStoreStep = old })
	var calls []string
	appStoreStep = func(_ context.Context, _ ConsoleUser, _ string, s string, args []string, _ time.Duration) (string, error) {
		calls = append(calls, s+" "+strings.Join(args, " "))
		return step(s, args[0])
	}
	return &calls
}

func TestCloseApp(t *testing.T) {
	e := stubAppStoreEnv(t)
	s := &AppStoreInstall{target: appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
	calls := stubSteps(t, func(string, string) (string, error) { t.Fatal("no prompt for a closed app"); return "", nil })
	if open, err := s.closeApp(context.Background()); open || err != nil || len(*calls) != 0 {
		t.Fatalf("closed app with a running login item: %v %v", err, *calls)
	}
	cases := map[string]struct {
		answer  string
		askErr  error
		quits   bool
		want    string
		wantNil bool
	}{
		"later":     {answer: "later\n", want: "Slack was open; the user chose Later"},
		"timeout":   {answer: "timeout\n", want: "Slack was open and nobody answered the update prompt within 10 minutes"},
		"no gui":    {answer: "", askErr: errors.New("exit status 1"), want: "Slack was open and the agent could not ask the user to quit it"},
		"forged":    {answer: "quit\n", askErr: errors.New("exit status 1"), want: "could not ask the user"},
		"stays":     {answer: "quit\n", want: "Slack was still open 0 seconds after the user chose to quit it"},
		"quits":     {answer: "quit\n", quits: true, wantNil: true},
		"weird out": {answer: "maybe\n", want: "could not ask the user"},
	}
	for label, c := range cases {
		e.running = true
		calls := stubSteps(t, func(step, _ string) (string, error) {
			switch step {
			case masStepAsk:
				return c.answer, c.askErr
			case masStepQuit:
				if c.quits {
					e.running = false
				}
				return "sent\n", nil
			}
			return "", errors.New("unexpected step")
		})
		open, err := s.closeApp(context.Background())
		if !open {
			t.Errorf("%s: an open app was reported closed", label)
		}
		switch {
		case c.wantNil && err != nil:
			t.Errorf("%s: %v", label, err)
		case !c.wantNil && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v want %q", label, err, c.want)
		}
		if (*calls)[0] != masStepAsk+" Slack" {
			t.Errorf("%s: calls %v", label, *calls)
		}
		quitAsked := len(*calls) > 1 && (*calls)[1] == masStepQuit+" "+slackID
		if quitAsked != (c.answer == "quit\n" && c.askErr == nil) {
			t.Errorf("%s: quit asked %v, calls %v", label, quitAsked, *calls)
		}
	}
}

func goodPkg(t *testing.T) *fakePkg {
	pki := newReceiptPKI(t, pkiOptions{})
	trustPKI(t, pki)
	return &fakePkg{
		sigOut:       readAppStoreFixture(t, "appstore_pkgutil.txt"),
		receipt:      buildReceipt(t, pki, receiptBuild{payload: slackPayload()}),
		plistVersion: "4.53.287",
	}
}

func verifyWith(t *testing.T, e *appStoreEnv, p *fakePkg, tg appStoreTarget, planned string) (*stagingRun, string, error) {
	t.Helper()
	e.pkg = p
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.remove)
	if err := os.WriteFile(run.path(stagedPkgName), []byte("pkg"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(run.path(stagedReceiptName), p.receipt, 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := verifyAppStorePackage(context.Background(), run, tg, planned, slackAdamID)
	return run, v, err
}

func TestVerifyAppStorePackage(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Version: "4.52.182"}
	p := goodPkg(t)
	p.groupWritable = true
	run, v, err := verifyWith(t, e, p, tg, "4.53.280")
	if err != nil || v != "4.53.287" {
		t.Fatalf("got %q %v", v, err)
	}
	receipt := run.path("Slack.app/Contents/_MASReceipt/receipt")
	data, err := os.ReadFile(receipt)
	info, _ := os.Stat(receipt)
	if err != nil || string(data) != string(p.receipt) || info.Mode().Perm() != 0o644 {
		t.Fatalf("receipt %v %v", info.Mode(), err)
	}
	if info, _ := os.Stat(run.path("Slack.app/Contents/MacOS/Slack")); info.Mode().Perm() != 0o755 {
		t.Errorf("group/other write not stripped: %v", info.Mode())
	}
	if info, _ := os.Lstat(run.path("Slack.app/Contents/link")); info.Mode()&os.ModeSymlink == 0 {
		t.Error("symlink was replaced")
	}
	if e.codesignCalls != 2 {
		t.Errorf("codesign ran %d times, want before and after the receipt", e.codesignCalls)
	}
}

func TestVerifyAppStorePackageRefusals(t *testing.T) {
	e := stubAppStoreEnv(t)
	base := appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Version: "4.52.182"}
	cases := map[string]struct {
		mutate  func(*fakePkg, *appStoreTarget)
		planned string
		codesig func(string) error
		want    string
	}{
		"developer id":     {mutate: func(p *fakePkg, _ *appStoreTarget) { p.sigOut = readAppStoreFixture(t, "homebrew_pkgutil.txt") }, want: "signed by Apple for the App Store"},
		"gatekeeper":       {mutate: func(p *fakePkg, _ *appStoreTarget) { p.spctlErr = "rejected" }, want: "Gatekeeper"},
		"other app":        {mutate: func(_ *fakePkg, tg *appStoreTarget) { tg.BundleID = "com.other" }, want: "is for com.tinyspeck.slackmacgap, not com.other"},
		"other name":       {mutate: func(_ *fakePkg, tg *appStoreTarget) { tg.Name = "Slack Beta" }, want: "installs Slack.app, not Slack Beta.app"},
		"not newer":        {mutate: func(_ *fakePkg, tg *appStoreTarget) { tg.Version = "4.53.287" }, want: "not newer"},
		"downgrade":        {mutate: func(_ *fakePkg, tg *appStoreTarget) { tg.Version = "5.0" }, want: "not newer"},
		"older than plan":  {planned: "4.54.0", want: "older than the planned 4.54.0"},
		"scripts":          {mutate: func(p *fakePkg, _ *appStoreTarget) { p.scripts = true }, want: "has scripts"},
		"two components":   {mutate: func(p *fakePkg, _ *appStoreTarget) { p.extraComponent = true }, want: "exactly the one component"},
		"bom outside":      {mutate: func(p *fakePkg, _ *appStoreTarget) { p.bom = "./Slack.app\t40755\t\n./etc/x\t100644\t1\n" }, want: "Bom"},
		"extra payload":    {mutate: func(p *fakePkg, _ *appStoreTarget) { p.extraPayload = true }, want: "payload is not exactly Slack.app"},
		"setuid":           {mutate: func(p *fakePkg, _ *appStoreTarget) { p.setuid = true }, want: "setuid"},
		"codesign":         {codesig: func(string) error { return errors.New("invalid") }, want: "not signed by Apple for the Mac App Store"},
		"plist version":    {mutate: func(p *fakePkg, _ *appStoreTarget) { p.plistVersion = "4.53.286" }, want: "the app's version is 4.53.286"},
		"receipt":          {mutate: func(p *fakePkg, _ *appStoreTarget) { p.receipt = []byte("forged receipt") }, want: "PKCS#7"},
		"existing receipt": {mutate: func(p *fakePkg, _ *appStoreTarget) { p.existingReceipt = true }, want: "already has a _MASReceipt"},
	}
	for label, c := range cases {
		p, tg := goodPkg(t), base
		if c.mutate != nil {
			c.mutate(p, &tg)
		}
		e.codesignErr = c.codesig
		_, _, err := verifyWith(t, e, p, tg, c.planned)
		wantVerifyFailure(t, label, err, c.want)
	}
}

func TestFinishChecksTheTargetBeforeAsking(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	p := goodPkg(t)
	e.pkg = p
	e.running = true
	if err := os.Rename(tg.Path, filepath.Join(e.apps, "Moved.app")); err != nil {
		t.Fatal(err)
	}
	e.installed(t, "Slack", "4.52.182")
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "pkg"}, [2]string{"R", string(p.receipt)}), false)
	s.target, s.adamID = tg, slackAdamID
	var progress strings.Builder
	_, err := s.Finish(context.Background(), &progress)
	if err == nil || !strings.Contains(err.Error(), "changed after the update started") {
		t.Fatalf("got %v", err)
	}
	if len(e.steps) != 0 {
		t.Errorf("the user was asked for nothing: %v", e.steps)
	}
}

func TestFinishInstalls(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	p := goodPkg(t)
	e.pkg = p
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "pkg"}, [2]string{"R", string(p.receipt)}), false)
	s.target, s.planned, s.adamID = tg, "4.53.280", slackAdamID
	var progress strings.Builder
	v, err := s.Finish(context.Background(), &progress)
	if err != nil || v != "4.53.287" {
		t.Fatalf("got %q %v", v, err)
	}
	if placed, err := inspectTarget(tg.Path); err != nil || placed.Version != "4.53.287" {
		t.Fatalf("placed %+v %v", placed, err)
	}
	if len(e.steps) != 1 || e.steps[0] != masStepRegister+" "+tg.Path {
		t.Errorf("steps %v", e.steps)
	}
	if entries, _ := os.ReadDir(e.staging); len(entries) != 0 {
		t.Errorf("staging not cleaned: %v", entries)
	}
}

func TestFinishDoesNotSwapAfterAStopBeforeThePlacement(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	p := goodPkg(t)
	e.pkg = p
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appStorePs = func(context.Context) (string, error) {
		cancel()
		return "", nil
	}
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "pkg"}, [2]string{"R", string(p.receipt)}), false)
	s.target, s.adamID = tg, slackAdamID
	_, err := s.Finish(ctx, io.Discard)
	var ie *AppStoreInstallError
	if !errors.As(err, &ie) || ie.Failed || err.Error() != "the run was stopped before the update was put in place" {
		t.Fatalf("got %v", err)
	}
	if cur, _ := inspectTarget(tg.Path); cur.Version != "4.52.182" {
		t.Error("the app was replaced after the run was stopped")
	}
}

func TestFinishCompletesThePlacementAfterAStopDuringTheSwap(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	p := goodPkg(t)
	e.pkg = p
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	appStoreAfterSwap = cancel
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "pkg"}, [2]string{"R", string(p.receipt)}), false)
	s.target, s.adamID = tg, slackAdamID
	v, err := s.Finish(ctx, io.Discard)
	if err != nil || v != "4.53.287" {
		t.Fatalf("got %q %v", v, err)
	}
	if placed, err := inspectTarget(tg.Path); err != nil || placed.Version != "4.53.287" {
		t.Fatalf("placed %+v %v", placed, err)
	}
	if len(e.steps) != 1 || e.steps[0] != masStepRegister+" "+tg.Path {
		t.Errorf("registration did not run after the stop: %v", e.steps)
	}
}

func TestFinishTurnsADeadlineIntoATimeLimitSkip(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	s := fakeCollector(t, handoverStream(t, [2]string{"Z", ""}), false)
	s.target, s.adamID = tg, slackAdamID
	_, err := s.Finish(ctx, io.Discard)
	if err == nil || err.Error() != "the patch run's time limit was reached before the update was put in place" {
		t.Fatalf("got %v", err)
	}
}

func TestReceiveReportsAnExitedCollector(t *testing.T) {
	stubAppStoreEnv(t)
	run, err := newStagingRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer run.remove()
	s := fakeCollector(t, nil, false)
	s.exited.Store(true)
	err = s.receive(context.Background(), run)
	if err == nil || !strings.Contains(err.Error(), "collector had already stopped; it allows 40 minutes for the download after the update prompt") {
		t.Fatalf("got %v", err)
	}
}

func TestCloseAppPassesTheIcon(t *testing.T) {
	e := stubAppStoreEnv(t)
	e.running = true
	s := &AppStoreInstall{target: appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack", IconFile: "electron.icns"}}
	calls := stubSteps(t, func(string, string) (string, error) { return "later\n", nil })
	if _, err := s.closeApp(context.Background()); err == nil {
		t.Fatal("Later must skip")
	}
	if (*calls)[0] != masStepAsk+" Slack /Applications/Slack.app/Contents/Resources/electron.icns" {
		t.Errorf("calls %v", *calls)
	}
	s.target.IconFile = "../../etc/x"
	*calls = nil
	_, _ = s.closeApp(context.Background())
	if (*calls)[0] != masStepAsk+" Slack" {
		t.Errorf("a bad icon name must fall back to no icon: %v", *calls)
	}
}

func TestCloseAppFirstRemembersTheAppWasOpen(t *testing.T) {
	e := stubAppStoreEnv(t)
	e.running = true
	s := &AppStoreInstall{target: appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
	stubSteps(t, func(step, _ string) (string, error) {
		if step == masStepQuit {
			e.running = false
		}
		return "quit\n", nil
	})
	if err := s.CloseAppFirst(context.Background()); err != nil || !s.wasOpen {
		t.Fatalf("err %v wasOpen %v", err, s.wasOpen)
	}
	closed := &AppStoreInstall{target: s.target}
	if err := closed.CloseAppFirst(context.Background()); err != nil || closed.wasOpen {
		t.Fatalf("closed app: err %v wasOpen %v", err, closed.wasOpen)
	}
}

func TestFinishLeavesReopeningToReopen(t *testing.T) {
	e := stubAppStoreEnv(t)
	tg := e.target(t)
	p := goodPkg(t)
	e.pkg = p
	s := fakeCollector(t, handoverStream(t, [2]string{"P", "pkg"}, [2]string{"R", string(p.receipt)}), false)
	s.target, s.adamID, s.wasOpen = tg, slackAdamID, true
	if _, err := s.Finish(context.Background(), io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Join(e.steps, "|") != masStepRegister+" "+tg.Path {
		t.Errorf("steps %v", e.steps)
	}
}

func TestReopen(t *testing.T) {
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for label, c := range map[string]struct {
		wasOpen, running bool
		ctx              context.Context
		openErr          error
		want             string
		wantOpen         bool
	}{
		"opened":            {wasOpen: true, ctx: context.Background(), want: "Opened Slack again\n", wantOpen: true},
		"after a stop":      {wasOpen: true, ctx: stopped, want: "Opened Slack again\n", wantOpen: true},
		"failed":            {wasOpen: true, ctx: context.Background(), openErr: errors.New("exit status 1: LSOpen failed"), want: "Could not open Slack again: exit status 1: LSOpen failed\n", wantOpen: true},
		"still running":     {wasOpen: true, running: true, ctx: context.Background()},
		"was not open":      {ctx: context.Background()},
		"was not open, ran": {running: true, ctx: context.Background()},
	} {
		e := stubAppStoreEnv(t)
		e.running = c.running
		calls := stubSteps(t, func(step, _ string) (string, error) {
			if step == masStepOpen {
				return "", c.openErr
			}
			return "", errors.New("unexpected step")
		})
		s := &AppStoreInstall{wasOpen: c.wasOpen, target: appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
		var progress strings.Builder
		s.Reopen(c.ctx, &progress)
		opened := len(*calls) == 1 && (*calls)[0] == masStepOpen+" "+slackID
		if opened != c.wantOpen || len(*calls) > 1 || progress.String() != c.want {
			t.Errorf("%s: calls %v progress %q", label, *calls, progress.String())
		}
	}
}

func TestCloseAppFirstLetsMasRunWhenTheCheckFails(t *testing.T) {
	stubAppStoreEnv(t)
	appStorePs = func(context.Context) (string, error) { return "", errors.New("ps failed") }
	calls := stubSteps(t, func(string, string) (string, error) {
		t.Fatal("no prompt without a working open check")
		return "", nil
	})
	s := &AppStoreInstall{target: appStoreTarget{Path: "/Applications/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
	if err := s.CloseAppFirst(context.Background()); err != nil || s.wasOpen || len(*calls) != 0 {
		t.Fatalf("err %v wasOpen %v calls %v", err, s.wasOpen, *calls)
	}
}

func TestCloseAppFirstStopAndDeadline(t *testing.T) {
	for label, deadline := range map[string]bool{"stop": false, "deadline": true} {
		e := stubAppStoreEnv(t)
		e.running = true
		appStoreQuitWait = time.Minute
		ctx, cancel := context.WithCancel(context.Background())
		if deadline {
			ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
		}
		stubSteps(t, func(step, _ string) (string, error) {
			if step == masStepQuit && !deadline {
				cancel()
			}
			return "quit\n", nil
		})
		s := &AppStoreInstall{target: appStoreTarget{Path: e.apps + "/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
		err := s.CloseAppFirst(ctx)
		cancel()
		want := "the run was stopped before the update was put in place"
		if deadline {
			want = "the patch run's time limit was reached before the update was put in place"
		}
		var ie *AppStoreInstallError
		if !errors.As(err, &ie) || ie.Failed || err.Error() != want || !s.wasOpen {
			t.Errorf("%s: err %v wasOpen %v", label, err, s.wasOpen)
		}
	}
}

func TestReopenSaysWhenItCannotCheck(t *testing.T) {
	stubAppStoreEnv(t)
	appStorePs = func(context.Context) (string, error) { return "", errors.New("ps failed") }
	calls := stubSteps(t, func(string, string) (string, error) { return "", nil })
	s := &AppStoreInstall{wasOpen: true, target: appStoreTarget{Path: "/Applications/Slack.app", Name: "Slack", BundleID: slackID, Executable: "Slack"}}
	var progress strings.Builder
	s.Reopen(context.Background(), &progress)
	if progress.String() != "Could not check whether Slack is open; not reopening it\n" || len(*calls) != 0 {
		t.Errorf("progress %q calls %v", progress.String(), *calls)
	}
}
