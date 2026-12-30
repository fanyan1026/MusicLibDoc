// Package path 收口音乐根分类、真实路径边界与软链白名单策略。
//
// 本包只依赖 internal/core 与 internal/atomicfs，不得反向 import internal/store；
// 白名单目标快照与版本由本包持有，store 负责在配置变更时同步它并递增配置快照版本。
// 公开类型与入口继续通过 internal/store 的类型别名和门面暴露，外部调用方无需改导入路径。
package path
