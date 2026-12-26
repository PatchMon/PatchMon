package handler

import (
	"errors"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// settingsRefusal is a settings change the caller may not make; its text is the answer.
type settingsRefusal string

func (e settingsRefusal) Error() string { return string(e) }

// invalidSetting is a settings value that cannot be saved.
type invalidSetting struct{ error }

func (e invalidSetting) Unwrap() error { return e.error }

func writeSettingsEditError(w http.ResponseWriter, err error, failed string) {
	var refusal settingsRefusal
	var invalid invalidSetting
	if ref, ok := license.AsRefusal(err); ok {
		license.WriteRefusal(w, ref)
		return
	}
	switch {
	case errors.As(err, &refusal):
		Error(w, http.StatusForbidden, refusal.Error())
	case errors.Is(err, errSecretEncryption):
		Error(w, http.StatusInternalServerError, secretEncryptionFailedMsg)
	case errors.As(err, &invalid):
		Error(w, http.StatusBadRequest, invalid.Error())
	case errors.Is(err, store.ErrLastWayIn):
		Error(w, http.StatusConflict, msgKeepWayIn)
	default:
		Error(w, http.StatusInternalServerError, failed)
	}
}
