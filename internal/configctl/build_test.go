package configctl

import (
	"testing"
	"time"
)

// 时间窗内复用 runtime，不重复下载；-f（Refresh）时强制重新拉取。
func TestApplyReusesRuntimeWithinMaxAge(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("MIHOMO_STARTUP_CONFIG", RuntimePath())
	t.Setenv("MIHOMO_BINARY", "/bin/true") // 校验交给桩，专注测试拉取次数

	local := []byte("x-mihomoctl:\n  remote: \"\"\nexternal-controller: 127.0.0.1:9090\nsecret: s\nmixed-port: 7890\n")
	if err := writeFileAtomic(LocalPath(), local, 0o600); err != nil {
		t.Fatal(err)
	}

	// 复用判断只看 meta，不需要真实 API：先写入 runtime + meta 模拟上次构建。
	if err := writeFileAtomic(RuntimePath(), []byte("mixed-port: 7890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saveBuildMeta(buildMeta{BuiltAt: time.Now(), Source: "local", Remote: ""})

	meta, ok := reusableRuntime("", 10*time.Minute)
	if !ok {
		t.Fatal("时间窗内应可复用")
	}
	if meta.Source != "local" {
		t.Fatalf("来源应保留: %q", meta.Source)
	}
	if _, ok := reusableRuntime("", 0); ok {
		t.Fatal("max-age=0 时不应复用")
	}
	if _, ok := reusableRuntime("https://other.invalid/sub", 10*time.Minute); ok {
		t.Fatal("订阅地址变化时不应复用")
	}

	saveBuildMeta(buildMeta{BuiltAt: time.Now().Add(-time.Hour), Source: "local"})
	if _, ok := reusableRuntime("", 10*time.Minute); ok {
		t.Fatal("超出时间窗不应复用")
	}
}
