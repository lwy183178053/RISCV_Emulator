package machine

// UART 是串口。命令行输入和输出都可以通过它传递。
type UART struct {
	Base               uint64 // 设备寄存器的物理起始地址
	IRQ                uint32 // 连接到 PLIC 的中断源编号
	RX                 []byte // 等待 CPU 读取的字节
	TX                 []byte // 等待发送到终端的字节
	ier, lcr, mcr, scr byte
	dll, dlm           byte // DLAB 置位时访问分频寄存器
	fifo, txIRQ        bool
}

// Keyboard 保存当前按下的按键编号，支持同时按下多个键。
type Keyboard struct {
	Pressed []uint16
}

// Mouse 保存相对移动量、滚轮变化量和按键状态。
type Mouse struct {
	DX, DY              int32
	Wheel               int32
	Left, Middle, Right bool
}
