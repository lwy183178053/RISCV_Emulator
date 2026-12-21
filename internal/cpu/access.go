package cpu

// 普通访存允许非对齐。跨页时两边的物理地址可能不连续。
func (s *step) read(addr uint64, size int, perm byte) (uint64, error) {
	if s.masking && perm != executePerm {
		addr = s.dataAddress(addr)
	}
	if perm == readPerm && s.watch&readPerm != 0 && s.breakpoint(addr, readPerm) {
		return 0, fault(3, addr, "读取断点")
	}
	if addr&pageMask+uint64(size) > pageSize {
		var v uint64
		for i := range size {
			b, err := s.read(addr+uint64(i), 1, perm)
			if err != nil {
				return 0, err
			}
			v |= b << (8 * i)
		}
		return v, nil
	}
	pa, err := s.resolve(addr, size, perm)
	if err != nil {
		return 0, err
	}
	if perm == executePerm && !s.ram.IsRAM(pa, size) {
		return 0, fault(1, addr, "只能从 RAM 取指")
	}
	v, err := s.bus.Read(pa, size)
	if err != nil {
		return 0, fault(accessCode(perm), addr, err.Error())
	}
	return v, nil
}

func (s *step) store(addr uint64, size int, v uint64) error {
	if s.masking {
		addr = s.dataAddress(addr)
	}
	if s.watch&writePerm != 0 && s.breakpoint(addr, writePerm) {
		return fault(3, addr, "写入断点")
	}
	if addr&pageMask+uint64(size) > pageSize {
		// 先验证两页再写，避免第二页故障时已改动第一页。
		var target [8]uint64
		for i := range size {
			a := addr + uint64(i)
			pa, err := s.resolve(a, 1, writePerm)
			if err != nil {
				return err
			}
			if !s.ram.IsRAM(pa, 1) {
				return fault(7, a, "跨页写入需要 RAM")
			}
			target[i] = pa
		}
		for i := range size {
			if err := s.bus.Write(target[i], 1, v>>(8*i)); err != nil {
				return fault(7, addr+uint64(i), err.Error())
			}
		}
		return nil
	}
	if p := s.mappedPage(addr, writePerm); p != nil {
		s.ram.WriteMapped(p.page|addr&pageMask, size, v)
		return nil
	}
	pa, err := s.resolve(addr, size, writePerm)
	if err != nil {
		return err
	}
	if err := s.bus.Write(pa, size, v); err != nil {
		return fault(7, addr, err.Error())
	}
	return nil
}
