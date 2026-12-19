.text
    .globl _start
_start:
    .option norvc
    auipc x1, 0            # RAM 基地址 0x80000000
    lui   x2, 0x10000      # 串口基地址 0x10000000
    addi  x3, x0, 65       # ASCII 字符 A
    sb    x3, 32(x1)       # 总线将第一个 SB 分发到 RAM
    lbu   x4, 32(x1)
    sb    x4, 0(x2)        # 第二个 SB 发到 UART
