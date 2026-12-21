package cpu

import sf "github.com/lwy183178053/RISCV_Emulator/internal/softfloat"

var single = &sf.Single
var double = &sf.Double
var half = &sf.Half

var floatOps = []operation{
	{0x0000707F, 0x00002007, fp(single, fload)},                // FLW
	{0x0000707F, 0x00002027, fp(single, fstore)},               // FSW
	{0x0600007F, 0x00000043, fp(single, fma)},                  // FMADD.S
	{0x0600007F, 0x00000047, fp(single, fma)},                  // FMSUB.S
	{0x0600007F, 0x0000004B, fp(single, fma)},                  // FNMSUB.S
	{0x0600007F, 0x0000004F, fp(single, fma)},                  // FNMADD.S
	{0xFE00007F, 0x00000053, fp(single, rounded(single.Add))},  // FADD.S
	{0xFE00007F, 0x08000053, fp(single, rounded(single.Sub))},  // FSUB.S
	{0xFE00007F, 0x10000053, fp(single, rounded(single.Mul))},  // FMUL.S
	{0xFE00007F, 0x18000053, fp(single, rounded(single.Div))},  // FDIV.S
	{0xFFF0007F, 0x58000053, fp(single, sqrt)},                 // FSQRT.S
	{0xFE00707F, 0x20000053, fp(single, signInject)},           // FSGNJ.S
	{0xFE00707F, 0x20001053, fp(single, signInject)},           // FSGNJN.S
	{0xFE00707F, 0x20002053, fp(single, signInject)},           // FSGNJX.S
	{0xFE00707F, 0x28000053, fp(single, minMax)},               // FMIN.S
	{0xFE00707F, 0x28001053, fp(single, minMax)},               // FMAX.S
	{0xFFF0007F, 0xC0000053, fp(single, toInt(32, false))},     // FCVT.W.S
	{0xFFF0007F, 0xC0100053, fp(single, toInt(32, true))},      // FCVT.WU.S
	{0xFFF0707F, 0xE0000053, fp(single, moveToX)},              // FMV.X.W
	{0xFE00707F, 0xA0002053, fp(single, compare)},              // FEQ.S
	{0xFE00707F, 0xA0001053, fp(single, compare)},              // FLT.S
	{0xFE00707F, 0xA0000053, fp(single, compare)},              // FLE.S
	{0xFFF0707F, 0xE0001053, fp(single, classify)},             // FCLASS.S
	{0xFFF0007F, 0xD0000053, fp(single, fromInt(32, false))},   // FCVT.S.W
	{0xFFF0007F, 0xD0100053, fp(single, fromInt(32, true))},    // FCVT.S.WU
	{0xFFF0707F, 0xF0000053, fp(single, moveToF)},              // FMV.W.X
	{0xFFF0007F, 0xC0200053, fp(single, toInt(64, false))},     // FCVT.L.S
	{0xFFF0007F, 0xC0300053, fp(single, toInt(64, true))},      // FCVT.LU.S
	{0xFFF0007F, 0xD0200053, fp(single, fromInt(64, false))},   // FCVT.S.L
	{0xFFF0007F, 0xD0300053, fp(single, fromInt(64, true))},    // FCVT.S.LU
	{0x0000707F, 0x00003007, fp(double, fload)},                // FLD
	{0x0000707F, 0x00003027, fp(double, fstore)},               // FSD
	{0x0600007F, 0x02000043, fp(double, fma)},                  // FMADD.D
	{0x0600007F, 0x02000047, fp(double, fma)},                  // FMSUB.D
	{0x0600007F, 0x0200004B, fp(double, fma)},                  // FNMSUB.D
	{0x0600007F, 0x0200004F, fp(double, fma)},                  // FNMADD.D
	{0xFE00007F, 0x02000053, fp(double, rounded(double.Add))},  // FADD.D
	{0xFE00007F, 0x0A000053, fp(double, rounded(double.Sub))},  // FSUB.D
	{0xFE00007F, 0x12000053, fp(double, rounded(double.Mul))},  // FMUL.D
	{0xFE00007F, 0x1A000053, fp(double, rounded(double.Div))},  // FDIV.D
	{0xFFF0007F, 0x5A000053, fp(double, sqrt)},                 // FSQRT.D
	{0xFE00707F, 0x22000053, fp(double, signInject)},           // FSGNJ.D
	{0xFE00707F, 0x22001053, fp(double, signInject)},           // FSGNJN.D
	{0xFE00707F, 0x22002053, fp(double, signInject)},           // FSGNJX.D
	{0xFE00707F, 0x2A000053, fp(double, minMax)},               // FMIN.D
	{0xFE00707F, 0x2A001053, fp(double, minMax)},               // FMAX.D
	{0xFFF0007F, 0x40100053, fp(single, convertFloat(double))}, // FCVT.S.D
	{0xFFF0007F, 0x42000053, fp(double, convertFloat(single))}, // FCVT.D.S
	{0xFE00707F, 0xA2002053, fp(double, compare)},              // FEQ.D
	{0xFE00707F, 0xA2001053, fp(double, compare)},              // FLT.D
	{0xFE00707F, 0xA2000053, fp(double, compare)},              // FLE.D
	{0xFFF0707F, 0xE2001053, fp(double, classify)},             // FCLASS.D
	{0xFFF0007F, 0xC2000053, fp(double, toInt(32, false))},     // FCVT.W.D
	{0xFFF0007F, 0xC2100053, fp(double, toInt(32, true))},      // FCVT.WU.D
	{0xFFF0007F, 0xD2000053, fp(double, fromInt(32, false))},   // FCVT.D.W
	{0xFFF0007F, 0xD2100053, fp(double, fromInt(32, true))},    // FCVT.D.WU
	{0xFFF0007F, 0xC2200053, fp(double, toInt(64, false))},     // FCVT.L.D
	{0xFFF0007F, 0xC2300053, fp(double, toInt(64, true))},      // FCVT.LU.D
	{0xFFF0707F, 0xE2000053, fp(double, moveToX)},              // FMV.X.D
	{0xFFF0007F, 0xD2200053, fp(double, fromInt(64, false))},   // FCVT.D.L
	{0xFFF0007F, 0xD2300053, fp(double, fromInt(64, true))},    // FCVT.D.LU
	{0xFFF0707F, 0xF2000053, fp(double, moveToF)},              // FMV.D.X

	// Zfhmin 只传输和转换半精度，计算可先扩宽到单精度或双精度。
	{0x0000707F, 0x00001007, fp(half, fload)},                // FLH
	{0x0000707F, 0x00001027, fp(half, fstore)},               // FSH
	{0xFFF0707F, 0xE4000053, fp(half, moveToX)},              // FMV.X.H
	{0xFFF0707F, 0xF4000053, fp(half, moveToF)},              // FMV.H.X
	{0xFFF0007F, 0x40200053, fp(single, convertFloat(half))}, // FCVT.S.H
	{0xFFF0007F, 0x44000053, fp(half, convertFloat(single))}, // FCVT.H.S
	{0xFFF0007F, 0x42200053, fp(double, convertFloat(half))}, // FCVT.D.H
	{0xFFF0007F, 0x44100053, fp(half, convertFloat(double))}, // FCVT.H.D

	// Zfa 的单精度和双精度指令。
	{0xFFF0707F, 0xF0100053, fp(single, floatImmediate)}, // FLI.S
	{0xFFF0707F, 0xF2100053, fp(double, floatImmediate)}, // FLI.D
	{0xFE00607F, 0x28002053, fp(single, minMax)},         // FMINM.S / FMAXM.S
	{0xFE00607F, 0x2A002053, fp(double, minMax)},         // FMINM.D / FMAXM.D
	{0xFFE0007F, 0x40400053, fp(single, floatRound)},     // FROUND.S / FROUNDNX.S
	{0xFFE0007F, 0x42400053, fp(double, floatRound)},     // FROUND.D / FROUNDNX.D
	{0xFE00607F, 0xA0004053, fp(single, compare)},        // FLEQ.S / FLTQ.S
	{0xFE00607F, 0xA2004053, fp(double, compare)},        // FLEQ.D / FLTQ.D
	{0xFFF0707F, 0xC2801053, fp(double, convertMod)},     // FCVTMOD.W.D
}

