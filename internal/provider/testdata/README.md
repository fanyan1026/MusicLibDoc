# Provider 响应契约样本

这些 JSON 来自 2026-12-23 匿名公开接口的响应，用于 `internal/provider/provider_contract_test.go` 的表驱动契约测试。抓取时未使用 Cookie、账号或私有令牌；仅保留解析入口依赖的字段与代表性记录，去掉了与解析无关的元数据（封面地址、音频大小、标签 IP、歌词文件的扩展字段等）。

- `kugou/search_tonghua.json`：酷狗 `mobilecdn.kugou.com/api/v3/search/song`，关键词「童话 光良」。
- `kuwo/search_tonghua.json`：酷我 `search.kuwo.cn/r.s`，关键词「童话 光良」。
- `lrclib/get_tonghua.json`：LRCLIB `/api/get`，歌名「童话」/歌手「光良」/专辑「童话 Fairy Tale」/时长 241 秒。
- `lrclib/search_tonghua.json`：LRCLIB `/api/search`，关键词「童话 光良」，保留前两条。
- `musicbrainz/artist_search_jay_chou.json`：MusicBrainz `/ws/2/artist/`，查询「周杰伦」。
- `qq/search_tonghua.json`：QQ 音乐 smartbox，关键词「童话 光良」。

更新样本时只替换响应体，不要把 Cookie、Authorization 或账号相关字段带进测试目录。