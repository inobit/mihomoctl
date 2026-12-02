package configctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type TakeoverKind int

const (
	TakeoverAlready TakeoverKind = iota // 启动配置已指向 runtime.yaml
	TakeoverMissing                     // 启动配置不存在
	TakeoverFile                        // 启动配置是普通文件
	TakeoverSymlink                     // 启动配置是软链但指向别处
)

// TakeoverPlan 描述一次「让 mihomo 启动配置等于 runtime.yaml」的动作。
//
// 软链在 Linux 写 home 目录、Windows 建 symlink 都需要额外权限；失败时不会
// 静默降级，而是返回 LinkError，由命令层提示提权重试或改用复制模式。
type TakeoverPlan struct {
	Target    string // 启动配置路径（target.Config）
	Runtime   string
	Kind      TakeoverKind
	OldTarget string // Kind == TakeoverSymlink 时的原指向
	Backup    string // Kind == TakeoverFile 时原文件的备份路径（仅首次接管生成）
}

// PlanTakeover 检查启动配置 target 的当前状态；runtime.yaml 必须已存在。
func PlanTakeover(target string) (*TakeoverPlan, error) {
	runtimePath := RuntimePath()
	if _, err := os.Stat(runtimePath); err != nil {
		return nil, fmt.Errorf("runtime.yaml 尚不存在，请先执行 mihomoctl config apply 生成配置")
	}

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
	default:
		return nil
	}
}

// Command 返回无法自动接管时用户可手动执行的命令。
func (p *TakeoverPlan) Command() string {
	return fmt.Sprintf("sudo ln -sfn %s %s", p.Runtime, p.Target)
}

// Execute 让启动配置与 runtime.yaml 同步。mode 取 auto（默认，只建软链）、
// symlink（同 auto）、copy（直接写内容）。返回实际采用的方式。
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

	if mode != "copy" {
		if err := linkAtomic(p.Runtime, p.Target); err == nil {
			return "linked", nil
		} else {
			return "", &LinkError{Plan: p, Err: err}
		}
	}

	data, err := os.ReadFile(p.Runtime)
	if err != nil {
		return "", fmt.Errorf("读取 runtime.yaml 失败: %w", err)
	}
	if err := writeFileAtomic(p.Target, data, 0o600); err != nil {
		return "", &LinkError{Plan: p, Err: fmt.Errorf("写入 %s 失败: %w", p.Target, err)}
	}
	return "copy", nil
}

// LinkError 表示启动配置无法自动接管（通常是权限不足），
// 调用方据此提示用户提权重试或改用复制模式。
type LinkError struct {
	Plan *TakeoverPlan
	Err  error
}

func (e *LinkError) Error() string { return fmt.Sprintf("接管 %s 失败: %v", e.Plan.Target, e.Err) }

func (e *LinkError) Unwrap() error { return e.Err }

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
	adoptSymlinkOwnership(path)
	return nil
}

// adoptSymlinkOwnership 在 sudo 下把新建软链的属主改回原用户（Lchown 作用于链接本身）。
func adoptSymlinkOwnership(path string) {
	if rootMode || geteuid() != 0 {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("SUDO_UID"))
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err != nil {
		return
	}
	_ = os.Lchown(path, uid, gid)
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

// WriteStartup 把 runtime.yaml 内容写入启动配置（复制模式，由 --link-mode copy 显式触发）。
func WriteStartup(target string) error {
	data, err := os.ReadFile(RuntimePath())
	if err != nil {
		return fmt.Errorf("读取 runtime.yaml 失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", filepath.Dir(target), err)
	}
	if err := writeFileAtomic(target, data, 0o600); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", target, err)
	}
	return nil
}

// StartupSynced 判断启动配置是否已反映 runtime.yaml（软链或内容相同），仅用于提示。
func StartupSynced(target string) bool {
	if samePath(target, RuntimePath()) {
		return true
	}
	runtimeBytes, err := os.ReadFile(RuntimePath())
	if err != nil {
		return false
	}
	startupBytes, err := os.ReadFile(target)
	if err != nil {
		return false
	}
	return string(runtimeBytes) == string(startupBytes)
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