// 只传递两个指针，避免每条浮点指令都在堆上分配临时对象。
type fpStep struct {
	*step
	format *sf.Format
}

func fp(f *sf.Format, run func(fpStep) error) handler {
	return func(s *step) error {
		if !s.floatEnabled() {
			return s.illegal()
		}
		return run(fpStep{s, f})
	}
}

// 窄精度浮点数的高位须全为 1。按位搬运和存储直接读原始位。
func (s fpStep) readF(reg uint32) uint64 {
	v := s.F[reg]
	mask := s.format.Sign*2 - 1
	if v|mask != ^uint64(0) {
		return s.format.NaN
	}
	return v & mask
}
func (s fpStep) putF(v, flags uint64) error {
	v |= ^(s.format.Sign*2 - 1)
	s.F[s.i.rd()] = v
	s.CSR[fcsr] |= flags
	s.dirtyFloat()
	return nil
}
func (s fpStep) integerResult(v, flags uint64) error {
	if flags != 0 {
		s.CSR[fcsr] |= flags
		s.dirtyFloat()
	}
	return s.putX(v)
}

// rm 为 7 时使用 frm 的动态舍入模式，其余合法值直接指定舍入方式。
func (s fpStep) mode() (sf.Mode, error) {
	rm := s.i.funct3()
	if rm == 7 {
		rm = uint32(s.CSR[fcsr]>>5) & 7
	}
	if rm > 4 {
		return 0, s.illegal()
	}
	return sf.Mode(rm), nil
}

