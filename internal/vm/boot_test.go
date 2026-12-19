//go:build integration

package vm

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 四个 hart 从只读安装盘引导。到达 GRUB 菜单后进入命令行并关机。
func TestInstallMenu(t *testing.T) {
	t.Chdir("../..")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	exe := filepath.Join(dir, "rv.exe")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("编译失败 %v\n%s", err, out)
	}
	cfg := `{"cores":2,"threads_per_core":2,"memory_mib":2048,"disks":[{"file":"system.img","size_gib":16}]}`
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
	for _, want := range []string{"OpenSBI", "HART Count         : 4", "U-Boot", "Scanning virtio 0:1", "Welcome to GRUB!", "grub>"} {
		if !bytes.Contains(log.Bytes(), []byte(want)) {
			t.Fatalf("缺少 %q\n%s", want, log.Bytes())
		}
	}
}
