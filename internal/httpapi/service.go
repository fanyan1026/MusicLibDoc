package httpapi

// svc 是应用服务层的进程级实例。
//
// httpapi 的 handler 目前是包级函数，没有 Server 结构体可挂依赖，所以先放一个
// 包级实例过渡；下一步（服务层铺开时）会把它收进 Server 的依赖字段里。
// 现阶段好处已经很实在：读模型（缓存 + 视图投影）只有一份实现，
// handler 里不再直接摆 scan/jobs 的取数细节。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/app"
)

var svc = app.New()
