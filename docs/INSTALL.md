# 安装与升级

## 环境要求

- fnOS 0.9.0 或更高版本
- x86_64 或 ARM64 架构；x86 包 `platform = x86`，ARM64 包 `platform = arm`
- 2.3.06 起按官方规范以 `run-as: package` 运行：常驻服务与安装/升级脚本都以应用专用账号 `musiclibdoc` 执行，不再使用 root。该账号由 `config/privilege` 声明、安装时由平台创建（UID 9xx），不出现在 NAS 登录用户列表。若报「应用专用账号 musiclibdoc 不存在」，说明当前 fnOS 没有按 `config/privilege` 创建服务账号，应改用平台已创建的应用账号或引用一个专用 NAS 账号后再打包。
- **曲库授权走官方路径**：安装后在「系统设置 → 应用 → 乐库医生 → 访问权限」把曲库目录授权给应用。系统会通过 `TRIM_DATA_ACCESSIBLE_PATHS` 把授权路径注入应用，首次启动时若配置里还没有音乐目录，会自动采用这些路径。也可以在「文件管理 → 选中目录 → 详情 → 权限 → 新增权限 → 应用 → 乐库医生」授予 读/写/执行（执行位是进目录必需），应用到「此文件夹、全部子文件夹和文件」；需要写入 `.lrc` 或内嵌歌词时还必须可写。没有授权时扫描会报权限错误。
- 局域网内可访问 NAS 的 `5667`（飞牛 Web）和配置的直连端口（默认 `8899`）

## 从飞牛应用中心安装

1. 打开 fnOS「应用中心」，搜索「乐库医生」并点击安装（项目已上架飞牛应用中心，不再从 GitHub Release 下载 FPK）。
2. 向导「运行设置」页只说明访问方式，默认不需要填端口（留空即用默认 `8899`）；想换直连端口时在那一页填即可。
   - 安装后到「系统设置 → 应用 → 乐库医生 → 访问权限」添加曲库目录，或在应用内「设置」里填音乐目录。
   - 端口默认 `8899` 且只监听 `127.0.0.1`，局域网直连默认关闭；需要时在数据目录写 `bind` 文件为 `0.0.0.0` 后重启。
   - 装好之后仍可在「应用中心 → 乐库医生 → 运行设置」里改端口，改后重启应用生效。
3. 安装完成后从飞牛桌面打开「乐库医生」。

桌面图标通过飞牛统一网关 `/app/MusicLibDoc/` 打开，自动继承飞牛登录身份，不需要重复登录，也不需要记端口。直连端口只影响 `http://NAS_IP:端口` 访问，不影响桌面图标。

`allUsers = true` 让所有飞牛用户都能看到并打开应用。普通飞牛用户进入后是**只读访客**：可以浏览曲库、搜索、试听、查看歌词和任务状态；扫描、修复、写歌词、清缓存、改设置等写操作仍只允许飞牛管理员（`X-Trim-Isadmin`）或「设置 → 网络选项 → 网关管理员白名单」中列出的用户。白名单可填飞牛用户名或用户 ID，每行一个；把普通用户加进白名单等于授予完整管理权限。

2.3.06 起安装脚本以应用账号 `musiclibdoc` 运行，数据目录（`TRIM_PKGVAR`）由飞牛创建并归属该账号；从 root 运行版（2.3.04 及以前）升级时，里面的 `config.json`、日志、`port`、`setup-code.txt` 属主可能仍是 root，安装会失败并提示执行一次：

```bash
sudo chown -R musiclibdoc:musiclibdoc /var/apps/MusicLibDoc/var
```

执行后重新安装即可，配置与曲库索引不会丢。安装不依赖 `data-share`。

**曲库授权两种方式（推荐第一种）**：

1. 系统设置 → 应用 → 乐库医生 → 访问权限 → 添加曲库目录。授权路径会经 `TRIM_DATA_ACCESSIBLE_PATHS` 注入应用，首次启动若配置里没有音乐目录会自动采用。
2. 文件管理 → 选中曲库目录 → 详情 → 权限 → 新增权限 → 切到「应用」页签 → 选「乐库医生」→ 勾 读/写/执行 → 应用于「此文件夹、全部子文件夹和文件」。这是 fnOS 的 Windows ACL 模型，可继承，qBittorrent 之后新下载的专辑会自动带上权限。

命令行兜底（「应用」列表里找不到乐库医生时）：

```bash
sudo setfacl -R -m u:musiclibdoc:rwX "/vol1/1000/音乐"
sudo setfacl -R -d -m u:musiclibdoc:rwX "/vol1/1000/音乐"
```

第二条 `-d` 是默认 ACL，让以后新建的文件自动继承；没有它，每下一张新专辑都要重跑一遍。注意用大写 `X`，小写 `x` 会给音频文件也加执行位。改完确认：

```bash
getfacl -p "/vol1/1000/音乐" | grep musiclibdoc
sudo runuser -u musiclibdoc -- test -w "/vol1/1000/音乐" && echo OK
```

### 权限校验（2.3.06 新增）

应用声明了 `trim.file.userAcl`：网关转发请求时，音频、封面、歌词以及 CUE、整理预览等读取本地文件的接口会按当前使用用户的 `uid` 调 `trim.file.checkUserACL`，只放行 `readable: true` 的路径；允许结果缓存 60 秒，拒绝结果缓存 10 秒。开放 API 不可用（无 `TRIM_API_TOKEN` 或 socket），或 `checkUserACL` 调用失败、返回条目与请求路径不匹配时，普通网关用户按**失败关闭**处理（返回 403 并记 WARN）；管理员、`gateway_admins` 白名单和本机直连登录不受影响。若 `checkUserACL` 明确返回不可读，但路径属于应用共享授权目录且应用账号的 OS 权限可读，则按飞牛官方做法兜底放行。该能力依赖系统 ≥ `1.2.0401`、App ≥ `1.34.0`。

