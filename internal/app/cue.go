package app

// CUE 文件预览与分割/补标签前置校验用例。
// HTTP 层只解析查询/请求体、调用服务并映射任务启动结果与错误。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/cue"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// UseCaseError 携带稳定的 HTTP 状态码、错误码、消息与参数，由传输层直接映射。
type UseCaseError struct {
	Status  int
	Code    string
	Message string
	Params  model.NoteParams
}

func (e *UseCaseError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// cueAudioExts 是「能当整轨源」的扩展名。DSF/DFF 也能切，但转 FLAC 后
// 音量与音质仍是 DSD 解出来的结果，不在这里拦，交给用户自己判断。
var cueAudioExts = map[string]bool{
	".flac": true, ".ape": true, ".wav": true, ".wv": true,
	".m4a": true, ".mp3": true, ".dsf": true, ".dff": true, ".tta": true,
}

// cueParseDetail 给 CUE 解析失败一个稳定明细码，原始解析器文案仍放在 detail。
func cueParseDetail(err error) model.NoteParams {
	return model.NoteParams(core.DetailParams(core.NewDetailError("cue_parse_invalid", err, model.NoteParams{
		"detail": err.Error()})))
}

// cueAllowedDirs 是分割允许触碰的目录：音乐目录 + 待整理目录 + 整理根。
// cue 通常躺在待整理目录里，只认 music_dirs 会把最常见的情况挡在外面。
func cueAllowedDirs(cfg *store.Config) []string {
	if cfg == nil {
		return nil
	}
	dirs := append([]string(nil), cfg.MusicDirs...)
	for _, v := range []string{cfg.Organize.Inbox, cfg.Organize.Root} {
		if v != "" {
			dirs = append(dirs, v)
		}
	}
	return dirs
}

func cueRootPolicy(cfg *store.Config) *store.RootPolicy {
	return cfg.RootPolicyForRoots(cueAllowedDirs(cfg))
}

// CueListInput 是 CUE 列表查询参数与权限回调。
type CueListInput struct {
	Dir    string
	Viewer bool
	ACL    func(string) bool
}

// CueItemView 是 CUE 列表的一项，字段与旧 JSON 协议保持一致。
type CueItemView struct {
	Cue         string           `json:"cue"`
	Name        string           `json:"name"`
	Dir         string           `json:"dir"`
	Error       string           `json:"error,omitempty"`
	ErrorCode   string           `json:"error_code,omitempty"`
	ErrorParams model.NoteParams `json:"error_params,omitempty"`
	Album       string           `json:"album,omitempty"`
	Artist      string           `json:"artist,omitempty"`
	Genre       string           `json:"genre,omitempty"`
	Date        string           `json:"date,omitempty"`
	Tracks      int              `json:"tracks,omitempty"`
	Multi       bool             `json:"multi,omitempty"`
	Mode        string           `json:"mode,omitempty"`
	Files       *[]string        `json:"files,omitempty"`
	Audio       string           `json:"audio,omitempty"`
	OutDir      string           `json:"out_dir,omitempty"`
}

// CueListResponse 是 CUE 列表响应，字段与旧 JSON 协议一致。
type CueListResponse struct {
	OK    bool          `json:"ok"`
	Dir   string        `json:"dir"`
	Inbox string        `json:"inbox"`
	Items []CueItemView `json:"items"`
}

// CueList 列出目录下的 cue（默认待整理目录），顺带把解析结果和候选整轨带出来。
// 只往下走三层：cue 一般就放在专辑目录里，再深的多半是备份/缓存。
func (s *OrganizeService) CueList(in CueListInput) (CueListResponse, *UseCaseError) {
	cfg := store.LoadConfigSnapshot()
	dir := strings.TrimSpace(in.Dir)
	inbox := ""
	if cfg != nil {
		inbox = cfg.Organize.Inbox
	}
	if dir == "" {
		dir = inbox
	}
	if dir == "" {
		return CueListResponse{}, &UseCaseError{Status: 400, Code: "cue_inbox_unset", Message: "没有待整理目录：请先在设置里指定，或带上 dir 参数"}
	}
	policy := cueRootPolicy(cfg)
	if !policy.CheckLoose(dir).Allow {
		return CueListResponse{}, &UseCaseError{Status: 403, Code: "cue_dir_outside_library", Message: "目录不在音乐目录或待整理目录内"}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() { // #nosec G703 -- dir 已通过 RootPolicy 白名单校验
		if in.Viewer {
			masked := readmodel.ViewerPath(true, dir)
			return CueListResponse{}, &UseCaseError{Status: 400, Code: "cue_dir_not_found", Message: "目录不存在：" + masked, Params: model.NoteParams{"dir": masked}}
		}
		return CueListResponse{}, &UseCaseError{Status: 400, Code: "cue_dir_not_found", Message: "目录不存在：" + dir, Params: model.NoteParams{"dir": dir}}
	}
	// 目录边界与存在性通过后再按当前使用用户做 ACL：只读访客对该目录无权时不应枚举其下 CUE。
	if in.ACL != nil && !in.ACL(dir) {
		return CueListResponse{}, &UseCaseError{Status: 403, Code: "cue_dir_access_denied", Message: "当前用户无权访问该目录"}
	}
	logicalRoot := filepath.Clean(dir)
	walkRoot, werr := store.ResolveWalkRoot(dir)
	if werr != nil {
		if in.Viewer {
			return CueListResponse{}, &UseCaseError{Status: 400, Code: "cue_dir_resolve_failed", Message: "目录无法解析", Params: readmodel.ViewerDetailParams(model.NoteParams{"dir": readmodel.ViewerPath(true, dir)})}
		}
		return CueListResponse{}, &UseCaseError{Status: 400, Code: "cue_dir_resolve_failed", Message: "目录无法解析：" + dir + "：" + werr.Error(), Params: model.NoteParams{"dir": dir, "detail": werr.Error()}}
	}
	base := cueOutBase(inbox, dir)
	walked, werr := cueWalkItems(walkRoot, logicalRoot, base, in.ACL)
	if werr != nil {
		if in.Viewer {
			return CueListResponse{}, &UseCaseError{Status: 500, Code: "cue_dir_read_failed", Message: "目录读取失败", Params: readmodel.ViewerDetailParams(model.NoteParams{"dir": readmodel.ViewerPath(true, dir)})}
		}
		return CueListResponse{}, &UseCaseError{Status: 500, Code: "cue_dir_read_failed", Message: "读取 CUE 目录失败：" + werr.Error(), Params: model.NoteParams{"dir": dir, "detail": werr.Error()}}
	}
	items := maskCueItems(in.Viewer, walked)
	sort.Slice(items, func(i, j int) bool { return items[i].Cue < items[j].Cue })
	return CueListResponse{OK: true, Dir: readmodel.ViewerPath(in.Viewer, dir), Inbox: readmodel.ViewerPath(in.Viewer, inbox), Items: items}, nil
}

// cueOutBase 是建议落点的基目录：优先待整理目录，没有就用当前目录。
func cueOutBase(inbox, dir string) string {
	if inbox != "" {
		return inbox
	}
	return dir
}

// cueWalkItems 遍历目录收集 cue 条目，深度超过三层就不再下钻。
// acl 非空时跳过当前用户无权读取的 CUE；软链文件不跟随，避免枚举库外目标。
// 根目录打不开时返回错误，不能吞掉后让接口返回 200 空列表；更深层子目录
// 无权读取时只跳过该子树，不能因为一个坏子目录让整个 CUE 列表 500。
func cueWalkItems(walkRoot, logicalRoot, base string, acl func(string) bool) ([]CueItemView, error) {
	walkRoot = filepath.Clean(walkRoot)
	logicalRoot = filepath.Clean(logicalRoot)
	items := make([]CueItemView, 0, 16)
	rootDepth := strings.Count(logicalRoot, string(os.PathSeparator))
	err := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error { // #nosec G703 -- 同上
		if err != nil {
			action := cueWalkErrAction(walkRoot, p, d, err)
			if action == nil || action == fs.SkipDir {
				store.Logf("WARN", "CUE scan: skip unreadable path "+p+"："+err.Error())
			}
			return action
		}
		lp := cueLogicalPath(p, walkRoot, logicalRoot)
		if d.IsDir() {
			if strings.Count(filepath.Clean(lp), string(os.PathSeparator))-rootDepth >= 3 {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(lp), ".cue") {
			return nil
		}
		if acl != nil && !acl(lp) {
			return nil
		}
		items = append(items, cueItem(lp, base))
		return nil
	})
	if err != nil {
		store.Logf("WARN", "CUE scan: cannot walk "+walkRoot+"："+err.Error())
		return items, err
	}
	return items, nil
}

// cueWalkErrAction 区分根目录失败与子项失败：根目录失败必须向上返回错误，
// 子目录失败跳过整棵子树，子文件失败忽略该项，保留其余 CUE 条目。
func cueWalkErrAction(walkRoot, p string, d fs.DirEntry, err error) error {
	if err == nil {
		return nil
	}
	if core.SamePath(p, walkRoot) {
		return err
	}
	if d != nil && d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// cueLogicalPath 软链根按真实路径遍历，但 CUE 列表仍用用户配置的逻辑路径。
func cueLogicalPath(p, walkRoot, logicalRoot string) string {
	p = filepath.Clean(p)
	walkRoot = filepath.Clean(walkRoot)
	logicalRoot = filepath.Clean(logicalRoot)
	if core.SamePath(walkRoot, logicalRoot) {
		return p
	}
	if core.SamePath(p, walkRoot) {
		return logicalRoot
	}
	sep := string(os.PathSeparator)
	if strings.HasPrefix(p, walkRoot+sep) {
		rel := strings.TrimPrefix(p, walkRoot+sep)
		if rel == "" {
			return logicalRoot
		}
		return filepath.Join(logicalRoot, rel)
	}
	return p
}

// cueItem 解析一条 cue，并按「一轨一文件 / 整轨」两种模式填好条目。
func cueItem(lp, base string) CueItemView {
	it := CueItemView{Cue: lp, Name: filepath.Base(lp), Dir: filepath.Dir(lp)}
	sh, perr := cue.ParseFile(lp)
	if perr != nil {
		it.Error = perr.Error()
		it.ErrorCode = "cue_parse_failed"
		it.ErrorParams = model.NoteParams{"detail": perr.Error()}
		return it
	}
	it.Album = sh.Album
	it.Artist = sh.Artist
	it.Genre = sh.Genre
	it.Date = sh.Date
	it.Tracks = len(sh.Tracks)
	cueDir := filepath.Dir(lp)
	if sh.OneTrackPerFile() {
		cueTagMode(&it, sh, cueDir)
	} else {
		cueSplitMode(&it, sh, cueDir, lp, base)
	}
	return it
}

// cueTagMode 一轨一个文件：不分割，改成按 cue 补标签 + 改名，文件原地不动。
func cueTagMode(it *CueItemView, sh *cue.Sheet, cueDir string) {
	it.Multi = true
	it.Mode = "tag"
	files := make([]string, 0, len(sh.Groups))
	missing := make([]string, 0, len(sh.Groups))
	for gi := range sh.Groups {
		ap := findCueAudio(cueDir, sh.GroupAudio(gi))
		if ap == "" {
			missing = append(missing, oneLine(sh.GroupAudio(gi)))
			continue
		}
		files = append(files, ap)
	}
	it.Files = &files
	if len(missing) > 0 {
		it.Error = "有 " + strconv.Itoa(len(missing)) + " 个 FILE 找不到对应文件：" +
			strings.Join(missing, "、")
		it.ErrorCode = "cue_files_missing"
		it.ErrorParams = model.NoteParams{"count": len(missing), "files": strings.Join(missing, ", ")}
	}
}

// cueSplitMode 整轨切分：找出候选整轨并给出建议落点。
func cueSplitMode(it *CueItemView, sh *cue.Sheet, cueDir, lp, base string) {
	it.Mode = "split"
	want := sh.File
	if sh.MultiFile() {
		// 有的是「一个 FILE 挂多轨」的写法：按第一组取源，切分时按组各切各的。
		want = sh.GroupAudio(0)
	}
	audio := findCueAudio(cueDir, want)
	if audio == "" {
		it.Error = "同目录里找不到整轨音频（cue 写的 FILE 是 " + oneLine(sh.File) + "）"
		it.ErrorCode = "cue_audio_missing"
		it.ErrorParams = model.NoteParams{"file": oneLine(sh.File)}
	}
	it.Audio = audio
	// 建议落点：待整理目录/专辑名；专辑名缺就用 cue 文件名。
	// 前端会把这个值放进输入框，用户可以改。
	name := organize.SafeName(strings.TrimSpace(sh.Album))
	if name == "" {
		name = organize.SafeName(strings.TrimSuffix(filepath.Base(lp), filepath.Ext(lp)))
	}
	it.OutDir = filepath.Join(base, name)
}

// maskCueItems 按查看者身份把绝对路径换成可展示形式。
func maskCueItems(viewer bool, items []CueItemView) []CueItemView {
	out := make([]CueItemView, len(items))
	for i, it := range items {
		if viewer {
			rawCue := it.Cue
			// os.ReadFile 的 PathError 会带完整 cue 路径；Error 自由文本、ErrorParams
			// 的 file/files/detail 等任意键都可能带绝对路径，统一走访客脱敏，
			// 不能只替换 detail 或只依赖 rawCue 一个 hint。
			it.Error = readmodel.MaskViewerNoteText(true, it.Error, rawCue)
			if len(it.ErrorParams) > 0 {
				it.ErrorParams = readmodel.MaskViewerNoteParams(true, it.ErrorParams, rawCue)
			}
			it.Cue = readmodel.ViewerPath(true, it.Cue)
			it.Dir = readmodel.ViewerPath(true, it.Dir)
			it.Audio = readmodel.ViewerPath(true, it.Audio)
			it.OutDir = readmodel.ViewerPath(true, it.OutDir)
		}
		if it.Files != nil {
			names := make([]string, len(*it.Files))
			for j, f := range *it.Files {
				names[j] = readmodel.ViewerPath(viewer, f)
			}
			it.Files = &names
		}
		out[i] = it
	}
	return out
}

// findCueAudio 在同目录里找整轨：优先 cue 的 FILE 行写明的名字（大小写和
// 空格写法各家不一，按不区分大小写比较）。
//
// 只有「目录里恰好只有一个候选音频」时才允许回退到它：以前 FILE 对不上就
// 直接拿目录里第一个音频，扩展名不同（CDImage.flac vs 实际 CDImage.wav）
// 或目录里还有别的歌时，会拿错的整轨切出一整批垃圾文件。
func findCueAudio(dir, want string) string {
	names := cueAudioCandidates(dir)
	if len(names) == 0 {
		return ""
	}
	// FILE 行可能写成带目录的路径（CD1/track.flac）或 Windows 反斜杠，
	// 和目录项比只能比文件名部分，否则永远对不上又走回退。
	want = cueBaseName(want)
	if want != "" {
		for _, n := range names {
			if strings.EqualFold(n, want) {
				return filepath.Join(dir, n)
			}
		}
	}
	if len(names) == 1 {
		return filepath.Join(dir, names[0])
	}
	return ""
}

// cueBaseName 取 cue FILE 行里的文件名部分（兼容 / 与 \ 两种分隔符）。
func cueBaseName(want string) string {
	want = strings.TrimSpace(want)
	want = strings.ReplaceAll(want, `\`, "/")
	if i := strings.LastIndex(want, "/"); i >= 0 {
		want = want[i+1:]
	}
	return strings.TrimSpace(want)
}

// cueAudioCandidates 列出目录里可以当整轨的音频文件（按名字排序，结果稳定）。
func cueAudioCandidates(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		// 文件软链不是受支持的整轨来源：列出来只会诱导分割任务跟随到库外。
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 || !cueAudioExts[strings.ToLower(filepath.Ext(e.Name()))] {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "（空）"
	}
	if len([]rune(s)) > 80 {
		return string([]rune(s)[:80]) + "…"
	}
	return s
}

// CueSplitInput 是分割前置校验输入。
type CueSplitInput struct {
	Cue    string
	Audio  string
	OutDir string
}

// CueSplitPlan 是分割任务启动前校验通过后的参数与建议落点。
type CueSplitPlan struct {
	OutDir string
}

// CueSplitPlan 校验路径、解析 cue、判断多 FILE 写法并计算默认输出目录。
func (s *OrganizeService) CueSplitPlan(in CueSplitInput) (CueSplitPlan, *UseCaseError) {
	cuePath := strings.TrimSpace(in.Cue)
	audio := strings.TrimSpace(in.Audio)
	out := strings.TrimSpace(in.OutDir)
	if cuePath == "" || audio == "" {
		return CueSplitPlan{}, &UseCaseError{Status: 400, Code: "cue_path_missing", Message: "缺少 cue 或整轨音频路径"}
	}
	cfg := store.LoadConfigSnapshot()
	policy := cueRootPolicy(cfg)
	if err := checkCueSourcePaths(policy, cuePath, audio); err != nil {
		return CueSplitPlan{}, err
	}
	// 只解析一次 cue：多 FILE 判断和默认专辑名都用这一份结果。
	sh, perr := cue.ParseFile(cuePath)
	if perr != nil {
		return CueSplitPlan{}, &UseCaseError{Status: 400, Code: "cue_parse_failed", Message: "解析 cue 失败：" + perr.Error(), Params: cueParseDetail(perr)}
	}
	// 多 FILE 的 cue 每个文件本身就是一轨，切了只是白转一道码必须转一遍，
	// 正确的处理是补标签 + 改名。
	if sh.OneTrackPerFile() {
		return CueSplitPlan{}, &UseCaseError{Status: 400, Code: "cue_multi_file_no_split", Message: "这条 cue 是多 FILE 写法（一轨一个文件），不需要分割，请用「补标签 + 改名」"}
	}
	if out == "" {
		out = defaultCueOutDir(cfg, cuePath, sh.Album)
	}
	// 输出路径必须是绝对路径：相对路径可能以 "-" 开头，传给 ffmpeg 时会被
	// 当成选项而不是输出文件名。正常配置本就要求绝对路径，这里兜底拒绝。
	if !filepath.IsAbs(out) {
		return CueSplitPlan{}, &UseCaseError{Status: 400, Code: "cue_output_not_absolute", Message: "输出目录必须是绝对路径"}
	}
	if !policy.CheckLoose(out).Allow {
		return CueSplitPlan{}, &UseCaseError{Status: 403, Code: "cue_output_outside_library", Message: "输出目录不在音乐目录或待整理目录内"}
	}
	return CueSplitPlan{OutDir: out}, nil
}

// checkCueSourcePaths 校验 cue 与整轨音频都在允许目录内且确实存在。
func checkCueSourcePaths(policy *store.RootPolicy, cuePath, audio string) *UseCaseError {
	for _, p := range []string{cuePath, audio} {
		if !policy.CheckLoose(p).Allow {
			return &UseCaseError{Status: 403, Code: "cue_path_outside_library", Message: "路径不在音乐目录或待整理目录内"}
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return &UseCaseError{Status: 400, Code: "cue_file_not_found", Message: "文件不存在：" + p, Params: model.NoteParams{"path": p}}
		}
	}
	return nil
}

// defaultCueOutDir 未显式给输出目录时，默认落到「待整理目录/专辑名」。
func defaultCueOutDir(cfg *store.Config, cuePath, album string) string {
	inbox := ""
	if cfg != nil {
		inbox = cfg.Organize.Inbox
	}
	if inbox == "" {
		inbox = filepath.Dir(cuePath)
	}
	name := organize.SafeName(album)
	if name == "" {
		name = organize.SafeName(strings.TrimSuffix(filepath.Base(cuePath), ".cue"))
	}
	return filepath.Join(inbox, name)
}

// CueTagPlan 校验「一轨一个文件」cue 并返回曲目数。
func (s *OrganizeService) CueTagPlan(cuePath string) (int, *UseCaseError) {
	cuePath = strings.TrimSpace(cuePath)
	if cuePath == "" {
		return 0, &UseCaseError{Status: 400, Code: "cue_path_missing", Message: "缺少 cue 路径"}
	}
	cfg := store.LoadConfigSnapshot()
	if !cueRootPolicy(cfg).CheckLoose(cuePath).Allow {
		return 0, &UseCaseError{Status: 403, Code: "cue_path_outside_library", Message: "路径不在音乐目录或待整理目录内"}
	}
	if st, err := os.Stat(cuePath); err != nil || st.IsDir() {
		return 0, &UseCaseError{Status: 400, Code: "cue_file_not_found", Message: "文件不存在：" + cuePath, Params: model.NoteParams{"path": cuePath}}
	}
	sh, perr := cue.ParseFile(cuePath)
	if perr != nil {
		return 0, &UseCaseError{Status: 400, Code: "cue_parse_failed", Message: "解析 cue 失败：" + perr.Error(), Params: cueParseDetail(perr)}
	}
	if !sh.OneTrackPerFile() {
		return 0, &UseCaseError{Status: 400, Code: "cue_not_multi_file", Message: "这条 cue 不是「一轨一个文件」的写法，应当用分割而不是补标签"}
	}
	return len(sh.Tracks), nil
}
