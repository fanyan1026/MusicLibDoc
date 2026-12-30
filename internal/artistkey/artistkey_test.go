package artistkey

import "testing"

func TestKeyNormalizesCaseScriptAndBandSuffix(t *testing.T) {
	if Key("  Adele ") != Key("adele") {
		t.Fatal("大小写与空白不应产生不同 key")
	}
	if Key("張學友") != Key("张学友") {
		t.Fatal("繁体与简体应落到同一 key")
	}
	if Key("黑豹") != Key("黑豹乐队") {
		t.Fatal("乐队后缀应归一")
	}
	if Key("Beyond") != Key("The Beyond") {
		t.Fatal("英文冠词应归一")
	}
	if Key("信乐团") == Key("信") {
		t.Fatal("去掉后缀后不足两个字符时不应继续裁剪")
	}
	if Key("张学友") == "" {
		t.Fatal("中文名归一结果不应为空")
	}
}

func TestGroupKeyKeepsLettersAndDigits(t *testing.T) {
	if got := GroupKey(" A-B 12! "); got != "ab12" {
		t.Fatalf("GroupKey=%q, want ab12", got)
	}
}
