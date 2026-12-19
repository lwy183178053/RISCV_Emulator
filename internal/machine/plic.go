package machine

import (
	"fmt"
	"math/bits"
)

// PLIC 接收外设中断。位图的第 n 位代表中断源 n，编号 0 保留。
type PLIC struct {
	Base     uint64
	Pending  uint64     // 正在等待处理的中断
	active   uint64     // 已领取、尚未完成的中断
	Priority [64]uint32 // 每个中断源的优先级

	M PLICContext // 发给 M 模式的中断配置
	S PLICContext // 发给 S 模式的中断配置
}

// PLICContext 决定一个目标接收哪些外部中断。
type PLICContext struct {
	Enabled   uint64 // 允许接收的中断源
	Threshold uint32 // 中断优先级必须高于此值
}

func (p *PLIC) raise(id uint32) {
	bit := uint64(1) << id
	if id != 0 && p.active&bit == 0 {
		p.Pending |= bit
	}
}

// 同优先级时先处理编号小的中断，优先级为零表示禁用。
func (p *PLIC) best(ctx *PLICContext) int {
	id := 0
	for set := p.Pending & ctx.Enabled; set != 0; set &= set - 1 {
		n := bits.TrailingZeros64(set)
		if p.Priority[n] > p.Priority[id] {
			id = n
		}
	}
	return id
}

func (p *PLIC) notify(ctx *PLICContext) bool {
	return p.Priority[p.best(ctx)] > ctx.Threshold
}

// 32 位寄存器。上下文 0 对应 M，1 对应 S。
func (p *PLIC) access(offset uint64, v uint32, write bool) (uint64, error) {
	switch {
	case offset < 64*4:
		id := offset / 4
		if write && id != 0 {
			p.Priority[id] = v & 7
		}
		return uint64(p.Priority[id]), nil
	case offset == 0x1000 || offset == 0x1004:
		return p.Pending >> ((offset & 4) * 8) & 0xffffffff, nil
	case offset == 0x2000 || offset == 0x2004 || offset == 0x2080 || offset == 0x2084:
		ctx := &p.M
		if offset >= 0x2080 {
			ctx = &p.S
		}
		shift := (offset & 4) * 8
		if write {
			ctx.Enabled = ctx.Enabled&^(uint64(0xffffffff)<<shift) | uint64(v)<<shift
			ctx.Enabled &^= 1
		}
		return ctx.Enabled >> shift & 0xffffffff, nil
	case offset == 0x200000 || offset == 0x200004 || offset == 0x201000 || offset == 0x201004:
		ctx := &p.M
		if offset >= 0x201000 {
			ctx = &p.S
		}
		if offset&4 == 0 {
			if write {
				ctx.Threshold = v & 7
			}
			return uint64(ctx.Threshold), nil
		}
		if write { // complete，设备仍然拉高中断线时，下一步重新挂起
			p.active &^= ctx.Enabled & (uint64(1) << v)
			return 0, nil
		}
		// claim 不受阈值影响，领取时同时清除 pending。
		id := p.best(ctx)
		if id != 0 {
			p.Pending &^= 1 << id
			p.active |= 1 << id
		}
		return uint64(id), nil
	}
	return 0, fmt.Errorf("未知 PLIC 寄存器 %#x", offset)
}
