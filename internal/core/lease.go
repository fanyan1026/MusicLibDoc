package core

// 手动写入槽位超时的统一文案。内部术语“占用/租约/回收”用户看不懂，
// 所有入口统一说“写入排队超时”，并与前端 @api/manual_write_lease_expired 保持同口径。
const (
	ManualWriteLeaseShort = "写入排队超时"
	ManualWriteLeaseMsg   = ManualWriteLeaseShort + "，操作已中止，请确认文件状态后重试"
)
