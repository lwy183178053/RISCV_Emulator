package virtio

import (
	"fmt"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

const (
	netHeader = 12                  // VirtIO 1.x 的包头。未协商分段或校验和卸载。
	MinFrame  = 14                  // 以太网头，不要求客机补齐物理链路上的填充字节
	MaxFrame  = MinFrame + 1500 + 4 // 以太网头、载荷和可选 VLAN 标记
	netStatus = 1 << 16
)

type Net struct {
	Device
	tx chan<- []byte
}

func NewNet(mac [6]byte) *Net {
	n := &Net{}
	n.id = 1
	n.features = 1<<5 | netStatus // MAC 和链路状态
	copy(n.config[:], mac[:])
	n.initQueues(nil, n.transmit) // 队列 0 接收，队列 1 发送
	return n
}

// 仅在接入前调用。客机可启用本地链路，发送帧没有出口，宿主也不会建立连接。
func (n *Net) Isolate() { n.config[6] = 1 }

// SetLink 在两轮执行之间模拟插拔网线，此时所有 hart 都已暂停。
func (n *Net) SetLink(tx chan<- []byte) {
	n.tx = tx
	n.config[6] = 0
	if tx != nil {
		n.config[6] = 1
	}
	n.generation++
	if n.regs.status&driverOK != 0 && n.regs.driver[0]&netStatus != 0 {
		n.regs.interrupt |= irqConfig
	}
}

func (n *Net) transmit(t *transfer) error {
	packet := make([]byte, 0, netHeader+MaxFrame)
	for _, b := range t.chain {
		if b.write || len(b.data) > cap(packet)-len(packet) {
			return fmt.Errorf("无效的网卡发送描述符")
		}
		packet = append(packet, b.data...)
	}
	if len(packet) >= netHeader+MinFrame {
		// 网线未连接或发送队列已满时丢包，不能卡住客机 CPU。
		select {
		case n.tx <- packet[netHeader:]:
		default:
		}
	}
	return nil
}

// Receive 把一个完整以太网帧写入驱动预先提供的缓冲区。
func (n *Net) Receive(ram *memory.RAM, frame []byte) error {
	if n.tx == nil || !n.dmaEnabled() || !n.regs.queues[0].ready || len(frame) < MinFrame || len(frame) > MaxFrame {
		return nil
	}
	return n.consume(ram, 0, 1, func(t *transfer) error {
		chain := t.chain
		packet := make([]byte, netHeader+len(frame))
		packet[10] = 1 // num_buffers = 1，整个包使用一条描述符链
		copy(packet[netHeader:], frame)
		for i, b := range chain {
			if !b.write {
				return fmt.Errorf("网卡接收缓冲区不可写")
			}
			chain[i].written = copy(b.data, packet)
			packet = packet[chain[i].written:]
			if len(packet) == 0 {
				return nil
			}
		}
		return fmt.Errorf("网卡接收缓冲区过小")
	})
}
