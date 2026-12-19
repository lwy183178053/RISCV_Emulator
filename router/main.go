// 只监听宿主机回环地址。一条连接相当于一根插在交换机上的网线。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	"github.com/sirupsen/logrus"
)

const gatewayMAC = "02:52:56:64:00:01"

type config struct {
	Port   uint16            `json:"port"`
	Leases map[string]string `json:"leases"` // IP → MAC，预留给指定网卡
}

func (c config) network() (*virtualnetwork.VirtualNetwork, error) {
	subnet := netip.MustParsePrefix("10.77.0.0/24")
	leases := make(map[string]string)
	seen := map[string]bool{gatewayMAC: true}
	for ip, addr := range c.Leases {
		a, err := netip.ParseAddr(ip)
		if err != nil || !subnet.Contains(a) || a.As4()[3] < 2 || a.As4()[3] >= 200 {
			return nil, fmt.Errorf("保留地址 %q 应在 10.77.0.2 到 10.77.0.199 之间", ip)
		}
		mac, err := net.ParseMAC(addr)
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" || seen[mac.String()] {
			return nil, fmt.Errorf("无效或重复的 MAC 地址 %q", addr)
		}
		seen[mac.String()] = true
		leases[ip] = mac.String()
	}
	// .200～.254 留给客机手动配置，.255 是广播地址。
	for i := 200; i <= 255; i++ {
		leases[fmt.Sprintf("10.77.0.%d", i)] = ""
	}
	return virtualnetwork.New(&types.Configuration{
		MTU: 1500, Subnet: subnet.String(), GatewayIP: "10.77.0.1",
		GatewayMacAddress: gatewayMAC, DHCPStaticLeases: leases,
	})
}

func main() {
	// 库会将正常断开连接的 EOF 也记录为错误。连接结果由本程序统一输出。
	logrus.SetLevel(logrus.FatalLevel)
	var c config
	data, err := os.ReadFile("config.json")
	if err != nil {
		log.Fatal(err)
	}
	// 支持 Windows 编辑器的 UTF-8 BOM，避免把拼错的 leases 当成空配置。
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		log.Fatal("config.json 解析失败，", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		log.Fatal("config.json 只能包含一份路由器配置")
	}
	if c.Port == 0 {
		log.Fatal("port 应在 1 到 65535 之间")
	}
	lan, err := c.network()
	if err != nil {
		log.Fatal(err)
	}
	defer lan.Close()
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	log.Printf("虚拟路由器 %s，网关和 DNS 10.77.0.1，DHCP 10.77.0.2～199", listener.Addr())
	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			defer conn.Close()
			log.Printf("接入网卡 %s", conn.RemoteAddr())
			// QEMU socket 的以太网帧格式为 4 字节大端长度，后面跟完整帧。
			err := lan.AcceptQemu(context.Background(), conn)
			if err != nil && !errors.Is(err, io.EOF) {
				log.Print(err)
			}
			log.Printf("断开网卡 %s", conn.RemoteAddr())
		}()
	}
}
