# ADR 0003：目录遍历与文件事务的唯一实现点

> 状态：已落地。本文只记录决策；当前实施状态、验证基线与逐文件例外以 [REFACTORING.md](../REFACTORING.md) 和 [MODULES.md](../MODULES.md) 为准。

## 背景

扫描、实时监控与目录体检曾各自实现目录遍历、软链授权、重复目录去重与跳过分类；配置写入、标签写入、歌词写入与整理落盘也曾各自处理 staging、fsync、备份、覆盖/不覆盖发布与失败恢复。同类规则多份实现会在边界条件（软链环、跨卷、Windows 占位文件、断电恢复）上产生行为漂移。

## 决策

### 目录遍历：`internal/fswalk`

- 扫描、监听、`store/dirprobe`、`organize/collect` 与 `library/relocate` 共用 `fswalk.Walk`；CUE 限深/ACL 遍历与独立诊断 CLI 作为逐文件例外保留专用遍历；目录身份去重使用 `atomicfs.DirVisitSet`，普通文件不参与按文件标识查重。
- 节点类型优先使用 `DirEntry.Type()`，只有回调确实需要大小/时间等元数据时才调用 `Info`；文件型软链与断链仍按需解析。
- 目录软链是否跟进由调用方传入的 `LinkAllowed` 策略决定，策略本身来自 `store.RootPolicy`；跳过原因由调用方用显式字段记录（例如扫描跳过目录区分 `unauthorized`、`benign` 与读取失败），不再比较错误字符串。
- `fsnotify` 的订阅、重试与事件归一化只放在监听模块内，业务包不直接创建 watcher。

### 文件事务：`internal/filetx` + `internal/atomicfs`

- 所有需要保证“旧文件完整或新文件完整”的写入按统一顺序执行：`Stage → Verify → Backup（如需）→ Publish → SyncDir → Recover`；域代码只负责内容生成与校验回调。
- `atomicfs` 独占底层原子写、无覆盖/覆盖发布、重命名重试与目录 fsync；`filetx` 独占 staging 生命周期、备份、发布策略与崩溃恢复清单。业务包不得直接调用 `os.Rename` 或私自实现临时文件替换。
- 失败时保留原文件与可恢复清单，审计只在确实发生提交或共享 staging 被外部改动时记录；不得用“失败后再走一套修复分支”替代事务原语。

## 约束

- `tools/check_primitive_calls.py` 约束 `os.Rename`、`fsnotify`、`filepath.EvalSymlinks` 的散落调用；`tools/check_legacy_path_calls.py` 禁止生产代码新增旧路径接口。
- 路径判定统一走 `store.RootPolicy`；批量任务复用同一份策略快照，不在循环内重复编译根列表/白名单。
- 遍历与事务原语的修改必须有不变量测试覆盖：目录去重/软链拒绝/跳过分类、故障注入下各提交步骤失败与恢复、并发写入不丢更新。

## 后果

正面：扫描/监听/体检的遍历语义一致；写入链路只有一套恢复与审计逻辑，边界修复只需改原语；目录遍历与文件事务都有独立门禁防止旧模式回流。

代价：原语需要保持较小的选项面，特殊场景通过回调（`LinkAllowed`、`OnFile`、校验函数）表达，而不是在原语里继续堆业务分支。
