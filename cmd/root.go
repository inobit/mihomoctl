package cmd

import (
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// version 通过 ldflags 注入，格式: -X github.com/inobit/mihomoctl/cmd.version=1.0.0
var version = "dev"

var rootCmd = &cobra.Command{
	Use:   "mihomoctl",
	Short: "Mihomo CLI 控制工具",
	Long: `mihomoctl 通过 Mihomo RESTful API 查看状态、管理代理策略组和查看日志。
无参数时显示 Mihomo 运行状态；切换策略组请用 mihomoctl group。`,
	Version: version,
	Run: func(cmd *cobra.Command, args []string) {
		if once, _ := cmd.Flags().GetBool("once"); once {
			runStatusOnce(cmd, args)
			return
		}
		runDashboard(cmd, args)
	},
}

// defaultRefreshInterval 常驻面板默认刷新间隔。
const defaultRefreshInterval = 5 * time.Second

func init() {
	rootCmd.Flags().Bool("once", false, "只输出一次状态，不进入常驻面板")
	rootCmd.Flags().Duration("interval", defaultRefreshInterval, "常驻面板的刷新间隔")
	rootCmd.PersistentFlags().StringP("server", "s", "", "Mihomo API 地址 (如 127.0.0.1:9090)")
	rootCmd.PersistentFlags().StringP("secret", "p", "", "Mihomo API 密钥（-p 不带值则交互式输入）")
	rootCmd.PersistentFlags().Lookup("secret").NoOptDefVal = "__prompt__"

	viper.BindPFlag("server", rootCmd.PersistentFlags().Lookup("server"))
	viper.BindPFlag("secret", rootCmd.PersistentFlags().Lookup("secret"))
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
