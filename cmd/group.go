package cmd

import (
	"os"

	"github.com/inobit/mihomoctl/internal/interact"
	"github.com/inobit/mihomoctl/internal/ui"
	"github.com/spf13/cobra"
)

var groupCmd = &cobra.Command{
	Use:   "group",
	Short: "交互式选择策略组与节点",
	Long:  `列出可手动选择的策略组，选中后进入节点列表；t 测速，Enter 切换。`,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		c := newClient()
		if err := interact.Run(c); err != nil {
			ui.Error("%v", err)
			os.Exit(1)
		}
	},
}

func init() {
	rootCmd.AddCommand(groupCmd)
}
