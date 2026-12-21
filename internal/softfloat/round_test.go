package softfloat

import (
	"math"
	"testing"
)

func TestHalfway(t *testing.T) {
	for mode, upward := range []bool{false, false, false, true, true} {
		got, flags := Single.Add(0x3f800000, 0x33800000, Mode(mode))
		want := uint64(0x3f800000)
		if upward {
			want++
		}
		if got != want || flags != NX {
			t.Errorf("rm=%d got %x/%x", mode, got, flags)
		}
	}
	v, flags := Double.Add(0x3ff0000000000001, 0x3ca0000000000000, RNE)
	if v != 0x3ff0000000000002 || flags != NX {
		t.Fatal("平分取偶错误")
	}
}

func TestSpecialValues(t *testing.T) {
	// 结果、标志都要一致。
	check := func(name string, want, wantFlags uint64) func(uint64, uint64) {
		return func(got, flags uint64) {
			t.Helper()
			if got != want || flags != wantFlags {
				t.Errorf("%s got %x/%x want %x/%x", name, got, flags, want, wantFlags)
			}
		}
	}
	check("负零", Double.Sign, 0)(Double.Sub(0, 0, RDN))
	check("零除零", Single.NaN, NV)(Single.Div(0, 0, RNE))
	check("除零", Double.inf, DZ)(Double.Div(math.Float64bits(2), 0, RNE))
	check("下溢", 0, UF|NX)(Single.Div(1, 0x40000000, RNE))
	check("精确次正规数", 1, 0)(Single.Div(2, 0x40000000, RNE))
	check("上溢", Single.inf-1, OF|NX)(Single.Mul(Single.inf-1, 0x40000000, RTZ))
	check("信号 NaN", 0, NV)(Single.MinMax(0x7f800001, 0, false))
	check("安静 NaN", 0, 0)(Double.Compare(Double.NaN, 0, 2))
	check("负数开根", Double.NaN, NV)(Double.Sqrt(math.Float64bits(-1), RNE))
	check("开根", 0x3ff6a09e667f3bcd, NX)(Double.Sqrt(math.Float64bits(2), RNE))
	check("NaN 转整数", 0x7fffffff, NV)(Double.ToInt(Double.NaN, 32, false, RNE))
	check("整数转单精度", 0x4b800000, NX)(Single.FromInt(16777217, 64, true, RNE))
	check("融合乘加", Single.NaN, NV)(Single.FMA(0, Single.inf, Single.NaN, RNE))
	// (1 + 2^-52)*(1 - 2^-52) - 1 = -2^-104，中间舍入会得到零。
	check("只舍入一次", math.Float64bits(-0x1p-104), 0)(Double.FMA(0x3ff0000000000001, 0x3feffffffffffffe, math.Float64bits(-1), RNE))
	// 两数指数相差超过 128，最小次正规数仍能影响定向舍入。
	const one = 0x3ff0000000000000
	check("向上舍入", one+1, NX)(Double.Add(one, 1, RUP))
	check("向下舍入", one-1, NX)(Double.Sub(one, 1, RDN))
	check("最大有限数开根", 0x5ff0000000000000, NX)(Double.Sqrt(Double.inf-1, RUP))
	check("无符号上限", 0x43f0000000000000, NX)(Double.FromInt(^uint64(0), 64, true, RNE))
	check("有符号下限", 1<<63, 0)(Double.ToInt(0xc3e0000000000000, 64, false, RNE))
	check("负小数舍入到零", 0, NX)(Double.ToInt(math.Float64bits(-0.25), 64, true, RTZ))
	check("负小数舍入后越界", 0, NV)(Double.ToInt(math.Float64bits(-0.25), 64, true, RDN))
	check("静默比较 qNaN", 0, 0)(Single.Compare(Single.NaN, 0, 4))
	check("静默比较 sNaN", 0, NV)(Single.Compare(0x7f800001, 0, 5))
	check("FMINM 传播 NaN", Single.NaN, 0)(Single.MinMaxM(0, Single.NaN, false))
	check("FROUND 保留负零", Double.Sign, 0)(Double.RoundIntegral(math.Float64bits(-0.25), RNE, false))
	check("FROUNDNX", math.Float64bits(2), NX)(Double.RoundIntegral(math.Float64bits(2.5), RNE, true))
	check("FCVTMOD 无穷", 0, NV)(Double.ModWord(Double.inf))
}

func TestHalfRoundTrip(t *testing.T) {
	// 所有 binary16 位模式都能精确扩宽；NaN 转换后只保留规范值。
	for h := uint64(0); h < 1<<16; h++ {
		want, flags := h, uint64(0)
		if h&0x7fff > 0x7c00 {
			want = Half.NaN
			if h&0x200 == 0 {
				flags = NV
			}
		}
		for _, format := range [...]Format{Single, Double} {
			x, exc := format.Convert(Half, h, RNE)
			got, loss := Half.Convert(format, x, RNE)
			if got != want || flags != exc || loss != 0 {
				t.Fatalf("half %#x -> %#x/%d -> %#x/%d", h, x, exc, got, loss)
			}
		}
	}
}
