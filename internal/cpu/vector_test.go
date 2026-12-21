package cpu

import "testing"

func TestVectorConfig(t *testing.T) {
	c, r := setup()
	r.Write(c.PC, 4, 0xc0027557) // vsetivli a0,4,e8,m1,tu,mu
	_, err := c.Step()
	requireFault(t, err, 2, 0xc0027557)
	if _, ok := c.readCSR(vlenb); ok {
		t.Fatal("VS=Off 时向量 CSR 也应禁用")
	}
	c.CSR[mstatus] |= vs
	runWord(t, c, 0x00307557) // vsetvli a0,zero,e8,m8
	if b, _ := c.readCSR(vlenb); b != 16 || c.X[10] != 128 {
		t.Fatal("错误的 VLEN 或 VLMAX")
	}
	runWord(t, c, 0xc0027557)
	runWord(t, c, 0x00907057) // 保持 VLMAX，切换到 e16,m2
	if c.CSR[vl] != 4 || c.CSR[vtype] != 9 {
		t.Fatal("vsetvli x0,x0 应保持 vl")
	}
	c.X[11], c.X[12] = 1, 1<<32
	runWord(t, c, 0x80c5f557) // vsetvl 检查完整的 XLEN
	if c.CSR[vtype] != vill || c.X[10] != 0 {
		t.Fatal("不支持的 vtype 必须置 vill 并清零 vl")
	}
	c.X[11] = r.Base + 128
	r.Write(c.X[11], 8, 0x12345678)
	runWord(t, c, 0x02858407) // vl1re8.v 不依赖 vtype
	if c.V[16] != 0x12345678 {
		t.Fatal("vill 不得阻止整寄存器恢复")
	}
}

func TestVectorInteger(t *testing.T) {
	c, r := setup()
	c.CSR[mstatus] |= vs
	runWord(t, c, 0xc0027557)
	c.V[0], c.V[16], c.V[32], c.V[48] = 5, 0x0403027f, 0x01010101, 0xaaaaaaaaaaaaaaaa
	runWord(t, c, 0x00880c57) // vadd.vv v24,v8,v16,v0.t
	if c.V[48] != 0xaaaaaaaaaa04aa80 {
		t.Fatalf("掩码或尾部被覆盖 %#x", c.V[48])
	}
	runWord(t, c, 0x86880c57) // vsadd.vv
	c.writeCSR(vxrm, 1)
	if c.CSR[vcsr] != 3 || c.vget(24, 0, 8) != 0x7f {
		t.Fatal("饱和标记应和 vxrm 共享 vcsr")
	}
	runWord(t, c, 0xaa80bc57) // vssrl.vi，3/2 和 127/2 都舍入到偶数
	if c.vget(24, 0, 32) != 0x02020140 {
		t.Fatal("定点舍入错误")
	}
	runWord(t, c, 0xd681bc57) // vwsll.vi v24,v8,3
	if c.V[48] != 0x00200018001003f8 {
		t.Fatal("扩宽移位写回宽度错误")
	}
	c.writeCSR(vstart, 1)
	r.Write(c.PC, 4, 0xc68824d7) // vwadd.vv v9,v8,v16，双寄存器组未对齐
	_, err := c.Step()
	requireFault(t, err, 2, 0xc68824d7)
	if c.CSR[vstart] != 1 {
		t.Fatal("非法指令不应重置 vstart")
	}
	runWord(t, c, 0x42066c57) // vmv.s.x，元素 0 已完成
	if c.CSR[vstart] != 0 || c.vget(24, 0, 16) != 0x3f8 {
		t.Fatal("标量写入忽略了重启位置")
	}
	runWord(t, c, 0x01307557)    // e32,m8
	r.Write(c.PC, 4, 0x53e82c57) // viota.m v24,v30，源掩码落在目标 v24–v31 内
	_, err = c.Step()
	requireFault(t, err, 2, 0x53e82c57)
}

func TestVectorWidenOverlap(t *testing.T) {
	c, r := setup()
	c.CSR[mstatus] |= vs
	runWord(t, c, 0xc1027557) // e32,m1
	c.V[18], c.V[19] = 0x0000000200000001, 0xfffffffc00000003
	runWord(t, c, 0xc6982457) // vwadd.vv v8,v9,v16，窄源可以位于目标高端
	if c.V[16] != 1 || c.V[17] != 2 || c.V[18] != 3 || c.V[19] != ^uint64(3) {
		t.Fatal("扩宽时覆盖了尚未读取的源元素")
	}
	// 乘加还要读取旧的 v8–v9，不能同时把 v9 当作窄源。
	for _, code := range []uint64{
		0xc6882457, // vwadd.vv v8,v8,v16，低端重叠
		0xf3049457, // vfwmacc.vv v8,v9,v16，vs1 高端重叠
		0xf6982457, // vwmacc.vv v8,v16,v9，vs2 高端重叠
	} {
		r.Write(c.PC, 4, code)
		_, err := c.Step()
		requireFault(t, err, 2, code)
	}
}

