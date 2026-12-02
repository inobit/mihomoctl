package configctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLocal(t *testing.T, body string) {
	t.Helper()
	if err := writeFileAtomic(LocalPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// local 优先级高于探测：flag > env > local > 默认推导。
func TestResolveTargetPriority(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	bin := "/bin/true" // 能执行 -v 即可

	writeLocal(t, "x-mihomoctl:\n  mihomo:\n    bin: "+bin+"\n    home: "+home+"\n")

	tgt, err := ResolveTarget(Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Bin != bin || tgt.Home != home {
		t.Fatalf("local 值未生效: %+v", tgt)
	}
	if tgt.Config != filepath.Join(home, "config.yaml") {
		t.Fatalf("未从 home 推导 config: %q", tgt.Config)
	}
	if tgt.Sources["config"] != srcDerived || tgt.Sources["bin"] != srcLocal {
		t.Fatalf("来源标记不正确: %+v", tgt.Sources)
	}

	// flag 覆盖 local
	other := t.TempDir()
	tgt, err = ResolveTarget(Overrides{Bin: "/bin/echo", Home: other})
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Bin != "/bin/echo" || tgt.Home != other || tgt.Sources["bin"] != srcFlag {
		t.Fatalf("flag 未覆盖: %+v", tgt)
	}
}

// 显式 -f 优先于 <home>/config.yaml。
func TestResolveTargetConfigFromFlag(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	custom := filepath.Join(t.TempDir(), "custom.yaml")

	tgt, err := ResolveTarget(Overrides{Bin: "/bin/true", Home: home, Config: custom})
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Config != custom || tgt.Sources["config"] != srcFlag {
		t.Fatalf("config 未使用 flag: %+v", tgt)
	}
}

// home 是硬需求；bin 缺失只是跳过校验（给 WARN，不报错）。
func TestResolveTargetHomeRequiredBinOptional(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MIHOMO_BINARY", "")
	t.Setenv("MIHOMO_HOME", "")
	t.Setenv("MIHOMO_STARTUP_CONFIG", "")
	t.Setenv("MIHOMOCTL_NO_PROBE", "1")
	t.Setenv("PATH", t.TempDir()) // 隔离 PATH，确保找不到校验器

	tgt, err := ResolveTarget(Overrides{Home: t.TempDir()})
	if err != nil {
		t.Fatalf("缺少 bin 不应报错: %v", err)
	}
	if tgt.Bin != "" {
		t.Fatalf("没有校验器时应留空: %q", tgt.Bin)
	}
	found := false
	for _, w := range tgt.Warnings {
		if strings.Contains(w, "跳过 mihomo -t 校验") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应提示跳过校验: %v", tgt.Warnings)
	}

	if _, err := ResolveTarget(Overrides{Bin: "/bin/true"}); err == nil {
		t.Fatal("缺少 home 时应报错")
	}
}

// bin 不可执行时降级为“无校验器”，而不是直接失败。
func TestResolveTargetUnusableBin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	bad := filepath.Join(t.TempDir(), "not-exec")
	if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tgt, err := ResolveTarget(Overrides{Bin: bad, Home: t.TempDir()})
	if err != nil {
		t.Fatalf("不可执行的 bin 不应让 pre-check 失败: %v", err)
	}
	if tgt.Bin != "" {
		t.Fatalf("不可执行的 bin 应被清空: %q", tgt.Bin)
	}
	if tgt.Sources["bin"] != "none" {
		t.Fatalf("来源应标记 none: %q", tgt.Sources["bin"])
	}
}

// local 与运行中进程不一致时要给出告警，而不是静默接管别的文件。
func TestTargetWarningsDetectMismatch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	writeLocal(t, "x-mihomoctl:\n  mihomo:\n    bin: /bin/true\n    home: "+home+"\n")

	proc := processInfo{Bin: "/opt/mihomo/mihomo", Home: "/etc/mihomo", Config: "/data/custom.yaml"}
	local, err := LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	tgt := &Target{Bin: "/bin/true", Home: home, Config: filepath.Join(home, "config.yaml")}

	proc.Found = true // 假设探测到了进程
	warns := targetWarnings(local, proc, tgt)
	if len(warns) < 2 {
		t.Fatalf("应提示 home 与 -f 不一致: %v", warns)
	}
	joined := ""
	for _, w := range warns {
		joined += w
	}
	for _, want := range []string{"/etc/mihomo", "/data/custom.yaml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("告警缺少 %q: %v", want, warns)
		}
	}
}

// 用户显式声明 home 时，即使探测不到进程也不再提示“无法确认”。
func TestTargetWarningsUserSpecified(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeLocal(t, "x-mihomoctl:\n  mihomo:\n    home: /srv/mihomo\n")
	tgt := &Target{
		Home:    "/srv/mihomo",
		Config:  "/srv/mihomo/config.yaml",
		Sources: map[string]string{"home": srcLocal, "config": srcDerived},
	}
	if warns := targetWarnings(nil, processInfo{}, tgt); len(warns) != 0 {
		t.Fatalf("用户已指定 home 时不应再告警: %v", warns)
	}
}

