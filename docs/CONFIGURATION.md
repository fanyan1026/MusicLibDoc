# 配置说明

配置文件位于应用数据目录：

```text
/var/apps/MusicLibDoc/var/config.json
```

大多数选项可以在网页「设置」里修改。直接编辑 `config.json` 前请先停止应用，并备份文件。

## 音乐库

| 字段 | 说明 |
| --- | --- |
| `music_dirs` | 音乐库绝对路径数组。支持多个目录；不能是根目录或不存在的路径。 |
| `skip_hidden` | 是否跳过隐藏文件；隐藏目录始终跳过。 |
| `scan_workers` | 扫描并发数，`0` 表示默认 4；机械盘建议 2，SSD/缓存盘可 4–8，上限 8。 |
| `scan_pace` | 扫描节流档位：`full`（全速）、`balanced`（均衡，默认）、`gentle`（温和，适合同时跑下载/转码/缩略图的机器）；只影响扫描速度和进程让路，不改变扫描结果。环境变量 `MUSICLIB_SCAN_PACE` 优先于这里的配置。 |
| `exclude_dirs` | 扫描时跳过的目录名（任意目录层级按目录名精确匹配；只写目录名，不支持路径或前缀），默认包含 `@eaDir`、`.@__thumb`、`#recycle`、`@Recycle`、`lost+found`。 |
| `rename_audio_with_lrc` | 是否允许按音频元数据的「音轨号 - 歌名 - 歌手」重命名音频文件。默认关闭。 |
| `write_instrumental_lrc` | 纯音乐是否生成占位 `.lrc`。默认开启。 |

## 歌词源

| 字段 | 说明 |
| --- | --- |
| `providers.lrclib` | 是否启用 LRCLIB。 |
| `providers.netease` | 是否启用网易云音乐。 |
| `providers.qq` | 是否启用 QQ 音乐。 |
| `providers.kuwo` | 是否启用酷我音乐。老配置缺键时默认关闭，可在设置页开启。 |
| `providers.kugou` | 是否启用酷狗音乐。老配置缺键时默认关闭，可在设置页开启。 |
| `lrclib.contact` | LRCLIB 联系邮箱，写入 User-Agent，降低 429 概率。 |
| `lrclib.app_id` | LRCLIB 应用标识，默认 `MusicLibDoc`，写入 `App-Id` 请求头。 |
| `min_match_score` | 最低匹配分，默认 `65`；低于该分数不会自动写入。 |
| `existing_compare` | 已有歌词的比较策略，默认 `auto`。 |

## Cookie

| 字段 | 说明 |
| --- | --- |
| `cookies.netease` | 网易云音乐 Web Cookie。需要账号权益时填写。 |
| `cookies.qq` | QQ 音乐 Web Cookie。 |

酷我、酷狗不需要填写 Cookie。

Cookie 只保存在本机 `config.json`，不会提交到仓库。网页会显示登录态：

- 网易云：通过账号接口确认。
- QQ 音乐：通过 `userInfo.VipQueryServer / SRFVipQuery_V2` 确认；`code=0` 且返回账号信息为有效，`code=1000` 为失效。

## 网络

| 字段 | 说明 |
| --- | --- |
| `net.prefer_ipv4` | 优先 IPv4。直连时生效；使用代理时不强制。 |
| `net.proxy` | HTTP 代理地址，留空表示直连。 |
| `trusted_proxies` | IP 或 CIDR 数组，例如 `["172.16.0.10", "172.16.0.0/24"]`。可在「设置 → 网络选项 → 可信反向代理」里逐行填写，也可手工加入 `config.json`。默认只信任本机回环地址；只有受信任的代理才可以代传 `X-Forwarded-For`（登录失败计数）与 `X-Forwarded-Proto`（决定是否给会话 Cookie 加 `Secure`），避免局域网直连伪造头绕过锁定或误判 HTTPS。**只填你自己控制的反代地址**，填错会让伪造头生效。 |
| `gateway_admins` | 飞牛网关管理员白名单，字符串数组。每项可填飞牛用户名或 `X-Trim-Userid`，最多 100 项、每项 128 字符；匹配时忽略大小写。飞牛管理员头 `X-Trim-Isadmin` 已经放行的账号不需要再加。普通网关用户默认是只读访客；白名单内的账号获得完整管理权限。 |

使用同机反向代理时，请确保代理会注入 `X-Forwarded-For`（或直接通过飞牛网关访问）；若代理不注入该头，本机回环收到的转发请求会被当作本机直连，可读取初始密码文件路径或在配置损坏时触发恢复。首次设置码已不再对本机回环豁免，任何直连来源都必须提供设置码（飞牛网关管理员除外）。

