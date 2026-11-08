package commands

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"runtime"
	"strings"
	"testing"

	"patchmon-agent/internal/pkgversion"
)

func stubUpdateOffer(t *testing.T, info *ServerVersionInfo, data []byte) *int {
	t.Helper()
	if !releaseSignatureRequired(runtime.GOOS) {
		t.Skipf("%s agents do not require a release signature yet", runtime.GOOS)
	}
	fetched := 0
	prevInfo, prevBinary, prevHelper := serverVersionInfo, latestBinary, useHelper
	serverVersionInfo = func() (*ServerVersionInfo, error) { return info, nil }
	latestBinary = func() (*ServerVersionResponse, error) {
		fetched++
		return &ServerVersionResponse{BinaryData: data}, nil
	}
	useHelper = func() bool { return false }
	t.Cleanup(func() { serverVersionInfo, latestBinary, useHelper = prevInfo, prevBinary, prevHelper })
	return &fetched
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestUpdateAgentSkipsAnUnsignedOfferWithoutDownloading(t *testing.T) {
	newKeyFixture(t)
	data := []byte("agent binary")
	fetched := stubUpdateOffer(t, &ServerVersionInfo{LatestVersion: "99.0.0", HasUpdate: true, Hash: hashOf(data)}, data)
	err := updateAgent()
	if !errors.Is(err, errUpdateSkipped) {
		t.Fatalf("err = %v, want errUpdateSkipped", err)
	}
	if *fetched != 0 {
		t.Fatal("the binary was downloaded for an unsigned offer")
	}
}

func TestUpdateAgentVerifiesTheSignatureBeforeInstalling(t *testing.T) {
	c := newInProcessCase(t, "2.1.7")
	sig := c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
	stubUpdateOffer(t, &ServerVersionInfo{LatestVersion: "2.2.0", HasUpdate: true, Hash: hashOf(c.data), Signature: sig}, c.data)
	err := updateAgent()
	if !errors.Is(err, errKeyNotTrusted) {
		t.Fatalf("err = %v, want the unendorsed key refused", err)
	}
	if errors.Is(err, errUpdateSkipped) || !strings.Contains(err.Error(), "signature was rejected") {
		t.Fatalf("err = %v, want a failure that names the rejected signature, not a skipped update", err)
	}
}

func TestUpdateAgentReportsAnAgentAlreadyCurrent(t *testing.T) {
	newKeyFixture(t)
	fetched := stubUpdateOffer(t, &ServerVersionInfo{LatestVersion: pkgversion.Version}, nil)
	err := updateAgent()
	if !errors.Is(err, errAgentCurrent) || !errors.Is(err, errUpdateSkipped) {
		t.Fatalf("err = %v, want errAgentCurrent", err)
	}
	if *fetched != 0 {
		t.Fatal("the binary was downloaded for an agent already current")
	}
}

func TestUpdateAgentReturnsAFailedVersionCheck(t *testing.T) {
	fetchErr := errors.New("server unreachable")
	fetched := 0
	prevInfo, prevBinary := serverVersionInfo, latestBinary
	serverVersionInfo = func() (*ServerVersionInfo, error) { return nil, fetchErr }
	latestBinary = func() (*ServerVersionResponse, error) {
		fetched++
		return nil, errors.New("not reached")
	}
	t.Cleanup(func() { serverVersionInfo, latestBinary = prevInfo, prevBinary })
	err := updateAgent()
	if !errors.Is(err, fetchErr) || errors.Is(err, errUpdateSkipped) {
		t.Fatalf("err = %v, want the version check's error", err)
	}
	if fetched != 0 {
		t.Fatal("the binary was downloaded after a failed version check")
	}
}
