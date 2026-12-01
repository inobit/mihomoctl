package configctl

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// mihomoctl 不管理 mihomo 的 service 文件；启动配置路径由用户决定。
// 这里尽量探测实际生效的启动配置，用于校验时确定 home 目录、判断是否需要接管。
const defaultStartupConfig = "/etc/mihomo/config.yaml"

// StartupConfigPath 返回 mihomo 当前实际读取的启动配置路径。
func StartupConfigPath() string {
	if p := detectStartupConfig(); p != "" {
		return p
	}
	return defaultStartupConfig
}

// StartupConfigWarning 在 mihomo 的启动配置与 runtime.yaml 内容不同步时给出提示。
// 返回空字符串表示已同步（软链指向 runtime.yaml，或复制模式下内容一致）。
func StartupConfigWarning() string {
	path := StartupConfigPath()
	if samePath(path, RuntimePath()) {
		return ""
	}
	runtimeBytes, err := os.ReadFile(RuntimePath())
	if err != nil {
		return fmt.Sprintf("mihomo 启动配置为 %s，未指向 runtime.yaml (%s)：apply 只对当前进程生效，重启后会失效", path, RuntimePath())
	}
	if startupBytes, err := os.ReadFile(path); err == nil && string(startupBytes) == string(runtimeBytes) {
		return ""
	}
	return fmt.Sprintf("mihomo 启动配置为 %s，与 runtime.yaml (%s) 不同步：重启后会失效，请执行 mihomoctl config apply 重新接管", path, RuntimePath())
}

type TakeoverKind int

const (
	TakeoverAlready     TakeoverKind = iota // 启动配置已指向 runtime.yaml
	TakeoverMissing                         // 启动配置不存在
	TakeoverFile                            // 启动配置是普通文件
	TakeoverSymlink                         // 启动配置是软链但指向别处
	TakeoverCopyManaged                     // 已用复制模式接管，无需再确认
)

// TakeoverPlan 描述一次「让 mihomo 启动配置等于 runtime.yaml」的动作。
//
// 软链在两个平台上都需要额外权限（Linux 写 /etc 要 root，Windows 建 symlink 要管理员
// 或开发者模式），因此失败时自动降级为「把 runtime.yaml 内容复制到启动配置」。
type TakeoverPlan struct {
	Target    string
	Runtime   string
	Kind      TakeoverKind
	OldTarget string // Kind == TakeoverSymlink 时的原指向
	Backup    string // Kind == TakeoverFile 时原文件的备份路径（仅首次接管生成）
}

// PlanTakeover 检查启动配置的当前状态；runtime.yaml 必须已存在。
func PlanTakeover() (*TakeoverPlan, error) {
	runtimePath := RuntimePath()
	if _, err := os.Stat(runtimePath); err != nil {
		return nil, fmt.Errorf("runtime.yaml 尚不存在，请先执行 mihomoctl config apply 生成配置")
	}

	target := StartupConfigPath()
	p := &TakeoverPlan{Target: target, Runtime: runtimePath}
	if samePath(target, runtimePath) {
		p.Kind = TakeoverAlready
		return p, nil
	}

	info, err := os.Lstat(target)
	switch {
	case os.IsNotExist(err):
		p.Kind = TakeoverMissing
	case err != nil:
		return nil, fmt.Errorf("检查 %s 失败: %w", target, err)
	case info.Mode()&os.ModeSymlink != 0:
		p.Kind = TakeoverSymlink
		if link, err := os.Readlink(target); err == nil {
			p.OldTarget = link
		}
	default:
		// 之前已用复制模式接管过：内容由 mihomoctl 维护，不再重复询问。
		if st := loadState(); st.Target == target && st.Mode == "copy" {
			p.Kind = TakeoverCopyManaged
			return p, nil
		}
		p.Kind = TakeoverFile
		p.Backup = backupName(target)
	}
	return p, nil
}

// NeedsConfirm 只有会覆盖已有配置时才需要用户确认。
func (p *TakeoverPlan) NeedsConfirm() bool {
	return p.Kind == TakeoverFile || p.Kind == TakeoverSymlink
}

