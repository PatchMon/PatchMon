package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"patchmon-agent/ee/vulninv"
	"patchmon-agent/ee/vulnscan"
	"patchmon-agent/internal/client"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"

	"github.com/spf13/cobra"
)

var vulnScanPrintOut bool

var vulnScanner = sync.OnceValue(func() *vulnscan.Scanner {
	return &vulnscan.Scanner{
		Logger:  logger,
		Collect: collectVulnInventory,
		Send: func(ctx context.Context, inv *vulninv.Inventory) error {
			return client.New(cfgManager, logger).SendVulnInventory(ctx, inv)
		},
		PauseFile: func() string {
			return filepath.Join(filepath.Dir(cfgManager.GetConfigFile()), "vuln-pause")
		},
		Warn: warnUnlessStopping,
	}
})

var vulnScanCmd = &cobra.Command{
	Use:   "vuln-scan",
	Short: "Collect the vulnerability inventory and send it to the server",
	RunE: func(_ *cobra.Command, _ []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), vulnscan.Timeout)
		defer cancel()
		inv, err := collectVulnInventory(ctx)
		if err != nil {
			return err
		}
		if vulnScanPrintOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(inv)
		}
		return client.New(cfgManager, logger).SendVulnInventory(ctx, inv)
	},
}

func init() {
	vulnScanCmd.Flags().BoolVar(&vulnScanPrintOut, "print", false, "print the inventory as JSON instead of sending it")
	rootCmd.AddCommand(vulnScanCmd)
}

func collectVulnInventory(ctx context.Context) (*vulninv.Inventory, error) {
	if !useHelper() {
		if vulnscan.Supported() {
			if pol, _ := privileged.LoadPolicy(privileged.PolicyPath); pol.CheckVulnInventory() != nil {
				return nil, fmt.Errorf("%w: %w", vulnscan.ErrPolicyRefused, pol.CheckVulnInventory())
			}
		}
		return vulninv.Collect(ctx, vulninv.Options{AgentVersion: pkgversion.Version})
	}
	res, err := privRunner().Run(ctx, &privileged.Request{Op: privileged.OpVulnCollect}, nil, nil)
	if err != nil {
		var re *privileged.RemoteError
		if errors.As(err, &re) && re.Code == privileged.ExitPolicy {
			return nil, fmt.Errorf("%w: %w", vulnscan.ErrPolicyRefused, err)
		}
		return nil, fmt.Errorf("vulnerability inventory via the privileged helper: %w", err)
	}
	var inv vulninv.Inventory
	if err := json.Unmarshal(res, &inv); err != nil {
		return nil, fmt.Errorf("decoding vulnerability inventory: %w", err)
	}
	return &inv, nil
}
