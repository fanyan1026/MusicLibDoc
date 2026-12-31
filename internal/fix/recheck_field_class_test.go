package fix

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// 行为一致性：分类表里的 FileDerived 字段在复检后必须全部来自本次
// InspectTrack/当前规则版本，旧记录里残留的脏值不能透传。以后给 Track 新增
// 文件派生字段却忘了在复检路径处理时，这个测试会直接指出字段名。
func TestRecheckReplacesEveryFileDerivedFieldFromFreshInspect(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "field-class.flac")
	flac := append([]byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}, make([]byte, 34)...)
	if err := os.WriteFile(audio, flac, 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "field-class.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]歌词\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := model.LyricConfig{}
	scanCfg := scan.Config{BiMode: cfg.Bi, WriteInstrumentalLRC: cfg.WriteInstrumentalLRC}
	fresh := scan.InspectTrackWithHint(audio, lrc, scanCfg, scan.InspectHint{})
	fresh.Sig = scan.TrackSig(audio, scan.LrcSigArr(lrc), scanCfg)
	fresh.Rules = scan.RulesVer

	rec := fresh.Clone()
	poisonFileDerivedFields(t, &rec)

	got := RecheckTrack(rec, lrc, cfg)
	gotV := reflect.ValueOf(&got).Elem()
	freshV := reflect.ValueOf(&fresh).Elem()
	for name, cls := range model.TrackFieldClasses() {
		if cls != model.TrackFieldFileDerived {
			continue
		}
		gotF := gotV.FieldByName(name)
		freshF := freshV.FieldByName(name)
		if !gotF.IsValid() || !freshF.IsValid() {
			t.Fatalf("分类表中的字段 %s 在 Track 反射视图中不存在", name)
		}
		if !reflect.DeepEqual(gotF.Interface(), freshF.Interface()) {
			t.Errorf("FileDerived 字段 %s 复检后未来自新扫描：got=%#v want=%#v", name, gotF.Interface(), freshF.Interface())
		}
	}
}

func poisonFileDerivedFields(t *testing.T, tr *model.Track) {
	t.Helper()
	v := reflect.ValueOf(tr).Elem()
	for name, cls := range model.TrackFieldClasses() {
		if cls != model.TrackFieldFileDerived || name == "Path" {
			// Path 是 RecheckTrack 的输入，不能投毒。
			continue
		}
		fv := v.FieldByName(name)
		if !fv.IsValid() || !fv.CanSet() {
			t.Fatalf("FileDerived 字段 %s 无法通过反射写入", name)
		}
		switch fv.Kind() {
		case reflect.String:
			fv.SetString("stale-" + name)
		case reflect.Bool:
			fv.SetBool(!fv.Bool())
		case reflect.Int, reflect.Int64:
			fv.SetInt(fv.Int() + 987654)
		case reflect.Float64:
			fv.SetFloat(fv.Float() + 123.5)
		case reflect.Interface:
			fv.Set(reflect.ValueOf("stale-year"))
		case reflect.Slice:
			fv.Set(reflect.Zero(fv.Type()))
		default:
			t.Fatalf("FileDerived 字段 %s 的类型 %s 尚未在行为测试中覆盖，请补充投毒/校验规则", name, fv.Kind())
		}
	}
}
