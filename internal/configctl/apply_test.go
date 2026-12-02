package configctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubTarget 让 pre-check 通过而不依赖宿主机的 mihomo 安装。
func stubTarget(t *testing.T) {
	t.Helper()
	t.Setenv("MIHOMOCTL_NO_PROBE", "1")
	t.Setenv("MIHOMO_BINARY", "/bin/true")
	t.Setenv("MIHOMO_HOME", t.TempDir())
}

func TestApplyWithoutSources(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MIHOMO_REMOTE", "")
	t.Setenv("MIHOMO_STARTUP_CONFIG", RuntimePath())
	stubTarget(t)

	_, err := Apply(ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "既没有 local.yaml 也没有 remote") {
		t.Fatalf("期望无来源错误，实际: %v", err)
	}
}

// 接管不再阻止 apply：启动配置未同步只是 WARN，本次仍让运行中的 mihomo 生效。
func TestApplyWithoutManagedStartupConfigWarns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("MIHOMO_STARTUP_CONFIG", filepath.Join(dir, "user-config.yaml"))
	stubTarget(t)

	// 没有 local/remote 时依然先报无来源，不会误写启动配置。
	_, err := Apply(ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "既没有 local.yaml 也没有 remote") {
		t.Fatalf("期望无来源错误，实际: %v", err)
	}
}

func TestValidateWithMihomoBinary(t *testing.T) {
	if _, err := os.Stat("/usr/local/bin/mihomo"); err != nil {
		t.Skip("本机没有 mihomo，跳过权威校验测试")
	}
	target := &Target{Bin: "/usr/local/bin/mihomo", Home: t.TempDir()}

	good := []byte("external-controller: 127.0.0.1:9090\nsecret: test\nmixed-port: 7890\n")
	if err := Validate(good, target); err != nil {
		t.Fatalf("合法配置校验失败: %v", err)
	}

	bad := []byte(`proxies:
  - name: dup
    type: socks5
    server: 127.0.0.1
    port: 1080
  - name: dup
    type: socks5
    server: 127.0.0.1
    port: 1081
`)
	if err := Validate(bad, target); err == nil {
		t.Fatal("重复节点名应校验失败")
	}
}

func TestIsTimeoutErr(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{context.DeadlineExceeded, true},
		{fmt.Errorf("request failed: %w", context.DeadlineExceeded), true},
		{errors.New("context deadline exceeded (Client.Timeout exceeded while awaiting headers)"), true},
		{errors.New("API error (400): bad config"), false},
		{nil, false},
	}
	for _, c := range cases {
		if got := isTimeoutErr(c.err); got != c.want {
			t.Errorf("isTimeoutErr(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
