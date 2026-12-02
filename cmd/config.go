package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/inobit/mihomoctl/internal/configctl"
	"github.com/inobit/mihomoctl/internal/ui"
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
			ui.Error("%v", err)
			os.Exit(1)
		}
		ui.OK("已生成 %s", configctl.LocalPath())
		ui.Info("下一步: mihomoctl config set --remote <订阅地址>（可选），然后 mihomoctl config apply")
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
		changed := cmd.Flags().Changed("server") || cmd.Flags().Changed("secret") || (remote != nil && remote.Changed) ||
			cmd.Flags().Changed("bin") || cmd.Flags().Changed("home") || cmd.Flags().Changed("config")

		if !changed {
			ui.Error("请至少指定 --server、--secret 或 --remote")
			os.Exit(1)
		}
		if remote != nil && remote.Changed && remote.Value.String() == "" {
			ui.Error("--remote 不能为空")
			os.Exit(1)
		}

		l, err := configctl.LoadLocal()
		if err != nil {
			ui.Error("%v", err)
			os.Exit(1)
		}
		if l == nil || !l.Exists {
			ui.Error("未找到 %s，请先运行 mihomoctl config init", configctl.LocalPath())
			os.Exit(1)
		}

		if cmd.Flags().Changed("server") {
			if server == "" {
				ui.Error("--server 不能为空")
				os.Exit(1)
			}
			if err := l.SetServer(server); err != nil {
				ui.Error("%v", err)
				os.Exit(1)
			}
		}
		if cmd.Flags().Changed("secret") {
			if secret == "__prompt__" {
				fmt.Print("输入 API 密钥: ")
				password, err := term.ReadPassword(int(os.Stdin.Fd()))
				if err != nil {
					fmt.Println()
					ui.Error("读取密钥失败: %v", err)
					os.Exit(1)
				}
				fmt.Println()
				secret = string(password)
			}
			if err := l.SetSecret(secret); err != nil {
				ui.Error("%v", err)
				os.Exit(1)
			}
		}
		if remote != nil && remote.Changed {
			if err := l.SetRemote(remote.Value.String()); err != nil {
				ui.Error("%v", err)
				os.Exit(1)
			}
		}
		if cmd.Flags().Changed("bin") || cmd.Flags().Changed("home") || cmd.Flags().Changed("config") {
			ov := targetOverrides(cmd)
			if cmd.Flags().Changed("bin") {
				if err := l.SetBin(ov.Bin); err != nil {
					ui.Error("%v", err)
					os.Exit(1)
				}
			}
			if cmd.Flags().Changed("home") {
				if err := l.SetHome(ov.Home); err != nil {
					ui.Error("%v", err)
					os.Exit(1)
				}
			}
			if cmd.Flags().Changed("config") {
				if err := l.SetConfigFile(ov.Config); err != nil {
					ui.Error("%v", err)
					os.Exit(1)
				}
			}
		}
		ui.OK("配置已保存到 %s", configctl.LocalPath())
	},
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "查看当前 runtime 配置",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		data, err := os.ReadFile(configctl.RuntimePath())
		if err != nil {
			ui.Error("读取 %s 失败（先运行 mihomoctl config apply）: %v", configctl.RuntimePath(), err)
			os.Exit(1)
		}
		masked, err := configctl.MaskSecret(data)
		if err != nil {
			ui.Error("%v", err)
			os.Exit(1)
		}
		fmt.Printf("# runtime: %s\n", configctl.RuntimePath())
		if tgt, err := configctl.ResolveTarget(configctl.Overrides{}); err == nil {
			fmt.Printf("# bin:    %s (%s)%s\n", tgt.Bin, tgt.Sources["bin"], versionSuffix(tgt.Version))
			fmt.Printf("# home:   %s (%s)\n", tgt.Home, tgt.Sources["home"])
			fmt.Printf("# config: %s (%s)\n", tgt.Config, tgt.Sources["config"])
		} else {
			fmt.Printf("# target: 未解析（%v）\n", err)
		}
		os.Stdout.Write(masked)
	},
}

