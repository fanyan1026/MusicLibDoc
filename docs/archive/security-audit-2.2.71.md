# 2.2.71 安全审计与 gosec 归零说明

本文件只记录“已确认、可复核”的结论。gosec 的 **Issues: 0** 不等于所有条目都做了代码重写：其中有 59 个节点是带规则 ID 和具体理由的 `#nosec` 精确抑制，其余条目通过代码改动消除。不能把“抑制”说成“漏洞已修复”，也不能把“本机测试通过”说成“fnOS 真机通过”。

> 注：本文中的 `Gxxx` 均为 gosec 规则编号（外部扫描器规则 ID），保留用于复核扫描结果，不属于项目内部记录编号。

## 本轮 gosec 结果

| 项目 | 结果 |
| --- | --- |
| 扫描范围 | `gosec -color=false -fmt=text -stdout -track-suppressions -show-ignored ./...` |
| 文件/行数 | 66 个文件、24,357 行 |
| Issues | **0** |
| Nosec | **59** 个带理由的受控抑制节点 |
| 报告文件 | `gosec-all.out`（完整 stdout，含 Summary） |
| 复跑前置 | `go build ./...`、`go test ./...` 均通过 |

## 实际代码修复

| 类别 | 修改 | 验证 |
| --- | --- | --- |
| 任务 ID 随机源（G404） | `internal/jobs/jobs_core.go` 的 `NewJob` 从 `math/rand` 改为 `crypto/rand` 4 字节后缀；随机失败时用 `binary.LittleEndian` 写入纳秒时间戳低 4 字节回退 | gosec G404 清零；任务 ID 单元测试通过 |
| 会话 Cookie（G124） | `internal/httpapi/server_auth.go` 新增统一 `setCookie`，集中设置 `HttpOnly`、`SameSite=Lax`，`Secure` 由 `SecureCookie(r)` 按 HTTP/HTTPS 动态决定 | 局域网 HTTP 直连仍能回传 Cookie；G124 只剩 `setCookie` 内两处带理由抑制 |
| 备份文件权限（G302） | `internal/store/config.go` 备份文件创建从 `0644` 收紧到 `0600` | 备份仍可写，权限更严 |
| 导出文件权限（G306） | `internal/store/export.go` 的 `AtomicWriteNew` 临时文件从 `0644` 收紧到 `0600` | 单元测试通过 |
| 缓存键哈希（G401/G501/G505） | 封面缩略图、内嵌封面缓存名、试听缓存键从 MD5/SHA1 改为 SHA-256；旧缓存会自然失效，不影响曲库主键 | 封面缓存/试听缓存相关测试通过 |
| 格式整数转换（G115） | 新增 `internal/media/safeconv.go`，把 ID3/FLAC/MP4/DSF/DFF 的长度和字节装箱收口到带范围说明的 helper；调用点替换裸 `uint32/uint64/byte` 转换 | `TestRewriteMP3VersionedChineseFrames`、DSD/FLAC 样本测试通过 |
| FLAC 24 位块长 | `internal/media/write_tags.go` 与 `internal/httpapi/playcache.go` 使用统一字节装箱 helper；写入前保留 `> 0xFFFFFF` 检查 | 单元测试通过 |
| 未检查错误（G104） | CSV 响应写入、图片响应写入、探测连接关闭、临时文件关闭、HTTP 响应体关闭、`os.Setenv` 分别处理或显式忽略；`os.Setenv` 失败直接退出启动 | `go vet`、`go test` 通过 |
| 命令调用（G204/G702） | `runWithTimeout` 只接收固定候选列表或 `LookPath` 找到的 `ffmpeg/ffprobe`，参数来自受控音频/缓存路径；逐点标注理由 | 试听缓存/转码路径测试通过 |
| 受控路径打开（G304/G703） | 30 个文件打开点和 12 个路径/Stat 点均在既有音乐根目录、`TrackLrcPathOK`、`SafeInside` 或私有数据目录边界之后标注；不改变打开逻辑 | gosec 只统计为 Nosec，不再作为 Issue |

