package core

// RawObj 是旧 JSON/配置/曲库原始记录的唯一动态对象边界类型。
// 业务层优先使用领域 struct；只有字段由外部协议或历史数据决定的场景
// 才允许使用该别名，禁止在新增业务接口上扩散裸 map。
type RawObj = map[string]any

// rawObj 保留给 core 内部既有辅助函数使用。
type rawObj = RawObj
