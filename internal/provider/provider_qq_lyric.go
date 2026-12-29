package provider

// QQ 音乐歌词接口：musicu 优先（带官方翻译），旧接口兜底。

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// QqLyricEx 把网络/解析失败与「平台没有歌词」分开返回，供自动下载区分
// 「可重试的失败」与「确实无歌词」。
func QqLyricEx(cfg *Runtime, songmid string) (string, error) {
	text, _, err := QqLyricTransEx(cfg, songmid)
	return text, err
}

// QqLyricTransEx 额外回传「是否合入了官方翻译（trans 字段）」，供上层记来源。
func QqLyricTransEx(cfg *Runtime, songmid string) (string, bool, error) {
	if songmid == "" {
		return "", false, nil
	}
	merged, inserted, err := qqLyricFromMusicu(cfg, songmid)
	if merged != "" {
		return merged, inserted, nil
	}
	return qqLyricFromLegacy(cfg, songmid, err)
}

func qqLyricFromMusicu(cfg *Runtime, songmid string) (string, bool, error) {
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": "0"},
		"req_0": map[string]interface{}{
			"module": "music.musichallSong.PlayLyricInfo",
			"method": "GetPlayLyricInfo",
			"param":  map[string]interface{}{"songMID": songmid, "songID": 0, "lrc_t": 0, "qrc_t": 0, "trans_t": 0, "format": "lrc", "type": 1},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := NewClient(cfg).PostJSON(QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		return "", false, err
	}
	var res struct {
		Code int `json:"code"`
		Req0 struct {
			Code int `json:"code"`
			Data struct {
				Lyric string `json:"lyric"`
				Trans string `json:"trans"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if json.Unmarshal(body, &res) != nil {
		return "", false, errors.New("QQ 音乐歌词响应解析失败")
	}
	if res.Code != 0 || res.Req0.Code != 0 {
		code := res.Code
		if code == 0 {
			code = res.Req0.Code
		}
		return "", false, fmt.Errorf("QQ 音乐歌词接口返回 code=%d", code)
	}
	lyric := DecodeMaybeBase64(res.Req0.Data.Lyric)
	trans := DecodeMaybeBase64(res.Req0.Data.Trans)
	merged, inserted := MergeTranslationCount(lyric, trans)
	return merged, inserted > 0, nil
}

func qqLyricFromLegacy(cfg *Runtime, songmid string, primaryErr error) (string, bool, error) {
	q := QqBaseQuery(cfg, "")
	q.Del("key")
	q.Set("songmid", songmid)
	q.Set("nobase64", "1")
	h := QqHeaders()
	h["Referer"] = QQWebBase + "/n/ryqq/songDetail/" + songmid
	body, err := NewClient(cfg).Get(qqLegacyLyr+"?"+q.Encode(), h, ProviderCookie(cfg, "qq"))
	if err != nil {
		if primaryErr != nil {
			return "", false, primaryErr
		}
		return "", false, err
	}
	s := strings.TrimSpace(string(body))
	s = strings.TrimPrefix(s, "MusicJsonCallback(")
	s = strings.TrimSuffix(s, ")")
	var res struct {
		Code  *int   `json:"code"`
		Lyric string `json:"lyric"`
	}
	if json.Unmarshal([]byte(s), &res) != nil {
		return "", false, errors.New("QQ 音乐旧接口歌词响应解析失败")
	}
	if res.Code != nil && *res.Code != 0 {
		err := fmt.Errorf("QQ 音乐旧歌词接口返回 code=%d", *res.Code)
		if primaryErr != nil {
			return "", false, primaryErr
		}
		return "", false, err
	}
	return DecodeMaybeBase64(res.Lyric), false, nil
}

func DecodeMaybeBase64(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return s
	}
	if out, err := base64.StdEncoding.DecodeString(s); err == nil && isPlainLyricText(out) {
		return string(out)
	}
	// 长串且只含 base64 字母：解码失败或解出二进制/乱码（QRC、压缩包等），
	// 不能把密文原样当歌词正文交给打分。短词（如 "Love"）不在此列。
	if isBase64Like(s) {
		return ""
	}
	// 不是 base64 就按纯文本返回。以前解码失败返回空串，QQ 的无时间轴歌词 /
	// 译文会被静默丢掉，看起来就是“接口有返回但歌词没了”。
	return s
}

// isBase64Like 只做保守的形态判断：足够长、长度合适且只含标准 base64 字符，
// 且必须带数字或 +/=，避免把纯字母的普通英文歌词/译文误判成编码数据。
func isBase64Like(s string) bool {
	if len(s) < 12 || len(s)%4 != 0 {
		return false
	}
	if !strings.ContainsAny(s, "+/=") && strings.IndexFunc(s, unicode.IsDigit) < 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=' {
			continue
		}
		return false
	}
	return true
}
