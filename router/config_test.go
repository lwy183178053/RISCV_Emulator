package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestDHCPRange(t *testing.T) {
	// /29 有 6 个可用地址，网关放在末端。只有 .10 可以动态分配。
	path := filepath.Join(t.TempDir(), "config.json")
	data := `{"port":26051,"gateway":"192.168.8.14/29","dhcp_start":"192.168.8.10","dhcp_end":"192.168.8.11",
        "leases":{"192.168.8.11":"02-AA-BB-CC-DD-01"}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	params, err := cfg.network()
	if err != nil {
		t.Fatal(err)
	}
	leases := params.DHCPStaticLeases
	if params.Subnet != "192.168.8.8/29" || params.GatewayIP != "192.168.8.14" || leases["192.168.8.11"] != "02:aa:bb:cc:dd:01" {
		t.Fatal("网关、子网或固定租约错误", params)
	}
	for _, ip := range []string{"192.168.8.9", "192.168.8.12", "192.168.8.13", "192.168.8.15"} {
		if mac, ok := leases[ip]; !ok || mac != "" {
			t.Fatal("未保留池外地址", ip)
		}
	}
	if len(leases) != 5 {
		t.Fatal("不应覆盖网关或动态地址")
	}
	cfg.DHCPEnd = cfg.Gateway.Addr()
	if _, err := cfg.network(); err == nil {
		t.Fatal("网关不能落入地址池")
	}
	cfg.DHCPEnd = netip.MustParseAddr("192.168.8.11")
	cfg.Leases["192.168.8.10"] = "02:aa:bb:cc:dd:01"
	if _, err := cfg.network(); err == nil {
		t.Fatal("同一 MAC 不能占用两个租约")
	}
}
