.text
    .globl _start
_start:
    auipc x5, 0           # x5 = RAM 基地址
    .option rvc
    c.li x8, 10           # 倒数到 0
    c.li x9, 0            # 累加器
loop:
    c.add x9, x8
    c.addi x8, -1
    c.bnez x8, loop       # 不为 0 时回到 loop

    .option norvc
    sd x9, 64(x5)         # 将 55 存入 RAM
    ld x10, 64(x5)        # 读回 55
    fcvt.d.l f1, x10      # 转为双精度
    fadd.d f2, f1, f1     # 55.0 + 55.0
    fcvt.l.d x11, f2      # x11 = 110
