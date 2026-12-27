package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var quotaCmd = &cobra.Command{
	Use:   "quota",
	Short: "Show 115 account and cloud storage quota",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if _, err := initAgent(cmd); err != nil {
			return err
		}
		quota, err := pAgent.GetQuota()
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, quota)
			return nil
		}
		fmt.Fprintf(outWriter(), "user:  %s (%s) vip=%v\n", quota.UserName, quota.UserIDMasked, quota.IsVIP)
		fmt.Fprintf(outWriter(), "total: %s (%d bytes)\n", fallbackString(quota.TotalFormat, formatSize(quota.TotalBytes)), quota.TotalBytes)
		fmt.Fprintf(outWriter(), "used:  %s (%d bytes)\n", fallbackString(quota.UsedFormat, formatSize(quota.UsedBytes)), quota.UsedBytes)
		fmt.Fprintf(outWriter(), "avail: %s (%d bytes)\n", fallbackString(quota.RemainingFormat, formatSize(quota.RemainingBytes)), quota.RemainingBytes)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(quotaCmd)
}
