package cmd

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/inobit/mihomoctl/internal/interact"
	"github.com/inobit/mihomoctl/internal/ui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var logCmd = &cobra.Command{
	Use:   "log",
	Short: "查看 Mihomo 实时日志",
	Long: `实时查看 Mihomo 日志，支持按级别过滤。
交互式终端下进入日志页：/ 搜索（空格分隔多个词，匹配所有列）；重定向输出时按行流式打印。`,
	Run: func(cmd *cobra.Command, args []string) {
		level, _ := cmd.Flags().GetString("level")
		validLevels := map[string]bool{"info": true, "warning": true, "error": true, "debug": true}
		if level != "" && !validLevels[level] {
			ui.Error("无效的日志级别 %s，可选: info, warning, error, debug", level)
			os.Exit(1)
		}

		c := newClient()
		// 流式请求不设超时，使用独立 Client 避免污染共享实例的 Timeout
		c.HTTPClient = &http.Client{Timeout: 0, Transport: c.HTTPClient.Transport}

		if term.IsTerminal(int(os.Stdout.Fd())) {
			if err := interact.LogViewer(c, level); err != nil {
				ui.Error("%v", err)
				os.Exit(1)
			}
			return
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			cancel()
		}()

		ui.Info("正在连接 %s/logs?level=%s ...", c.BaseURL, level)
		if err := c.StreamLogs(ctx, level, os.Stdout); err != nil {
			if ctx.Err() != nil {
				return // 用户中断
			}
			ui.Error("%v", err)
			os.Exit(1)
		}
	},
}

func init() {
	logCmd.Flags().StringP("level", "l", "info", "日志级别过滤 (info|warning|error|debug)")
	rootCmd.AddCommand(logCmd)
}
