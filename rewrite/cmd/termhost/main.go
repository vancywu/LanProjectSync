package main

import (
	"flag"
	"fmt"
	"os"

	"lanprojectsync/internal/terminal"
)

func main() {
	serveStdin := flag.Bool("serve-stdin", false, "从标准输入读取配置并托管单个终端会话")
	flag.Parse()
	if !*serveStdin {
		fmt.Fprintln(os.Stderr, "请通过 GeneralStore 启动终端宿主")
		os.Exit(2)
	}
	if err := terminal.RunHostFromStdin(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