## 保留的精确抑制（59 个节点）

| gosec 规则 | 数量（按规则 ID 计） | 保留原因 |
| --- | --- | --- |
| G304 | 30 | 路径来自已授权音乐根目录、已入库曲目/歌词、或应用私有数据目录固定文件名；入口层已有 `SafeInside`/`TrackLrcPathOK` 校验。逐点标注而不是全局关闭规则。 |
| G703 | 12 | 与 G304 同一批受控路径进入 `Stat/ReadFile/Open`，部分注释同时覆盖 G304+G703。 |
| G115 | 8 | 只保留在 `safeconv.go` 的 helper 内：低 8 位截断是 FLAC/ID3/MP4 协议要求的装箱语义，范围由调用方或 helper 保证。 |
| G104 | 4 | HTTP 响应写入/探测连接关闭等无法回滚业务的错误，显式忽略并注明原因；关键数据写入已单独处理。 |
| G401 | 3 | `scan_names.go` 的曲目/歌手/专辑稳定 ID 与 `core/lrc.go` 的已落库文件签名使用 SHA1/MD5 兼容；换算法会改主键或破坏旧签名。 |
| G501 | 1 | `core/lrc.go` 的 MD5 兼容签名；不是新口令/安全校验。 |
| G505 | 1 | `scan_names.go` 的 SHA1 稳定 ID；不是安全哈希。 |
| G124 | 2 | 局域网 HTTP 直连不能强制 `Secure=true`，否则登录 Cookie 不回传；`HttpOnly`、`SameSite` 已设置。 |
| G204 | 1 | 固定 `ffmpeg/ffprobe` 候选路径。 |
| G702 | 1 | 同上，参数为受控音频与缓存路径。 |

## 仍未闭环、不能宣称完成的部分

1. **2.2.71 安装包不含本轮审计改动**：`dist/MusicLibDoc-2.2.71.fpk` 是进度条修复包，本轮审计代码晚于该包生成。要让 NAS 用上审计版本，必须重新打包并重新安装。
2. **fnOS 真机未复验**：本轮只做了本机 `go build`、`go test`、`go test -race`、`go vet`、`staticcheck`、`govulncheck`、`gosec`、前端/脚本语法检查；没有在 fnOS 上重新安装审计版本。
3. **真实网关头**：`X-Trim-Isadmin` 的实际取值（`1`/`true`/其他）仍未在 fnOS 网关注入后验证。
4. **package 用户文件级权限**：`runuser -u musiclibdoc -- test -w /vol2/1000/影视库2/音乐` 仍未执行。
5. **核心包覆盖率**：已为 `albummeta/fix/jobs/match/media/notify/provider/scan` 补测试，但覆盖率仍不高（scan 46.0%、fix 20.4%，其余多数低于 15%）；gosec 归零和路径守卫测试不等于所有业务链路都有回归。

## gosec 抑制点复核方式

59 个 `#nosec` 不是“批量静音”，本轮补了两层可执行约束：

- `internal/store/safe_path_test.go:TestSafeInsideGuard`：验证 `SafeInside` 会拒绝音乐根目录外的文件、`..` 越界、前缀相同的兄弟目录和指向目录外的软链，同时放行目录内文件和目录内软链。G304/G703 的“路径已校验”理由由此有测试支撑。
- `internal/store/safe_path_test.go:TestNosecAnnotationsAreScoped`：扫描全部非测试 Go 源码，要求每个 `#nosec` 都带具体 `Gxxx` 规则 ID 和 `--` 理由，并拒绝裸 `#nosec`；新增的未分类抑制会直接让测试失败。

gosec 仍会正常报告真实问题，当前基线为 `Files: 66 / Lines: 24,357 / Nosec: 59 / Issues: 0`。

## 音频标签写入

`internal/media/write_tags.go` 现在是单事务 staging 管线：请求先归一化为同一份字段模型，随后在同目录 staging 上完成 MP3 歌词帧清理、M4A 最小容器修复，再交给 `github.com/hanxi/tag` 做唯一一次标签写入；回读校验通过后才 `rename` 替换原文件。原文件在失败/并发修改时保持不变。

