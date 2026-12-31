package cue

// 整轨分割：把一张 cue 表 + 一个整轨音频切成分轨文件。
//
// 输出统一成 FLAC：APE/WAV 解出来是无损的，FLAC 也是无损的，转一道不丢东西，
// 还能带标签与封面（APE 标签难写、WAV 不支持封面）。FLAC 进 FLAC 也只重编一层，
// 不做有损转码。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// FindFFmpeg 找一个可用的 ffmpeg（PATH 优先，其次常见安装位置）。
func FindFFmpeg() string { return avio.FindFFmpeg() }

// ErrCancelled 表示用户取消，调用方据此区分「失败」与「主动停止」。
var ErrCancelled = errors.New("任务已取消")

// partSuffix 是分轨中间态的后缀：隐藏文件 + 保留扩展名，避免扫描把半成品
// 当成正式曲目，同时让 ffmpeg 按扩展名选容器。
const partSuffix = ".mldpart"

// boundedTempStem 把临时文件名的主体截到单段路径名 255 字节以内（CreateTemp
// 还会追加随机数字）。只按 UTF-8 边界截断，并去掉末尾容易在 Windows 失效的
// 点/空格；正常长度的输出名不受影响。
func boundedTempStem(stem, marker, ext string) string {
	const maxSegmentBytes = 255
	const randomRoom = 16
	budget := maxSegmentBytes - 1 - len(marker) - randomRoom - len(ext)
	if budget < 0 {
		budget = 0
	}
	if len(stem) <= budget {
		return stem
	}
	cut := budget
	for cut > 0 && !utf8.RuneStart(stem[cut]) {
		cut--
	}
	return strings.TrimRight(stem[:cut], ". ")
}

// uniquePartTempFile 生成唯一的隐藏中间态**文件**（已建好，留给 ffmpeg 写），
// 保留扩展名方便 ffmpeg 选容器。不再使用固定 .mldpart 名并先删除：
// 用户目录里恰有同名文件时不能被误删。
// 注意和 organize.reservePartPath 的区别：那边只借 CreateTemp 占个名字就把文件删掉。
func uniquePartTempFile(dst string) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	marker := partSuffix + "-"
	stem = boundedTempStem(stem, marker, ext)
	return uniqueTempPath(dst, "."+stem+marker+"*"+ext)
}

// uniqueBackupPath 生成唯一的旧文件备份名，不覆盖用户已有文件。
func uniqueBackupPath(dst string) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	marker := ".mldbak-"
	stem = boundedTempStem(stem, marker, ext)
	return uniqueTempPath(dst, "."+stem+marker+"*"+ext)
}

func uniqueTempPath(dst, pattern string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(dst), pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(name)
		return "", cerr
	}
	// 只借 CreateTemp 占唯一名字；后续 rename 前移走占位文件，
	// Windows 上 rename 不能覆盖已存在的目标。
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// SplitOptions 控制输出位置与封面。
type SplitOptions struct {
	// OutDir 输出目录；为空则报错（调用方必须明确落点）。
	OutDir string
	// Cover 封面图片路径；留空时自动找同目录的 cover/folder/front。
	Cover string
	// Total 整轨总时长；0 表示自动探测。最后一轨靠它算时长。
	Total float64
	// Progress 每切完一轨回调一次（从 1 开始计数）。
	Progress func(i, total int, msg string)
	// Source 单 FILE 时的整轨路径：cue 里写的名字在目录里对不上时兜底。
	Source string
	// Overwrite 允许覆盖已存在的分轨。默认 false：重跑同一张 cue 必须报错，
	// 不能让用户在不知情的情况下把上次切好的文件替换掉。
	Overwrite bool
	// Ctx 取消信号：取消时中断正在跑的 ffmpeg，并在下一轨开始前停止。
	// 不传就是不可取消（老调用方/测试）。
	Ctx context.Context
	// Resume 续切：只有同时存在匹配的完成标记（源文件基名/大小/修改时间、
	// 轨起点/时长）与同名输出文件，才视为上次已切好直接跳过；标记缺失或不匹配
	// 按冲突处理，先备份再重切，不再用文件大小猜完成度。
	Resume bool
}

// splitTargetAbs 可在测试中替换，用来覆盖无法转绝对路径的异常分支。
var splitTargetAbs = filepath.Abs

