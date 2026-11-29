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
| `skip_hidden` | 是否跳过隐藏文件。 |
| `exclude_dirs` | 扫描时跳过的目录名，默认包含 `@eaDir`、`.@__thumb`、`#recycle`、`@Recycle`、`lost+found`。 |
| `rename_audio_with_lrc` | 是否随歌词一起重命名音频文件。默认关闭。 |
| `write_instrumental_lrc` | 纯音乐是否生成占位 `.lrc`。默认开启。 |

## 歌词源

| 字段 | 说明 |
| --- | --- |
| `providers.lrclib` | 是否启用 LRCLIB。 |
| `providers.netease` | 是否启用网易云音乐。 |
| `providers.qq` | 是否启用 QQ 音乐。 |
| `lrclib.contact` | LRCLIB 联系邮箱，写入 User-Agent，降低 429 概率。 |
| `lrclib.app_id` | LRCLIB 应用标识，可选。 |
| `min_match_score` | 最低匹配分，默认 `65`；低于该分数不会自动写入。 |
| `existing_compare` | 已有歌词的比较策略，默认 `auto`。 |

## Cookie

| 字段 | 说明 |
| --- | --- |
| `cookies.netease` | 网易云音乐 Web Cookie。需要账号权益时填写。 |
| `cookies.qq` | QQ 音乐 Web Cookie。 |

Cookie 只保存在本机 `config.json`，不会提交到仓库。网页会显示登录态：

- 网易云：通过账号接口确认。
- QQ 音乐：通过 `userInfo.VipQueryServer / SRFVipQuery_V2` 确认；`code=0` 且返回账号信息为有效，`code=1000` 为失效。

## 网络

| 字段 | 说明 |
| --- | --- |
| `net.prefer_ipv4` | 优先 IPv4。直连时生效；使用代理时不强制。 |
| `net.proxy` | HTTP 代理地址，留空表示直连。 |
| `trusted_proxies` | IP 或 CIDR 数组，例如 `["172.16.0.10", "172.16.0.0/24"]`。可在「设置 → 网络选项 → 可信反向代理」里逐行填写，也可手工加入 `config.json`。默认只信任本机回环地址；只有受信任的代理才可以代传 `X-Forwarded-For`（登录失败计数）与 `X-Forwarded-Proto`（决定是否给会话 Cookie 加 `Secure`），避免局域网直连伪造头绕过锁定或误判 HTTPS。**只填你自己控制的反代地址**，填错会让伪造头生效。 |

## 任务与备份

| 字段 | 说明 |
| --- | --- |
| `auto_backup` | 写入歌词或音频标签前自动备份，默认开启。 |
| `jobs.max_parallel` | 后台任务并发数，范围 1–8，默认 `3`。 |

备份位于：

```text
/var/apps/MusicLibDoc/var/backups/
```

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

浅色 / 深色 / 跟随系统 / 自动切换只保存在当前浏览器的 `localStorage`，不会写入 `config.json`，也不会影响其他设备。

## 安全建议

- 不要把 `config.json`、`tracks.json`、日志或 `backups/` 上传到公开仓库。
- 不要把 `8899` 暴露到公网；优先使用飞牛统一网关。
- 分享截图前检查是否包含 Cookie、内网 IP、NAS 路径和账号信息。
