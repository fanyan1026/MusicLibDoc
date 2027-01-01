package main

// 命令行的一次性管理动作（数据目录、账号、设置向导等），由 main 负责装配与调度。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func applyCLIActions(o *cliOptions) bool {
	keepMusic := applyMusicDirFlags(o.addMusic, o.setMusic, o.serve)
	keepAdmin := applyAdminFlags(o.username, o.adminPass, o.serve)
	keepReset := applyResetAuth(o.resetAuth, o.resetSet, o.serve)
	keepRepair := applyRepairDBFlag(o.repairDB, o.serve)
	return keepMusic && keepAdmin && keepReset && keepRepair
}

// applyRepairDBFlag 处理 --repair-db：先备份当前 SQLite 曲库，再清理损坏 JSON 行。
// 运行前需停止服务（否则写事务拿不到锁会明确拒绝）；修复后默认退出，带 --serve 再起服务。
func applyRepairDBFlag(repair, serve bool) bool {
	if !repair {
		return true
	}
	backup, removed, err := store.RepairLibraryDB()
	if err != nil {
		fmt.Println("曲库修复失败：" + err.Error())
		os.Exit(1)
	}
	if removed == 0 {
		fmt.Printf("曲库检查完成：未发现损坏记录；原库已备份到 %s\n", backup)
	} else {
		fmt.Printf("曲库修复完成：已清理损坏记录 %d 条；原库已备份到 %s\n", removed, backup)
	}
	return serve
}

// resolveMusicDirFlags 合并/校验 --add-music-dir 与 --set-music-dirs 的输入。
// 新输入必须是通过配置根校验的绝对路径（离线目录按语法保留），避免相对路径
// 进入配置后被 RootPolicy 按进程工作目录解析。
func resolveMusicDirFlags(addMusicDir, setMusicDirs string, existing []string) ([]string, error) {
	var dirs []string
	src := addMusicDir
	if setMusicDirs != "" {
		src = setMusicDirs
	} else {
		dirs = append(dirs, existing...)
	}
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		seen[filepath.Clean(strings.TrimSpace(d))] = true
	}
	provided := 0
	for _, part := range strings.FieldsFunc(src, func(r rune) bool { return r == '\n' || r == '\r' || r == ';' }) {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		provided++
		p = filepath.Clean(p)
		if !store.ValidConfiguredRoot(p) {
			return nil, fmt.Errorf("音乐目录不存在或不是合法的绝对路径目录：%s", p)
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		dirs = append(dirs, p)
	}
	if provided == 0 {
		return nil, fmt.Errorf("未提供有效的音乐目录")
	}
	return dirs, nil
}

// applyMusicDirFlags 处理 --add-music-dir / --set-music-dirs。
// 返回 false 表示动作已完成且不需要继续起服务。
func applyMusicDirFlags(addMusicDir, setMusicDirs string, serve bool) bool {
	if addMusicDir == "" && setMusicDirs == "" {
		return true
	}
	cfg := store.LoadConfig()
	dirs, err := resolveMusicDirFlags(addMusicDir, setMusicDirs, store.MusicDirs(cfg))
	if err != nil {
		fmt.Println("音乐目录参数无效：", err)
		os.Exit(1)
	}
	cfg["music_dirs"] = toAnySlice(dirs)
	store.MarkMusicDirsUserSet(cfg)
	if _, ok := cfg["providers"]; !ok {
		// 首次写配置时平台清单来自注册表，新增平台不用再回来补这里。
		names := provider.Names()
		m := map[string]any{}
		for _, n := range names {
			m[n] = true
		}
		cfg["providers"] = m
	}
	if _, ok := cfg["min_match_score"]; !ok {
		cfg["min_match_score"] = 65
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("写入音乐目录失败：", err)
		os.Exit(1)
	}
	// SaveConfig 对新增目录只异步入队探测：CLI 默认保存后立即退出，不等一下
	// 会截断正在写探针文件的 goroutine，既可能漏掉不可写提示，也可能留下
	// .mld-write-test-* 残留；与等待预算一致，最多等 2 秒。
	if !store.WaitDirCheckIdle(2 * time.Second) {
		fmt.Println("提示：后台目录权限探测尚未完成，启动服务后可在设置页查看体检结果")
	}
	fmt.Println("音乐目录已保存：", strings.Join(dirs, " | "))
	return serve
}

// applyAdminFlags 处理 --set-username / --set-password。
func applyAdminFlags(setUsername, adminPass string, serve bool) bool {
	if setUsername == "" && adminPass == "" {
		return true
	}
	cfg := store.LoadConfig()
	if user := strings.TrimSpace(setUsername); user != "" {
		cfg["username"] = user
	}
	if adminPass != "" {
		if msg := httpapi.PasswordPolicyError(adminPass); msg != "" {
			fmt.Println(msg)
			os.Exit(1)
		}
		store.SetPassword(cfg, adminPass)
		store.ClearSetupCode(cfg)
		cfg["must_change_password"] = false
		store.RemoveInitialPasswordFile()
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("写入管理员账号失败：", err)
		os.Exit(1)
	}
	fmt.Println("管理员账号已保存：", core.CfgStr(cfg, "username"))
	return serve
}

// applyResetAuth 处理 --reset-auth。
func applyResetAuth(resetAuth string, present, serve bool) bool {
	if !present {
		return true
	}
	cfg := store.LoadConfig()
	if resetAuth == "" {
		delete(cfg, "access_token")
		delete(cfg, "access_token_hash")
		delete(cfg, "must_change_password")
	} else {
		if msg := httpapi.PasswordPolicyError(resetAuth); msg != "" {
			fmt.Println(msg)
			os.Exit(1)
		}
		store.SetPassword(cfg, resetAuth)
		cfg["must_change_password"] = false
	}
	if err := store.SaveConfig(cfg); err != nil {
		fmt.Println("重置失败：", err)
		os.Exit(1)
	}
	if resetAuth == "" {
		fmt.Println("已清除登录密码：下次启动会重新生成内置 admin 账号和随机初始密码")
	} else {
		store.RemoveInitialPasswordFile()
		fmt.Println("已重置登录密码（config.json 中保存的是哈希，不是明文）")
	}
	fmt.Println("账号：", store.LoadConfigSnapshot().Username)
	return serve
}
