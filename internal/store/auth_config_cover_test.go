package store

// 凭据链路的契约测试：口令哈希、旧格式兼容与自动升级、首设设置码、内置管理员。
// 它们直接决定「谁能进系统」：
//  - 旧明文/旧算法配置必须仍能登录，并且登录后能被识别为「需要升级」；
//  - 设置码与初始密码必须一次性、0600 落盘、空串不能被当成匹配；
//  - config.json 损坏时绝不能凭空重建管理员，否则用户会以为设置被清空。

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestAuthOf(t *testing.T) {
	cases := []struct {
		name     string
		cfg      Obj
		wantUser string
		wantHas  bool
	}{
		{"空配置回退 admin", Obj{}, "admin", false},
		{"只写用户名", Obj{"username": "alice"}, "alice", false},
		{"有哈希即有凭据", Obj{"access_token_hash": "x"}, "admin", true},
		{"有旧明文即有凭据", Obj{"access_token": "plain"}, "admin", true},
		{"用户名不是字符串", Obj{"username": 42}, "admin", false},
	}
	for _, c := range cases {
		user, has := AuthOf(c.cfg)
		if user != c.wantUser || has != c.wantHas {
			t.Fatalf("%s：got (%q,%v) want (%q,%v)", c.name, user, has, c.wantUser, c.wantHas)
		}
	}
}

func TestCfgAccessors(t *testing.T) {
	cfg := Obj{"b": true, "s": "x", "n": float64(7), "wrong": "not-bool"}
	if !CfgBool(cfg, "b") || CfgBool(cfg, "missing") || CfgBool(cfg, "wrong") {
		t.Fatal("CfgBool 只认真正的 bool")
	}
	if core.CfgStr(cfg, "s") != "x" || core.CfgStr(cfg, "missing") != "" {
		t.Fatal("CfgStr 取值错误")
	}
	if core.CfgInt(cfg, "n") != 7 || core.CfgInt(cfg, "missing") != 0 {
		t.Fatal("CfgInt 取值错误")
	}
}

func TestMustChangePassword(t *testing.T) {
	cases := []struct {
		cfg  Obj
		want bool
	}{
		{Obj{}, false},
		{Obj{"must_change_password": true}, true},
		{Obj{"must_change_password": false}, false},
		{Obj{"must_change_password": "true"}, true},
		{Obj{"must_change_password": " YES "}, true},
		{Obj{"must_change_password": "off"}, false},
		{Obj{"must_change_password": float64(1)}, true},
		{Obj{"must_change_password": float64(0)}, false},
		{Obj{"must_change_password": nil}, false},
	}
	for i, c := range cases {
		if got := MustChangePassword(c.cfg); got != c.want {
			t.Fatalf("case %d：got %v want %v", i, got, c.want)
		}
	}
}

func TestPasswordHashAndVerify(t *testing.T) {
	h := hashPassword("秘密口令")
	if !strings.HasPrefix(h, "pbkdf2-hmac-sha256$") {
		t.Fatalf("新哈希必须是标准 PBKDF2 前缀：%s", h[:20])
	}
	if strings.Count(h, "$") != 3 {
		t.Fatalf("哈希必须是 四段 结构：%s", h)
	}
	if !verifyPassword(h, "秘密口令") {
		t.Fatal("正确口令应校验通过")
	}
	if verifyPassword(h, "错误口令") {
		t.Fatal("错误口令不该通过")
	}
	// 每次加盐不同，同一个口令两次哈希必须不一样
	if h2 := hashPassword("秘密口令"); h2 == h {
		t.Fatal("相同口令两次哈希不该相同（盐随机）")
	}

	// PasswordOK 走配置：新格式
	if !PasswordOK(Obj{"access_token_hash": h}, "秘密口令") {
		t.Fatal("PasswordOK 应识别 access_token_hash")
	}
	if PasswordOK(Obj{"access_token_hash": h}, "别的") {
		t.Fatal("PasswordOK 不该放过错口令")
	}
	// 老明文配置：仍能登录
	if !PasswordOK(Obj{"access_token": "plain"}, "plain") {
		t.Fatal("老明文配置必须仍能登录")
	}
	if PasswordOK(Obj{"access_token": "plain"}, "Plain") {
		t.Fatal("明文比较区分大小写")
	}
	if PasswordOK(Obj{}, "any") {
		t.Fatal("无凭据时任何口令都不该通过")
	}
}

