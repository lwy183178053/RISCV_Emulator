package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/lwy183178053/RISCV_Emulator/internal/vm"
)

func main() {
	auto := flag.Bool("autoinstall", false, "在新盘上自动安装 Ubuntu Server 22.04.5，默认镜像为 "+vm.DefaultMedia)
	jit := flag.Bool("jit", false, "启用 amd64 即时编译，-jit=false 强制使用解释器")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "用法：go run . [-jit] [-autoinstall] [虚拟机目录 [安装镜像]]")
		fmt.Fprintln(os.Stderr, "默认目录为 vms/ubuntu。只传目录启动已有系统，另传镜像则手动安装。")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 2 {
		flag.Usage()
		os.Exit(2)
	}
	dir := "vms/ubuntu"
	if flag.NArg() > 0 {
		dir = flag.Arg(0)
	}
	var override *bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "jit" {
			override = jit
		}
	})
	if err := vm.Boot(dir, flag.Arg(1), *auto, override); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
