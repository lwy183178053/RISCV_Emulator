package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/lwy183178053/RISCV_Emulator/internal/vm"
)

func main() {
	auto := flag.Bool("autoinstall", false, "在新盘上自动安装 Ubuntu Server 22.04.5，默认镜像为 "+vm.DefaultMedia)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "用法：go run . [-autoinstall] [虚拟机目录 [安装镜像]]")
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
	if err := vm.Boot(dir, flag.Arg(1), *auto); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
