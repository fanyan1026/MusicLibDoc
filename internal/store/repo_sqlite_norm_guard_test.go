package store

// 目录归一化口径的唯一性守卫（r22 审核轮 P3）。
// 目录过滤走生成列 album_dir_norm（SQL 表达式 albumDirNormSQL），Go 侧 normDir
// 用来算上下界、拼前缀区间。两份实现一旦漂移，点目录会漏歌或串目录，而且只在
// 特定写法（反斜杠 / 尾斜杠 / 双斜杠）下复现。这里逐例比对两者的结果。

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNormDirMatchesGeneratedColumn(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer repo.Close()
	inputs := []string{
		"", "/", "//", "/music", "/music/", "/music//a", "music/a/b/",
		`\music\a`, `/music\a\`, `//music///a//`, " /music/a ",
		"/音乐/周杰伦/七里香/", "C:/Music/a", "C:\\Music\\a\\", "/a/b\tc",
	}
	// albumDirNormSQL 里写的是列名，这里换成占位符求值，表达式本体不变。
	evalSQL := `SELECT ` + strings.Replace(albumDirNormSQL, "album_dir", "?", 1)
	for _, in := range inputs {
		var sqlVal string
		if err := repo.db.QueryRow(evalSQL, in).Scan(&sqlVal); err != nil {
			t.Fatalf("eval %q: %v", in, err)
		}
		if sqlVal != normDir(in) {
			t.Errorf("归一化口径漂移：输入 %q SQL=%q Go=%q", in, sqlVal, normDir(in))
		}
	}
}

// 生成列实际取值必须与 Go 侧一致（列值由 SQLite 算，过滤边界却由 Go 算）。
func TestAlbumDirNormColumnMatchesGo(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer repo.Close()
	raws := []string{"/music/a", `/music/a\b`, "/music/a//c/", "music/a"}
	for i, raw := range raws {
		if _, err := repo.db.Exec(`INSERT INTO tracks(tkey,id,album_dir,extra_json) VALUES(?,?,?,'{}')`,
			"k"+string(rune('a'+i)), "id"+string(rune('a'+i)), raw); err != nil {
			t.Fatalf("insert %q: %v", raw, err)
		}
		var got string
		if err := repo.db.QueryRow(`SELECT album_dir_norm FROM tracks WHERE tkey=?`, "k"+string(rune('a'+i))).Scan(&got); err != nil {
			t.Fatalf("select: %v", err)
		}
		if got != normDir(raw) {
			t.Errorf("生成列取值漂移：album_dir=%q 列=%q Go=%q", raw, got, normDir(raw))
		}
	}
}
