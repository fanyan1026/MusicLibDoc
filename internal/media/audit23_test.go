package media

// 审计 23 的回归：QuickTime 风格 moov/meta 不得写出第二份标签；
// albumartist 只写 TPE2，旧 TXXX:albumartist 必须清掉。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateM4ATagsKeepsSingleMetaWithoutUDTA(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "quicktime.m4a")
	ilst := BuildM4ABox("ilst", BuildM4ATextItem("\xa9nam", "Old Title"))
	meta := BuildM4ABox("meta", make([]byte, 4), BuildM4ABox("hdlr", make([]byte, 8)), ilst)
	moov := BuildM4ABox("moov", meta)
	data := append(BuildM4ABox("ftyp", []byte("M4A ")), moov...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateM4ATags(path, map[string]string{"title": "New Title"}, nil, false, nil); err != nil {
		t.Fatalf("写标签失败：%v", err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	outMoov := M4AFindBox(M4AParseBoxes(out, 0, len(out)), "moov")
	if outMoov == nil {
		t.Fatal("写出后缺少 moov")
	}
	metas, udtas := 0, 0
	for _, c := range M4AParseBoxes(out, outMoov.Body, outMoov.End) {
		switch c.Typ {
		case "meta":
			metas++
		case "udta":
			udtas++
		}
	}
	if metas != 1 || udtas != 0 {
		t.Fatalf("moov 直接子级 meta=%d udta=%d，期望 meta=1 udta=0（不得新建 udta）", metas, udtas)
	}
	if !bytes.Contains(out, []byte("New Title")) {
		t.Fatal("新标题未写入 moov/meta/ilst")
	}
	// meta 里的标题必须是新值，不能还留着旧值。
	Meta := M4AFindBox(M4AParseBoxes(out, outMoov.Body, outMoov.End), "meta")
	if Meta == nil {
		t.Fatal("找不到 moov/meta")
	}
	inner := M4AMetaInnerStart(out, Meta.Body, Meta.End)
	ilst2 := M4AFindBox(M4AParseBoxes(out, inner, Meta.End), "ilst")
	if ilst2 == nil {
		t.Fatal("找不到 ilst")
	}
	if bytes.Contains(out[ilst2.Start:ilst2.End], []byte("Old Title")) {
		t.Fatal("ilst 里仍有旧标题")
	}
}

func TestRewriteMP3AlbumArtistSingleRepresentation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "aa.mp3")
	body := append(TextFrameVersion(3, "TPE2", "Old Album Artist"), txxxFrameVersion(3, "albumartist", "Stale TXXX")...)
	body = append(body, TextFrameVersion(3, "TIT2", "Song")...)
	audio := []byte{0xFF, 0xFB, 0x90, 0x00, 1, 2, 3, 4}
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte(len(body)>>21) & 0x7F, byte(len(body)>>14) & 0x7F,
		byte(len(body)>>7) & 0x7F, byte(len(body)) & 0x7F}
	data := append(hdr, body...)
	data = append(data, audio...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RewriteMP3(path, map[string]string{"albumartist": "New Album Artist"}, nil, false, nil); err != nil {
		t.Fatalf("写标签失败：%v", err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	end, bodyEnd, ver, err := ID3TagForRewrite(out)
	if err != nil || end == 0 {
		t.Fatalf("读回 ID3 失败：%v", err)
	}
	frames := SplitFrames(out[10:bodyEnd], ver)
	tpe2, staleTXXX := 0, 0
	for _, fr := range frames {
		if fr.ID == "TPE2" {
			tpe2++
			if got := DecodeTextFrame(fr.Body); got != "New Album Artist" {
				t.Fatalf("TPE2=%q，期望新值", got)
			}
		}
		if fr.ID == "TXXX" {
			if k, _, ok := DecodeTXXX(fr.Body); ok && strings.EqualFold(strings.TrimSpace(k), "albumartist") {
				staleTXXX++
			}
		}
	}
	if tpe2 != 1 {
		t.Fatalf("TPE2 帧数=%d，期望 1", tpe2)
	}
	if staleTXXX != 0 {
		t.Fatalf("TXXX:albumartist 帧数=%d，期望 0", staleTXXX)
	}
}

func TestReadM4ADuplicateMetaPrefersLaterAlbumArtist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.m4a")
	directIlst := BuildM4ABox("ilst", BuildM4ATextItem("aART", "Old Album Artist"))
	direct := BuildM4ABox("meta", make([]byte, 4), BuildM4ABox("hdlr", make([]byte, 8)), directIlst)
	udtaIlst := BuildM4ABox("ilst", BuildM4ATextItem("aART", "New Album Artist"))
	udta := BuildM4ABox("udta", BuildM4ABox("meta", make([]byte, 4), BuildM4ABox("hdlr", make([]byte, 8)), udtaIlst))
	moov := BuildM4ABox("moov", direct, udta)
	data := append(BuildM4ABox("ftyp", []byte("M4A ")), moov...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := ReadM4A(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.AlbumArtist != "New Album Artist" {
		t.Fatalf("读到 albumartist=%q，期望后一份 udta 里的新值", info.AlbumArtist)
	}
}

// 后出现的空标签只是占位，不能覆盖前一份非空 title/artist/album。
func TestReadM4ADuplicateMetaEmptyLaterDoesNotClearFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup-empty.m4a")
	directIlst := BuildM4ABox("ilst",
		BuildM4ATextItem("\xa9nam", "真实标题"),
		BuildM4ATextItem("\xa9ART", "真实歌手"),
		BuildM4ATextItem("\xa9alb", "真实专辑"))
	direct := BuildM4ABox("meta", make([]byte, 4), BuildM4ABox("hdlr", make([]byte, 8)), directIlst)
	udtaIlst := BuildM4ABox("ilst",
		BuildM4ATextItem("\xa9nam", ""),
		BuildM4ATextItem("\xa9ART", ""),
		BuildM4ATextItem("\xa9alb", ""))
	udta := BuildM4ABox("udta", BuildM4ABox("meta", make([]byte, 4), BuildM4ABox("hdlr", make([]byte, 8)), udtaIlst))
	data := append(BuildM4ABox("ftyp", []byte("M4A ")), BuildM4ABox("moov", direct, udta)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := ReadM4A(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "真实标题" || info.Artist != "真实歌手" || info.Album != "真实专辑" {
		t.Fatalf("后一份空标签不应清空真实标签：title=%q artist=%q album=%q", info.Title, info.Artist, info.Album)
	}
}
