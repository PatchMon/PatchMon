//go:build !windows

package commands

// The hypervisor's side reads exactly this path.
var guestProofFile = "/etc/patchmon/guest-proof"

func guestProofPath() (string, error) { return guestProofFile, nil }

func writeGuestProof(proof string) error {
	return replaceFile(guestProofFile, []byte(proof+"\n"))
}