func TestVectorClip(t *testing.T) {
	c, _ := setup()
	c.CSR[mstatus] |= vs
	runWord(t, c, 0xc0027557)
	c.writeCSR(vxrm, 1) // RNE
	c.writeCSR(vstart, 1)
	c.V[0], c.V[16], c.V[48] = 0b1011, 0xfeff0100fffd0100, 0xaaaaaaaa
	runWord(t, c, 0xbc80bc57) // vnclip.wi v24,v8,1,v0.t
	// 两个 256 都被跳过，-3/2 和 -257/2 舍入到偶数，均未饱和。
	if c.V[48] != 0x80aafeaa || c.CSR[vcsr] != 2 {
		t.Fatal("跳过的元素不应写回或产生饱和标志")
	}
	c.V[16] = 255
	runWord(t, c, 0xbc80bc57)
	if c.V[48]&255 != 127 || c.CSR[vcsr] != 3 {
		t.Fatal("255/2 应先舍入到 128，再饱和到 127")
	}
}

func TestVectorRestart(t *testing.T) {
	c, r := setup()
	c.CSR[mstatus] |= vs | mIE
	runWord(t, c, 0xc0027557)
	end := r.Base + uint64(len(r.Data))
	c.X[11] = end - 2
	r.Write(end-2, 2, 0x2211)
	r.Write(c.PC, 4, 0x02058407) // vle8.v v8,(a1)
	_, err := c.Step()
	requireFault(t, err, 5, end)
	if c.CSR[vstart] != 2 || c.V[16] != 0x2211 {
		t.Fatal("未记录前两个已完成的元素")
	}
	c.X[11] = end - 4
	r.Write(end-4, 4, 0x4433ffff)
	runWord(t, c, 0x02058407)
	if c.CSR[vstart] != 0 || c.V[16] != 0x44332211 {
		t.Fatal("重新执行时覆盖了已完成的元素")
	}
	c.writeCSR(tdata1, 2<<60|1<<6|readPerm)
	c.writeCSR(tdata2, end-2)
	r.Write(c.PC, 4, 0x03058407) // vle8ff.v 不能把调试断点当作短读
	_, err = c.Step()
	requireFault(t, err, 3, end-2)
	c.writeCSR(tdata1, 0)
	c.X[11] = end - 3
	runWord(t, c, 0x03058407)
	if c.CSR[vstart] != 0 || c.CSR[vl] != 3 {
		t.Fatal("故障后应缩短 vl 并清除 vstart")
	}
}

func TestVectorSegmentRestart(t *testing.T) {
	s, r := paged(t)
	s.CSR[mstatus] |= vs
	s.PC, s.CSR[stvec], s.CSR[medeleg] = 0x100, 0x108, 1<<15
	s.X[11], s.V[0], s.V[60], s.V[62] = 0xffb, 0b1101, 0x44332211, 0x88776655
	r.Write(r.Base+0x2000, 8, r.Base>>2|0xc0f|pteA|pteD)
	r.Write(r.Base+0x3100, 4, 0xc0727557) // vsetivli a0,4,e8,mf2
	r.Write(r.Base+0x3104, 4, 0x20058f27) // vsseg2e8.v v30,(a1),v0.t
	r.Write(r.Base+0x3108, 4, 0x12000073) // sfence.vma
	r.Write(r.Base+0x310c, 4, 0x10200073) // sret
	// 段 0 已写入，段 1 被掩码跳过，段 2 的第二个字节跨到 A/D 未置位的下一页。
	for range 2 {
		if _, err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if s.CSR[scause] != 15 || s.CSR[stval] != 0x1000 || s.CSR[sepc] != 0x104 || s.CSR[vstart] != 2 {
		t.Fatal("vstart 应记录出错段号，sepc 应指向段存储指令")
	}
	if got, _ := r.Read(r.Base+0x3ffb, 4); got != 0x5511 {
		t.Fatalf("前两段写入错误 %#x", got)
	}
	r.Write(r.Base+0x2008, 8, r.Base>>2|0x1407|pteA|pteD)
	r.Write(r.Base+0x3ffb, 4, 0xdeadbeef)
	for range 3 { // 刷新页表、返回并重试
		if _, err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.read(0xffb, 8, readPerm); err != nil || got != 0x88447733deadbeef || s.CSR[vstart] != 0 {
		t.Fatalf("段存储恢复错误 %#x，vstart=%d，%v", got, s.CSR[vstart], err)
	}
}

func TestVectorFloat(t *testing.T) {
	c, _ := setup()
	c.CSR[mstatus] |= vs
	runWord(t, c, 0xc0827557) // e16,m1
	c.V[16] = 0xc0003c00
	runWord(t, c, 0x4a861c57) // vfwcvt.f.f.v，1 和 -2
	if c.V[48] != 0xc00000003f800000 {
		t.Fatal("半精度扩宽转换错误")
	}
	runWord(t, c, 0xc1027557) // e32,m1
	c.V[0], c.V[16], c.V[32] = 1, 0x3f8000003f800000, 0x40000000
	runWord(t, c, 0x80881c57) // vfdiv.vv，掩码关闭的除零不能产生浮点标志
	if c.CSR[fcsr] != 0 || c.vget(24, 0, 32) != 0x3f000000 {
		t.Fatal("掩码浮点运算错误")
	}
	c.V[16] = 0x7f76543200718abc
	runWord(t, c, 0x4e821c57) // V 1.0 VFRSQRT7 与 VFREC7 范例
	if c.V[48] != 0x1f8200005f080000 {
		t.Fatalf("平方根倒数 %#x", c.V[48])
	}
	runWord(t, c, 0x4e829c57)
	if c.V[48] != 0x002140007e900000 {
		t.Fatalf("倒数 %#x", c.V[48])
	}
}