// checkSplitTargets 在真正调用 ffmpeg 之前核对所有输出位置：
// 已存在就整批拒绝，而不是切到一半才覆盖或才发现重名。
func checkSplitTargets(sh *Sheet, outDir string, opt SplitOptions) error {
	if sh == nil {
		return nil
	}
	groups := sh.Groups
	if len(groups) == 0 {
		groups = []Group{{File: sh.File, Start: 0, Count: len(sh.Tracks)}}
	}
	// 批内去重与磁盘检查是两件事：多 FILE cue（CD1/CD2 同曲号同名曲）或
	// 同一文件里重复 TRACK 号时，后一组会静默覆盖前一组，切少一首却报成功。
	// 重名必须整批拒绝，跟是否允许覆盖无关。
	seen := map[string]int{}
	for _, g := range groups {
		for i := g.Start; i < g.Start+g.Count && i < len(sh.Tracks); i++ {
			// 起点为负的轨会被跳过，不产生文件。
			if sh.Tracks[i].Start < 0 {
				continue
			}
			name := OutputName(sh.Tracks[i])
			low := strings.ToLower(name)
			if n, ok := seen[low]; ok {
				return core.NewAppError("cue_target_duplicate",
					fmt.Sprintf("批内目标文件重名（第 %d 轨与第 %d 轨都输出 %s），已整批拒绝", n, sh.Tracks[i].No, name),
					model.NoteParams{"first": n, "second": sh.Tracks[i].No, "file": name})
			}
			seen[low] = sh.Tracks[i].No
			dst := filepath.Join(outDir, name)
			abs, aerr := splitTargetAbs(dst)
			if aerr != nil {
				return core.NewAppError("cue_target_path_invalid",
					fmt.Sprintf("第 %d 轨输出路径无法解析为绝对路径：%s，请检查输出目录", sh.Tracks[i].No, name),
					model.NoteParams{"track": sh.Tracks[i].No, "file": name})
			}
			dst = abs
			if err := checkSplitTargetPathLen(dst, sh.Tracks[i].No); err != nil {
				return err
			}
			if opt.Overwrite || opt.Resume {
				continue
			}
			if _, err := os.Stat(dst); err == nil {
				return core.NewAppError("cue_target_exists",
					"目标文件已存在，未覆盖（确认要重新切分请开启覆盖）："+filepath.Base(dst),
					model.NoteParams{"file": filepath.Base(dst)})
			}
		}
	}
	return nil
}

// Split 逐轨切分，返回生成的文件路径（按曲序）。
//
// 单 FILE 的常规用法：调用方已经找到整轨，直接把它当所有轨的源。
// 多 FILE 请用 SplitAll，让它按每组自己的文件切。
func Split(sh *Sheet, audioPath string, opt SplitOptions) ([]string, error) {
	opt.Source = audioPath
	return SplitAll(sh, filepath.Dir(audioPath), opt)
}

// groupAudioPath 解析某一组 cue 的文件路径。多 FILE 时禁止回落到整轨 Source：
// 某组文件缺失时悄悄用别的音频去切，会切出一批「看起来成功」但内容错误的歌，
// 标签和时长全对不上，而且没有任何报错。
func groupAudioPath(baseDir, file string, multi bool, fallback string) (string, error) {
	audio := resolveAudio(baseDir, file)
	if audio != "" {
		return audio, nil
	}
	if multi {
		return "", fmt.Errorf("多 FILE cue 的音频文件缺失：%s（不会回落到整轨音频）", file)
	}
	fallback = strings.TrimSpace(fallback)
	if fallback == "" {
		return "", nil
	}
	// 回落路径也可能被调用方传成库外文件或文件软链，必须和 resolveAudio 走同一道
	// 目录/真实路径校验，不能只信 opt.Source。
	if !cueAudioInsideDir(baseDir, fallback) {
		return "", fmt.Errorf("整轨音频不在 cue 所在目录内或指向库外：%s", file)
	}
	return fallback, nil
}