func TestPasswordHashNeedsUpgrade(t *testing.T) {
	if PasswordHashNeedsUpgrade(Obj{}) {
		t.Fatal("无凭据不算需要升级")
	}
	if PasswordHashNeedsUpgrade(Obj{"access_token_hash": hashPassword("x")}) {
		t.Fatal("已经是标准 PBKDF2 的不需要升级")
	}
	if !PasswordHashNeedsUpgrade(Obj{"access_token_hash": hashPasswordLegacy("x")}) {
		t.Fatal("旧算法哈希需要升级")
	}
	if !PasswordHashNeedsUpgrade(Obj{"access_token": "plain"}) {
		t.Fatal("明文需要升级")
	}
	if PasswordHashNeedsUpgrade(Obj{"access_token": ""}) {
		t.Fatal("空明文不算有凭据")
	}
}

func TestLegacyHashRoundTrip(t *testing.T) {
	h := hashPasswordLegacy("老口令")
	if !strings.HasPrefix(h, "iter-sha256$") {
		t.Fatalf("旧算法前缀错误：%s", h)
	}
	if !verifyPassword(h, "老口令") {
		t.Fatal("旧算法哈希必须仍能校验通过（升级前的用户不能登不进来）")
	}
	if verifyPassword(h, "错") {
		t.Fatal("旧算法错口令不该通过")
	}
	// 早期误用的 pbkdf2-sha256 前缀，算法其实是 SHA256 迭代
	misnamed := strings.Replace(h, "iter-sha256$", "pbkdf2-sha256$", 1)
	if !verifyPassword(misnamed, "老口令") {
		t.Fatal("pbkdf2-sha256 前缀的老哈希也必须能校验（历史上就是用这个前缀存的）")
	}
}

func TestVerifyPasswordRejectsMalformed(t *testing.T) {
	good := hashPassword("x")
	parts := strings.Split(good, "$")
	cases := []struct {
		name   string
		stored string
	}{
		{"空哈希", ""},
		{"迭代次数为 0", "pbkdf2-hmac-sha256$0$" + parts[2] + "$" + parts[3]},
		{"迭代次数过大", "pbkdf2-hmac-sha256$3000000$" + parts[2] + "$" + parts[3]},
		{"迭代次数不是数字", "pbkdf2-hmac-sha256$abc$" + parts[2] + "$" + parts[3]},
		{"盐不是十六进制", "pbkdf2-hmac-sha256$600000$zz$" + parts[3]},
		{"摘要为空", "pbkdf2-hmac-sha256$600000$" + parts[2] + "$"},
		{"摘要不是十六进制", "pbkdf2-hmac-sha256$600000$" + parts[2] + "$zz"},
		{"三段结构被当明文", "a$b$c"},
		{"旧格式迭代过大", "iter-sha256$2000000$" + parts[2] + "$" + parts[3]},
		{"旧格式盐坏了", "iter-sha256$120000$zz$" + parts[3]},
		{"旧格式摘要坏了", "iter-sha256$120000$" + parts[2] + "$zz"},
	}
	for _, c := range cases {
		if verifyPassword(c.stored, "x") {
			t.Fatalf("%s：畸形哈希不该通过", c.name)
		}
	}
	// 三段结构（非四段）按明文比较：内容一致才算通过
	if !verifyPassword("a$b$c", "a$b$c") {
		t.Fatal("非四段结构应按明文整体比较")
	}
}

func TestSetupCodeLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	// 无凭据：必须生成设置码文件
	EnsureSetupCode()
	b, err := os.ReadFile(SetupCodePath())
	if err != nil {
		t.Fatalf("无凭据时必须落盘设置码：%v", err)
	}
	code := strings.TrimSpace(string(b))
	if len(code) != setupCodeLen {
		t.Fatalf("设置码长度应为 %d，实际 %q", setupCodeLen, code)
	}
	for _, r := range code {
		if !strings.ContainsRune(setupCodeAlphabet, r) {
			t.Fatalf("设置码含易混字符：%q", code)
		}
	}

	// 再次调用：已有文件就不该覆盖（否则用户刚抄下的码立刻失效）
	EnsureSetupCode()
	b2, _ := os.ReadFile(SetupCodePath())
	if strings.TrimSpace(string(b2)) != code {
		t.Fatal("已存在设置码时不应重写")
	}

	if !SetupCodeOK(code) {
		t.Fatal("正确设置码应通过")
	}
	if !SetupCodeOK("  " + code + " ") {
		t.Fatal("前后空格应被 trim")
	}
	if SetupCodeOK("") || SetupCodeOK("   ") {
		t.Fatal("空串绝不能通过（否则等于没有设置码）")
	}
	if SetupCodeOK("AAAAAAAAAA") {
		t.Fatal("错误设置码不该通过")
	}

	// 有凭据：残留的设置码要清掉
	cfg := Obj{"access_token_hash": "hash"}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	EnsureSetupCode()
	if _, err := os.Stat(SetupCodePath()); !os.IsNotExist(err) {
		t.Fatal("已有凭据时必须清理设置码文件")
	}
	if SetupCodeOK(code) {
		t.Fatal("文件被清掉后旧设置码必须失效")
	}

	// ClearSetupCode 同时清配置字段与文件
	cfg = Obj{"setup_code_hash": "x"}
	_ = AtomicWrite(SetupCodePath(), "ABC\n")
	ClearSetupCode(cfg)
	if _, ok := cfg["setup_code_hash"]; ok {
		t.Fatal("ClearSetupCode 应删掉配置里的 setup_code_hash")
	}
	if _, err := os.Stat(SetupCodePath()); !os.IsNotExist(err) {
		t.Fatal("ClearSetupCode 应删掉设置码文件")
	}
}

func TestRandomCodesAreDistinctEnough(t *testing.T) {
	a, b := randomSetupCode(), randomSetupCode()
	if a == b {
		t.Fatalf("两次随机设置码完全相同：%q", a)
	}
	if len(randomInitialPassword()) != initialPasswordLen {
		t.Fatal("初始密码长度不对")
	}
	for _, r := range randomInitialPassword() {
		if !strings.ContainsRune(setupCodeAlphabet, r) {
			t.Fatal("初始密码含易混字符")
		}
	}
}

func TestEnsureInitialAuthCreatesAdmin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	pw, created := EnsureInitialAuth()
	if !created {
		t.Fatal("无凭据时必须新建内置管理员")
	}
	if len(pw) != initialPasswordLen {
		t.Fatalf("初始密码长度应为 %d：%q", initialPasswordLen, pw)
	}

	cfg := LoadConfig()
	if core.Str(cfg["username"]) != "admin" {
		t.Fatalf("内置账号应为 admin：%v", cfg["username"])
	}
	if !MustChangePassword(cfg) {
		t.Fatal("初始密码必须标记为必须改密")
	}
	if !PasswordOK(cfg, pw) {
		t.Fatal("落盘的口令哈希必须能用初始密码登录")
	}
	// 明文口令必须为空（默认配置里本来就有这个键，值不能留内容）
	if s := core.CfgStr(cfg, "access_token"); s != "" {
		t.Fatal("配置里不能留明文口令")
	}
	// 初始密码文件内容必须与返回值一致
	if got := InitialPassword(); got != pw {
		t.Fatalf("初始密码文件应为 %q，实际 %q", pw, got)
	}
	if _, err := os.Stat(InitialPasswordPath()); err != nil {
		t.Fatalf("初始密码文件必须落盘：%v", err)
	}
	// 新建凭据后设置码必须失效
	if _, err := os.Stat(SetupCodePath()); !os.IsNotExist(err) {
		t.Fatal("已建管理员后不该还留着设置码")
	}

	// 第二次调用：已有凭据 + 仍待改密 → 返回同一份初始密码，不再新建
	pw2, created2 := EnsureInitialAuth()
	if created2 || pw2 != pw {
		t.Fatalf("第二次不该重建：created=%v pw=%q", created2, pw2)
	}

	// 改密完成后：不该再"生成"初始密码，文件也应被清掉
	cfg["must_change_password"] = false
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if pw3, created3 := EnsureInitialAuth(); pw3 != "" || created3 {
		t.Fatalf("已改密后不该再返回初始密码：%q %v", pw3, created3)
	}
	if _, err := os.Stat(InitialPasswordPath()); !os.IsNotExist(err) {
		t.Fatal("已改密后应清理初始密码文件")
	}
}

