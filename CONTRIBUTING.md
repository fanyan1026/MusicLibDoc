# Contributing

感谢你愿意改进歌词医生。这个项目主要面向 fnOS / NAS 本地音乐库，改动会直接接触用户的音频和歌词文件，所以请优先保证安全和可回滚。

## 开发环境

- Go 1.22+
- Python 3.9+（仅打包 FPK 时需要）
- 可选：本地 fnOS 设备或 Linux 虚拟机，用于验证 FPK 安装和网关行为

```bash
go test ./...
go vet ./...
go build -trimpath -o build/MusicLibDoc .
python3 tools/build_fpk.py
```

## 提交前检查

- 新增逻辑尽量补测试，至少覆盖正常路径和失败路径。
- 不要提交 `build/`、`dist/`、`*.fpk`、`*.exe`、真实 `config.json`、`tracks.json`、日志或 Cookie。
- 不要在测试里写本机绝对路径；用 `t.TempDir()` 或相对路径。
- 涉及文件写入的改动必须考虑备份、路径边界和失败回滚。
- 涉及 Cookie / 登录态的改动，请用假 Cookie 做测试，不要贴真实账号信息。
- UI 改动请附截图，并说明浅色 / 深色、桌面 / 窄屏是否都检查过。

## Pull Request

1. Fork 仓库并从 `main` 开分支。
2. 提交信息尽量说明「改了什么、为什么」。
3. 在 PR 描述里写清测试命令和验证结果。
4. 如果改动影响安装包，请说明是否需要重新打包 FPK。

## 问题反馈

- Bug 请使用 Bug Report 模板，附版本、fnOS 版本、架构、安装方式和脱敏日志。
- 功能建议请说明使用场景，不要只写「加个按钮」。
- 安全漏洞不要开公开 Issue，按 [SECURITY.md](SECURITY.md) 私下报告。

## 代码风格

- `gofmt` 格式化 Go 代码。
- 前端保持现有单页结构，避免引入构建链和额外运行时依赖。
- 注释解释「为什么」，不要重复代码字面意思。
- 用户可见文案保持简体中文；必要的平台术语保留原文。

## License

提交代码即表示你同意以本仓库的 MIT License 发布你的贡献。
