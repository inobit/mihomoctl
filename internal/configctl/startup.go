package configctl

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// mihomoctl 不管理 mihomo 的 service 文件；启动配置路径由用户决定。
// 这里尽量探测实际生效的启动配置，用于校验时确定 home 目录并给出偏差提示。
const defaultStartupConfig = "/etc/mihomo/config.yaml"

// StartupConfigWarning 在 mihomo 的启动配置不指向 runtime.yaml 时返回提示。
// 此时 config apply 仍通过 API 改变当前进程，但重启后会回退到用户自己的配置。
func StartupConfigWarning() string {
	path := detectStartupConfig()
	if path == "" {
		return fmt.Sprintf("无法确认 mihomo 的启动配置文件；请保证 %s 是 %s 的软链，否则 apply 只对当前进程生效", defaultStartupConfig, RuntimePath())
	}
	if samePath(path, RuntimePath()) {
		return ""
	}
	return fmt.Sprintf("mihomo 启动配置为 %s，未指向 runtime.yaml (%s)：apply 只对当前进程生效，重启后会失效；请调整 service 的 -f/-d 或修正软链", path, RuntimePath())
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
	if _, err := os.Lstat(defaultStartupConfig); err == nil {
		return defaultStartupConfig
	}
	return ""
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
