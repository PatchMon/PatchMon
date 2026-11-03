package macos

import "os"

func fileUID(_ os.FileInfo) (uint32, bool) { return 0, false }

func fileGID(_ os.FileInfo) (uint32, bool) { return 0, false }