var configAdoptCmd = &cobra.Command{
	Use:   "adopt",
	Short: "接管 mihomo 的启动配置",
	Long: `把 mihomo 的启动配置（-f，缺省为 <home>/config.yaml）接管为 runtime.yaml，
使重启后依然使用 mihomoctl 装配出的配置。

启动方式按 flag > local.yaml > 运行中进程 的顺序解析；解析失败直接报错，不做任何改动。
默认只打印将要执行的命令，加 --run 才真正写入；软链失败会提示提权重试或 --link-mode copy。`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		run, _ := cmd.Flags().GetBool("run")
		linkMode, _ := cmd.Flags().GetString("link-mode")

		target, err := configctl.ResolveTarget(targetOverrides(cmd))
		if err != nil {
			ui.Error("%v", err)
			os.Exit(1)
		}
		for _, w := range target.Warnings {
			ui.Warn("%s", w)
		}

		plan, err := configctl.PlanTakeover(target.Config)
		if err != nil {
			ui.Error("%v", err)
			os.Exit(1)
		}
		if plan.Kind == configctl.TakeoverAlready {
			ui.OK("%s 已指向 %s", plan.Target, plan.Runtime)
			return
		}

		if !run {
			for _, line := range plan.Summary() {
				ui.Info("%s", line)
			}
			ui.Info("执行以下命令完成同步（需相应权限）:")
			fmt.Println("  mihomoctl config adopt --run")
			fmt.Println("  " + plan.Command())
			return
		}

		mode, err := plan.Execute(linkMode)
		if err != nil {
			var linkErr *configctl.LinkError
			if errors.As(err, &linkErr) {
				printLinkFailure(linkErr.Plan, "config adopt", linkMode)
				os.Exit(1)
			}
			ui.Error("%v", err)
			os.Exit(1)
		}
		ui.OK("%s 已同步到 %s（方式: %s）", plan.Target, plan.Runtime, takeoverLabel(mode))
	},
}

var configApplyCmd = &cobra.Command{
	Use:   "apply",
	Short: "装配、校验并生效 runtime 配置",
	Long: `local + remote 合并生成 runtime 配置，经 mihomo -t 校验通过后写盘并通过 API 生效。

先做 pre-check 确定 mihomo 的启动方式（bin / home / config），来源优先级：
--bin/--home/--config > 环境变量 > local.yaml 的 x-mihomoctl 段 > 运行中进程探测。
探测失败直接报错，不下载、不写盘。config 缺省为 <home>/config.yaml。

首次执行会接管 mihomo 的启动配置：提示确认后
原地备份原文件，再建软链指向 runtime.yaml。软链需要权限（Linux 写 /etc 需 root，
Windows 需管理员或开发者模式）；权限不足时不会静默降级，而是提示二选一：
  1) 提权后重跑本命令（会用时间窗内已生成的 runtime，不重复下载）
  2) 加 --link-mode copy，把 runtime 内容复制到原配置文件（保持原文件名）

--max-age       时间窗（默认 10m）：窗口内复用已有 runtime，不重新下载订阅
--timeout       reload 超时（默认 60s）；超时不会立即回滚，先等待 mihomo 恢复响应
-f, --force     忽略时间窗，强制重新下载并重新装配
--force-inbound 同时重建全部入站监听（PUT /configs?force=true）
--payload-only  只让运行中的 mihomo 生效，不改动启动配置
--link-mode     接管方式：auto（默认，仅软链）/ symlink / copy
未配置 remote 时只用 local（会给出 WARN）；两者都没有则报错。校验失败只报错，不改变任何配置。`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		remote, _ := cmd.Flags().GetString("remote")
		refresh, _ := cmd.Flags().GetBool("force")
		forceInbound, _ := cmd.Flags().GetBool("force-inbound")
		payloadOnly, _ := cmd.Flags().GetBool("payload-only")
		autoYes, _ := cmd.Flags().GetBool("yes")
		linkMode, _ := cmd.Flags().GetString("link-mode")
		maxAge, _ := cmd.Flags().GetDuration("max-age")
		timeout, _ := cmd.Flags().GetDuration("timeout")

		res, err := configctl.Apply(configctl.ApplyOptions{
			Force:        forceInbound,
			Refresh:      refresh,
			MaxAge:       maxAge,
			Timeout:      timeout,
			OnPhase:      phaseStart,
			OnPhaseDone:  phaseDone,
			Remote:       remote,
			Server:       viper.GetString("server"),
			Secret:       viper.GetString("secret"),
			SkipTakeover: payloadOnly,
			LinkMode:     linkMode,
			Confirm:      confirmTakeover(autoYes),
			Overrides:    targetOverrides(cmd),
		})
		if res != nil {
			printApplyResult(res, err)
		}
		if err != nil {
			var linkErr *configctl.LinkError
			if errors.As(err, &linkErr) {
				printLinkFailure(linkErr.Plan, "config apply", linkMode)
				os.Exit(1)
			}
			ui.Error("装配配置失败: %v", err)
			os.Exit(1)
		}
	},
}

