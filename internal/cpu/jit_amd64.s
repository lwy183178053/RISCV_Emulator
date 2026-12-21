//go:build windows || linux

#include "textflag.h"

// 生成的代码不调用 Go、不操作栈。DI 指向 x16，所有寄存器均可用 8 位偏移访问。
TEXT ·enterBlock(SB), NOSPLIT, $0-48
	MOVQ entry+0(FP), AX
	MOVQ regs+8(FP), DI
	ADDQ $128, DI
	MOVQ env+16(FP), SI
	MOVQ budget+24(FP), DX
	CALL AX
	MOVQ AX, pc+32(FP)
	MOVQ DX, left+40(FP)
	RET
