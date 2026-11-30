package main

import (
	"os"

	"github.com/inobit/mihomoctl/cmd"
	"github.com/inobit/mihomoctl/internal/configctl"
	"github.com/inobit/mihomoctl/internal/ui"
	"github.com/spf13/viper"
)

func main() {
	viper.SetEnvPrefix("MIHOMO")
	viper.AutomaticEnv()

	// local.yaml 是唯一的用户配置入口；缺失时不自动 init，
	// 由各命令按自身逻辑处理（如 apply 可只用 remote）。
	local, err := configctl.LoadLocal()
	if err != nil {
		ui.Error("%v", err)
		os.Exit(1)
	}
	if local != nil {
		viper.SetDefault("server", local.Server())
		viper.SetDefault("secret", local.Secret())
	}

	cmd.Execute()
}