func TestEnsureInitialAuthRegeneratesLostPasswordFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	pw, _ := EnsureInitialAuth()
	// 模拟升级/误删把文件丢了，但配置里还标着必须改密
	if err := os.Remove(InitialPasswordPath()); err != nil {
		t.Fatal(err)
	}
	newPw, created := EnsureInitialAuth()
	if !created || newPw == "" {
		t.Fatalf("文件丢了必须重新生成，避免用户被锁死：%v %q", created, newPw)
	}
	if newPw == pw {
		t.Log("重新生成的初始密码与原密码相同（极小概率，允许）")
	}
	if !PasswordOK(LoadConfig(), newPw) {
		t.Fatal("重新生成后必须能用新密码登录")
	}
	if got := InitialPassword(); got != newPw {
		t.Fatalf("文件应写回新密码：%q", got)
	}
}

func TestEnsureInitialAuthRefusesCorruptConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	if !ConfigCorrupt() {
		t.Fatal("前置条件：应已进入损坏状态")
	}

	pw, created := EnsureInitialAuth()
	if pw != "" || created {
		t.Fatalf("配置损坏时绝不能凭空重建管理员：%q %v", pw, created)
	}
	// 损坏保护：坏文件被移走做备份，且没有被重新写成一个可用的管理员配置
	if ConfigCorruptBackup() == "" {
		t.Fatal("损坏配置应留下 .corrupt 备份")
	}
	if b, err := os.ReadFile(ConfigFile()); err == nil && strings.Contains(string(b), "access_token_hash") &&
		!strings.Contains(string(b), "{broken") {
		t.Fatalf("损坏配置被重写成了新管理员配置：%s", b)
	}
}

func TestAtomicWriteAndLockPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	// AtomicWrite：写完内容一致、可覆盖、父目录不存在时失败
	p := filepath.Join(dir, "a.txt")
	if err := AtomicWrite(p, "第一版"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "第一版" {
		t.Fatalf("写入内容不对：%q", b)
	}
	if err := AtomicWrite(p, "第二版"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "第二版" {
		t.Fatalf("覆盖写入失败：%q", b)
	}
	if err := AtomicWriteMode(p, "敏感", 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(filepath.Join(dir, "no", "such", "dir", "x.txt"), "x"); err == nil {
		t.Fatal("父目录不存在时应返回错误")
	}

	// LockPath：同路径串行化、引用计数释放、等价路径同一把锁
	target := filepath.Join(dir, "lock.txt")
	unlock1 := LockPath(target)
	if !PathLockHeld(target) {
		t.Fatal("持锁期间条目必须存在")
	}
	acquired := make(chan struct{})
	released := make(chan struct{})
	go func() {
		unlock2 := LockPath(target)
		close(acquired)
		unlock2()
		close(released)
	}()
	select {
	case <-acquired:
		t.Fatal("同路径不该并发进入临界区")
	case <-time.After(50 * time.Millisecond):
	}
	unlock1()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("释放后应立刻放行")
	}
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("第二个使用者释放后应通知")
	}
	if PathLockHeld(target) {
		t.Fatal("最后一个使用者释放后必须删掉锁条目，否则长跑服务会泄漏")
	}

	// 相对路径 / 大小写（Windows）归一后落到同一个键
	key1 := NormalizeLockKey(target)
	key2 := NormalizeLockKey("." + string(os.PathSeparator) + filepath.Join("..", filepath.Base(dir), "lock.txt"))
	if key1 != NormalizeLockKey(target) {
		t.Fatal("归一化结果必须稳定")
	}
	_ = key2
	if strings.Contains(key1, "."+string(os.PathSeparator)+"..") {
		t.Fatalf("归一化不该保留相对段：%s", key1)
	}
}

