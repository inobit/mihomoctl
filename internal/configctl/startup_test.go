package configctl

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSamePathFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "runtime.yaml")
	link := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if !samePath(link, target) {
		t.Fatal("软链应视为同一路径")
	}
	if samePath(link, filepath.Join(dir, "other.yaml")) {
		t.Fatal("不同路径不应视为同一文件")
	}
}

func TestSamePathBrokenSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "runtime.yaml")
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	// 目标尚未创建时也应能按链接指向判断。
	if !samePath(link, target) {
		t.Fatal("断链也应解析到目标路径")
	}
}
