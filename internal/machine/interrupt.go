package machine

// CLINT 为当前 hart 提供计时器和软件中断。
type CLINT struct {
	Base     uint64 // 物理起始地址
	MTime    uint64 // 当前计时值
	MTimeCmp uint64 // 计时值达到此值时，机器定时器中断挂起
	MSIP     bool   // 机器软件中断是否挂起
}

// PLIC 接收串口等外设的中断。初版用一个 uint64 表示中断源集合，
// 第 n 位对应编号 n，编号 0 保留。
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
