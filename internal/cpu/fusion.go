package cpu

import "encoding/binary"

// 普通 LD、SD 命中整页 RAM 时也可直接访问，跨页、缺页、外设走通用路径。
func load64(s *step) error {
	addr := s.src1() + s.i.immI()
	if p, tag := s.lookup(addr, readPerm); p.tag == tag && addr&pageMask <= pageSize-8 {
		return s.putX(s.ram.ReadMapped64(p.page | addr&pageMask))
	}
	v, err := s.read(addr, 8, readPerm)
	if err != nil {
		return err
	}
	return s.putX(v)
}

func store64(s *step) error {
	addr := s.src1() + s.i.immS()
	if p, tag := s.lookup(addr, writePerm); p.tag == tag && addr&pageMask <= pageSize-8 {
		s.ram.WriteMapped64(p.page|addr&pageMask, s.src2())
		return nil
	}
	return s.store(addr, 8, s.src2())
}

// 一次取指的两个半字恰好是同类栈指令时才尝试融合。
func stackOp(s *step) error {
	perm := compressedTable[s.raw&0xffff].stack
	if compressedTable[s.raw>>16].stack == perm && s.stackRun(perm) {
		return nil
	}
	if perm == readPerm {
		return load64(s)
	}
	return store64(s)
}

// 函数进出时常连续保存或恢复寄存器。相同的栈指令可以共用一次地址转换。
func (s *step) stackRun(perm byte) bool {
	sp := s.X[2]
	budget := s.end - *s.steps
	if budget < 2 || sp&7 != 0 || s.code.Data == nil {
		return false
	}
	p, tag := s.lookup(sp, perm)
	if p.tag != tag {
		return false
	}

	// 不越过下一次定时器中断、当前代码页和已检查权限的栈页。
	off := s.PC & pageMask
	limit := min(budget, (pageSize-off)/2)
	var n uint64
	page := s.ram.LockPage(p.page)
	for n < limit && !s.code.VersionChanged() {
		// 栈可能与代码指向同一物理页。写后重新取指，取指副本过期时回到主循环。
		raw := binary.LittleEndian.Uint16(s.code.Data[off:])
		d := &compressedTable[raw]
		addr := (sp & pageMask) + uint64(d.offset)
		if d.stack != perm || addr > pageSize-8 {
			break
		}
		if perm == readPerm {
			s.X[d.reg] = binary.LittleEndian.Uint64(page.Data[addr:])
		} else {
			binary.LittleEndian.PutUint64(page.Data[addr:], s.X[d.reg])
			if page.TrackWrites {
				s.ram.MarkWritten(p.page+addr, 8)
			}
		}
		n++
		off += 2
	}
	page.Unlock()
	if n == 0 {
		return false
	}
	// 主循环已为第一条预留了 2 字节，并会给它计数。
	s.next += 2 * (n - 1)
	*s.steps += n - 1
	s.retire(s.inhibit, n-1)
	return true
}
