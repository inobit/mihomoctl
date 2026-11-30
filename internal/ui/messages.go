// Package ui 统一命令行提示前缀：INFO 为普通信息、WARN 为警告、ERROR 为错误，
// OK 用于成功结果。表格/配置正文等数据输出不经过这里。
// TTY 下仅给 header 上色；输出被重定向或设置 NO_COLOR 时保持纯文本。
package ui

import (
	"fmt"
	"os"

	"golang.org/x/term"
)

const (
	colorInfo  = "\x1b[36m" // cyan
	colorWarn  = "\x1b[33m" // yellow
	colorError = "\x1b[31m" // red
	colorOK    = "\x1b[32m" // green
	colorReset = "\x1b[0m"
)

func header(w *os.File, color, label string) string {
	if os.Getenv("NO_COLOR") != "" || !term.IsTerminal(int(w.Fd())) {
		return label
	}
	return color + label + colorReset
}

func Info(format string, args ...any) {
	fmt.Printf("%s %s\n", header(os.Stdout, colorInfo, "INFO:"), fmt.Sprintf(format, args...))
}

func Warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s %s\n", header(os.Stderr, colorWarn, "WARN:"), fmt.Sprintf(format, args...))
}

func Error(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s %s\n", header(os.Stderr, colorError, "ERROR:"), fmt.Sprintf(format, args...))
}

func OK(format string, args ...any) {
	fmt.Printf("%s %s\n", header(os.Stdout, colorOK, "✓"), fmt.Sprintf(format, args...))
}
