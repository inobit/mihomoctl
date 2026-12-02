package cmd

import (
	"fmt"
	"os"

	"github.com/inobit/mihomoctl/internal/interact"
	"github.com/inobit/mihomoctl/internal/status"
	"github.com/inobit/mihomoctl/internal/ui"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "查看运行状态概览",
	Long: `以面板形式查看 Mihomo 运行状态：流量、连接、内存、入口端口、网络开关、节点与规则规模。

默认（无参数运行 mihomoctl）是类似 top 的常驻面板，用 --interval 控制刷新频率；
加 --once 或使用本命令则只输出一次。`,
	Run: runStatusOnce,
}

// runStatusOnce 输出一次状态面板并退出。
func runStatusOnce(cmd *cobra.Command, args []string) {
	c := newClient()
	if _, err := c.GetConfig(); err != nil {
		ui.Error("连接 mihomo API 失败: %v", err)
		os.Exit(1)
	}

	status.SetController(viper.GetString("server"))
	snap := status.Collect(c)

	width := 0
	color := term.IsTerminal(int(os.Stdout.Fd())) && os.Getenv("NO_COLOR") == ""
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		width = w
	}
	fmt.Print(status.Render(snap, width, color))
}

// runDashboard 常驻刷新（类似 top）。
func runDashboard(cmd *cobra.Command, args []string) {
	interval, _ := cmd.Flags().GetDuration("interval")
	if interval <= 0 {
		interval = defaultRefreshInterval
	}

	c := newClient()
	if _, err := c.GetConfig(); err != nil {
		ui.Error("连接 mihomo API 失败: %v", err)
		os.Exit(1)
	}

	status.SetController(viper.GetString("server"))
	if err := interact.Dashboard(c, interval); err != nil {
		ui.Error("%v", err)
		os.Exit(1)
	}
}
