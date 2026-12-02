package configctl

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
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
	// MIHOMOCTL_NO_PROBE=1 关闭进程探测（仍会回退到 PATH 查找校验器）。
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
		candidate{lookPathMihomo(detect), srcPath},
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

	if t.Home == "" {
		return nil, fmt.Errorf("未确定 mihomo 工作目录：请在 local.yaml 设置 x-mihomoctl.home，或加 --home <dir>（探测失败时不做任何改动）")
	}

	t.Warnings = append(t.Warnings, targetWarnings(local, proc, t)...)

	if t.Bin != "" {
		version, err := binVersion(t.Bin)
		if err != nil {
			t.Warnings = append(t.Warnings, fmt.Sprintf("mihomo 可执行文件不可用（%s: %v），将跳过校验", t.Bin, err))
			t.Bin = ""
			t.Sources["bin"] = "none"
		} else {
			t.Version = version
		}
	}
	if t.Bin == "" {
		t.Warnings = append(t.Warnings, "未找到可用于校验的 mihomo（x-mihomoctl.mihomo.bin / 运行中进程 / PATH 均未命中），将跳过 mihomo -t 校验")
	}
	if proc.Bin != "" && proc.Version != "" && t.Version != "" && proc.Version != t.Version {
		t.Warnings = append(t.Warnings, fmt.Sprintf("运行中的 mihomo 版本为 %s，而校验用的 %s 为 %s；校验结果可能与实际行为不一致", proc.Version, t.Bin, t.Version))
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

	// home/config 是否由用户显式声明（命令行 / 环境变量 / local.yaml）。
	// 用户指定了就以用户为准，不再提示“无法确认”。
	declared := func(key string) bool {
		switch t.Sources[key] {
		case srcFlag, srcEnv, srcLocal:
			return true
		}
		return false
	}
	userSpecified := declared("home") || declared("config")

	if !userSpecified {
		switch {
		case !proc.Found:
			warns = append(warns, fmt.Sprintf(
				"未能探测到运行中的 mihomo，%s 是推导出来的路径；本次通过 API 让运行中的实例生效，重启后是否使用该文件取决于启动命令（排查可设 MIHOMOCTL_DEBUG=1）",
				t.Config))
		case proc.Home == "" && proc.Config == "":
			warns = append(warns, fmt.Sprintf(
				"检测到 mihomo 进程/服务但读不到启动参数（SYSTEM 服务需要管理员权限），%s 是推导出来的路径；本次通过 API 让运行中的实例生效，重启后是否生效取决于启动命令",
				t.Config))
		}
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

// lookPathMihomo 在 PATH（始终查）与常见安装位置（仅探测开启时）找 mihomo。
func lookPathMihomo(detect bool) string {
	if p, err := exec.LookPath("mihomo"); err == nil {
		return p
	}
	if !detect {
		return ""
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
	Found   bool // 找到了 mihomo 进程/服务，但可能读不到启动参数
}

var (
	procOnce  sync.Once
	procCache processInfo
)

// detectProcess 读取运行中 mihomo 的启动参数（结果在进程内缓存，
// Windows 上每次探测都要起一次 PowerShell，避免重复开销）。
func detectProcess() processInfo {
	procOnce.Do(func() { procCache = detectProcessPlatform() })
	return procCache
}

// detectProcessPlatform 按平台探测；Linux 走 /proc，Windows 走 WMI。
func detectProcessPlatform() processInfo {
	switch runtime.GOOS {
	case "linux":
		return detectProcessLinux()
	case "windows":
		return detectProcessWindows()
	}
	return processInfo{}
}

func detectProcessLinux() processInfo {
	var info processInfo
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
		info.Found = true
		return info
	}
	return info
}

// ---- Windows 进程探测 ----

// detectProcessWindows 通过 WMI 读取 mihomo 的 ExecutablePath 与 CommandLine。
// WinSW 启动前会把 %BASE% 展开，因此拿到的就是真实参数。
func detectProcessWindows() processInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ps := "Get-CimInstance Win32_Process -Filter \"name='mihomo.exe'\" | " +
		"Select-Object ExecutablePath,CommandLine | ConvertTo-Json -Compress"
	var wmi processInfo
	if out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Output(); err == nil {
		debugf("Win32_Process 输出: %s", strings.TrimSpace(string(out)))
		wmi = parseProcessJSON(out)
	} else {
		debugf("PowerShell 查询失败: %v", err)
		if out, err := exec.CommandContext(ctx, "wmic", "process", "where", "name='mihomo.exe'",
			"get", "ExecutablePath,CommandLine", "/format:list").Output(); err == nil {
			// PowerShell 不可用（被策略禁用/不存在）时回退 wmic
			debugf("wmic 输出: %s", strings.TrimSpace(string(out)))
			wmi = parseWMICList(out)
		} else {
			debugf("wmic 查询失败: %v", err)
		}
	}
	if wmi.Home != "" || wmi.Config != "" {
		wmi.Found = true
		return wmi
	}

	// SYSTEM 服务的命令行需要管理员权限才能读取，改读服务注册表里的启动命令
	// （WinSW wrapper 的参数在其 XML 里），这条路径不需要提权。
	if svc := windowsServiceStartup(); svc.Home != "" || svc.Config != "" {
		return svc
	}
	if wmi.Found {
		return wmi
	}
	return processInfo{}
}

type windowsProcess struct {
	ExecutablePath string `json:"ExecutablePath"`
	CommandLine    string `json:"CommandLine"`
}

// parseProcessJSON 解析 ConvertTo-Json 输出（单对象或数组）。
func parseProcessJSON(out []byte) processInfo {
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return processInfo{}
	}
	var list []windowsProcess
	if out[0] == '[' {
		if err := json.Unmarshal(out, &list); err != nil {
			return processInfo{}
		}
	} else {
		var one windowsProcess
		if err := json.Unmarshal(out, &one); err != nil {
			return processInfo{}
		}
		list = []windowsProcess{one}
	}
	return pickWindowsProcess(list)
}

