package cmd

import (
	"fmt"
	"os"

	"github.com/inobit/mihomoctl/internal/configctl"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var configInitCmd = &cobra.Command{
	Use:   "init",
	Short: "生成最小 local 配置",
	Long:  `生成 $XDG_CONFIG_HOME/mihomoctl/local.yaml：API 地址、随机 secret 与 mixed-port。不会自动配置 remote，也不会改动 mihomo 的文件。`,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		force, _ := cmd.Flags().GetBool("force")
		if err := configctl.Init(force); err != nil {
			fmt.Fprintf(os.Stderr, "错误: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✓ 已生成 %s\n", configctl.LocalPath())
		fmt.Println("  下一步: mihomoctl config set --remote <订阅地址>（可选），然后 mihomoctl config apply")
	},
}

var configSetCmd = &cobra.Command{
	Use:   "set",
	Short: "修改 local 配置",
	Long:  `修改 local.yaml 的 server（external-controller）、secret 或 remote（订阅地址）。`,
	Run: func(cmd *cobra.Command, args []string) {
		server, _ := cmd.Flags().GetString("server")
		secret, _ := cmd.Flags().GetString("secret")
		remote := cmd.Flags().Lookup("remote")
		changed := cmd.Flags().Changed("server") || cmd.Flags().Changed("secret") || (remote != nil && remote.Changed)

		if !changed {
			fmt.Fprintln(os.Stderr, "错误: 请至少指定 --server、--secret 或 --remote")
			os.Exit(1)
		}
		if remote != nil && remote.Changed && remote.Value.String() == "" {
			fmt.Fprintln(os.Stderr, "错误: --remote 不能为空")
			os.Exit(1)
		}

		l, err := configctl.LoadLocal()
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %v\n", err)
			os.Exit(1)
		}
		if l == nil || !l.Exists {
			fmt.Fprintf(os.Stderr, "错误: 未找到 %s，请先运行 mihomoctl config init\n", configctl.LocalPath())
			os.Exit(1)
		}

		if cmd.Flags().Changed("server") {
			if server == "" {
				fmt.Fprintln(os.Stderr, "错误: --server 不能为空")
				os.Exit(1)
			}
			if err := l.SetServer(server); err != nil {
				fmt.Fprintf(os.Stderr, "错误: %v\n", err)
				os.Exit(1)
			}
		}
		if cmd.Flags().Changed("secret") {
			if secret == "__prompt__" {
				fmt.Print("输入 API 密钥: ")
				password, err := term.ReadPassword(int(os.Stdin.Fd()))
				if err != nil {
					fmt.Fprintf(os.Stderr, "\n读取密钥失败: %v\n", err)
					os.Exit(1)
				}
				fmt.Println()
				secret = string(password)
			}
			if err := l.SetSecret(secret); err != nil {
				fmt.Fprintf(os.Stderr, "错误: %v\n", err)
				os.Exit(1)
			}
		}
		if remote != nil && remote.Changed {
			if err := l.SetRemote(remote.Value.String()); err != nil {
				fmt.Fprintf(os.Stderr, "错误: %v\n", err)
				os.Exit(1)
			}
		}
		fmt.Printf("✓ 配置已保存到 %s\n", configctl.LocalPath())
	},
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "查看当前 runtime 配置",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		data, err := os.ReadFile(configctl.RuntimePath())
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: 读取 %s 失败（先运行 mihomoctl config apply）: %v\n", configctl.RuntimePath(), err)
			os.Exit(1)
		}
		masked, err := configctl.MaskSecret(data)
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("# runtime: %s\n", configctl.RuntimePath())
		os.Stdout.Write(masked)
	},
}

var configApplyCmd = &cobra.Command{
	Use:   "apply",
	Short: "装配、校验并生效 runtime 配置",
	Long: `local + remote 合并生成 runtime 配置，经 mihomo -t 校验通过后写盘并通过 API 生效。
要求 mihomo 的启动配置指向 runtime.yaml；否则默认直接报错，不下载也不合并。
--payload-only 表示明确接受只对当前进程生效，跳过启动配置检查。
未配置 remote 时只用 local（会提示 warning）；两者都没有则报错。校验失败只报错，不改变任何配置。`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		remote, _ := cmd.Flags().GetString("remote")
		force, _ := cmd.Flags().GetBool("force")
		payloadOnly, _ := cmd.Flags().GetBool("payload-only")
		res, err := configctl.Apply(configctl.ApplyOptions{
			Force:            force,
			Remote:           remote,
			Server:           viper.GetString("server"),
			Secret:           viper.GetString("secret"),
			AllowPayloadOnly: payloadOnly,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "装配配置失败: %v\n", err)
			os.Exit(1)
		}
		for _, w := range res.Warnings {
			fmt.Fprintf(os.Stderr, "warning: %s\n", w)
		}
		fmt.Printf("✓ 已生成并生效: %s (来源: %s)\n", res.Runtime, res.Source)
		if res.Backup != "" {
			fmt.Printf("  上一版备份: %s\n", res.Backup)
		}
	},
}

var configRollbackCmd = &cobra.Command{
	Use:   "rollback [备份文件]",
	Short: "恢复上一版 runtime 配置",
	Args:  cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		file := ""
		if len(args) > 0 {
			file = args[0]
		}
		force, _ := cmd.Flags().GetBool("force")
		payloadOnly, _ := cmd.Flags().GetBool("payload-only")
		err := configctl.Rollback(file, configctl.ApplyOptions{
			Force:            force,
			Server:           viper.GetString("server"),
			Secret:           viper.GetString("secret"),
			AllowPayloadOnly: payloadOnly,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "回滚失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✓ 已回滚 %s 并生效\n", configctl.RuntimePath())
	},
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "管理 local / runtime 配置",
}

func init() {
	configInitCmd.Flags().Bool("force", false, "覆盖已有 local.yaml")
	configSetCmd.Flags().String("remote", "", "远程配置订阅地址")
	configApplyCmd.Flags().String("remote", "", "本次使用的订阅地址（覆盖 local.yaml）")
	configApplyCmd.Flags().Bool("force", false, "同时重建全部入站监听")
	configApplyCmd.Flags().Bool("payload-only", false, "跳过启动配置检查，只影响当前进程")
	configRollbackCmd.Flags().Bool("force", false, "同时重建全部入站监听")
	configRollbackCmd.Flags().Bool("payload-only", false, "跳过启动配置检查，只影响当前进程")

	configCmd.AddCommand(configInitCmd)
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configApplyCmd)
	configCmd.AddCommand(configRollbackCmd)
	rootCmd.AddCommand(configCmd)
}