// targetOverrides 收集 --bin / --home / --config 三个临时覆盖。
func targetOverrides(cmd *cobra.Command) configctl.Overrides {
	bin, _ := cmd.Flags().GetString("bin")
	home, _ := cmd.Flags().GetString("home")
	config, _ := cmd.Flags().GetString("config")
	return configctl.Overrides{Bin: bin, Home: home, Config: config}
}

// addTargetFlags 给命令加上启动方式覆盖参数。
func addTargetFlags(cmd *cobra.Command) {
	cmd.Flags().String("bin", "", "mihomo 可执行文件路径（覆盖探测结果）")
	cmd.Flags().String("home", "", "mihomo 工作目录 -d（覆盖探测结果）")
	cmd.Flags().String("config", "", "mihomo 启动配置 -f（缺省 <home>/config.yaml）")
}

// progressTTY 决定进度行是否用回车覆盖（仅在终端下）。
var progressTTY = term.IsTerminal(int(os.Stderr.Fd()))

// spinnerFrames 用方块点阵旋转，不用 emoji。
var spinnerFrames = []string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"}

var activePhase *phaseSpinner

type phaseSpinner struct {
	stop chan struct{}
	done chan struct{}
}

// phaseStart 在终端里起一个旋转指示，非终端只输出一行。
func phaseStart(name string) {
	stopSpinner()
	if !progressTTY {
		fmt.Fprintf(os.Stderr, "   ... %s\n", name)
		return
	}
	sp := &phaseSpinner{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(sp.done)
		for i := 0; ; i++ {
			select {
			case <-sp.stop:
				return
			default:
			}
			fmt.Fprintf(os.Stderr, "\r\033[K   %s %s", spinnerFrames[i%len(spinnerFrames)], name)
			time.Sleep(100 * time.Millisecond)
		}
	}()
	activePhase = sp
}

// stopSpinner 停止并清掉当前进度行（确认提示前必须先停）。
func stopSpinner() {
	if activePhase == nil {
		return
	}
	close(activePhase.stop)
	<-activePhase.done
	activePhase = nil
	fmt.Fprint(os.Stderr, "\r\033[K")
}

// phaseDone 输出阶段结果，耗时不到 0.1s 的不显示，减少噪音。
func phaseDone(name string, d time.Duration, err error) {
	stopSpinner()
	mark := "✓"
	if err != nil {
		mark = "✗"
	}
	fmt.Fprintf(os.Stderr, "   %s %s%s\n", mark, name, durationSuffix(d))
}

func durationSuffix(d time.Duration) string {
	if d < 100*time.Millisecond {
		return ""
	}
	return fmt.Sprintf(" (%.1fs)", d.Seconds())
}

