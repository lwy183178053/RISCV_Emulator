//go:build integration

package vm

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 四个 hart 从只读安装盘引导。到达 GRUB 菜单后进入命令行并关机。
func TestInstallMenu(t *testing.T) {
	t.Chdir("../..")
	// 启用竞态检测时子进程也会受插桩开销影响。
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	dir := t.TempDir()
	exe := filepath.Join(dir, "rv.exe")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("编译失败 %v\n%s", err, out)
	}
	link, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	cfg := fmt.Sprintf(`{"cores":2,"threads_per_core":2,"memory_mib":2048,
		"network":{"mac":"02:52:56:64:00:11","router_port":%d},
		"disks":[{"file":"system.img","size_gib":16}]}`, link.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, dir, "images/jammy-live-server-riscv64.raw")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// 验证虚拟网线确实接到了配置中的端口，无需占用真实路由器。
	link.SetDeadline(time.Now().Add(15 * time.Second))
	conn, err := link.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var log bytes.Buffer
	reader := bufio.NewReader(out)
	for {
		b, err := reader.ReadByte()
		if err != nil {
			break
		}
		log.WriteByte(b)
		if bytes.HasSuffix(log.Bytes(), []byte("Try or Install Ubuntu Server")) {
			_, err = io.WriteString(in, "chalt\r")
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	in.Close()
	if _, err = log.ReadFrom(reader); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, log.Bytes())
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Fatal("关机时网卡未正常断开", err)
	}
	for _, want := range []string{"OpenSBI", "HART Count         : 4", "U-Boot", "virtio-net", "Scanning virtio 0:1", "Welcome to GRUB!", "grub>"} {
		if !bytes.Contains(log.Bytes(), []byte(want)) {
			t.Fatalf("缺少 %q\n%s", want, log.Bytes())
		}
	}
}
