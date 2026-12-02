//go:build windows

package configctl

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// windowsServiceStartup 从服务注册表读取启动命令（无需管理员权限）。
//
// WinSW 封装的服务，注册表 ImagePath 指向 wrapper（如 MihomoProxy.exe），
// 真正的启动参数在 wrapper 同目录的 <name>.xml 里；直接把 mihomo 注册成服务时
// ImagePath 里就带参数。两种情况都解析 -d / -f。
func windowsServiceStartup() processInfo {
	const servicesPath = `SYSTEM\CurrentControlSet\Services`
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, servicesPath,
		registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
	if err != nil {
		return processInfo{}
	}
	defer root.Close()

	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return processInfo{}
	}
	for _, name := range names {
		key, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		imagePath, _, err := key.GetStringValue("ImagePath")
		key.Close()
		if err != nil || imagePath == "" {
			continue
		}
		if !strings.Contains(strings.ToLower(imagePath), "mihomo") {
			continue
		}
		debugf("服务 %s ImagePath: %s", name, imagePath)
		if info := parseServiceImagePath(imagePath); info.Home != "" || info.Config != "" {
			info.Found = true
			return info
		}
	}
	return processInfo{}
}

// parseServiceImagePath 处理两种注册表写法：带参数的 mihomo 命令行，或 WinSW wrapper。
func parseServiceImagePath(imagePath string) processInfo {
	args := splitCommandLine(strings.TrimSpace(imagePath))
	if len(args) == 0 {
		return processInfo{}
	}
	if strings.Contains(strings.ToLower(filepath.Base(args[0])), "mihomo") {
		return parseMihomoArgs(args[0], args)
	}

	// WinSW wrapper：同目录下的 XML 记录了真实启动命令
	dir := filepath.Dir(args[0])
	entries, err := os.ReadDir(dir)
	if err != nil {
		return processInfo{}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".xml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		info := parseWinSWConfig(data, dir)
		if info.Home != "" || info.Config != "" {
			info.Found = true
			return info
		}
	}
	return processInfo{}
}
