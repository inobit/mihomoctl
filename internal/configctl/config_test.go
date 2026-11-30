package configctl

import (
	"os"
	"testing"
)

func TestInitLoadAndSet(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	if err := Init(false); err != nil {
		t.Fatal(err)
	}
	if err := Init(false); err == nil {
		t.Fatal("重复 init 应报错")
	}

	l, err := LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	if !l.Exists {
		t.Fatal("local.yaml 应存在")
	}
	if len(l.Secret()) != 64 {
		t.Fatalf("secret 长度异常: %d", len(l.Secret()))
	}
	if l.Remote() != "" {
		t.Fatalf("remote 初始应为空: %q", l.Remote())
	}
	if l.Server() == "" {
		t.Fatal("server 初始不应为空")
	}

	if err := l.SetRemote("https://example.invalid/sub"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetServer("127.0.0.1:9091"); err != nil {
		t.Fatal(err)
	}

	again, err := LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	if again.Remote() != "https://example.invalid/sub" || again.Server() != "127.0.0.1:9091" {
		t.Fatalf("写回失败: remote=%q server=%q", again.Remote(), again.Server())
	}

	info, err := os.Stat(LocalPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("local.yaml 权限应为 0600，实际 %v", info.Mode().Perm())
	}
}

func TestLoadLocalMissing(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	l, err := LoadLocal()
	if err != nil {
		t.Fatal(err)
	}
	if l == nil || l.Exists {
		t.Fatal("缺失时不应自动 init")
	}
}
