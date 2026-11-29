package main

// 命令行的一次性管理动作。逻辑与旧版 main 内嵌代码逐字一致，
// 只是从入口函数里挪出来，让 main 只负责装配与调度。

import (
	"fmt"
	"os"
	"strings"
)

// applyMusicDirFlags 处理 --add-music-dir / --set-music-dirs。
// 返回 false 表示动作已完成且不需要继续起服务。
func applyMusicDirFlags(addMusicDir, setMusicDirs string, serve bool) bool {
	if addMusicDir == "" && setMusicDirs == "" {
		return true
	}
	cfg := loadConfig()
	var dirs []string
	src := addMusicDir
	if setMusicDirs != "" {
		src = setMusicDirs
		dirs = nil
	} else {
		for _, d := range musicDirs(cfg) {
			dirs = append(dirs, d)
		}
	}
	for _, part := range strings.FieldsFunc(src, func(r rune) bool { return r == '\n' || r == '\r' || r == ';' }) {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		dup := false
		for _, d := range dirs {
			if d == p {
				dup = true
				break
			}
		}
		if !dup {
			dirs = append(dirs, p)
		}
	}
	cfg["music_dirs"] = toAnySlice(dirs)
	if _, ok := cfg["providers"]; !ok {
		cfg["providers"] = Obj{"lrclib": true, "netease": true, "qq": true}
	}
	if _, ok := cfg["min_match_score"]; !ok {
		cfg["min_match_score"] = 65
	}
	if err := saveConfig(cfg); err != nil {
		fmt.Println("写入音乐目录失败：", err)
		os.Exit(1)
	}
	fmt.Println("音乐目录已保存：", strings.Join(dirs, " | "))
	return serve
}

// applyAdminFlags 处理 --set-username / --set-password。
func applyAdminFlags(setUsername, adminPass string, serve bool) bool {
	if setUsername == "" && adminPass == "" {
		return true
	}
	cfg := loadConfig()
	if user := strings.TrimSpace(setUsername); user != "" {
		cfg["username"] = user
	}
	if adminPass != "" {
		if len(adminPass) < 4 {
			fmt.Println("密码至少 4 位")
			os.Exit(1)
		}
		setPassword(cfg, adminPass)
		clearSetupCode(cfg)
	}
	if err := saveConfig(cfg); err != nil {
		fmt.Println("写入管理员账号失败：", err)
		os.Exit(1)
	}
	fmt.Println("管理员账号已保存：", cfgStr(cfg, "username"))
	return serve
}

// applyResetAuth 处理 --reset-auth。
func applyResetAuth(resetAuth string, present, serve bool) bool {
	if !present {
		return true
	}
	cfg := loadConfig()
	if resetAuth == "" {
		delete(cfg, "access_token")
		delete(cfg, "access_token_hash")
	} else {
		setPassword(cfg, resetAuth)
	}
	if err := saveConfig(cfg); err != nil {
		fmt.Println("重置失败：", err)
		os.Exit(1)
	}
	if resetAuth == "" {
		fmt.Println("已清除登录密码：下次打开网页必须用数据目录 setup-code.txt 里的设置码重新设置账号密码")
	} else {
		fmt.Println("已重置登录密码（config.json 中保存的是哈希，不是明文）")
	}
	fmt.Println("账号：", cfgStr(loadConfig(), "username"))
	return serve
}
