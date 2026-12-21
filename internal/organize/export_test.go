package organize

import "time"

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// RegionStamp 是给前端看的「识别于」时间。
func RegionStamp() int64 { return time.Now().Unix() }