## 部署环境变量（可选）

绝大多数选项在网页「设置」里修改；下面这些是部署侧的覆盖项，不设置时保持原默认行为。

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `MUSICLIB_FFMPEG` | 自动发现 | ffmpeg 可执行文件绝对路径或命令名。无效时回退到内置候选路径。 |
| `MUSICLIB_FFPROBE` | 自动发现 | ffprobe 可执行文件绝对路径或命令名。无效时回退到内置候选路径。 |
| `MUSICLIB_PLAYCACHE_MAX_MB` | `500` | 试听缓存容量上限，允许 `50`–`10240` MB。 |
| `MUSICLIB_PLAYCACHE_WATERMARK_MB` | 上限的 70% | LRU 回收目标水位，最小 `10` MB；大于等于上限时按 70% 处理。 |
| `MUSICLIB_COVER_THUMB_TTL_DAYS` | `30` | 封面缩略图自动回收保留天数，允许 `7`–`3650` 天。 |
| `MUSICLIB_SCAN_PACE` | 配置 `scan_pace` | 临时覆盖扫描节流档位（`full` / `balanced` / `gentle`）；不写配置，无法识别的值按 `balanced` 处理。 |

这些值只影响缓存/外部工具发现，不改变曲库、标签和用户配置。

## 任务与写入事务

| 字段 | 说明 |
| --- | --- |
| `jobs.max_parallel` | 后台任务并发数，范围 1–8，默认 `3`。 |

### 写入事务

应用不生成曲库备份副本（`auto_backup` / `backup_mode` 配置项、备份中心页与还原接口均已移除），写文件走「写入事务」：

1. 在目标文件同目录放一份隐藏留底 `.<文件名>.mltx-<随机>`（源文件不存在则跳过，视为新建）；
2. 写入新内容；
3. 读回逐字节校验；
4. 校验不一致就用留底原子覆盖回原文件，并返回「已自动还原」错误；
5. 校验通过立刻删除留底。

所以正常路径下磁盘上不会长期存在副本，只有在写入进行中的几毫秒里有留底文件。音频标签写入本来就是「同目录临时文件 → 校验 → rename」，原文件在成功前不会被改动。

这条防线只管**写入过程本身出错**（断电、磁盘满、读回不一致）。写完很久之后你自己后悔、或文件被外部工具改坏，它救不了——那种情况请用 fnOS / Btrfs 存储快照，或看下面「操作记录」。

`/var/apps/MusicLibDoc/var/backups/` 仅用于升级时保存上一版二进制（`MusicLibDoc.prev`）；应用不会在这里生成曲库备份批次。旧版本留下的历史备份可手工清理。

写操作记录追加在：

```text
/var/apps/MusicLibDoc/var/audit.jsonl
```

记录操作时间、操作者、动作、结果和简短说明，不保存请求正文、Cookie 或密码；文件超过 4MB 会自动轮换一份 `.1` 旧文件。

## 账号

| 字段 | 说明 |
| --- | --- |
| `username` | 管理员账号，默认 `admin`。 |
| `access_token_hash` | PBKDF2-SHA256 密码哈希。不要手工填写明文。 |
| `access_token` | 旧版明文字段；登录成功后会自动升级并清除。 |

忘记密码时，可以停止应用后删除 `config.json` 里的 `access_token_hash`，再通过数据目录里的 `setup-code.txt` 重新设置；也可以运行：

```bash
./MusicLibDoc --data-dir /var/apps/MusicLibDoc/var --reset-auth 新密码
```

## 歌手分组

`artist_aliases` 保存歌手别名表，用于把「黑豹 / 黑豹乐队」「S.H.E. / S.H.E」等不同写法合并到同一歌手。建议在网页「设置 → 歌手分组」里维护，不要直接改 JSON。

## 外观

外观设置只保存在当前浏览器的 `localStorage`，不会写入 `config.json`，也不会影响其他设备。内置浅色、深色两套默认皮肤并支持跟随系统切换；主题色提供 5 个预设 + 取色器自定义，透明度 30%–100% 可调，低于 100% 时开启 Apple 风格半透明毛玻璃，支持一键恢复默认，登录页同步生效。

## 安全建议

- 不要把 `config.json`、`tracks.sqlite`（或 JSON 回退时的 `tracks.json`）、日志或 `backups/` 上传到公开仓库。
- 不要把 `8899` 暴露到公网；优先使用飞牛统一网关。
- 分享截图前检查是否包含 Cookie、内网 IP、NAS 路径和账号信息。
