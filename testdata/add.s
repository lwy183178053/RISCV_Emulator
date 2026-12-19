    .text
    .option norvc          # 固定使用 32 位指令，方便逐条对照
    .globl _start
_start:
    addi x1, x0, 10
    addi x2, x0, 20
    add  x3, x1, x2
