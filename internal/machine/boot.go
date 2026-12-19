package machine

import (
	"encoding/binary"
	"fmt"
)

const KernelOffset = 2 << 20

// Boot 准备 OpenSBI 的入口。只运行固件时使用 fw_jump，带内核时使用 fw_dynamic。
func (m *Machine) Boot(firmware, kernel, initrd []byte, args string) error {
	ram := m.RAM.Data
	if len(ram) < 64<<20 || len(firmware) == 0 || len(firmware) > 1<<20 {
		return fmt.Errorf("固件大小无效或 RAM 不足 64 MiB")
	}
	// 末尾预留 2 MiB 给设备树及固件的增补内容。
	dtbAt := len(ram) - (2 << 20)
	initAt := (dtbAt - len(initrd)) &^ 4095
	if len(kernel) > initAt-KernelOffset {
		return fmt.Errorf("内核、initrd 和 DTB 在 RAM 中重叠")
	}
	if len(kernel) > 0 {
		if len(kernel) < 64 || binary.LittleEndian.Uint32(kernel[56:60]) != 0x05435352 {
			return fmt.Errorf("需要未压缩的 RISC-V Linux Image")
		}
		if binary.LittleEndian.Uint64(kernel[8:]) != KernelOffset || binary.LittleEndian.Uint64(kernel[16:]) > uint64(initAt-KernelOffset) {
			return fmt.Errorf("内核偏移或内存占用超出当前布局")
		}
	}
	base := m.RAM.Base
	start := base + uint64(initAt)
	dtb := m.DeviceTree(args, start, start+uint64(len(initrd)))
	if len(dtb) > 1<<20 {
		return fmt.Errorf("设备树过大")
	}
	copy(ram, firmware)
	copy(ram[KernelOffset:], kernel)
	copy(ram[initAt:], initrd)
	copy(ram[dtbAt:], dtb)
	m.CPU.Reset(base)
	m.CPU.X[10] = m.CPU.HartID
	m.CPU.X[11] = base + uint64(dtbAt)
	if len(kernel) > 0 {
		// a2 -> fw_dynamic_info，下一阶段由 S 模式执行。
		const infoAt = 1 << 20
		m.CPU.X[12] = base + infoAt
		for i, v := range []uint64{0x4942534f, 2, base + KernelOffset, 1, 0, m.CPU.HartID} {
			binary.LittleEndian.PutUint64(ram[infoAt+8*i:], v)
		}
	}
	return nil
}