// phaseSummary 只汇总 >=0.5s 的阶段，避免一堆 0.0s。
func phaseSummary(phases []configctl.PhaseTiming) string {
	var total time.Duration
	var parts []string
	for _, p := range phases {
		total += p.Elapsed
		if p.Elapsed < 500*time.Millisecond {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %.1fs", p.Name, p.Elapsed.Seconds()))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("总计 %.1fs", total.Seconds())
	}
	return fmt.Sprintf("%s · 总计 %.1fs", strings.Join(parts, " · "), total.Seconds())
}

// printApplyResult 统一输出结果：先告警，再一行结论，最后细节。
// applyErr 非空表示有阶段失败，结论要明确区分「配置已生效但接管失败」。
func printApplyResult(res *configctl.ApplyResult, applyErr error) {
	stopSpinner()
	for _, w := range res.Warnings {
		ui.Warn("%s", w)
	}

	switch {
	case applyErr == nil && res.Takeover != "":
		ui.OK("完成：配置已生效，启动配置已同步（%s）", takeoverLabel(res.Takeover))
	case applyErr == nil && res.SkipTakeover:
		ui.OK("完成：配置已生效（未接管启动配置）")
	case applyErr == nil:
		ui.OK("完成：配置已生效")
	case res.Applied:
		ui.Warn("部分完成：配置已对运行中的 mihomo 生效，但启动配置未接管（重启后仍是旧配置）")
	default:
		// 失败详情由调用方打印
	}

	if bin := validatorLine(res); bin != "" {
		ui.Info("%s", bin)
	}
	if res.Backup != "" {
		ui.Info("上一版备份: %s", res.Backup)
	}
	if len(res.Phases) > 0 {
		ui.Info("耗时: %s", phaseSummary(res.Phases))
	}
}

// validatorLine 只在“用 PATH 里的 mihomo 校验”时提示，
// local 指定或从运行中进程探测到的校验器属于预期内，不额外打扰；
// 校验器缺失/不可用/跳过则由 Warnings 以 WARN 输出。
func validatorLine(res *configctl.ApplyResult) string {
	if res.Target == nil || res.Target.Bin == "" {
		return ""
	}
	if res.Target.Sources["bin"] != "path" {
		return ""
	}
	version := ""
	if res.Target.Version != "" {
		version = " " + res.Target.Version
	}
	return fmt.Sprintf("校验使用 PATH 中的 mihomo: %s%s", res.Target.Bin, version)
}

// printLinkFailure 在软链失败时给出两条出路：提权重跑或改用复制模式。
// base 为等价的自命令（如 config apply / config adopt）。
func printLinkFailure(plan *configctl.TakeoverPlan, base, mode string) {
	stopSpinner()
	ui.Error("接管 %s 失败：需要写入权限", plan.Target)
	fmt.Println("  1) 只提权接管（配置已生效，无需重新装配）:")
	fmt.Println("      " + sudoCommand("config adopt"))
	if mode != "copy" {
		fmt.Println("  2) 改用复制方式写入原配置文件（保持原文件名，需对目标文件有写权限）:")
		fmt.Println("      mihomoctl " + base + " --link-mode copy")
	}
}

// sudoCommand 生成提权命令：只提权接管这一步，并显式带上配置目录，
// 避免 sudo 后 HOME 变化导致配置写到 /root。
func sudoCommand(base string) string {
	exe, err := os.Executable()
	if err != nil {
		exe = "mihomoctl"
	}
	extra := "--yes"
	if strings.HasPrefix(base, "config adopt") {
		extra = "--run"
	}
	return fmt.Sprintf("sudo %s %s %s", exe, base, extra)
}

// confirmTakeover 返回接管确认回调；非交互终端下需要 --yes 才会自动同意。
func confirmTakeover(autoYes bool) func(*configctl.TakeoverPlan) bool {
	return func(plan *configctl.TakeoverPlan) bool {
		stopSpinner()
		fmt.Println()
		ui.Info("接管 mihomo 启动配置：")
		for _, line := range plan.Summary() {
			fmt.Println("    " + line)
		}
		if autoYes {
			ui.Info("--yes 已自动确认")
			return true
		}
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			ui.Warn("非交互环境无法确认，本次跳过接管；需要接管请加 --yes，或只更新运行中的实例用 --payload-only")
			return false
		}
		fmt.Print("    继续? [y/N]: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return false
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true
		default:
			return false
		}
	}
}

