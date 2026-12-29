package core

// 网络端口范围的唯一判定：监听端口、CLI/环境变量端口、SMTP 端口等统一走这里。
const (
	MinPort = 1
	MaxPort = 65535
)

// ValidPort 判断端口是否在 1..65535 的合法 TCP/UDP 端口范围。
func ValidPort(port int) bool {
	return port >= MinPort && port <= MaxPort
}
