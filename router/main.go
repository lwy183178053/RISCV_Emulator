// 每个本机 TCP 连接相当于插到虚拟交换机上的一根网线。
package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"

	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	"github.com/sirupsen/logrus"
)

func main() {
	// 忽略库对正常断开连接的 EOF 报错，统一在本程序记录连接结果。
	logrus.SetLevel(logrus.FatalLevel)
	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

func serve() error {
	cfg, err := loadConfig("config.json")
	if err != nil {
		return err
	}
	params, err := cfg.network()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", netip.AddrPortFrom(cfg.ListenIP, cfg.Port).String())
	if err != nil {
		return err
	}
	defer listener.Close()
	lan, err := virtualnetwork.New(params)
	if err != nil {
		return err
	}
	defer lan.Close()
	log.Printf("虚拟路由器 %s，网关和 DNS %s，DHCP %s～%s", listener.Addr(), params.GatewayIP, cfg.DHCPStart, cfg.DHCPEnd)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer conn.Close()
			log.Printf("接入网卡 %s", conn.RemoteAddr())
			// QEMU socket 格式，在完整以太网帧前加 4 字节大端长度。
			err := lan.AcceptQemu(context.Background(), conn)
			if err != nil && !errors.Is(err, io.EOF) {
				log.Print(err)
			}
			log.Printf("断开网卡 %s", conn.RemoteAddr())
		}()
	}
}