// SplitAll 按 cue 的 FILE 分组逐个切分：单 FILE 时就是普通整轨分割；
// 多 FILE 时每组用自己的音频文件和自己的时间点，互不串味。
//
// 任何一轨失败就停下并返回已切出的文件与错误——已切出来的东西保留，
// 不做回滚：用户能看到切到第几轨、哪一轨出的问题。
func SplitAll(sh *Sheet, baseDir string, opt SplitOptions) ([]string, error) {
	// 恢复扫描与备份提交共用一把锁：并发调用 SplitAll 时不会互相把对方刚写入
	// 但尚未改名的 pending 清单误判为过期清理掉。
	cueRecoveryMu.Lock()
	defer cueRecoveryMu.Unlock()
	r, err := newSplitRun(sh, opt)
	if err != nil {
		return nil, err
	}
	return r.run(baseDir)
}

// splitRun 是一次整轨分割的执行状态：分组、输出目录与已生成的文件。
type splitRun struct {
	sh     *Sheet
	opt    SplitOptions
	exe    string
	outDir string
	groups []Group
	out    []string
}

// newSplitRun 做切分前的全部前置校验，通过后才真正动 ffmpeg。
func newSplitRun(sh *Sheet, opt SplitOptions) (*splitRun, error) {
	if sh == nil || len(sh.Tracks) == 0 {
		return nil, errors.New("cue 里没有可切的曲目")
	}
	exe := FindFFmpeg()
	if exe == "" {
		return nil, errors.New("找不到 ffmpeg：请先安装 ffmpeg 或确认它在 PATH 里")
	}
	if err := sh.ValidateTimeline(); err != nil {
		return nil, err
	}
	outDir := strings.TrimSpace(opt.OutDir)
	if outDir == "" {
		return nil, errors.New("没有指定输出目录")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil { // #nosec G301 -- 切出来的分轨目录要给播放器读
		return nil, err
	}
	// 先把上次崩溃遗留的隐藏备份恢复成正式文件名，再做目标冲突预检。
	// 损坏/非法清单会被隔离，离线/暂不可达的目标保留清单稍后重试，均不阻塞
	// 其它目录切分；只有恢复目录本身读不了才拒绝继续切。
	if err := recoverPendingLocked(); err != nil {
		return nil, fmt.Errorf("恢复上次未完成的 CUE 切分备份失败：%w", err)
	}
	r := &splitRun{sh: sh, opt: opt, exe: exe, outDir: outDir, out: make([]string, 0, len(sh.Tracks))}
	// 没有分组信息（坏 cue 缺 FILE 行）时兜一个组，避免整张切不出来。
	r.groups = sh.Groups
	if len(r.groups) == 0 {
		r.groups = []Group{{File: sh.File, Start: 0, Count: len(sh.Tracks)}}
	}
	// 先做一次预检：所有目标名都算出来，有同名就整批拒绝。
	// 等切到第 N 轨才发现重名，前面已经切好的文件就成了半成品。
	if err := checkSplitTargets(sh, outDir, opt); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *splitRun) run(baseDir string) ([]string, error) {
	for _, g := range r.groups {
		if g.Count <= 0 {
			continue
		}
		if err := r.splitGroup(baseDir, g); err != nil {
			return r.out, err
		}
	}
	return r.out, nil
}

// splitGroup 切一个 FILE 组：各探自己的时长与封面，再逐轨切。
func (r *splitRun) splitGroup(baseDir string, g Group) error {
	if r.opt.Ctx != nil && r.opt.Ctx.Err() != nil {
		return ErrCancelled
	}
	audio, aerr := groupAudioPath(baseDir, g.File, len(r.groups) > 1, r.opt.Source)
	if aerr != nil {
		return aerr
	}
	if audio == "" {
		return fmt.Errorf("找不到 cue 里写的音频文件：%s", g.File)
	}
	// 输出目标就是输入整轨本身时必须整组拒绝：续切/覆盖会先把同名目标备份再删除，
	// 撞上整轨时原文件被某一轨替换，后续轨道还会从错误音源继续切。
	if err := r.checkOutputsNotSource(g, audio); err != nil {
		return err
	}
	// opt.Total 只对单 FILE 有意义；多 FILE 的每段时长必须各探各的。
	total := 0.0
	if len(r.groups) == 1 {
		total = r.opt.Total
	}
	if total <= 0 {
		total = ProbeDurationCtx(r.opt.Ctx, audio)
		if r.opt.Ctx != nil && r.opt.Ctx.Err() != nil {
			return ErrCancelled
		}
	}
	cover := strings.TrimSpace(r.opt.Cover)
	if cover == "" {
		cover = findCover(filepath.Dir(audio))
	}
	for i := g.Start; i < g.Start+g.Count && i < len(r.sh.Tracks); i++ {
		if err := r.splitTrack(g, i, audio, total, cover); err != nil {
			return err
		}
	}
	return nil
}

// checkOutputsNotSource 在动 ffmpeg 之前拒绝「某轨输出目标就是该组输入整轨」。
func (r *splitRun) checkOutputsNotSource(g Group, audio string) error {
	for i := g.Start; i < g.Start+g.Count && i < len(r.sh.Tracks); i++ {
		if r.sh.Tracks[i].Start < 0 {
			continue
		}
		name := OutputName(r.sh.Tracks[i])
		if sameFilePath(filepath.Join(r.outDir, name), audio) {
			return core.NewAppError("cue_target_is_source",
				fmt.Sprintf("第 %d 轨的输出目标与输入整轨是同一个文件（%s），已整批拒绝；请更换输出目录或调整文件名",
					r.sh.Tracks[i].No, name),
				model.NoteParams{"track": r.sh.Tracks[i].No, "file": name})
		}
	}
	return nil
}

// sameFilePath 判断两个路径是否指向同一个已存在的文件（按文件身份，兼容软链与
// Windows 大小写别名）。任一方不存在都视为不同，不会把尚未创建的目标误判成源。
func sameFilePath(a, b string) bool {
	fa, ea := os.Stat(a)
	fb, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(fa, fb)
}

func (r *splitRun) splitTrack(g Group, i int, audio string, total float64, cover string) error {
	if r.opt.Ctx != nil && r.opt.Ctx.Err() != nil {
		return ErrCancelled
	}
	t := r.sh.Tracks[i]
	// 起点为负的轨会被跳过，不产生文件。
	if t.Start < 0 {
		return nil
	}
	lastInGroup := i+1 >= g.Start+g.Count || i+1 >= len(r.sh.Tracks)
	dur, err := trackDuration(t, lastInGroup, total)
	if err != nil {
		return err
	}
	name := OutputName(t)
	dst := filepath.Join(r.outDir, name)
	if r.resumeHit(dst, name, i, audio, t, dur) {
		return nil
	}
	// 先写隐藏中间态，成功后再改名成最终文件：ffmpeg 中途被杀/磁盘写满
	// 只会留下可清理的半成品，不会顶着一个看起来正常的正式文件名。
	tmp, terr := uniquePartTempFile(dst)
	if terr != nil {
		return fmt.Errorf("第 %d 轨创建中间文件失败：%v", t.No, terr)
	}
	if rerr := r.render(tmp, t, dur, audio, cover); rerr != nil {
		_ = os.Remove(tmp)
		return rerr
	}
	if cerr := r.commit(tmp, dst, audio, t, dur); cerr != nil {
		return cerr
	}
	r.out = append(r.out, dst)
	r.noteProgress(i, name)
	return nil
}

// trackDuration 算单轨时长；缺终点只允许最后一轨用整轨总时长补齐。
func trackDuration(t Track, lastInGroup bool, total float64) (float64, error) {
	dur := t.Duration
	// 只有每组最后一轨没有「下一轨起点」，才允许用整轨总时长补终点。
	// 中间轨缺终点说明时间轴坏了，补成「切到文件尾」会吞掉后面所有轨。
	if dur <= 0 && lastInGroup && total > 0 {
		dur = total - t.Start
	}
	if dur <= 0 && total > 0 {
		if t.Start >= total {
			return 0, fmt.Errorf("第 %d 轨起点 %.2f 秒已经超过整轨总时长 %.2f 秒", t.No, t.Start, total)
		}
		return 0, fmt.Errorf("第 %d 轨缺少有效的结束时间（INDEX 时间轴异常），已拒绝切出会与后续轨重叠的音频", t.No)
	}
	if dur <= 0 {
		return 0, fmt.Errorf("第 %d 轨缺少有效的结束时间（INDEX 时间轴异常），已拒绝切分", t.No)
	}
	return dur, nil
}

func (r *splitRun) noteProgress(i int, msg string) {
	if r.opt.Progress != nil {
		r.opt.Progress(i+1, len(r.sh.Tracks), msg)
	}
}

// render 把一轨转成中间的 FLAC 半成品；取消与转码失败分开处理。
func (r *splitRun) render(tmp string, t Track, dur float64, audio, cover string) error {
	args := buildArgs(audio, tmp, t, dur, cover, r.sh, len(r.sh.Tracks))
	var cmd *avio.Cmd
	if r.opt.Ctx != nil {
		cmd = avio.CommandContext(r.opt.Ctx, r.exe, args...) // #nosec G204 -- exe 来自固定候选/LookPath，参数由受控路径与 cue 文本拼成
	} else {
		cmd = avio.Command(r.exe, args...) // #nosec G204 -- 同上
	}
	b, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if r.opt.Ctx != nil && r.opt.Ctx.Err() != nil {
		return ErrCancelled
	}
	msg := strings.TrimSpace(string(b))
	if len(msg) > 400 {
		msg = core.TruncateUTF8Bytes(msg, 400)
	}
	return fmt.Errorf("第 %d 轨转码失败：%v %s", t.No, err, msg)
}

// backupTargetForOverwrite 把将被覆盖的正式文件改名为隐藏备份；改名前先落
// 恢复清单，失败路径负责清理半成品 tmp，返回的错误可直接交给调用方。
func (r *splitRun) backupTargetForOverwrite(dst string, t Track, tmp string) (string, error) {
	if !(r.opt.Overwrite || r.opt.Resume) {
		return "", nil
	}
	if _, serr := os.Stat(dst); serr != nil {
		return "", nil
	}
	bak, berr := uniqueBackupPath(dst)
	if berr != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("第 %d 轨创建备份名失败：%v", t.No, berr)
	}
	if werr := writeCueRecoveryCommitRecord(dst, bak, tmp); werr != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("第 %d 轨写入恢复清单失败，未改动旧文件：%v", t.No, werr)
	}
	if rerr := atomicfs.RenameRetry(dst, bak); rerr != nil {
		_ = removeCueRecoveryRecord(dst)
		_ = os.Remove(tmp)
		return "", fmt.Errorf("第 %d 轨备份旧文件失败：%v", t.No, rerr)
	}
	return bak, nil
}

