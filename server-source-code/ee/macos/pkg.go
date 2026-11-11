package macos

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const pkgFileName = "PatchMonAgent.pkg"

func servePkg(w http.ResponseWriter, r *http.Request, binDir string) {
	notFound := func() {
		handler.JSON(w, http.StatusNotFound, map[string]string{
			"error": "macOS installer package not found. Ensure " + pkgFileName + " exists in the agent binaries directory.",
		})
	}
	pkgPath, err := util.SafePathUnderBase(binDir, pkgFileName)
	if err != nil {
		slog.Warn("macOS pkg path validation failed", "error", err)
		notFound()
		return
	}
	info, err := os.Stat(pkgPath)
	if err != nil || info.IsDir() {
		notFound()
		return
	}
	f, err := os.Open(pkgPath)
	if err != nil {
		slog.Error("failed to open macOS pkg", "path", pkgPath, "error", err)
		handler.JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to serve macOS installer package"})
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+pkgFileName+`"`)
	http.ServeContent(w, r, pkgFileName, info.ModTime(), f)
}
