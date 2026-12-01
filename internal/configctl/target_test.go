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

	writeLocal(t, "x-mihomoctl:\n  bin: "+bin+"\n  home: "+home+"\n")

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

// 探测失败（无 bin 或无 home）时必须直接报错，什么都不做。
func TestResolveTargetFailsWithoutBinOrHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MIHOMO_BINARY", "")
	t.Setenv("MIHOMO_HOME", "")
	t.Setenv("MIHOMO_STARTUP_CONFIG", "")
	t.Setenv("MIHOMOCTL_NO_PROBE", "1")

	if _, err := ResolveTarget(Overrides{Home: t.TempDir()}); err == nil {
		t.Fatal("缺少 bin 时应报错")
	}
	if _, err := ResolveTarget(Overrides{Bin: "/bin/true"}); err == nil {
		t.Fatal("缺少 home 时应报错")
	}
}

func TestResolveTargetUnusableBin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	bad := filepath.Join(t.TempDir(), "not-exec")
	if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveTarget(Overrides{Bin: bad, Home: t.TempDir()}); err == nil {
		t.Fatal("不可执行的 bin 应报错")
	}
}

// local 与运行中进程不一致时要给出告警，而不是静默接管别的文件。
func TestTargetWarningsDetectMismatch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	writeLocal(t, "x-mihomoctl:\n  bin: /bin/true\n  home: "+home+"\n")

	proc := processInfo{Bin: "/opt/mihomo/mihomo", Home: "/etc/mihomo", Config: "/data/custom.yaml"}
	local, err := LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	tgt := &Target{Bin: "/bin/true", Home: home, Config: filepath.Join(home, "config.yaml")}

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

// 未检测到运行中进程时提示“重启是否生效取决于启动命令”。
func TestTargetWarningsNoProcess(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeLocal(t, "x-mihomoctl:\n  bin: /bin/true\n  home: "+t.TempDir()+"\n")
	tgt := &Target{Bin: "/bin/true", Home: t.TempDir(), Config: "/tmp/x/config.yaml"}
	warns := targetWarnings(nil, processInfo{}, tgt)
	if len(warns) == 0 || !strings.Contains(warns[0], "未检测到运行中的 mihomo") {
		t.Fatalf("缺少未运行提示: %v", warns)
	}
}
