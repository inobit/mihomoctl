package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func init() {
	// 根命令的 -h 给出完整命令树；子命令仍用 cobra 默认帮助。
	defaultHelp := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		if c == rootCmd {
			printFullHelp(c)
			return
		}
		defaultHelp(c, args)
	})
}

// printFullHelp 列出所有命令（含嵌套子命令）及其参数与说明。
func printFullHelp(root *cobra.Command) {
	fmt.Println(root.Long)
	fmt.Println()
	fmt.Println("用法:")
	fmt.Println("  mihomoctl [命令] [参数]")
	fmt.Println("  mihomoctl                          显示 Mihomo 运行状态（无参数时）")
	fmt.Println()
	fmt.Println("全局参数:")
	printFlagUsages(root.Flags(), 2)
	fmt.Println()
	fmt.Println("命令:")
	printCommandTree(root, "")
}

func printCommandTree(parent *cobra.Command, prefix string) {
	for _, sub := range parent.Commands() {
		if sub.Hidden {
			continue
		}
		use := sub.Use
		if prefix != "" {
			use = prefix + " " + use
		}
		path := "mihomoctl " + use
		fmt.Printf("  %-46s %s\n", path, sub.Short)

		if flags := sub.LocalNonPersistentFlags(); flags.HasFlags() {
			printFlagUsages(flags, 6)
		}
		printCommandTree(sub, use)
	}
}

func printFlagUsages(flags interface{ FlagUsages() string }, indent int) {
	pad := strings.Repeat(" ", indent)
	text := strings.TrimRight(flags.FlagUsages(), "\n")
	if text == "" {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		fmt.Println(pad + line)
	}
}
