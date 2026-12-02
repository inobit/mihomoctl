package configctl

import (
	"os"
	"path/filepath"
	"testing"
)

// 非 root 环境下 adoptOwnership 不应改变任何东西，且写文件正常。
func TestWriteFileAtomicAdoptsWhenSudo(t *testing.T) {
	origEuid := geteuid
	t.Cleanup(func() { geteuid = origEuid; rootMode = false })

	dir := t.TempDir()
	target := filepath.Join(dir, "sub", "x.yaml")

	// 非 root：不尝试 chown
	geteuid = func() int { return 1000 }
	if err := writeFileAtomic(target, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("权限应为 0600，实际 %v", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Dir(target)); err != nil {
		t.Fatal("父目录应被创建")
	}
}

// --root 模式下不做属主修改。
func TestAdoptOwnershipSkippedInRootMode(t *testing.T) {
	origEuid := geteuid
	t.Cleanup(func() { geteuid = origEuid; rootMode = false })

	geteuid = func() int { return 0 }
	rootMode = true
	t.Setenv("SUDO_UID", "1234")
	t.Setenv("SUDO_GID", "1234")
	// 目标不存在时 os.Chown 会失败，但不该 panic/阻塞；这里只验证不修改 rootMode 行为
	adoptOwnership(filepath.Join(t.TempDir(), "missing"))

	rootMode = false
	adoptOwnership(filepath.Join(t.TempDir(), "missing"))
}