func (s fpStep) size() int {
	if s.format == half {
		return 2
	}
	if s.format == single {
		return 4
	}
	return 8
}

func fload(s fpStep) error {
	v, err := s.loadReg(s.size())
	if err != nil {
		return err
	}
	return s.putF(v, 0)
}

func fstore(s fpStep) error {
	return s.store(s.src1()+s.i.immS(), s.size(), s.F[s.i.rs2()])
}

func rounded(fn func(uint64, uint64, sf.Mode) (uint64, uint64)) func(fpStep) error {
	return func(s fpStep) error {
		rm, err := s.mode()
		if err != nil {
			return err
		}
		return s.putF(fn(s.readF(s.i.rs1()), s.readF(s.i.rs2()), rm))
	}
}
func sqrt(s fpStep) error {
	rm, err := s.mode()
	if err != nil {
		return err
	}
	return s.putF(s.format.Sqrt(s.readF(s.i.rs1()), rm))
}
func fma(s fpStep) error {
	rm, err := s.mode()
	if err != nil {
		return err
	}
	a, b, c := s.readF(s.i.rs1()), s.readF(s.i.rs2()), s.readF(uint32(s.i>>27))
	// opcode[3] 取反乘积，opcode[2] 取反加数。
	if s.i&8 != 0 {
		a ^= s.format.Sign
	}
	if s.i&4 != 0 {
		c ^= s.format.Sign
	}
	return s.putF(s.format.FMA(a, b, c, rm))
}
func signInject(s fpStep) error {
	a, b := s.readF(s.i.rs1()), s.readF(s.i.rs2())
	sign := b & s.format.Sign
	if s.i.funct3() == 1 {
		sign ^= s.format.Sign
	}
	if s.i.funct3() == 2 {
		sign ^= a & s.format.Sign
	}
	return s.putF(a&^s.format.Sign|sign, 0)
}
func minMax(s fpStep) error {
	a, b := s.readF(s.i.rs1()), s.readF(s.i.rs2())
	if s.i.funct3()&2 != 0 {
		return s.putF(s.format.MinMaxM(a, b, s.i.funct3()&1 != 0))
	}
	return s.putF(s.format.MinMax(a, b, s.i.funct3() == 1))
}
func compare(s fpStep) error {
	return s.integerResult(s.format.Compare(s.readF(s.i.rs1()), s.readF(s.i.rs2()), s.i.funct3()))
}
func classify(s fpStep) error { return s.putX(s.format.Class(s.readF(s.i.rs1()))) }
func moveToX(s fpStep) error {
	return s.putX(sext(s.F[s.i.rs1()], 8*s.size()))
}
func moveToF(s fpStep) error { return s.putF(s.src1(), 0) }

func toInt(width int, unsigned bool) func(fpStep) error {
	return func(s fpStep) error {
		rm, err := s.mode()
		if err != nil {
			return err
		}
		v, flags := s.format.ToInt(s.readF(s.i.rs1()), width, unsigned, rm)
		if width == 32 {
			v = word(v)
		}
		return s.integerResult(v, flags)
	}
}
func fromInt(width int, unsigned bool) func(fpStep) error {
	return func(s fpStep) error {
		rm, err := s.mode()
		if err != nil {
			return err
		}
		return s.putF(s.format.FromInt(s.src1(), width, unsigned, rm))
	}
}
func convertFloat(src *sf.Format) func(fpStep) error {
	return func(s fpStep) error {
		rm, err := s.mode()
		if err != nil {
			return err
		}
		in := fpStep{s.step, src}
		return s.putF(s.format.Convert(*src, in.readF(s.i.rs1()), rm))
	}
}
func floatImmediate(s fpStep) error { return s.putF(s.format.Immediate(s.i.rs1()), 0) }
func floatRound(s fpStep) error {
	rm, err := s.mode()
	if err != nil {
		return err
	}
	return s.putF(s.format.RoundIntegral(s.readF(s.i.rs1()), rm, s.i.rs2() == 5))
}
func convertMod(s fpStep) error {
	value, flags := s.format.ModWord(s.readF(s.i.rs1()))
	return s.integerResult(word(value), flags)
}
