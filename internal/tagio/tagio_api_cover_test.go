package tagio

// 标签读写入口此前 Read / Validate / IsUnsupportedWrite 全 0%：
// 它们决定「读不到标签」会不会被当成「文件损坏」，以及不支持写入时
// 上层是否还能走旧 writer 修复。

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// writeMinimalWAV 造一个能解析的最小 WAV（PCM 16bit 单声道 44100Hz）。
func writeMinimalWAV(t *testing.T, path string, samples int) {
	t.Helper()
	dataSize := uint32(samples * 2)
	le := func(v uint32) []byte { return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }
	le16 := func(v uint16) []byte { return []byte{byte(v), byte(v >> 8)} }
	hdr := []byte("RIFF")
	hdr = append(hdr, le(36+dataSize)...)
	hdr = append(hdr, []byte("WAVEfmt ")...)
	hdr = append(hdr, le(16)...)      // fmt 块大小
	hdr = append(hdr, le16(1)...)     // PCM
	hdr = append(hdr, le16(1)...)     // 单声道
	hdr = append(hdr, le(44100)...)   // 采样率
	hdr = append(hdr, le(44100*2)...) // 字节率
	hdr = append(hdr, le16(2)...)     // 块对齐
	hdr = append(hdr, le16(16)...)    // 位深
	hdr = append(hdr, []byte("data")...)
	hdr = append(hdr, le(dataSize)...)
	data := append(hdr, make([]byte, dataSize)...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadMissingAndGarbage(t *testing.T) {
	if _, err := Read(filepath.Join(t.TempDir(), "none.mp3")); err == nil {
		t.Fatal("文件不存在必须报错")
	}
	p := filepath.Join(t.TempDir(), "bad.mp3")
	if err := os.WriteFile(p, []byte("this is not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(p); err == nil {
		t.Fatal("无法解析的文件必须报错，不能返回空标签冒充成功")
	}
}

func TestReadMinimalWAV(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ok.wav")
	writeMinimalWAV(t, p, 8)
	meta, err := Read(p)
	if err != nil {
		t.Fatalf("最小 WAV 应能读出标签：%v", err)
	}
	if meta.Path != p || meta.Size == 0 {
		t.Fatalf("应回填路径与大小：%+v", meta)
	}
}

func TestValidateAndWriteRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ok.wav")
	writeMinimalWAV(t, p, 8)
	if err := Validate(p); err != nil {
		t.Fatalf("Validate 应能重新解析刚写的文件：%v", err)
	}
	if err := Validate(filepath.Join(t.TempDir(), "none.wav")); err == nil {
		t.Fatal("Validate 对不存在的文件必须报错")
	}

	// 写标签：不支持的字段必须给出带分类的 Error（Kind 可被上层区分）
	err := Write(p, WriteOptions{ClearFields: []ClearField{"not_a_field"}})
	if err == nil {
		t.Fatal("未知清空字段必须报错")
	}
	var terr *Error
	if !errors.As(err, &terr) || terr.Kind != KindUnsupportedField || terr.Field != "not_a_field" {
		t.Fatalf("应返回 KindUnsupportedField 且带字段名：%+v", err)
	}
	if terr.Error() == "" {
		t.Fatal("Error() 不能是空串")
	}
	// 未知格式/字段判定的分类也要对
	if KindOf(err) != KindUnsupportedField {
		t.Fatalf("KindOf 应能穿过包装取出分类：%v", err)
	}
}

func TestIsKnownFieldAndUnsupportedWrite(t *testing.T) {
	for _, f := range []Field{FieldTitle, FieldArtist, FieldAlbum, FieldAlbumArtist,
		FieldYear, FieldGenre, FieldTrack, FieldDisc, FieldLanguage, FieldStyle, FieldLyrics} {
		if !IsKnownField(f) {
			t.Fatalf("%q 应属于规范字段", f)
		}
	}
	for _, f := range []Field{"comment", "custom_key", ""} {
		if IsKnownField(f) {
			t.Fatalf("%q 不该被当成规范字段（应按自定义标签处理）", f)
		}
	}
	// 能力表：歌词只有文本类格式可写，封面不在可写字段里
	if c := CapsFor(".flac"); !c.CanWrite(FieldLyrics) {
		t.Fatalf("FLAC 应可写歌词：%+v", c)
	}
	// 未知扩展名：能力全 false，不能默认当成可写
	if c := CapsFor(".xyz"); c.Write || c.Scan || c.Read {
		t.Fatalf("未知格式不该有任何能力：%+v", c)
	}
	if IsUnsupportedWrite(errors.New("普通 IO 错误")) {
		t.Fatal("普通错误不能被当成不支持写入")
	}
}

func TestErrorUnwrapKeepsCause(t *testing.T) {
	cause := errors.New("底层原因")
	e := &Error{Kind: KindReadFailed, Message: "读取失败", Cause: cause}
	if !errors.Is(e, cause) {
		t.Fatal("Error 必须能解到底层原因")
	}
	if e.Error() != "读取失败" {
		t.Fatalf("Error() 应优先返回 Message：%q", e.Error())
	}
	// 没有 Message 时退化为 Kind 字符串，便于日志定位
	e2 := &Error{Kind: KindIO}
	if e2.Error() != "io" {
		t.Fatalf("无 Message 时应返回 Kind：%q", e2.Error())
	}
	var nilErr *Error
	_ = nilErr.Error() // 空指针调用不能 panic
}