// rollbackCueCommit 在提交失败后把旧文件备份改回正式名；只有回滚成功才删清单，
// 回滚失败时清单保持 rollback 状态，方便下次恢复或人工处理。回滚状态写失败时
// 保留 tmp：否则清单停留在 publishing 且 tmp 消失，会被下次恢复误判成已发布。
func rollbackCueCommit(dst, bak, tmp string, track int, cause error) error {
	stateErr := updateCueRecoveryState(dst, cueRecoveryRollback)
	if stateErr == nil && tmp != "" {
		if rerr := os.Remove(tmp); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			store.Logf("WARN", "CUE 回滚清理中间文件失败: "+tmp+" : "+rerr.Error())
		}
	}
	if rbErr := atomicfs.RenameNoReplace(bak, dst); rbErr != nil {
		if stateErr != nil {
			return fmt.Errorf("第 %d 轨提交失败：%v；旧文件备份在 %s，中间文件已保留在 %s，请手动恢复（清单状态更新失败：%v；回滚失败：%v）", track, cause, bak, tmp, stateErr, rbErr)
		}
		return fmt.Errorf("第 %d 轨提交失败：%v；旧文件备份在 %s，恢复清单已保留，请手动恢复（回滚失败：%v）", track, cause, bak, rbErr)
	}
	// 先清中间文件再删清单：即使随后崩溃，残留清单仍可驱动恢复流程收敛
	//（备份已恢复、中间文件已删，恢复时走“备份缺失”分支清理清单）。
	if stateErr != nil && tmp != "" {
		if rerr := os.Remove(tmp); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			store.Logf("WARN", "CUE 回滚后清理中间文件失败: "+tmp+" : "+rerr.Error())
		}
	}
	if rerr := removeCueRecoveryRecord(dst); rerr != nil {
		store.Logf("WARN", "CUE 回滚后恢复清单清理失败: "+dst+" : "+rerr.Error())
	}
	return nil
}

