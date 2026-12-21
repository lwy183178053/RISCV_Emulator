package cpu

import "github.com/lwy183178053/RISCV_Emulator/internal/memory"

const (
	pageSize = memory.PageSize
	pageMask = pageSize - 1
	busPage  = 1 << 7 // TLB 标签中标记不能直读写的页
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

func (s *step) accessTag(perm byte) uint64 {
	// Bare 模式也要检查 PMP，固件和引导器可以复用整页的权限结果。
	// 利用页内偏移的 12 位区分权限、虚拟化状态和 MMIO。
	status := s.CSR[mstatus]
	tag := uint64(perm) | (status&(sum|mxr))>>13
	priv := s.Priv
	if s.hlv || status&mprv != 0 {
		priv = s.effective(perm)
	}
	tag |= uint64(priv) << 3
	if (s.Virtual || s.hlv || status&mpv != 0) && s.guestAccess(perm) {
		tag |= 1<<8 | (s.CSR[vsstatus]&(sum|mxr))>>9
		if s.hlvx {
			tag |= 1 << 11
		}
	}
	return tag
}

// 同一页的读、写、取指分开选槽，命中仍要核对完整的 tag。
func (s *step) slot(addr uint64, perm byte) *translation {
	index := (addr >> 12) ^ (uint64(perm) << 7)
	return &s.tlb[index%uint64(len(s.tlb))]
}

// 每条 SYSTEM 指令都会结束本执行段。段内的普通读写共用权限，HLV/HSV 另行查表。
func (s *step) mappedPage(addr uint64, perm byte) *translation {
	p := s.slot(addr, perm)
	if !s.fast || s.hlv || p.tag != addr&^pageMask|s.dataTag|uint64(perm) {
		return nil
	}
	return p
}

func (s *step) resolve(addr uint64, size int, perm byte) (uint64, error) {
	entry, tag := s.slot(addr, perm), addr&^pageMask|s.accessTag(perm)
	// MMIO 也能复用地址转换。只有标签完全匹配的整页 RAM 才能绕过总线。
	if entry.tag&^busPage == tag {
		return entry.page | addr&pageMask, nil
	}
	priv := s.effective(perm)
	page := addr &^ pageMask
	if priv != ModeM {
		root := uint32(satp)
		if tag&(1<<8) != 0 {
			root = vsatp
		}
		if s.CSR[root]>>60 == 8 {
			var err error
			page, err = s.walk(addr, perm, priv, root, s.hlvx)
			if err != nil {
				return 0, err
			}
		}
		if root == vsatp && s.CSR[hgatp]>>60 == 8 {
			gpa := page | addr&pageMask
			pa, err := s.guestPhysical(gpa, perm, addr, perm, 0)
			if err != nil {
				return 0, err
			}
			page = pa &^ pageMask
		}
	}
	pa := page | addr&pageMask
	// 只有整页通过 PMP 才缓存。更新 PMP 或 satp 时清空 TLB。
	need := perm
	if s.hlvx {
		need |= executePerm
		if !s.ram.IsRAM(pa, size) {
			return 0, fault(5, addr, "HLVX 需要可执行内存")
		}
	}
	if s.allowed(page, pageSize, need, priv) {
		if !s.ram.ContainsPage(page) {
			tag |= busPage
		}
		*entry = translation{tag: tag, page: page}
	} else if !s.allowed(pa, size, need, priv) {
		return 0, fault(accessCode(perm), addr, "PMP 拒绝访问")
	}
	return pa, nil
}

// G 阶段既翻译最终地址，也翻译 VS 页表本身的地址。故障类型始终跟随原指令。
func (s *step) guestPhysical(gpa uint64, access byte, va uint64, original byte, inst uint64) (uint64, error) {
	page, err := s.walk(gpa, access, ModeU, hgatp, s.hlvx && inst == 0)
	if err == nil {
		return page | gpa&pageMask, nil
	}
	e := err.(*Exception)
	if e.Code < 12 {
		return 0, fault(accessCode(original), va, e.Reason)
	}
	cause := uint64(23)
	switch original {
	case executePerm:
		cause = 20
	case readPerm:
		cause = 21
	}
	return 0, &Exception{Code: cause, Value: va, Reason: "客机页错误", gpa: gpa >> 2, inst: inst, gva: true}
}

// Sv39 逐层取 9 位索引。Sv39x4 的第一级多两位，输入为零扩展的 41 位客机物理地址。
func (s *step) walk(addr uint64, perm byte, priv Privilege, root uint32, hlvx bool) (uint64, error) {
	if root == hgatp && addr>>41 != 0 || root != hgatp && sext(addr, 39) != addr {
		return 0, pageFault(perm, addr)
	}
	twoStage := root == vsatp && s.CSR[hgatp]>>60 == 8
	pbmtEnabled := s.CSR[menvcfg]&pbmte != 0 && (root != vsatp || s.CSR[henvcfg]&pbmte != 0)
retry:
	table := (s.CSR[root] & ppnMask) << 12
	for level := 2; level >= 0; level-- {
		index := (addr >> (12 + 9*level)) & 511
		if root == hgatp && level == 2 {
			index = addr >> 30
		}
		entry := table + index*8
		ptr := entry
		if twoStage {
			var err error
			ptr, err = s.guestPhysical(entry, readPerm, addr, perm, 0x3000)
			if err != nil {
				return 0, err
			}
		}
		if !s.ram.IsRAM(ptr, 8) || !s.allowed(ptr, 8, readPerm, ModeS) {
			return 0, fault(accessCode(perm), addr, "无法读取页表")
		}
		pte, err := s.ram.Read(ptr, 8)
		if err != nil {
			return 0, fault(accessCode(perm), addr, err.Error())
		}
		pbmt := pte >> 61 & 3
		napot := pte>>63 != 0
		if pte&pteV == 0 || pte&(pteR|pteW) == pteW || pte>>54&127 != 0 ||
			pbmt == 3 || pbmt != 0 && !pbmtEnabled {
			return 0, pageFault(perm, addr)
		}
		table = (pte >> 10 & ppnMask) << 12
		if pte&(pteR|pteX) == 0 {
			if pte&(pteU|pteA|pteD) != 0 || napot || pbmt != 0 {
				return 0, pageFault(perm, addr)
			}
			continue
		}
		// Svnapot 目前只定义最低层 64 KiB 映射，页号低四位来自 VPN。
		if napot {
			if level != 0 || table&0xf000 != 0x8000 {
				return 0, pageFault(perm, addr)
			}
			table = table&^0xf000 | addr&0xf000
		}

		// 大页低位物理页号必须为零，用虚拟页号的相应部分补齐。
		mask := uint64(1)<<(12+9*level) - 1
		if table&mask != 0 || !s.pageAllowed(pte, perm, priv, root, hlvx) {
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
			if twoStage {
				writable, err := s.guestPhysical(entry, writePerm, addr, perm, 0x3020)
				if err != nil {
					return 0, err
				}
				if writable != ptr {
					goto retry
				}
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

func (s *step) pageAllowed(pte uint64, perm byte, priv Privilege, root uint32, hlvx bool) bool {
	status := s.CSR[mstatus]
	if root == vsatp {
		status = s.CSR[vsstatus] | status&mxr
	}
	if priv == ModeU && pte&pteU == 0 {
		return false
	}
	if priv == ModeS && pte&pteU != 0 && (perm == executePerm || status&sum == 0) {
		return false
	}
	if hlvx {
		return pte&pteX != 0
	}
	if status&mxr != 0 && pte&pteX != 0 {
		pte |= pteR
	}
	return byte(pte>>1)&perm == perm
}
