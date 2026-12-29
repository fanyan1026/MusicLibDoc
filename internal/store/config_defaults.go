package store

// 配置 schema 的生效默认值与范围钳制只在 store 解析时落地一次；领域包直接
// 消费类型化快照，不再各自补默认值或重复钳制。
const (
	DefaultPreferIPv4 = true

	DefaultWatchDebounceSeconds = 30
	MinWatchDebounceSeconds     = 5
	MaxWatchDebounceSeconds     = 300

	DefaultOrganizeTemplate   = "{分类}/{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}"
	DefaultOrganizeOverwrite  = "quality"
	DefaultAutoIngestDelaySec = 120
	MinAutoIngestDelaySec     = 30
	MaxAutoIngestDelaySec     = 3600
	DefaultVerifyIntegrity    = true
	DefaultReuseAlbumDir      = true
	DefaultRegionSplitMode    = "auto"
	DefaultRegionSplitMale    = "男歌手"
	DefaultRegionSplitFemale  = "女歌手"
	DefaultRegionSplitGroup   = "组合"
	DefaultEmailPort          = 465
	DefaultEmailTLS           = true
)

// 配置的出厂默认值。按用途分段，改默认值只需动对应那一段，
// 不必在一百行的字面量里找键。
func defaultConfig() Obj {
	return Obj{
		"music_dirs": []interface{}{},
		// 库内目录软链（软链专辑）显式允许指向的真实目录：空列表时软链目标
		// 必须仍在已配置音乐根内；填写后允许指向这些额外目录（如另一个卷）。
		"allowed_symlink_dirs": []interface{}{},
		"providers":            defaultProviders(),
		"cookies":              defaultCookies(),
		"artist_aliases":       []interface{}{},
		// 歌手分组是否自动套用内置别名清单（中文名/英文名/拼音归到同一位）。
		// 缺省开启；用户显式关掉时必须能存下来，否则每次保存又被默认值盖回去。
		"artist_alias_seed": true,
		"net":               Obj{"prefer_ipv4": DefaultPreferIPv4, "proxy": ""},
		"lrclib":            Obj{"contact": "", "app_id": "MusicLibDoc"},
		"min_match_score":   65,
		"skip_hidden":       true,
		"scan_workers":      0,
		// 扫描节流档位：full 全速 / balanced 均衡 / gentle 温和。
		// 只影响扫描期间把 CPU 摊多快，不改变扫描结果。
		"scan_pace":                "balanced",
		"exclude_dirs":             []interface{}{"@eaDir", ".@__thumb", "#recycle", "@Recycle", "lost+found"},
		"rename_audio_with_lrc":    false,
		"verify_skip_instrumental": true,
		"write_instrumental_lrc":   true,
		"tag_write":                false, // 刮削时是否把元数据（封面/标题/专辑等）写回音频文件；默认 false，保持存量行为
		"username":                 "admin",
		"gateway_admins":           []interface{}{},
		"access_token":             "",
		"access_token_hash":        "",
		"jobs":                     Obj{"max_parallel": 3},
		"auto_scrape":              Obj{"enabled": false, "max_batch": 200, "last_run": 0, "last_status": "", "last_summary": ""},
		"watch":                    Obj{"enabled": true, "debounce_seconds": DefaultWatchDebounceSeconds},
		"organize":                 defaultOrganizeConfig(),
		"notify":                   defaultNotifyConfig(),
	}
}

// 自动整理入库：待整理目录、目标根、命名模板、分类规则表与覆盖策略。
// 没有总开关：是否入库由每次整理任务显式发起，配置里留一个不参与判断的
// enabled 只会让界面事后以为“关掉了”，所以不设这个键。
func defaultOrganizeConfig() Obj {
	return Obj{
		"inbox":     "",
		"root":      "",
		"template":  DefaultOrganizeTemplate,
		"overwrite": DefaultOrganizeOverwrite,
		// 内置四类：华语 / 日韩 / 欧美 / 其它。字形兜底让新艺人先有地方落，
		// 用户可以在设置里改成自己库里的目录名或再加类别。
		"categories": []interface{}{
			Obj{"dir": "华语", "keywords": []interface{}{"mandopop", "cantopop", "国语", "华语", "粤语", "中文"}, "script": "han"},
			Obj{"dir": "日韩", "keywords": []interface{}{"jpop", "kpop", "j-rock", "k-rock"}, "script": "kana"},
			Obj{"dir": "欧美", "keywords": []interface{}{"pop", "rock", "jazz", "classical", "electronic", "country", "folk", "hiphop", "rnb"}, "script": "latin"},
			Obj{"dir": "其它"},
		},
		"delete_source": false,
		// 自动入库：后台定时把「识别完整、无同名冲突」的文件直接落位；
		// 开关默认关闭，delay 是文件写入后至少静置多少秒才搬（防下载器还在写）。
		"auto_ingest":       false,
		"auto_ingest_delay": DefaultAutoIngestDelaySec,
		// 自动入库前是否完整解码一遍（调用系统 ffmpeg）。
		// 飞牛自带 ffmpeg；没有时自动入库会停下来等配置，而不是冒险搬半成品。
		"verify_integrity": DefaultVerifyIntegrity,
		"ffmpeg_path":      "",
		// 整理入库账本每批提交条数（1-200）；越大写盘越少，崩溃时待核对的一批也越大。
		"ledger_batch": 20,
		// 复用库里已有的同专辑目录（只差年份写法），避免一张专辑被拆成两个目录。
		"reuse_album_dir": DefaultReuseAlbumDir,
		"regions":         defaultRegionsConfig(),
	}
}

