package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	steps := flag.Uint64("steps", 0, "最多执行的步数，默认不限")
	sbi := flag.Bool("sbi", false, "只运行 OpenSBI，进入 S 模式后停止")
	ubuntu := flag.Bool("ubuntu", false, "启动 Ubuntu 22.04.5，默认只读串口 Shell")
	systemd := flag.Bool("systemd", false, "搭配 -ubuntu，读写挂载磁盘并启动 systemd 和本地 root 控制台")
	var cfg bootConfig
	flag.StringVar(&cfg.kernel, "kernel", "", "自定义未压缩的 RISC-V Linux Image")
	flag.StringVar(&cfg.initrd, "initrd", "", "可选的 initramfs")
	flag.StringVar(&cfg.disk, "disk", "", "VirtIO 原始磁盘文件")
	flag.BoolVar(&cfg.writable, "rw", false, "允许写入磁盘镜像")
	flag.StringVar(&cfg.args, "append", "", "替换默认内核命令行")
	flag.Parse()
	if flag.NFlag() == 0 && flag.NArg() == 0 {
		flag.Usage()
		return
	}

	// 固件自检无需 Linux 参数。Ubuntu 预设会补齐默认内核和系统盘。
	invalid := flag.NArg() != 0 || *systemd && !*ubuntu || *ubuntu && cfg.kernel != ""
	if *ubuntu {
		cfg.ubuntu(*systemd)
	}
	if *sbi {
		invalid = invalid || cfg != (bootConfig{})
	} else {
		invalid = invalid || cfg.kernel == "" || cfg.writable && cfg.disk == ""
	}
	if invalid {
		flag.Usage()
		os.Exit(2)
	}
	if err := boot(cfg, *steps); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