func versionSuffix(v string) string {
	if v == "" {
		return ""
	}
	return " " + v
}

func takeoverLabel(mode string) string {
	if mode == "copy" {
		return "复制内容"
	}
	return "软链"
}

var configRollbackCmd = &cobra.Command{
	Use:   "rollback [备份文件]",
	Short: "回滚到历史 runtime 配置",
	Long: `把 runtime.yaml 恢复到备份版本（默认最新一份），并 reload 生效。

默认只替换 runtime.yaml：启动配置是软链时自动跟随，不需要额外操作。
如果你用的是 copy 方式（启动配置是真实文件），加 --link-mode copy 一并改写它。`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		file := ""
		if len(args) > 0 {
			file = args[0]
		}
		force, _ := cmd.Flags().GetBool("force")
		payloadOnly, _ := cmd.Flags().GetBool("payload-only")
		linkMode, _ := cmd.Flags().GetString("link-mode")
		err := configctl.Rollback(file, configctl.ApplyOptions{
			Force:        force,
			Server:       viper.GetString("server"),
			Secret:       viper.GetString("secret"),
			SkipTakeover: payloadOnly,
			LinkMode:     linkMode,
			Overrides:    targetOverrides(cmd),
		})
		if err != nil {
			ui.Error("回滚失败: %v", err)
			os.Exit(1)
		}
		ui.OK("完成：已回滚 %s 并生效", configctl.RuntimePath())
	},
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "管理 local / runtime 配置",
}

func init() {
	configInitCmd.Flags().Bool("force", false, "覆盖已有 local.yaml")
	configAdoptCmd.Flags().Bool("run", false, "直接写入（需要 root 或目标目录可写）")
	configAdoptCmd.Flags().String("link-mode", "auto", "同步方式: auto|symlink|copy")
	addTargetFlags(configAdoptCmd)
	configSetCmd.Flags().String("remote", "", "远程配置订阅地址")
	addTargetFlags(configSetCmd)
	configApplyCmd.Flags().String("remote", "", "本次使用的订阅地址（覆盖 local.yaml）")
	configApplyCmd.Flags().BoolP("force", "f", false, "强制重新下载订阅并重新装配（忽略时间窗）")
	configApplyCmd.Flags().Bool("force-inbound", false, "同时重建全部入站监听")
	configApplyCmd.Flags().Duration("max-age", 10*time.Minute, "时间窗内复用已有 runtime，0 表示每次都重新拉取")
	configApplyCmd.Flags().Duration("timeout", 60*time.Second, "reload 超时（配置大或 rule-provider 多时需要更久）")
	configApplyCmd.Flags().Bool("payload-only", false, "只让运行中的 mihomo 生效，不改动启动配置")
	configApplyCmd.Flags().BoolP("yes", "y", false, "自动确认首次接管启动配置")
	configApplyCmd.Flags().String("link-mode", "auto", "接管方式: auto|symlink|copy")
	addTargetFlags(configApplyCmd)
	configRollbackCmd.Flags().Bool("force", false, "同时重建全部入站监听")
	configRollbackCmd.Flags().Bool("payload-only", false, "只让运行中的 mihomo 生效，不改动启动配置")
	configRollbackCmd.Flags().String("link-mode", "", "同时按该方式改写启动配置（copy）；默认只回滚 runtime.yaml")
	addTargetFlags(configRollbackCmd)

	configCmd.AddCommand(configInitCmd)
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configAdoptCmd)
	configCmd.AddCommand(configApplyCmd)
	configCmd.AddCommand(configRollbackCmd)
	rootCmd.AddCommand(configCmd)
}
