package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
)

type config struct {
	ListenIP   netip.Addr        `json:"listen_ip"`
	Port       uint16            `json:"port"`
	Gateway    netip.Prefix      `json:"gateway"` // 同时指定网关地址和子网前缀
	GatewayMAC string            `json:"gateway_mac"`
	MTU        int               `json:"mtu"`
	DHCPStart  netip.Addr        `json:"dhcp_start"`
	DHCPEnd    netip.Addr        `json:"dhcp_end"`
	Leases     map[string]string `json:"leases"` // 固定租约，IP → MAC
}

func loadConfig(path string) (config, error) {
	// 兼容只写 port 和 leases 的旧配置。文件里的值优先。
	c := config{
		ListenIP:   netip.MustParseAddr("127.0.0.1"),
		Gateway:    netip.MustParsePrefix("10.77.0.1/24"),
		GatewayMAC: "02:52:56:64:00:01",
		MTU:        1500,
		DHCPStart:  netip.MustParseAddr("10.77.0.2"),
		DHCPEnd:    netip.MustParseAddr("10.77.0.199"),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s 解析失败，%w", path, err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("%s 只能包含一份路由器配置", path)
	}
	return c, nil
}

// 统一成小写冒号格式，地址池按字符串匹配 MAC。
func unicastMAC(raw string) (string, error) {
	mac, err := net.ParseMAC(raw)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return "", fmt.Errorf("无效的单播 MAC 地址 %q", raw)
	}
	return mac.String(), nil
}

func (c config) network() (*types.Configuration, error) {
	if !c.ListenIP.Is4() || !c.ListenIP.IsLoopback() || c.Port == 0 {
		return nil, fmt.Errorf("listen_ip 必须是本机 IPv4 回环地址，port 应在 1 到 65535 之间")
	}
	if c.MTU < 576 || c.MTU > 1500 {
		return nil, fmt.Errorf("mtu 应在 576 到 1500 之间")
	}
	subnet, gateway := c.Gateway.Masked(), c.Gateway.Addr()
	// 库会枚举可分配的地址，限定子网规模以免意外生成巨大的预留表。
	if !gateway.Is4() || !gateway.IsGlobalUnicast() || subnet.Bits() < 16 || subnet.Bits() > 30 {
		return nil, fmt.Errorf("gateway 需要 IPv4 单播地址和 /16 到 /30 的前缀")
	}
	isHost := func(ip netip.Addr) bool {
		return subnet.Contains(ip) && ip != subnet.Addr() && subnet.Contains(ip.Next())
	}
	inPool := func(ip netip.Addr) bool {
		return !ip.Less(c.DHCPStart) && !c.DHCPEnd.Less(ip)
	}
	if !isHost(gateway) || !isHost(c.DHCPStart) || !isHost(c.DHCPEnd) {
		return nil, fmt.Errorf("gateway、dhcp_start 和 dhcp_end 必须是 %s 的可用主机地址", subnet)
	}
	if c.DHCPEnd.Less(c.DHCPStart) || inPool(gateway) {
		return nil, fmt.Errorf("DHCP 范围应从小到大且避开网关 %s", gateway)
	}
	mac, err := unicastMAC(c.GatewayMAC)
	if err != nil {
		return nil, fmt.Errorf("gateway_mac 错误，%w", err)
	}

	leases := make(map[string]string)
	seen := map[string]bool{mac: true}
	for ip, raw := range c.Leases {
		a, err := netip.ParseAddr(ip)
		if err != nil || !a.Is4() || !inPool(a) {
			return nil, fmt.Errorf("固定租约 %q 应在 %s 到 %s 之间", ip, c.DHCPStart, c.DHCPEnd)
		}
		addr, err := unicastMAC(raw)
		if err != nil {
			return nil, fmt.Errorf("租约 %s 错误，%w", ip, err)
		}
		if seen[addr] {
			return nil, fmt.Errorf("重复的 MAC 地址 %s", addr)
		}
		seen[addr] = true
		leases[ip] = addr
	}
	// 库从网络地址的下一项一直分配到广播地址。用空 MAC 占住池外地址，网关由库预留。
	for ip := subnet.Addr().Next(); subnet.Contains(ip); ip = ip.Next() {
		if ip != gateway && !inPool(ip) {
			leases[ip.String()] = ""
		}
	}
	return &types.Configuration{
		MTU: c.MTU, Subnet: subnet.String(), GatewayIP: gateway.String(),
		GatewayMacAddress: mac, DHCPStaticLeases: leases,
	}, nil
}
