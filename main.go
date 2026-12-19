package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/lwy183178053/RISCV_Emulator/internal/vm"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "用法：go run . [虚拟机目录 [安装镜像]]")
		fmt.Fprintln(os.Stderr, "默认虚拟机目录为 vms/ubuntu。安装时只读接入镜像，并新建系统盘。")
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
	if err := vm.Boot(dir, flag.Arg(1)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