`hanxi/tag` 覆盖 FLAC、M4A/M4B/MP4、MP3、WAV、APE、DSF 以及 DFF 的部分写入。WAV 走 RIFF INFO + 同级 `id3 ` chunk（歌词/封面等无 RIFF 映射字段走 ID3），APE 走 APEv2，DSF 走完整 ID3；读取侧新增 `ReadWAV` / `ReadAPE`，从库的 `Metadata.Raw` 取 `sample_rate / channels / bits_per_sample`。DFF 的写入只支持 `DIIN/DITI`（标题）和 `DIIN/DIAR`（歌手），因此 `buildTagPlan` 对 `.dff` 只放行 title/artist；专辑、歌词、封面、自定义字段会明确拒绝，不会静默丢弃。`ReadDFF` 已补 DITI/DIAR 回读。MP3 写/清歌词仍保留自写的 `stripMP3LyricFrames` 前置清理，因为库的 `FieldLyrics` 只清 `USLT`，不会清 `SYLT` 与歌词类 `TXXX`。库明确拒绝的非标准容器（缺 MPEG 帧的测试 MP3、缺 `mvhd` 的最小 M4A）只在 staging 上用旧 writer 修复一次，不在顶层做双 writer 回退。WAV/APE/DSF/DFF 没有旧 writer 回退；库拒绝即失败，原文件不变。

DSF/DFF 的读取仍解析 DSD 规格与 ID3；DFF 的外挂 `.lrc` 走独立 sidecar，不依赖容器，可以正常读取/导出；DFF 内嵌歌词不在本轮支持范围内，`fix.ActWriteInline` 只放行 FLAC/MP3/WAV/APE/DSF。

对应回归测试：

- `internal/media/media_library_write_test.go`：未知字段保留、封面保留、历史 `UNSYNCEDLYRICS/SYNCLYRICS` 清理、只清歌词不写新歌词、写入失败原文件不变。
- `internal/media/wav_ape_test.go`：最小 WAV/APE 写入标题/艺人/专辑/专辑艺人/年份/歌词/封面后，用 `ReadAudio` 回读并校验技术参数。
- `internal/media/dsd_write_test.go`：最小 DSF 写完整 ID3（含歌词/封面）后回读；最小 DFF 写 DITI/DIAR 后回读，并验证非标题/歌手字段被明确拒绝。
- `internal/media/media_roundtrip_test.go`：MP3/FLAC/M4A 写回后本机回读 + ffprobe 外部校验。

## 本轮验证命令与结果

```text
go build ./...                         PASS
go test ./...                          PASS
go test -shuffle=on ./...              PASS
go test -race ./...                    PASS
go vet ./...                           PASS（无输出）
staticcheck ./...                      PASS（无输出）
govulncheck ./...                      PASS（No vulnerabilities found）
node --check cmd/musiclibdoc/web/app.js PASS
bash -n fpk/cmd/main                   PASS
bash -n fpk/cmd/install_callback       PASS
gosec ./...                            Issues: 0 / Nosec: 59
```

## 真机验收命令（只读优先）

```bash
# 1. 应用账号是否存在（隐藏服务账号，不出现在登录用户列表）
id musiclibdoc

# 2. 进程实际身份与启动命令
ps -o user,pid,ppid,args -C MusicLibDoc

# 3. socket 位置、安装目录软链与属主
ls -l /vol1/@appcenter/MusicLibDoc/app.sock
ls -l /vol1/@appdata/MusicLibDoc/app.sock

# 4. 网关入口（管理员/普通用户各一次）
curl -i http://NAS:5666/app/MusicLibDoc/api/health

# 5. 音乐目录可读可写（用应用账号执行）
runuser -u musiclibdoc -- test -r /vol2/1000/影视库2/音乐
runuser -u musiclibdoc -- test -w /vol2/1000/影视库2/音乐
```

只有 1–5 全部有预期结果，才能把“真机验证通过”写进交付说明。
