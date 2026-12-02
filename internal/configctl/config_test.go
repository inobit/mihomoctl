package configctl

import (
	"fmt"
	"os"
	"os/user"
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

// sudo 提权时回退到发起命令用户的目录；--root 反向。
func TestConfigDirSudoFallback(t *testing.T) {
	origEuid, origLookup := geteuid, lookupUID
	t.Cleanup(func() { geteuid, lookupUID = origEuid, origLookup })
	t.Cleanup(func() { overrideDir = ""; rootMode = false })

	t.Setenv("MIHOMOCTL_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SUDO_USER", "alice")
	overrideDir, rootMode = "", false

	geteuid = func() int { return 0 }
	lookupUID = func(name string) (*user.User, error) {
		if name != "alice" {
			return nil, fmt.Errorf("unknown user %s", name)
		}
		return &user.User{Username: "alice", HomeDir: "/home/alice"}, nil
	}

	if got, want := ConfigDir(), "/home/alice/.config/mihomoctl"; got != want {
		t.Fatalf("ConfigDir() = %q, want %q", got, want)
	}

	// --root：真的用 root 自己的目录
	SetRootMode(true)
	t.Setenv("HOME", "/root")
	if got := ConfigDir(); got != "/root/.config/mihomoctl" {
		t.Fatalf("--root 应使用 root 目录，实际 %q", got)
	}
	SetRootMode(false)
}

// 显式目录优先于 sudo 回退。
func TestConfigDirExplicitWins(t *testing.T) {
	origEuid := geteuid
	t.Cleanup(func() { geteuid = origEuid; overrideDir = "" })
	geteuid = func() int { return 0 }
	t.Setenv("SUDO_USER", "alice")

	SetConfigDir("/opt/mihomoctl")
	if got := ConfigDir(); got != "/opt/mihomoctl" {
		t.Fatalf("--config-dir 应优先，实际 %q", got)
	}

	overrideDir = ""
	t.Setenv("MIHOMOCTL_CONFIG_DIR", "/srv/mihomoctl")
	if got := ConfigDir(); got != "/srv/mihomoctl" {
		t.Fatalf("环境变量应生效，实际 %q", got)
	}
}