// parseWMICList 解析 wmic /format:list 输出（Key=Value 行）。
func parseWMICList(out []byte) processInfo {
	var list []windowsProcess
	var cur windowsProcess
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			if cur.ExecutablePath != "" || cur.CommandLine != "" {
				list = append(list, cur)
				cur = windowsProcess{}
			}
			continue
		}
		switch strings.TrimSpace(key) {
		case "CommandLine":
			cur.CommandLine = strings.TrimSpace(value)
		case "ExecutablePath":
			cur.ExecutablePath = strings.TrimSpace(value)
		}
	}
	if cur.ExecutablePath != "" || cur.CommandLine != "" {
		list = append(list, cur)
	}
	return pickWindowsProcess(list)
}

// pickWindowsProcess 在多个同名进程里挑出带 -d/-f 参数的那个
// （Scoop shim 会额外产生一层 shim 进程）。
func pickWindowsProcess(list []windowsProcess) processInfo {
	if len(list) == 0 {
		return processInfo{}
	}
	var fallback *windowsProcess
	for i := range list {
		args := splitCommandLine(list[i].CommandLine)
		if hasFlag(args, "-d") || hasFlag(args, "-f") {
			info := parseMihomoArgs(list[i].ExecutablePath, args)
			info.Found = true
			return info
		}
		if fallback == nil {
			fallback = &list[i]
		}
	}
	if fallback != nil {
		info := parseMihomoArgs(fallback.ExecutablePath, splitCommandLine(fallback.CommandLine))
		info.Found = true
		return info
	}
	return processInfo{Found: true}
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

// splitCommandLine 按 Windows 规则切分命令行（支持双引号）。
func splitCommandLine(s string) []string {
	var args []string
	var cur strings.Builder
	inQuote := false
	started := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			started = true
		case r == ' ' && !inQuote:
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, cur.String())
	}
	return args
}

// parseMihomoArgs 从命令行解析 -d / -f。
func parseMihomoArgs(exePath string, args []string) processInfo {
	info := processInfo{}
	if len(args) > 0 && args[0] != "" {
		info.Bin = args[0]
	}
	if exePath != "" {
		info.Bin = exePath
	}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-d" && i+1 < len(args):
			i++
			info.Home = args[i]
		case strings.HasPrefix(args[i], "-d="):
			info.Home = strings.TrimPrefix(args[i], "-d=")
		case args[i] == "-f" && i+1 < len(args):
			i++
			info.Config = args[i]
		case strings.HasPrefix(args[i], "-f="):
			info.Config = strings.TrimPrefix(args[i], "-f=")
		}
	}
	return info
}

// debugf 在 MIHOMOCTL_DEBUG=1 时输出探测细节，便于排查 Windows 服务场景。
func debugf(format string, args ...any) {
	if os.Getenv("MIHOMOCTL_DEBUG") == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "DEBUG: "+format+"\n", args...)
}

// winswConfig 对应 WinSW 3 的服务 XML（只取用到的字段）。
type winswConfig struct {
	Executable       string `xml:"executable"`
	Arguments        string `xml:"arguments"`
	WorkingDirectory string `xml:"workingdirectory"`
}

// parseWinSWConfig 从 WinSW XML 中解析真实启动命令。
// %BASE% 由 WinSW 定义为 wrapper 所在目录，其它 %VAR% 按系统环境变量展开。
func parseWinSWConfig(data []byte, baseDir string) processInfo {
	var cfg winswConfig
	if err := xml.Unmarshal(data, &cfg); err != nil {
		return processInfo{}
	}
	if cfg.Executable == "" || !strings.Contains(strings.ToLower(cfg.Executable), "mihomo") {
		return processInfo{}
	}
	exe := expandPercent(cfg.Executable, baseDir)
	args := splitCommandLine(expandPercent(cfg.Arguments, baseDir))
	info := parseMihomoArgs(exe, append([]string{exe}, args...))
	return info
}

// expandPercent 展开 %BASE% 与其它 %VAR%（WinSW/Windows 风格）。
func expandPercent(s, base string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		end := strings.IndexByte(s[i+1:], '%')
		if end < 0 {
			b.WriteByte(s[i])
			continue
		}
		name := s[i+1 : i+1+end]
		switch {
		case strings.EqualFold(name, "BASE"):
			b.WriteString(base)
		default:
			if v := os.Getenv(name); v != "" {
				b.WriteString(v)
			} else {
				b.WriteString("%" + name + "%")
			}
		}
		i += end + 1
	}
	return b.String()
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
