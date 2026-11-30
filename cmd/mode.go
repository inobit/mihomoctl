package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/inobit/mihomoctl/internal/client"
	"github.com/inobit/mihomoctl/internal/configctl"
	"github.com/inobit/mihomoctl/internal/interact"
	"github.com/inobit/mihomoctl/internal/ui"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var validModes = map[string]bool{"rule": true, "global": true, "direct": true}

var modeCmd = &cobra.Command{
	Use:   "mode",
	Short: "查看当前代理模式",
	Long:  `显示当前 Mihomo 代理模式 (rule / global / direct)。`,
	Run: func(cmd *cobra.Command, args []string) {
		c := newClient()
		cfg, err := c.GetConfig()
		if err != nil {
			ui.Error("获取配置失败: %v", err)
			os.Exit(1)
		}
		fmt.Printf("Mode: %s\n", cfg.Mode)
	},
}

var modeSetCmd = &cobra.Command{
	Use:   "set [rule|global|direct]",
	Short: "切换代理模式",
	Long: `切换 Mihomo 代理模式（运行时临时修改，不写配置文件）:
  rule    — 规则模式
  global  — 全局模式
  direct  — 直连模式`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		c := newClient()

		if len(args) == 0 {
			if err := interact.ModeSelect(c); err != nil {
				ui.Error("%v", err)
				os.Exit(1)
			}
			return
		}

		mode := strings.ToLower(args[0])
		if !validModes[mode] {
			ui.Error("无效模式: %s (可选: rule, global, direct)", args[0])
			os.Exit(1)
		}

		if err := c.PatchConfig(map[string]any{"mode": mode}); err != nil {
			ui.Error("切换模式失败: %v", err)
			os.Exit(1)
		}
		ui.OK("已切换到 %s 模式", mode)
	},
}

func init() {
	modeCmd.AddCommand(modeSetCmd)
	rootCmd.AddCommand(modeCmd)
}

func newClient() *client.Client {
	server := viper.GetString("server")
	secret := viper.GetString("secret")

	if server == "" {
		if _, err := os.Stat(configctl.LocalPath()); os.IsNotExist(err) {
			ui.Error("未找到 %s，请先运行 mihomoctl config init，或设置 MIHOMO_SERVER", configctl.LocalPath())
		} else {
			ui.Error("未配置 server，请先运行 mihomoctl config set --server <地址>，或设置 MIHOMO_SERVER")
		}
		os.Exit(1)
	}

	if !strings.HasPrefix(server, "http") {
		server = "http://" + server
	}

	return client.New(server, secret)
}
