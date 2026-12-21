package httpapi

// 试听缓存已统一到 internal/playback.Cache：playCache 与 playbackLogf 在
// server_runtime.go 中初始化，handler/测试直接调用对应方法，不再经过本文件转发。