// 分类层靠地区时的国家码映射与细分规则。只影响「库里没有的新艺人」怎么落位，
// 库里已有的目录永远优先。
func defaultRegionsConfig() Obj {
	return Obj{
		"enabled": true,
		// 内置国家码：华语 / 日韩 / 欧美都在，剩下的落「其它」。
		// 用户库里叫别的名字时，由 regions.dirs 决定真实目录名。
		"map":     defaultRegionMap(),
		"default": "其它",
		// 标准分类名 → 库里实际目录名。库里把华语那层叫「国语」「中文歌手」时，
		// 在这里固定下来，规则和地区映射里的「华语」都会换成那个目录名。
		"dirs": Obj{},
		// 手工归类：艺人 → 类别。用户在「地区分配表」里改一条就写到这里，
		// 优先级高于识别结果，用来纠正识别错的人。
		"manual": Obj{},
		// 用户点过「忘记」的本地清单艺人：下次读缓存不再回补这些条目。
		"skip": []interface{}{},
		// 细分层：地区下面再按性别/组合分一层，只对库里没有的新艺人生效。
		// mode=auto 表示跟着库里已有结构走：平三层库保持平，
		// 已经细分过的分类才给新艺人补一层。
		"split": Obj{"mode": DefaultRegionSplitMode, "male": DefaultRegionSplitMale, "female": DefaultRegionSplitFemale, "group": DefaultRegionSplitGroup},
	}
}

// defaultRegionMap 是内置的国家/地区码归类表：中东与拉美按用户口径一并归欧美。
func defaultRegionMap() Obj {
	return Obj{
		"CN": "华语", "HK": "华语", "TW": "华语", "MO": "华语",
		"JP": "日韩", "KR": "日韩", "KP": "日韩",
		"US": "欧美", "GB": "欧美", "CA": "欧美", "AU": "欧美", "NZ": "欧美", "IE": "欧美",
		"FR": "欧美", "DE": "欧美", "IT": "欧美", "ES": "欧美", "PT": "欧美", "NL": "欧美",
		"BE": "欧美", "CH": "欧美", "AT": "欧美", "SE": "欧美", "NO": "欧美", "DK": "欧美",
		"FI": "欧美", "PL": "欧美", "RU": "欧美", "GR": "欧美", "CZ": "欧美",
		"TR": "欧美", "IL": "欧美", "SA": "欧美", "AE": "欧美", "QA": "欧美", "KW": "欧美",
		"BH": "欧美", "OM": "欧美", "JO": "欧美", "LB": "欧美", "IQ": "欧美", "IR": "欧美",
		"EG": "欧美", "MA": "欧美", "DZ": "欧美", "TN": "欧美",
		"BR": "欧美", "MX": "欧美", "AR": "欧美", "CL": "欧美", "CO": "欧美", "PE": "欧美",
		"VE": "欧美", "UY": "欧美", "EC": "欧美", "BO": "欧美", "PY": "欧美", "CR": "欧美",
		"CU": "欧美", "DO": "欧美", "PA": "欧美", "GT": "欧美", "SV": "欧美", "HN": "欧美",
		"NI": "欧美", "TT": "欧美",
	}
}

// 通知：邮件与企微，以及哪些事件触发。
func defaultNotifyConfig() Obj {
	return Obj{"email_enabled": false, "email_host": "", "email_port": DefaultEmailPort, "email_tls": DefaultEmailTLS,
		"email_user": "", "email_pass": "", "email_from": "", "email_to": "",
		"wecom_enabled": false, "wecom_webhook": "",
		"on_download": true, "on_auto": true, "on_error": true, "on_ingest": false}
}
