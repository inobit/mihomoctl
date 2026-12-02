//go:build !windows

package configctl

// windowsServiceStartup 仅 Windows 实现，其它平台返回空。
func windowsServiceStartup() processInfo { return processInfo{} }