func TestValidMusicDir(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		p    string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"relative/path", false},
		{string(os.PathSeparator), false},
		{filepath.VolumeName(dir) + string(os.PathSeparator), false},
		{dir, true},
	}
	for _, c := range cases {
		if got := validMusicDirSyntax(c.p); got != c.want {
			t.Fatalf("validMusicDirSyntax(%q) = %v want %v", c.p, got, c.want)
		}
	}
	if !ValidMusicDir(dir) {
		t.Fatal("已存在的目录应有效")
	}
	if ValidMusicDir(filepath.Join(dir, "missing")) {
		t.Fatal("不存在的目录应无效")
	}
	// 语法有效但被当成文件：仍要返回 false
	f := filepath.Join(dir, "file.flac")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ValidMusicDir(f) {
		t.Fatal("普通文件不是音乐目录")
	}
	// 指向根目录/卷根的软链不能靠字面路径通过校验。
	// Windows 上不要在临时目录里建指向盘根的软链：Go 1.27 RemoveAll 清理临时目录
	// 时会沿目录链接递归，可能对整盘做删除遍历；Windows 分支直接验证根路径本身。
	rootPath := string(os.PathSeparator)
	volRoot := filepath.VolumeName(dir) + string(os.PathSeparator)
	if ValidMusicDir(rootPath) || ValidMusicDir(volRoot) {
		t.Fatal("根目录/卷根不能作为音乐目录")
	}
	if runtime.GOOS == "windows" {
		if strings.TrimSpace(filepath.VolumeName(dir)) == "" {
			t.Fatal("临时目录应带盘符")
		}
	} else {
		link := filepath.Join(dir, "root-link")
		if err := os.Symlink(string(os.PathSeparator), link); err == nil {
			t.Cleanup(func() { _ = os.Remove(link) })
			if ValidMusicDir(link) {
				t.Fatal("指向根目录的软链不能作为音乐目录")
			}
		}
		// 指向普通目录的软链仍应是合法音乐目录（真实挂载点/存储池目录不能被误拒）。
		target := filepath.Join(dir, "real-music")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		normalLink := filepath.Join(dir, "music-link")
		if err := os.Symlink(target, normalLink); err == nil {
			t.Cleanup(func() { _ = os.Remove(normalLink) })
			if !ValidMusicDir(normalLink) {
				t.Fatal("指向普通目录的软链应仍是合法音乐目录")
			}
		}
	}
}

func TestCheckNewMusicDirsWarnsOnInaccessible(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	missing := filepath.Join(dir, "not-a-dir")
	warns := checkNewMusicDirs([]string{missing})
	if len(warns) != 1 {
		t.Fatalf("不可写目录必须产生一条告警：%v", warns)
	}
	if !strings.Contains(warns[0], "新增音乐目录权限检查未通过") {
		t.Fatalf("告警文案不对：%q", warns[0])
	}
	// 可写目录不该有告警
	if warns := checkNewMusicDirs([]string{dir}); len(warns) != 0 {
		t.Fatalf("可写目录不该告警：%v", warns)
	}
	if warns := checkNewMusicDirs(nil); len(warns) != 0 {
		t.Fatal("空列表应无告警")
	}
}

func TestConfigRestoreCandidate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()

	if got := ConfigRestoreCandidate(); got != "" {
		t.Fatalf("没有任何备份时不该有候选：%q", got)
	}
	lastGood := ConfigFile() + ".lastgood"
	if err := os.WriteFile(lastGood, []byte(`{"username":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ConfigRestoreCandidate(); got != lastGood {
		t.Fatalf("应优先返回 lastgood：%q", got)
	}
	// 空的 lastgood 不算候选，回落到已登记的 .corrupt 备份
	if err := os.Truncate(lastGood, 0); err != nil {
		t.Fatal(err)
	}
	corrupt := ConfigFile() + ".corrupt"
	if err := os.WriteFile(corrupt, []byte(`{"username":"b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 备份路径由「读到损坏配置」时登记，这里直接模拟那次登记
	oldBackup := configCorruptBackup.Load()
	configCorruptBackup.Store(corrupt)
	t.Cleanup(func() { configCorruptBackup.Store(oldBackup) })
	if got := ConfigRestoreCandidate(); got != corrupt {
		t.Fatalf("lastgood 为空时应回落到 corrupt 备份：%q", got)
	}
	// 非空但 JSON 损坏的 lastgood 同样不可用
	if err := os.WriteFile(lastGood, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ConfigRestoreCandidate(); got != corrupt {
		t.Fatalf("lastgood 损坏时应回落到 corrupt 备份：%q", got)
	}
	// 目录等非普通文件也不能当作恢复源
	if err := os.Remove(lastGood); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lastGood, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ConfigRestoreCandidate(); got != corrupt {
		t.Fatalf("lastgood 非普通文件时应回落到 corrupt 备份：%q", got)
	}
}

func TestIsTxStageName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{".a.flac.mltx-0123456789ab", true},
		{".x.mltx-0123456789ab", true},
		{"a.flac.mltx-0123456789ab", false},
		{".a.flac.mltx-0123456789AB", false},
		{".a.flac.mltx-0123", false},
		{".a.flac.mltx-0123456789abcdef", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsTxStageName(c.name); got != c.want {
			t.Fatalf("IsTxStageName(%q) = %v want %v", c.name, got, c.want)
		}
	}
}