// Summary 返回给用户看的接管说明。
func (p *TakeoverPlan) Summary() []string {
	switch p.Kind {
	case TakeoverMissing:
		return []string{fmt.Sprintf("%s 不存在，将新建软链指向 %s", p.Target, p.Runtime)}
	case TakeoverFile:
		return []string{
			fmt.Sprintf("%s 将被替换为指向 %s 的软链", p.Target, p.Runtime),
			fmt.Sprintf("原文件备份为 %s", p.Backup),
		}
	case TakeoverSymlink:
		return []string{
			fmt.Sprintf("%s 目前指向 %s，将改为指向 %s", p.Target, p.OldTarget, p.Runtime),
		}
	case TakeoverCopyManaged:
		return []string{
			fmt.Sprintf("%s 以复制方式维护，将覆盖为最新 runtime 内容", p.Target),
		}
	default:
		return nil
	}
}

// Command 返回无法自动接管时用户可手动执行的命令。
func (p *TakeoverPlan) Command() string {
	return fmt.Sprintf("sudo ln -sfn %s %s", p.Runtime, p.Target)
}

// Execute 让启动配置与 runtime.yaml 同步。mode 取 auto（默认，优先软链，失败降级复制）、
// symlink（只建软链）、copy（直接复制内容）。返回实际采用的方式。
func (p *TakeoverPlan) Execute(mode string) (string, error) {
	if p.Kind == TakeoverAlready {
		return "linked", nil
	}
	if err := os.MkdirAll(filepath.Dir(p.Target), 0o755); err != nil {
		return "", fmt.Errorf("创建目录 %s 失败: %w", filepath.Dir(p.Target), err)
	}

	// 覆盖前先备份原文件，只在首次接管时发生。
	if p.Kind == TakeoverFile && p.Backup != "" {
		if err := copyFile(p.Target, p.Backup, 0o600); err != nil {
			return "", &LinkError{Plan: p, Err: fmt.Errorf("备份 %s 失败: %w", p.Target, err)}
		}
	}

	if mode != "copy" && p.Kind != TakeoverCopyManaged {
		if err := linkAtomic(p.Runtime, p.Target); err == nil {
			saveState(takeoverState{Target: p.Target, Mode: "linked"})
			return "linked", nil
		} else {
			// 不自动降级：权限不足时交由调用方提示“提权重试”或“改用 --link-mode copy”。
			return "", &LinkError{Plan: p, Err: err}
		}
	}

	data, err := os.ReadFile(p.Runtime)
	if err != nil {
		return "", fmt.Errorf("读取 runtime.yaml 失败: %w", err)
	}
	if err := writeFileAtomic(p.Target, data, 0o600); err != nil {
		return "", fmt.Errorf("写入 %s 失败（需要相应权限）: %w", p.Target, err)
	}
	saveState(takeoverState{Target: p.Target, Mode: "copy"})
	return "copy", nil
}

// LinkError 表示启动配置无法自动接管（通常是权限不足），
// 调用方据此提示用户提权重试或改用复制模式。
type LinkError struct {
	Plan *TakeoverPlan
	Err  error
}

func (e *LinkError) Error() string { return fmt.Sprintf("创建软链失败: %v", e.Err) }

func (e *LinkError) Unwrap() error { return e.Err }

type takeoverState struct {
	Target string `yaml:"target"`
	Mode   string `yaml:"mode"`
}

// 接管状态记在 mihomoctl 配置目录，用于区分「复制模式已接管」和「用户自己的普通文件」。
func stateFile() string { return filepath.Join(ConfigDir(), "takeover.yaml") }

func loadState() takeoverState {
	var st takeoverState
	data, err := os.ReadFile(stateFile())
	if err != nil {
		return st
	}
	_ = yaml.Unmarshal(data, &st)
	return st
}

func saveState(st takeoverState) {
	if data, err := yaml.Marshal(st); err == nil {
		_ = writeFileAtomic(stateFile(), data, 0o600)
	}
}