// 未指定且探测不到时才提示（路径是推导出来的）。
func TestTargetWarningsGuessedPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	tgt := &Target{
		Home:    "/home/u/.config/mihomo",
		Config:  "/home/u/.config/mihomo/config.yaml",
		Sources: map[string]string{"home": "home", "config": srcDerived},
	}
	warns := targetWarnings(nil, processInfo{}, tgt)
	if len(warns) == 0 || !strings.Contains(warns[0], "未能探测到运行中的 mihomo") {
		t.Fatalf("缺少“推导路径”提示: %v", warns)
	}
	if !strings.Contains(warns[0], tgt.Config) {
		t.Fatalf("提示应写明目标文件: %v", warns)
	}
}

func TestSplitCommandLine(t *testing.T) {
	got := splitCommandLine(`"D:\apps\Scoop\shims\mihomo.exe" -d "D:\My Services\mihomo" -f "D:\cfg\config.yaml"`)
	want := []string{`D:\apps\Scoop\shims\mihomo.exe`, "-d", `D:\My Services\mihomo`, "-f", `D:\cfg\config.yaml`}
	if len(got) != len(want) {
		t.Fatalf("参数个数 %d，期望 %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个参数 %q，期望 %q", i, got[i], want[i])
		}
	}
}

// WMI(JSON) 输出：优先带 -d 的进程（Scoop shim 会多一层）。
func TestParseProcessJSON(t *testing.T) {
	out := []byte(`[
	{"ExecutablePath":"D:\\apps\\Scoop\\shims\\mihomo.exe","CommandLine":"\"D:\\apps\\Scoop\\shims\\mihomo.exe\""},
	{"ExecutablePath":"D:\\apps\\Scoop\\apps\\mihomo\\current\\mihomo.exe","CommandLine":"\"D:\\apps\\Scoop\\apps\\mihomo\\current\\mihomo.exe\" -d \"D:\\Services\\Mihomo\""}
]`)
	info := parseProcessJSON(out)
	if info.Home != `D:\Services\Mihomo` {
		t.Fatalf("home 解析错误: %q", info.Home)
	}
	if info.Bin != `D:\apps\Scoop\apps\mihomo\current\mihomo.exe` {
		t.Fatalf("应选真实进程而非 shim: %q", info.Bin)
	}
	if info.Config != "" {
		t.Fatalf("没有 -f 时不应有 config: %q", info.Config)
	}
}

func TestParseProcessJSONSingleAndCustomFlags(t *testing.T) {
	out := []byte(`{"ExecutablePath":"C:\\mihomo\\mihomo.exe","CommandLine":"mihomo.exe -d=C:\\mh -f=C:\\mh\\custom.yaml"}`)
	info := parseProcessJSON(out)
	if info.Home != `C:\mh` || info.Config != `C:\mh\custom.yaml` {
		t.Fatalf("-d=/-f= 解析错误: %+v", info)
	}
}

func TestParseWMICList(t *testing.T) {
	out := []byte("CommandLine=\"D:\\mihomo.exe\" -d D:\\mh\r\r\nExecutablePath=D:\\mihomo.exe\r\r\n\r\n")
	info := parseWMICList(out)
	if info.Home != `D:\mh` || info.Bin != `D:\mihomo.exe` {
		t.Fatalf("wmic 解析错误: %+v", info)
	}
}

// WinSW 3 的 XML：arguments 里带 -d %BASE%，%BASE% 展开为 wrapper 目录。
func TestParseWinSWConfig(t *testing.T) {
	xmlData := []byte(`<service>
  <id>MihomoProxy</id>
  <executable>D:\apps\Scoop\shims\mihomo.exe</executable>
  <arguments>-d %BASE% -f %BASE%\custom.yaml</arguments>
  <workingdirectory>%BASE%</workingdirectory>
</service>`)
	base := `D:\services\MihomoProxy`
	info := parseWinSWConfig(xmlData, base)
	if info.Home != base {
		t.Fatalf("home = %q, want %q", info.Home, base)
	}
	if info.Config != base+`\custom.yaml` {
		t.Fatalf("config = %q", info.Config)
	}
	if info.Bin != `D:\apps\Scoop\shims\mihomo.exe` {
		t.Fatalf("bin = %q", info.Bin)
	}
}

func TestExpandPercent(t *testing.T) {
	if got := expandPercent(`-d %BASE%`, `C:\base`); got != `-d C:\base` {
		t.Fatalf("BASE 展开错误: %q", got)
	}
	// 未知变量原样保留
	if got := expandPercent(`%NOT_SET_XYZ%\x`, "b"); got != `%NOT_SET_XYZ%\x` {
		t.Fatalf("未知变量不应被替换: %q", got)
	}
}
