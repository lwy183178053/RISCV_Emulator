package main

import (
	"strings"
	"testing"
)

func TestUbuntuConfig(t *testing.T) {
	// 默认走只读磁盘。只有 -rw 或 -systemd 才能开启写入。
	for _, tc := range []struct {
		rw, systemd bool
		want        string
	}{
		{false, false, "root=/dev/vda ro init=/usr/local/sbin/rv-shell"},
		{true, false, "root=/dev/vda rw init=/usr/local/sbin/rv-shell"},
		{false, true, "root=/dev/vda rw nompath cloud-init=disabled systemd.unit=multi-user.target"},
	} {
		cfg := bootConfig{writable: tc.rw}
		cfg.ubuntu(tc.systemd)
		if cfg.disk != "images/ubuntu.img" || cfg.kernel != "images/ubuntu-Image" ||
			cfg.writable != (tc.rw || tc.systemd) || !strings.Contains(cfg.args, tc.want) {
			t.Errorf("Ubuntu 启动参数有误 %+v", cfg)
		}
	}

	// 客户机请求 rw 不能绕过宿主机的只读保护。
	cfg := bootConfig{disk: "lab.img", args: "console=ttyS0 root=/dev/vda rw"}
	cfg.ubuntu(false)
	if cfg.writable || cfg.disk != "lab.img" || cfg.args != "console=ttyS0 root=/dev/vda rw" {
		t.Fatalf("自定义磁盘、内核参数或权限被覆盖 %+v", cfg)
	}
}
