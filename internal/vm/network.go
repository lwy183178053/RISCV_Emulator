package vm

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

const routerPort = 26050

type network struct {
	MAC        string `json:"mac"`
	RouterPort uint16 `json:"router_port"`
}

// 新建虚拟机时分配本地单播地址，写入配置后随整机一起移动。
func newNetwork() *network {
	mac := make(net.HardwareAddr, 6)
	rand.Read(mac)
	mac[0] = 0x02
	return &network{MAC: mac.String(), RouterPort: routerPort}
}

func (n *network) attach(m *machine.Machine) error {
	mac, err := net.ParseMAC(n.MAC)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" || mac.String() == "02:52:56:64:00:01" {
		return fmt.Errorf("network.mac 应为独立的单播 MAC 地址，例如 02:52:56:64:00:10")
	}
	m.AttachNet([6]byte(mac))
	return nil
}

// 有帧时交给接收队列。没有帧时表示插拔网线，tx 为 nil 表示断开。
type netEvent struct {
	frame []byte
	tx    chan<- []byte
}

func (n *network) connect(ctx context.Context, events chan<- netEvent) {
	port := n.RouterPort
	if port == 0 {
		port = routerPort
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	dialer := net.Dialer{Timeout: 2 * time.Second}
	for ctx.Err() == nil {
		conn, err := dialer.DialContext(ctx, "tcp4", addr)
		if err == nil {
			serveLink(ctx, conn, events)
		}
		// 路由器可以晚于虚拟机启动，断开后也允许重新插线。
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func serveLink(ctx context.Context, conn net.Conn, events chan<- netEvent) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tx := make(chan []byte, 64)
	go writeFrames(ctx, conn, tx)

	deliver := func(e netEvent) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}
	deliver(netEvent{tx: tx})
	defer deliver(netEvent{})
	// 取消时 writeFrames 关闭连接，让阻塞中的 ReadFull 一起返回。
	for {
		var size [4]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		length := binary.BigEndian.Uint32(size[:])
		if length < virtio.MinFrame || length > virtio.MaxFrame {
			return
		}
		frame := make([]byte, length)
		if _, err := io.ReadFull(conn, frame); err != nil {
			return
		}
		deliver(netEvent{frame: frame})
	}
}

// 读写由宿主机并行处理。网卡寄存器和 RAM 始终留给模拟线程访问。
func writeFrames(ctx context.Context, conn net.Conn, tx <-chan []byte) {
	defer conn.Close()
	var buf [4 + virtio.MaxFrame]byte
	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-tx:
			binary.BigEndian.PutUint32(buf[:], uint32(len(frame)))
			copy(buf[4:], frame)
			conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if _, err := conn.Write(buf[:4+len(frame)]); err != nil {
				return
			}
		}
	}
}
