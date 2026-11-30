package configctl

import (
	"os"
	"strings"
	"testing"
)

func TestApplyWithoutSources(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MIHOMO_REMOTE", "")
	t.Setenv("MIHOMO_STARTUP_CONFIG", RuntimePath())

	_, err := Apply(ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "既没有 local.yaml 也没有 remote") {
		t.Fatalf("期望无来源错误，实际: %v", err)
	}
}

func TestApplyRequiresManagedStartupConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MIHOMO_STARTUP_CONFIG", "/tmp/not-runtime.yaml")

	_, err := Apply(ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "启动配置未由 mihomoctl 管理") {
		t.Fatalf("期望启动配置检查报错，实际: %v", err)
	}
}

func TestValidateWithMihomoBinary(t *testing.T) {
	if _, err := os.Stat("/usr/local/bin/mihomo"); err != nil {
		t.Skip("本机没有 mihomo，跳过权威校验测试")
	}

	good := []byte("external-controller: 127.0.0.1:9090\nsecret: test\nmixed-port: 7890\n")
	if err := Validate(good); err != nil {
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
	if err := Validate(bad); err == nil {
		t.Fatal("重复节点名应校验失败")
	}
}
