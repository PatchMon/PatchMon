package accountlink

import (
	"os"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/testnet"
)

func TestMain(m *testing.M) { os.Exit(testnet.Main(m)) }
