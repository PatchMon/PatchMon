package database

import "sync"

func ResetJITWarning() { jitWarning = sync.Once{} }
