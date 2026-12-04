# 安装与升级

## 环境要求

- fnOS 0.9.0 或更高版本
- x86_64 或 ARM64 架构；x86 包 `platform = x86`，ARM64 包 `platform = arm`
- 应用以飞牛专用账号 `musiclibdoc`（`run-as: package`）运行，不再使用 root；该账号是安装时由平台创建的服务账号（UID 9xx），不会出现在 NAS 登录用户列表。若安装回调报「应用专用账号 musiclibdoc 不存在」，说明当前 fnOS 没有按 `config/privilege` 创建服务账号，此时不要改回 root，应改用平台已创建的应用账号或引用一个专用 NAS 账号后再打包。音乐库目录需要在该应用「授权目录」中授权给此账号，需要写入 `.lrc` 或内嵌歌词时还需可写
- 局域网内可访问 NAS 的 `5667`（飞牛 Web）和配置的直连端口（默认 `8899`）

## 从 FPK 安装

1. 从 [Releases](https://github.com/fanyan1026/MusicLibDoc/releases) 下载对应架构的 FPK：x86 设备用 `MusicLibDoc-<版本>.fpk`，ARM64 设备用 `MusicLibDoc-<版本>-arm64.fpk`。
2. 打开 fnOS「应用中心 → 手动安装」，选择 FPK。
3. 按向导填写：
   - **音乐库绝对路径**：例如 `/vol1/1000/music`，多个路径用分号或换行分隔。
   - **管理员账号 / 密码**：用于局域网直连 `http://NAS_IP:8899`。
   - **局域网直连端口**：默认 `8899`，范围 1–65535；非法值回退 `8899`。
4. 安装完成后从飞牛桌面打开「乐库医生」。

桌面图标通过飞牛统一网关 `/app/MusicLibDoc/` 打开，自动继承飞牛登录身份，不需要重复登录。直连端口只影响 `http://NAS_IP:端口` 访问，不影响桌面图标。

`allUsers = true` 让所有飞牛用户都能看到并打开应用。普通飞牛用户进入后是**只读访客**：可以浏览曲库、搜索、试听、查看歌词和任务状态；扫描、修复、写歌词、清缓存、改设置等写操作仍只允许飞牛管理员（`X-Trim-Isadmin`）或「设置 → 网络选项 → 网关管理员白名单」中列出的用户。白名单可填飞牛用户名或用户 ID，每行一个；把普通用户加进白名单等于授予完整管理权限。

安装脚本会把 `TRIM_PKGVAR` 数据目录 chown 给 `musiclibdoc` 应用账号（飞牛安装时自动创建，UID 一般 899，不出现在 NAS 登录用户列表）。音乐库不在数据目录里：安装后请在飞牛「系统设置 → 应用 → 乐库医生 → 授权目录」里把音乐文件夹授权给该应用账号，否则扫描会报权限错误。

飞牛网关按 `ui/config` 的相对 `gatewaySocket = app.sock` 查找 socket；绝对路径会被安装校验拒绝（`path must stay inside application target`）。真实 socket 在 `TRIM_PKGVAR/app.sock`，安装目录 `$TRIM_APPDEST/app.sock` 是指向它的软链。真机对照确认飞牛实际使用安装目录软链，不需要再往 `/var/apps` 写额外软链。如果桌面图标 502，先检查 `$TRIM_APPDEST/app.sock` 是否指向数据目录。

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
audit.jsonl        写操作记录（追加写入，不保存 Cookie / 密码 / 请求正文）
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
| `--socket` | 飞牛统一网关 Unix Socket 路径，例如 `$TRIM_PKGVAR/app.sock` |
| `--add-music-dir` | 追加音乐目录，多个用换行或分号分隔 |
| `--set-music-dirs` | 覆盖音乐目录 |
| `--set-username` | 设置管理员账号 |
| `--set-password` | 设置管理员密码，至少 8 个字符 |
| `--reset-auth` | 重置登录；留空则清除密码并重新生成首次设置码；非空时作为新密码，至少 8 个字符 |
| `--version` | 打印版本号 |
| `--serve` | 完成管理动作后继续前台起服务 |

## 从源码构建 FPK

```bash
# 同时交叉编译 amd64 / arm64 并打两个 FPK
python3 tools/build_fpk.py --arch all --build

# 只打 ARM64
python3 tools/build_fpk.py --arch arm64 --build
```

产物：
- `dist/MusicLibDoc-<版本>.fpk`：x86_64，`platform = x86`
- `dist/MusicLibDoc-<版本>-arm64.fpk`：ARM64，`platform = arm`

脚本会校验包内二进制 ELF 架构，避免把 x86 二进制误装进 arm64 包。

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