飞牛网关按 `ui/config` 的相对 `gatewaySocket = app.sock` 查找 socket；绝对路径会被安装校验拒绝（`path must stay inside application target`）。实际位置取决于安装目录是否可写：`$TRIM_APPDEST` 可写时，真实 socket 直接建在 `$TRIM_APPDEST/app.sock`；部分版本 `@appcenter` 只读时，才退回 `TRIM_PKGVAR/app.sock`，并尝试把 `$TRIM_APPDEST/app.sock` 软链到它（软链失败会写 WARN 到 `server.log`）。如果桌面图标 502，先检查 `$TRIM_APPDEST/app.sock` 是否存在且可被网关访问；软链回退时还要确认它指向 `$TRIM_PKGVAR/app.sock`。

## 首次设置

首次打开直连地址时，如果还没有管理员密码，页面会要求输入应用数据目录里的 `setup-code.txt` 中的设置码。设置完成后该文件会自动删除。

FPK 的数据目录由 `TRIM_PKGVAR` 决定，通常在：

```text
/var/apps/MusicLibDoc/var/
```

其中包含：

```text
config.json        配置
tracks.sqlite      曲库索引（默认；SQLite）
tracks.json        仅 MUSICLIB_STORE=json 时使用；首次启动会从这里迁移到 SQLite
audit.jsonl        写操作记录（追加写入，不保存 Cookie / 密码 / 请求正文）
MusicLibDoc.log    应用内运行日志（Go 进程写入）
server.log         FPK 启停脚本捕获的标准输出/标准错误（启动失败、优雅关闭超时等先看这里）
setup-code.txt     首次设置码（设置完成后删除）
```

## 升级

1. 建议先在应用中心停止旧应用，释放直连端口。
2. 安装新版本 FPK，走应用升级流程。
3. 打开应用，确认版本号、音乐库目录和 Cookie 状态。
4. 如果桌面图标仍显示旧图标或旧行为，删除快捷方式后重新添加，或 `Ctrl+F5` 刷新网页缓存。

应用身份已统一为 `MusicLibDoc`。旧应用 `com.ryan.MusicLibDoc` 不会被原地升级，也不会自动迁移数据；需要旧数据时请自行备份旧数据目录。

## 卸载

- 卸载只卸载程序本体，配置、管理员账号、曲库索引、试听缓存等应用数据保留在应用数据目录，不会自动删除；需要彻底清理时手动删除该目录。音乐库和 `.lrc` 文件不受影响。
- 卸载前如需保留配置或索引，请自行复制 `config.json`、`tracks.sqlite`（以及 JSON 回退时的 `tracks.json`）。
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
| `--port` | 监听端口，优先级：`--port` > 数据目录 `port` 文件 > `TRIM_SERVICE_PORT`/`PORT` > `8899` |
| `--data-dir` | 数据目录，默认 `TRIM_PKGVAR` 或可执行文件旁的 `data/` |
| `--socket` | 飞牛统一网关 Unix Socket 路径，例如 `$TRIM_PKGVAR/app.sock` |
| `--add-music-dir` | 追加音乐目录，多个用换行或分号分隔 |
| `--set-music-dirs` | 覆盖音乐目录 |
| `--set-username` | 设置管理员账号 |
| `--set-password` | 设置管理员密码，至少 8 个字符 |
| `--reset-auth` | 重置登录；留空则清除密码并重新生成首次设置码；非空时作为新密码，至少 8 个字符 |
| `--repair-db` | 备份曲库数据库后清理损坏记录（坏行）；运行前请先停止服务，不加 `--serve` 时修复完即退出 |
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
- `dist/MusicLibDoc-<版本>-amd64.fpk`：x86_64，`platform = x86`
- `dist/MusicLibDoc-<版本>-arm64.fpk`：ARM64，`platform = arm`

脚本会校验包内二进制 ELF 架构，避免把 x86 二进制误装进 arm64 包。

## 常见问题

### 桌面图标打开白屏

确认使用的是走飞牛统一网关的版本，而不是旧的 `http://NAS:8899` iframe。当前版本入口为 `type = iframe`、`gatewayPrefix = /app/MusicLibDoc`。

### 直连端口打不开

- 确认应用已启动；启动失败或退出原因先看数据目录 `server.log`，应用内运行日志在 `MusicLibDoc.log`。
- 确认防火墙 / 路由器没有拦截端口。
- 如果改了端口，访问 `http://NAS_IP:新端口`，不要继续用 `8899`。

### 升级后配置还在吗

FPK 升级默认保留数据目录。卸载时选择「保留数据」也会保留。删除数据后需要重新扫描。

### Windows 上提示无法读取配置文件

Windows 版首次启动会把数据目录的权限收紧为仅当前运行账户、SYSTEM 与 Administrators 可访问。如果更换了运行账户或迁移了数据目录，新账户可能读不到 `config.json`。请用管理员终端执行下面的命令重置数据目录权限，然后重启应用（应用启动后会重新收紧权限）：

```powershell
icacls "<数据目录>" /reset /T
```

`<数据目录>` 默认是可执行文件旁的 `data` 文件夹；如果启动时用 `--data-dir` 指定过其他位置，替换为实际路径。Linux / fnOS 上遇到同类提示，请检查数据目录的属主与读取权限（见上方「从飞牛应用中心安装」一节）。

### 能不能暴露到公网

不建议。应用设计为局域网 / 飞牛网关内使用；公网暴露会扩大 Cookie、账号和音乐库的风险。