// cleanupCuePublishedBackup 在发布成功后先把清单标成 published 再删旧备份，
// 这样中途崩溃也不会把已发布的旧备份误判成未完成回滚。
func cleanupCuePublishedBackup(dst, bak string) {
	if uerr := updateCueRecoveryState(dst, cueRecoveryPublished); uerr != nil {
		store.Logf("WARN", "CUE 发布后更新恢复清单状态失败: "+dst+" : "+uerr.Error())
	}
	if rerr := os.Remove(bak); rerr != nil {
		// 备份删除失败不能静默：目录/占用/只读都会让旧文件残留成隐藏备份。
		// 清单留着，下次启动按 published 状态再清理这份旧备份。
		store.Logf("WARN", "CUE 切分备份删除失败: "+bak+" : "+rerr.Error())
		return
	}
	if rerr := removeCueRecoveryRecord(dst); rerr != nil {
		store.Logf("WARN", "CUE 切分恢复清单清理失败: "+dst+" : "+rerr.Error())
	}
}

// commit 把半成品改名成正式文件；覆盖/续切冲突时先把旧文件改名备份，失败可回退。
// 提交成功后写入完成标记，供下次续切判断同名输出是否可信。
func (r *splitRun) commit(tmp, dst, audio string, t Track, dur float64) error {
	// 兜底防线：目标就是当前输入整轨时，覆盖/续切会把整轨备份后删掉，再拿它当
	// 后续轨道的源。正常在 splitGroup 已整组拒绝，这里防止绕过预检的调用方。
	if sameFilePath(dst, audio) {
		_ = os.Remove(tmp)
		return core.NewAppError("cue_target_is_source",
			fmt.Sprintf("第 %d 轨的输出目标与输入整轨是同一个文件（%s），已拒绝覆盖", t.No, filepath.Base(dst)),
			model.NoteParams{"track": t.No, "file": filepath.Base(dst)})
	}
	// 同名目标是目录（用户手工建了 01 - 歌名.flac/ 这类目录）：绝不能把目录
	// rename 成备份再删掉，直接拒绝该轨，避免非空目录残留在隐藏备份名下。
	if df, derr := os.Stat(dst); derr == nil && df.IsDir() {
		_ = os.Remove(tmp)
		return fmt.Errorf("第 %d 轨目标是目录，拒绝切分：%s", t.No, dst)
	}
	bak, berr := r.backupTargetForOverwrite(dst, t, tmp)
	if berr != nil {
		return berr
	}
	if bak != "" {
		// 先把清单标成 publishing 再发布：若在 RenameNoReplace 成功后、
		// 标 published 之前崩溃，恢复逻辑可凭临时文件与目标指纹安全收敛。
		if perr := updateCueRecoveryState(dst, cueRecoveryPublishing); perr != nil {
			if rbErr := rollbackCueCommit(dst, bak, tmp, t.No, perr); rbErr != nil {
				return rbErr
			}
			return fmt.Errorf("第 %d 轨更新恢复清单状态失败，已回滚旧文件：%v", t.No, perr)
		}
	}
	if err := atomicfs.RenameNoReplace(tmp, dst); err != nil {
		if bak != "" {
			// 回滚也不能覆盖提交窗口里新出现的同名目标；失败时保留隐藏备份和
			// rollback 清单，不能先删清单或先删 tmp 再搬文件。
			if rbErr := rollbackCueCommit(dst, bak, tmp, t.No, err); rbErr != nil {
				return rbErr
			}
		} else {
			_ = os.Remove(tmp)
		}
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("第 %d 轨提交时目标已出现，未覆盖：%s", t.No, dst)
		}
		return fmt.Errorf("第 %d 轨提交失败：%v", t.No, err)
	}
	if bak != "" {
		cleanupCuePublishedBackup(dst, bak)
	}
	if err := r.writeDoneMark(dst, audio, t, dur); err != nil {
		// 标记写失败不回滚已提交的音频：留待下次续切时按冲突重切。但不能静默——
		// 用户看到的是「切过了却没标记」，下次续切会当成新曲再切一遍。
		store.Logf("WARN", "CUE 完成标记写入失败: "+dst+" : "+err.Error())
	}
	return nil
}
