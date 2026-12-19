//go:build integration || systemd

package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 从真实命令行启动，等串口提示符出现后再输入命令。
func runGuest(t *testing.T, timeout time.Duration, prompt, commands string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	exe := filepath.Join(t.TempDir(), "rv.exe")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("编译失败 %v\n%s", err, out)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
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
		if bytes.HasSuffix(log.Bytes(), []byte(prompt)) {
			t.Logf("串口已就绪，执行 %s", commands)
			_, err = fmt.Fprint(in, commands+"\r")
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
		t.Fatalf("%v\n%s", err, log.String())
	}
	// 串口通常用 CRLF 换行。Bash 关闭粘贴模式后还会单独用 CR 回到行首。
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(log.String())
}

func TestUbuntu(t *testing.T) {
	output := runGuest(t, 5*time.Minute, "bash-5.1# ",
		"uname -r; dpkg --print-architecture; cat /etc/os-release; cat /proc/cpuinfo; mount; exit",
		"-ubuntu", "-steps", "2000000000")
	for _, want := range []string{"OpenSBI v1.9", "Platform Name               : MyRV64",
		"6.8.0-41-generic", "\nriscv64\n", "Ubuntu 22.04.5 LTS", "sv39",
		"/dev/vda on / type ext4 (ro", "devpts on /dev/pts", "reboot: Power down"} {
		if !strings.Contains(output, want) {
			t.Fatalf("缺少 %q\n%s", want, output)
		}
	}
}
