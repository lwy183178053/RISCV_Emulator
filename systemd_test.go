//go:build systemd

package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// 完整启动较慢，单独启用。所有写入只发生在临时副本中。
func TestSystemd(t *testing.T) {
	src, err := os.Open("images/ubuntu.img")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	disk, err := os.CreateTemp(t.TempDir(), "ubuntu-*.img")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(disk, src)
	closeErr := disk.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	output := runGuest(t, 50*time.Minute, "root@rv64:/# ",
		"systemctl is-system-running --wait; cat /proc/1/comm; systemctl is-active multi-user.target; "+
			"systemctl --no-pager --failed; echo rv64-persisted >/root/boot-test; poweroff",
		"-ubuntu", "-systemd", "-disk", disk.Name())
	for _, want := range []string{"\nrunning\n", "\nsystemd\n", "\nactive\n", "0 loaded units listed.", "reboot: Power down"} {
		if !strings.Contains(output, want) {
			t.Fatalf("缺少 %q\n%s", want, output)
		}
	}
	t.Log("systemd 正常运行，已关机。以只读方式重启并检查持久化。")
	output = runGuest(t, 5*time.Minute, "bash-5.1# ", "cat /root/boot-test; exit", "-ubuntu", "-disk", disk.Name())
	if !strings.Contains(output, "\nrv64-persisted\n") || !strings.Contains(output, "reboot: Power down") {
		t.Fatalf("重新启动后未读回文件或未正常关机\n%s", output)
	}
}
