package configctl

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// writeFileAtomic 在同目录写临时文件后 rename，避免读到半写入的配置。
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	created, err := mkdirAll(dir, 0o700)
	if err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".mihomoctl-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入 %s 失败: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}

	adoptOwnership(path)
	for i := len(created) - 1; i >= 0; i-- {
		adoptOwnership(created[i])
	}
	return nil
}

// mkdirAll 创建目录并返回本次新建的目录（由深到浅）。
func mkdirAll(dir string, mode os.FileMode) ([]string, error) {
	var created []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			break
		}
		created = append(created, p)
		if parent := filepath.Dir(p); parent == p {
			break
		}
	}
	if err := os.MkdirAll(dir, mode); err != nil {
		return nil, err
	}
	return created, nil
}

// adoptOwnership 在 sudo 下把新建文件的属主改回发起命令的用户，
// 避免后续以普通用户运行 mihomoctl 时读写不了自己的配置。
// --root 模式或非 sudo 环境不处理；Windows 上 Chown 不可用，忽略错误。
func adoptOwnership(path string) {
	if rootMode || geteuid() != 0 {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("SUDO_UID"))
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err != nil {
		return
	}
	_ = os.Chown(path, uid, gid)
}
