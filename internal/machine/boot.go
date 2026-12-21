package machine

import (
	"encoding/binary"
	"fmt"
)

// Boot 设置上电时的内存布局和 OpenSBI 入口寄存器。
func (m *Machine) Boot(firmware, uboot []byte) error {
	const region = 2 << 20
	const infoAt = 1 << 20
	const ubootAt = region
	ram := m.RAM.Data
	dtbAt := len(ram) - region
	if len(firmware) == 0 || len(firmware) > infoAt || len(uboot) == 0 || len(uboot) > dtbAt-ubootAt {
		return fmt.Errorf("固件或 U-Boot 为空，或超出内存布局")
	}
	sbiAt := 0
	if len(m.Harts) > 32 {
		// U-Boot 的入口和初始栈顶都固定在 0x80200000。将可重定位的 OpenSBI
		// 放在 U-Boot 后的 2 MiB 边界，避免扩大的 PMP 保护区覆盖向下增长的栈。
		sbiAt = (ubootAt + len(uboot) + region - 1) &^ (region - 1)
		if sbiAt+region > dtbAt {
			return fmt.Errorf("U-Boot 后没有足够空间留给 OpenSBI")
		}
	}
	copy(ram[sbiAt:], firmware)
	copy(ram[ubootAt:], uboot)
	copy(ram[dtbAt:], m.DeviceTree())

	// fw_dynamic_info 依次是标识、版本、下一阶段入口、S 模式、选项和首选重定位 hart。
	base := m.RAM.Base
	info := [...]uint64{0x4942534f, 2, base + ubootAt, 1, 0, 0}
	for i, value := range info {
		binary.LittleEndian.PutUint64(ram[infoAt+8*i:], value)
	}
	// 各 hart 同时从固件入口上电。OpenSBI 选一个 hart 引导，其余等待 Linux 唤醒。
	for id := range m.Harts {
		h := &m.Harts[id]
		h.Reset(base+uint64(sbiAt), &h.port)
		h.HardwareAD = m.HardwareAD
		h.waiting = false
		h.X[10] = h.HartID             // a0
		h.X[11] = base + uint64(dtbAt) // a1
		h.X[12] = base + infoAt        // a2
	}
	return nil
}
