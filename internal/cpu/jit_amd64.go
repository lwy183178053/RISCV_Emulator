//go:build windows || linux

package cpu

import (
	"bytes"
	"os"
	"sync/atomic"

	"github.com/lwy183178053/RISCV_Emulator/internal/memory"
)

// 多 hart 也有只有一个运行的轮次。为三种访存约束分别缓存代码。
type accessMode uint8

const (
	jitParallel accessMode = iota // 共享访存交给 Go 加锁
	jitAlone                      // 其他 hart 休眠，写入需检查页版本
	jitSingle                     // 单 hart 机器
)

// 每个 hart 独占自己的代码缓存，不跨线程改写可执行内存。
type jit struct {
	code   []byte
	used   int
	blocks []nativeBlock
	env    nativeEnv
	asm    emitter
	mode   accessMode
	// 并行时，按半字偏移记住上次无法编译的取指页和版本。
	skip [pageSize / 2]memory.CodePage
}

type nativeBlock struct {
	pc          uint64
	raw         []byte
	offset      uint32
	hits, count uint8
	stores      bool
	mode        accessMode
}

// 只把执行所需的翻译表和 RAM 交给本机代码，不能用客机地址直接索引宿主内存。
type nativeEnv struct {
	tlb               *translation
	ram               *byte
	base, codePage    uint64
	readTag, writeTag uint64
	versions          *atomic.Uint64
}

//go:noescape
func enterBlock(entry *byte, regs *[32]uint64, env *nativeEnv, budget uint64) (pc, left uint64)

func (c *CPU) EnableJIT() error {
	if c.jit != nil {
		return nil
	}
	slots := 16384
	if c.scratch.ram != nil && c.scratch.ram.SingleHart() {
		slots *= 4
	}
	cache, err := allocCode(slots * 256)
	if err != nil {
		return err
	}
	// 启动时检查宿主是否允许执行动态代码，以便在加载磁盘前报告配置错误。
	if err := protectCode(cache, true); err != nil {
		freeCode(cache)
		return err
	}
	c.jit = &jit{code: cache, blocks: make([]nativeBlock, slots)}
	return nil
}

func (c *CPU) CloseJIT() {
	if c.jit != nil {
		freeCode(c.jit.code)
		c.jit = nil
	}
}

// 只将写入范围涉及的页短暂改为可写，此时本 hart 一定在 Go 中。
func (j *jit) publish(data []byte) (uint32, error) {
	page := os.Getpagesize()
	if j.used+len(data) > len(j.code) {
		clear(j.blocks[:])
		j.used = 0
	}
	off := j.used
	pages := j.code[off&-page : (off+len(data)+page-1)&-page]
	if err := protectCode(pages, false); err != nil {
		return 0, err
	}
	copy(j.code[off:], data)
	if err := protectCode(pages, true); err != nil {
		return 0, err
	}
	j.used = (off + len(data) + 15) &^ 15
	return uint32(off), nil
}

// 特权切换、修改 CSR 均结束一轮执行，块内可以复用同一套权限标签。
func (j *jit) prepare(s *step) {
	direct, versions := s.ram.DirectPages()
	if !direct {
		j.mode = jitParallel
		return
	}
	j.mode = jitSingle
	if versions != nil {
		j.mode = jitAlone
	}
	j.env.tlb, j.env.ram = &s.tlb[0], &s.ram.Data[0]
	j.env.base, j.env.versions = s.ram.Base, versions
	j.env.readTag = s.dataTag | readPerm
	j.env.writeTag = s.dataTag | writePerm
}

const hot = 32

// 并行取指使用有版本号的只读副本。页被改写或替换后，重新核对机器码。
func (j *jit) eligible(s *step) bool {
	return s.fast && s.code.Data != nil && (j.mode != jitParallel || j.skip[(s.PC&pageMask)>>1] != s.code.CodePage)
}

func (j *jit) execute(s *step) bool {
	pc := s.PC
	b := &j.blocks[((pc>>1)^(pc>>17)^uint64(j.mode)<<13)&uint64(len(j.blocks)-1)]
	data := s.code.Data[pc&pageMask:]
	// 包括负缓存也核对客机代码。不同地址空间复用同一 PC 或运行时改写都安全。
	if b.pc != pc || b.mode != j.mode || b.hits == hot && (len(data) < len(b.raw) || !bytes.Equal(data[:len(b.raw)], b.raw)) {
		*b = nativeBlock{pc: pc, mode: j.mode}
	}
	if b.count == 0 {
		if b.hits >= hot {
			if j.mode == jitParallel {
				j.skip[(pc&pageMask)>>1] = s.code.CodePage
			}
			return false
		}
		b.hits++
		if b.hits != hot {
			return false
		}
		block, code := j.asm.translate(pc, data, j.mode)
		if len(code) == 0 {
			*b = block
			return false
		}
		off, err := j.publish(code)
		if err != nil {
			s.CloseJIT()
			return false
		}
		block.offset = off
		*b = block
	}
	budget := min(s.end-*s.steps, uint64(2048))
	if b.mode == jitParallel {
		budget = min(budget, 64)
	}
	if budget < uint64(b.count) || b.stores && s.reservation.size != 0 {
		return false
	}
	j.env.codePage = s.code.physical
	next, left := enterBlock(&j.code[b.offset], &s.X, &j.env, budget)
	if budget == left {
		return false
	}
	n := budget - left
	s.PC = next
	*s.steps += n
	return true
}
