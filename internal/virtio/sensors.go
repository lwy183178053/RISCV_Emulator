package virtio

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// Android 17 的 Cuttlefish 用 hvc18 传控制消息，用 hvc19 接收读数。
// 每个端口的偶数队列供客机读，紧邻的奇数队列供客机写。
const (
	sensorControl = 2 + 18*2
	sensorData    = 2 + 19*2
)

type sensorService struct {
	partial []byte
	replies [2][]byte
}

// HVC 是字节流，一条消息可以跨多次写入，也可能一次写入多条消息。
func (s *sensorService) request(t *transfer) error {
	const limit = 4096
	in, out, err := t.chain.split()
	if err != nil || len(out) != 0 || in.size() > limit {
		return fmt.Errorf("无效的传感器控制缓冲区")
	}
	for _, b := range in {
		s.partial = append(s.partial, b.data...)
	}
	for len(s.partial) >= 8 {
		cmd, size := le.Uint32(s.partial), le.Uint32(s.partial[4:])
		if cmd != 0 || size > 64 { // 客机控制命令使用 64 字节的文本缓冲区
			s.partial = nil
			break
		}
		if len(s.partial) < 8+int(size) {
			break
		}
		text := string(s.partial[8 : 8+size])
		s.partial = s.partial[8+size:]
		switch text {
		case "list-sensors":
			s.reply(0, "1\n") // 位 0 对应加速度计
		case "set:acceleration:1":
			// 手机竖直静止，Y 轴向上。客机 HAL 缓存最近读数，按采样周期上报。
			s.reply(1, "acceleration:0:9.80665:0\n")
		}
	}
	return nil
}

func (s *sensorService) reply(port int, text string) {
	b := s.replies[port]
	if len(b)+8+len(text) > 4096 {
		return
	}
	// Cuttlefish RawMessage 头依次为命令 2（kUpdateHal）加响应位、正文长度。
	b = le.AppendUint32(b, 1<<31|2)
	b = le.AppendUint32(b, uint32(len(text)))
	s.replies[port] = append(b, text...)
}

func (s *sensorService) flush(d *Device, ram *memory.RAM) error {
	for i, index := range []uint32{sensorControl, sensorData} {
		for len(s.replies[i]) > 0 && d.regs.queues[index].ready {
			pending := s.replies[i]
			err := d.consume(ram, index, 1, func(t *transfer) error {
				in, out, err := t.chain.split()
				if err != nil || len(in) != 0 || out.size() == 0 {
					return fmt.Errorf("无效的传感器响应缓冲区")
				}
				n := min(uint64(len(pending)), out.size())
				if err := out.write(pending[:n]); err != nil {
					return err
				}
				s.replies[i] = pending[n:]
				return nil
			})
			if err != nil {
				return err
			}
			if len(pending) == len(s.replies[i]) {
				break // 客机还没提交接收缓冲区
			}
		}
	}
	return nil
}
