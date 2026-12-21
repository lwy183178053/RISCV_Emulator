package vm

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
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
func (n *network) validate() error {
	if !n.RouterIP.IsValid() {
		n.RouterIP = defaultRouter.Addr()
	}
	if !n.RouterIP.Is4() || !n.RouterIP.IsLoopback() {
		return fmt.Errorf("network.router_ip 必须是本机 IPv4 回环地址")
	}
	if n.RouterPort == 0 {
		n.RouterPort = defaultRouter.Port()
	}
	return nil
}

// 先检查所有地址，避免配置出错时只接入一部分网卡。
func (cfg config) attachNetwork(m *machine.Machine) error {
	addresses := slices.Clip(cfg.IsolatedNICs)
	if cfg.Network != nil {
		if err := cfg.Network.validate(); err != nil {
			return err
		}
		addresses = append(addresses, cfg.Network.MAC)
	}
	var macs [machine.MaxNICs][6]byte
	if len(addresses) > len(macs) {
		return fmt.Errorf("最多支持 %d 张网卡", len(macs))
	}
	for i, address := range addresses {
		mac, err := net.ParseMAC(address)
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
			return fmt.Errorf("网卡需要非零的 6 字节单播 MAC 地址，收到 %q", address)
		}
		macs[i] = [6]byte(mac)
		if slices.Contains(macs[:i], macs[i]) {
			return fmt.Errorf("网卡 MAC 地址重复 %q", address)
		}
	}
	for i := range addresses {
		m.AttachNet(i, macs[i], i < len(cfg.IsolatedNICs))
	}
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
