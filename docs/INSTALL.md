# 安装与升级

## 环境要求

- fnOS 0.9.0 或更高版本
- x86_64 架构（当前 FPK 的 `platform = x86`）
- 音乐库目录对应用运行账号可读；需要写入 `.lrc` 或内嵌歌词时还需可写
- 局域网内可访问 NAS 的 `5667`（飞牛 Web）和配置的直连端口（默认 `8899`）

## 从 FPK 安装

1. 从 [Releases](https://github.com/fanyan1026/MusicLibDoc/releases) 下载 `MusicLibDoc-<版本>.fpk`。
2. 打开 fnOS「应用中心 → 手动安装」，选择 FPK。
3. 按向导填写：
   - **音乐库绝对路径**：例如 `/vol1/1000/music`，多个路径用分号或换行分隔。
   - **管理员账号 / 密码**：用于局域网直连 `http://NAS_IP:8899`。
   - **局域网直连端口**：默认 `8899`，范围 1–65535；非法值回退 `8899`。
4. 安装完成后从飞牛桌面打开「乐库医生」。

桌面图标通过飞牛统一网关 `/app/MusicLibDoc/` 打开，自动继承飞牛登录身份，不需要重复登录。直连端口只影响 `http://NAS_IP:端口` 访问，不影响桌面图标。

## 首次设置

首次打开直连地址时，如果还没有管理员密码，页面会要求输入应用数据目录里的 `setup-code.txt` 中的设置码。设置完成后该文件会自动删除。

FPK 的数据目录由 `TRIM_PKGVAR` 决定，通常在：

```text
/var/apps/MusicLibDoc/var/
```

其中包含：

```text
config.json        配置
tracks.json        曲库索引
backups/           歌词 / 音频标签写入前的备份
MusicLibDoc.log    运行日志
setup-code.txt     首次设置码（设置完成后删除）
```

## 升级

1. 建议先在应用中心停止旧应用，释放直连端口。
2. 安装新版本 FPK，走应用升级流程。
3. 打开应用，确认版本号、音乐库目录和 Cookie 状态。
4. 如果桌面图标仍显示旧图标或旧行为，删除快捷方式后重新添加，或 `Ctrl+F5` 刷新网页缓存。

应用身份已统一为 `MusicLibDoc`。旧应用 `com.ryan.MusicLibDoc` 不会被原地升级，也不会自动迁移数据；需要旧数据时请自行备份旧数据目录。

## 卸载

- 卸载向导默认保留应用数据；选择删除数据时，音乐库和 `.lrc` 文件不受影响。
- 卸载前建议备份 `config.json`、`tracks.json` 和 `backups/`。
- 应用数据删除后，重新安装需要重新扫描曲库。

## 直接运行二进制

```bash
# Linux amd64
chmod +x MusicLibDoc-linux-amd64
./MusicLibDoc-linux-amd64 --data-dir ./data --port 8899 --serve
```

常用参数：

| 参数 | 说明 |
| --- | --- |
| `--port` | 监听端口，默认读 `TRIM_SERVICE_PORT` 或 `8899` |
| `--data-dir` | 数据目录，默认 `TRIM_PKGVAR` 或可执行文件旁的 `data/` |
| `--socket` | 飞牛统一网关 Unix Socket 路径，例如 `$TRIM_APPDEST/app.sock` |
| `--add-music-dir` | 追加音乐目录，多个用换行或分号分隔 |
| `--set-music-dirs` | 覆盖音乐目录 |
| `--set-username` | 设置管理员账号 |
| `--set-password` | 设置管理员密码，至少 4 位 |
| `--reset-auth` | 重置登录；留空则清除密码并重新生成首次设置码 |
| `--version` | 打印版本号 |
| `--serve` | 完成管理动作后继续前台起服务 |

## 从源码构建 FPK

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o build/MusicLibDoc .
python3 tools/build_fpk.py
```

产物：`dist/MusicLibDoc-<版本>.fpk`。

## 常见问题

### 桌面图标打开白屏

确认使用的是走飞牛统一网关的版本，而不是旧的 `http://NAS:8899` iframe。当前版本入口为 `type = iframe`、`gatewayPrefix = /app/MusicLibDoc`。

### 直连端口打不开

- 确认应用已启动，日志在数据目录 `MusicLibDoc.log`。
- 确认防火墙 / 路由器没有拦截端口。
- 如果改了端口，访问 `http://NAS_IP:新端口`，不要继续用 `8899`。

### 升级后配置还在吗

FPK 升级默认保留数据目录。卸载时选择「保留数据」也会保留。删除数据后需要重新扫描。

### 能不能暴露到公网

不建议。应用设计为局域网 / 飞牛网关内使用；公网暴露会扩大 Cookie、账号和音乐库的风险。