// linkAtomic 先建临时软链再 rename，避免出现半成品链接。
func linkAtomic(target, path string) error {
	tmp := path + ".mihomoctl.tmp"
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func backupName(path string) string {
	stamp := time.Now().Format("20060102-150405")
	backup := fmt.Sprintf("%s.bak-%s", path, stamp)
	for i := 1; ; i++ {
		if _, err := os.Lstat(backup); os.IsNotExist(err) {
			return backup
		}
		backup = fmt.Sprintf("%s.bak-%s-%d", path, stamp, i)
	}
}

func copyFile(src, dst string, mode os.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeFileAtomic(dst, data, mode)
}

// SyncStartup 在 runtime.yaml 内容变化后同步启动配置（复制模式下重写内容）。
// 启动配置仍是软链时无需额外动作。
func SyncStartup() {
	p, err := PlanTakeover()
	if err != nil || p.Kind == TakeoverAlready || p.Kind == TakeoverMissing {
		return
	}
	if info, err := os.Lstat(p.Target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return // 软链会自动跟随 runtime.yaml
	}
	data, err := os.ReadFile(p.Runtime)
	if err != nil {
		return
	}
	_ = writeFileAtomic(p.Target, data, 0o600)
}

// validatorHome 返回校验时用的 mihomo home 目录，与启动配置同目录。
func validatorHome() string {
	if v := os.Getenv("MIHOMO_HOME"); v != "" {
		return v
	}
	if p := detectStartupConfig(); p != "" && p != defaultStartupConfig {
		return filepath.Dir(p)
	}
	return "/etc/mihomo"
}

func detectStartupConfig() string {
	if v := os.Getenv("MIHOMO_STARTUP_CONFIG"); v != "" {
		return v
	}
	if runtime.GOOS == "linux" {
		if p := configFromProc(); p != "" {
			return p
		}
	}
	if p := defaultStartupForOS(); p != "" {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
	}
	return ""
}

// defaultStartupForOS 返回各平台 mihomo 的默认配置文件位置
// （mihomo 未指定 -f 时读 <home>/config.yaml）。
func defaultStartupForOS() string {
	if runtime.GOOS == "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, ".config", "mihomo", "config.yaml")
	}
	return defaultStartupConfig
}

// configFromProc 从 /proc/<pid>/cmdline 还原 mihomo 的 -f/-d 参数。
func configFromProc() string {
	matches, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range matches {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		args := strings.Split(string(data), "\x00")
		if len(args) == 0 || args[0] == "" {
			continue
		}
		bin := filepath.Base(args[0])
		if !strings.Contains(bin, "mihomo") || strings.Contains(bin, "mihomoctl") {
			continue
		}
		var home, file string
		for i := 1; i < len(args); i++ {
			switch {
			case args[i] == "-f" && i+1 < len(args):
				i++
				file = args[i]
			case strings.HasPrefix(args[i], "-f="):
				file = strings.TrimPrefix(args[i], "-f=")
			case args[i] == "-d" && i+1 < len(args):
				i++
				home = args[i]
			case strings.HasPrefix(args[i], "-d="):
				home = strings.TrimPrefix(args[i], "-d=")
			}
		}
		if home != "" && !filepath.IsAbs(home) {
			if cwd, err := os.Readlink(filepath.Join(filepath.Dir(f), "cwd")); err == nil {
				home = filepath.Join(cwd, home)
			}
		}
		if file == "" {
			file = filepath.Join(homeOrDefault(home), "config.yaml")
		} else if !filepath.IsAbs(file) {
			if cwd, err := os.Readlink(filepath.Join(filepath.Dir(f), "cwd")); err == nil {
				file = filepath.Join(cwd, file)
			}
		}
		return file
	}
	return ""
}

func homeOrDefault(home string) string {
	if home != "" {
		return home
	}
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return filepath.Join(v, "mihomo")
	}
	if u, err := os.UserHomeDir(); err == nil {
		return filepath.Join(u, ".config", "mihomo")
	}
	return "/etc/mihomo"
}

func samePath(a, b string) bool { return resolvedPath(a) == resolvedPath(b) }

// resolvedPath 解析软链；目标不存在时也能按链接指向比较。
func resolvedPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	for i := 0; i < 8; i++ {
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(p)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		p = target
	}
	return filepath.Clean(p)
}
