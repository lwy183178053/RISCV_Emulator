package cpu

import "github.com/lwy183178053/RISCV_Emulator/internal/memory"

const (
	pageSize = memory.PageSize
	pageMask = pageSize - 1
	busPage  = 1 << 7 // TLB 标签低 7 位是访问权限，下一位标记不能直读写的页
	ppnMask  = (1 << 44) - 1

	pteV = 1 << 0
	pteR = 1 << 1
	pteW = 1 << 2
	pteX = 1 << 3
	pteU = 1 << 4
	pteA = 1 << 6
	pteD = 1 << 7
)

// 即使是大页也只缓存本次访问的 4 KiB 子页，按访问类型和有效权限区分。
type translation struct {
	tag, page uint64
}

func (c *CPU) flushTLB() {
	clear(c.tlb[:])
	c.code = codePage{}
}

func accessCode(perm byte) uint64 {
	if perm == executePerm {
		return 1
	}
	if perm == readPerm {
		return 5
	}
	return 7
}

func pageFault(perm byte, addr uint64) error {
	code := uint64(15)
	if perm == executePerm {
		code = 12
	}
	if perm == readPerm {
		code = 13
	}
	return fault(code, addr, "Sv39 页错误")
}

func (s *step) lookup(addr uint64, perm byte) (*translation, uint64) {
	// Bare 模式也要检查 PMP，固件和引导器可以复用整页的权限结果。
	// 用页内偏移的低 7 位区分访问类型、有效特权级、SUM 和 MXR。
	tag := addr&^pageMask | uint64(perm) | uint64(s.effective(perm))<<3 | (s.CSR[mstatus]&(sum|mxr))>>13
	// 同一页的读、写、取指分开选槽，命中仍要核对完整的 tag。
	index := (addr >> 12) ^ (uint64(perm) << 7)
	return &s.tlb[index%uint64(len(s.tlb))], tag
}

func (s *step) resolve(addr uint64, size int, perm byte) (uint64, error) {
	entry, tag := s.lookup(addr, perm)
	// MMIO 也能复用地址转换。只有标签完全匹配的整页 RAM 才能绕过总线。
	if entry.tag&^busPage == tag {
		return entry.page | addr&pageMask, nil
	}
	priv := s.effective(perm)
	page := addr &^ pageMask
	if priv != ModeM && s.CSR[satp]>>60 == 8 {
		var err error
		page, err = s.walk(addr, perm, priv)
		if err != nil {
			return 0, err
		}
	}
	pa := page | addr&pageMask
	// 只有整页通过 PMP 才缓存。更新 PMP 或 satp 时清空 TLB。
	if s.allowed(page, pageSize, perm, priv) {
		if !s.ram.ContainsPage(page) {
			tag |= busPage
		}
		*entry = translation{tag: tag, page: page}
	} else if !s.allowed(pa, size, perm, priv) {
		return 0, fault(accessCode(perm), addr, "PMP 拒绝访问")
	}
	return pa, nil
}

// Sv39 的虚拟地址为 [符号扩展 25][VPN2 9][VPN1 9][VPN0 9][页内偏移 12]。
func (s *step) walk(addr uint64, perm byte, priv Privilege) (uint64, error) {
	if sext(addr, 39) != addr {
		return 0, pageFault(perm, addr)
	}
retry:
	table := (s.CSR[satp] & ppnMask) << 12
	for level := 2; level >= 0; level-- {
		index := (addr >> (12 + 9*level)) & 511
		ptr := table + index*8
		if !s.ram.IsRAM(ptr, 8) || !s.allowed(ptr, 8, readPerm, ModeS) {
			return 0, fault(accessCode(perm), addr, "无法读取页表")
		}
		pte, err := s.ram.Read(ptr, 8)
		if err != nil {
			return 0, fault(accessCode(perm), addr, err.Error())
		}
		if pte&pteV == 0 || pte&(pteR|pteW) == pteW || pte>>54 != 0 {
			return 0, pageFault(perm, addr)
		}
		table = (pte >> 10) << 12
		if pte&(pteR|pteX) == 0 {
			if pte&(pteU|pteA|pteD) != 0 {
				return 0, pageFault(perm, addr)
			}
			continue
		}

		// 大页低位物理页号必须为零，用虚拟页号的相应部分补齐。
		mask := uint64(1)<<(12+9*level) - 1
		if table&mask != 0 || !s.pageAllowed(pte, perm, priv) {
			return 0, pageFault(perm, addr)
		}
		flags := uint64(pteA)
		if perm&writePerm != 0 {
			flags |= pteD
		}
		if pte&flags != flags {
			// Svade 将缺失的 A/D 位交给操作系统处理，不能先修改页表或缓存映射。
			if !s.HardwareAD {
				return 0, pageFault(perm, addr)
			}
			if !s.allowed(ptr, 8, writePerm, ModeS) {
				return 0, fault(accessCode(perm), addr, "无法更新页表 A/D 位")
			}
			// 其他 hart 可能在查表期间换了映射。仅在原页表项未变时设置 A/D。
			_, ok := s.ram.Atomic(ptr, 8, func(current uint64) (uint64, bool) {
				return pte | flags, current == pte
			})
			if !ok {
				goto retry
			}
		}
		return table | addr&mask&^pageMask, nil
	}
	return 0, pageFault(perm, addr)
}

func (s *step) pageAllowed(pte uint64, perm byte, priv Privilege) bool {
	if priv == ModeU && pte&pteU == 0 {
		return false
	}
	if priv == ModeS && pte&pteU != 0 && (perm == executePerm || s.CSR[mstatus]&sum == 0) {
		return false
	}
	if s.CSR[mstatus]&mxr != 0 && pte&pteX != 0 {
		pte |= pteR
	}
	return byte(pte>>1)&perm == perm
}
