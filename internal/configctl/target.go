package configctl

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Target 描述 mihomo 的启动方式：可执行文件、工作目录（-d）与启动配置（-f）。
//
// home 是必须的（cache/geo/provider 都在里面），config 缺省为 <home>/config.yaml。
// 三者来源优先级：命令行 flag > 环境变量 > local.yaml（用户手写，优先于探测）
// > 运行中的进程探测 > PATH/常见路径。
type Target struct {
	Bin      string
	Home     string
	Config   string
	Version  string
	Sources  map[string]string
	Warnings []string
}

// Overrides 是命令行对启动方式的临时覆盖。
type Overrides struct {
	Bin    string
	Home   string
	Config string
}

const (
	srcFlag    = "flag"
	srcEnv     = "env"
	srcLocal   = "local"
	srcProcess = "process"
	srcPath    = "path"
	srcDerived = "derived"
)

type candidate struct {
	value  string
	source string
}

func firstSet(cands ...candidate) (string, string) {
	for _, c := range cands {
		if strings.TrimSpace(c.value) != "" {
			return c.value, c.source
		}
	}
	return "", ""
}

// ResolveTarget 解析 mihomo 启动方式，作为 apply / link / rollback 的统一 pre-check。
// 探测失败时返回错误，调用方应直接终止，不下载、不写盘。
func ResolveTarget(o Overrides) (*Target, error) {
	local, err := LoadLocal()
	if err != nil {
		return nil, err
	}
	// MIHOMOCTL_NO_PROBE=1 关闭自动探测，只认 flag/env/local（用于严格环境或测试）。
	proc := processInfo{}
	detect := os.Getenv("MIHOMOCTL_NO_PROBE") == ""
	if detect {
		proc = detectProcess()
	}

	t := &Target{Sources: map[string]string{}}

	var source string
	t.Bin, source = firstSet(
		candidate{o.Bin, srcFlag},
		candidate{os.Getenv("MIHOMO_BINARY"), srcEnv},
		candidate{localField(local, func(l *Local) string { return l.Bin() }), srcLocal},
		candidate{proc.Bin, srcProcess},
		candidate{pathCandidate(detect), srcPath},
	)
	t.Sources["bin"] = source

	t.Home, source = firstSet(
		candidate{o.Home, srcFlag},
		candidate{os.Getenv("MIHOMO_HOME"), srcEnv},
		candidate{localField(local, func(l *Local) string { return l.Home() }), srcLocal},
		candidate{proc.Home, srcProcess},
	)
	t.Sources["home"] = source

	t.Config, source = firstSet(
		candidate{o.Config, srcFlag},
		candidate{os.Getenv("MIHOMO_STARTUP_CONFIG"), srcEnv},
		candidate{localField(local, func(l *Local) string { return l.ConfigFile() }), srcLocal},
		candidate{proc.Config, srcProcess},
	)
	t.Sources["config"] = source

	if t.Home == "" && t.Config != "" {
		t.Home = filepath.Dir(t.Config)
		t.Sources["home"] = srcDerived
	}
	if t.Config == "" && t.Home != "" {
		t.Config = filepath.Join(t.Home, "config.yaml")
		t.Sources["config"] = srcDerived
	}

	if t.Bin == "" {
		return nil, fmt.Errorf("未找到 mihomo 可执行文件：请在 local.yaml 设置 x-mihomoctl.bin，或加 --bin <path>（探测失败时不做任何改动）")
	}
	if t.Home == "" {
		return nil, fmt.Errorf("未确定 mihomo 工作目录：请在 local.yaml 设置 x-mihomoctl.home，或加 --home <dir>（探测失败时不做任何改动）")
	}

	t.Warnings = append(t.Warnings, targetWarnings(local, proc, t)...)

	version, err := binVersion(t.Bin)
	if err != nil {
		return nil, fmt.Errorf("%s 无法执行: %w", t.Bin, err)
	}
	t.Version = version
	if proc.Bin != "" && proc.Version != "" && version != "" && proc.Version != version {
		t.Warnings = append(t.Warnings, fmt.Sprintf("运行中的 mihomo 版本为 %s，而 %s 为 %s；校验结果可能与实际行为不一致", proc.Version, t.Bin, version))
	}
	return t, nil
}

