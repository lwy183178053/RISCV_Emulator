package vm

import (
	"os"

	"golang.org/x/term"
)

// 终端进入原始模式后，回显、退格和 Ctrl+C 都由客机处理。
// 读取宿主机键盘的 goroutine 通过通道交付字节，主循环在轮次之间写入 UART。
func console() (<-chan []byte, func(), error) {
	fd := int(os.Stdin.Fd())
	restore := func() {}
	if term.IsTerminal(fd) {
		old, err := term.MakeRaw(fd)
		if err != nil {
			return nil, nil, err
		}
		restore = func() { term.Restore(fd, old) }
	}
	input := make(chan []byte, 1)
	go func() {
		defer close(input)
		for {
			buf := make([]byte, 256)
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				input <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	return input, restore, nil
}
