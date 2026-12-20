package vm

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/lwy183178053/RISCV_Emulator/internal/machine"
	"github.com/lwy183178053/RISCV_Emulator/internal/virtio"
)

var defaultRouter = netip.MustParseAddrPort("127.0.0.1:26050")

type network struct {
	MAC        string     `json:"mac"`
	RouterIP   netip.Addr `json:"router_ip"`
	RouterPort uint16     `json:"router_port"`
}

// 新建虚拟机时分配本地单播地址，写入配置后随整机一起移动。
func newNetwork() *network {
	mac := make(net.HardwareAddr, 6)
	rand.Read(mac)
	mac[0] = 0x02
	return &network{MAC: mac.String(), RouterIP: defaultRouter.Addr(), RouterPort: defaultRouter.Port()}
}

// 这里是宿主机上的接线地址。客机的 IP、网关、DNS 由 Ubuntu 设置或通过 DHCP 获取。
func (n *network) attach(m *machine.Machine) error {
	if !n.RouterIP.IsValid() {
		n.RouterIP = defaultRouter.Addr()
	}
	if !n.RouterIP.Is4() || !n.RouterIP.IsLoopback() {
		return fmt.Errorf("network.router_ip 必须是本机 IPv4 回环地址")
	}
	if n.RouterPort == 0 {
		n.RouterPort = defaultRouter.Port()
	}
	mac, err := net.ParseMAC(n.MAC)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return fmt.Errorf("network.mac 应为非零的 6 字节单播 MAC 地址")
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
	addr := netip.AddrPortFrom(n.RouterIP, n.RouterPort).String()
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

// 后台只收发以太网帧，通过通道交给虚拟机，避免直接访问网卡寄存器和客机内存。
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