func localField(l *Local, get func(*Local) string) string {
	if l == nil {
		return ""
	}
	return get(l)
}

// targetWarnings 提示 local 配置与运行中进程不一致的情况。
func targetWarnings(local *Local, proc processInfo, t *Target) []string {
	var warns []string
	if proc.Bin == "" {
		warns = append(warns, "未检测到运行中的 mihomo：本次只写入配置与启动配置文件，重启后是否生效取决于你的启动命令")
	}
	if proc.Home != "" && local != nil {
		if h := local.Home(); h != "" && filepath.Clean(h) != filepath.Clean(proc.Home) {
			warns = append(warns, fmt.Sprintf("运行中的 mihomo 使用 %s，与 local 配置的 %s 不同：本次 reload 只影响运行中的实例", proc.Home, h))
		}
	}
	if proc.Config != "" && filepath.Clean(proc.Config) != filepath.Clean(t.Config) {
		warns = append(warns, fmt.Sprintf("运行中的 mihomo 启动命令使用 -f %s，与将接管的 %s 不同：请确认启动命令是否应改为 %s", proc.Config, t.Config, t.Config))
	}
	return warns
}

// binVersion 用 `mihomo -v` 做可执行性检查并取版本号（不加载 geo，开销很小）。
func binVersion(bin string) (string, error) {
	out, err := exec.Command(bin, "-v").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return "", nil
	}
	fields := strings.Fields(lines[0])
	if len(fields) >= 3 {
		return fields[2], nil
	}
	return strings.TrimSpace(lines[0]), nil
}

func pathCandidate(detect bool) string {
	if !detect {
		return ""
	}
	return lookPathMihomo()
}

// lookPathMihomo 在 PATH 与常见安装位置里找 mihomo。
func lookPathMihomo() string {
	if p, err := exec.LookPath("mihomo"); err == nil {
		return p
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{`C:\Program Files\mihomo\mihomo.exe`}
	} else {
		candidates = []string{"/usr/local/bin/mihomo", "/usr/bin/mihomo", "/opt/mihomo/mihomo"}
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".mihomo", "mihomo"))
		}
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// processInfo 是从运行中的 mihomo 探测出的启动方式。
type processInfo struct {
	Bin     string
	Home    string
	Config  string
	Version string
}

// detectProcess 从 /proc 读取运行中 mihomo 的启动参数；其他平台返回空。
func detectProcess() processInfo {
	var info processInfo
	if runtime.GOOS != "linux" {
		return info
	}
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
		base := filepath.Base(args[0])
		if !strings.Contains(base, "mihomo") || strings.Contains(base, "mihomoctl") {
			continue
		}

		info.Bin = args[0]
		if exe, err := os.Readlink(filepath.Join(filepath.Dir(f), "exe")); err == nil {
			info.Bin = exe
		}
		for i := 1; i < len(args); i++ {
			switch {
			case args[i] == "-f" && i+1 < len(args):
				i++
				info.Config = args[i]
			case strings.HasPrefix(args[i], "-f="):
				info.Config = strings.TrimPrefix(args[i], "-f=")
			case args[i] == "-d" && i+1 < len(args):
				i++
				info.Home = args[i]
			case strings.HasPrefix(args[i], "-d="):
				info.Home = strings.TrimPrefix(args[i], "-d=")
			}
		}
		info.Home = absFromProc(f, info.Home)
		info.Config = absFromProc(f, info.Config)
		return info
	}
	return info
}

// absFromProc 把相对路径按进程 cwd 还原为绝对路径。
func absFromProc(cmdlineFile, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	if cwd, err := os.Readlink(filepath.Join(filepath.Dir(cmdlineFile), "cwd")); err == nil {
		return filepath.Join(cwd, p)
	}
	return p
}
