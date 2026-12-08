package blob

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestB0606Redact(t *testing.T) {
	t.Run("B0606-T4 脱敏", func(t *testing.T) {
		sentinels := []string{
			"SENTINEL_KEY_VALUE", "SENTINEL_SECRET_VALUE", "SENTINEL_TOKEN_VALUE", "SENTINEL_PASSWORD_VALUE",
			"SENTINEL_AUTH_VALUE", "sk-SENTINELfakeNotReal", "AIzaSENTINELfakeNotReal",
			"Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z", "0123456789abcdef0123456789abcdef",
		}
		jsonDoc := `{"outer":{"api_key":"SENTINEL_KEY_VALUE","list":[{"client_secret":"SENTINEL_SECRET_VALUE"}]},` +
			`"Access_Token":"SENTINEL_TOKEN_VALUE","note":"use sk-SENTINELfakeNotReal now"}`
		text := "password = SENTINEL_PASSWORD_VALUE\n" +
			"Authorization: SENTINEL_AUTH_VALUE\n" +
			"header: Bearer abcSENTINELbearer\n" +
			"g: AIzaSENTINELfakeNotReal\n" +
			"r: Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z\n" +
			"h: 0123456789abcdef0123456789abcdef\n"
		for _, c := range []struct{ mt, body string }{{"application/json", jsonDoc}, {"text/plain", text}} {
			orig := []byte(c.body)
			keep := append([]byte(nil), orig...)
			got := string(redact(c.mt, orig))
			for _, s := range append(sentinels, "abcSENTINELbearer") {
				if strings.Contains(got, s) {
					t.Errorf("%s 泄露 %q：%s", c.mt, s, got)
				}
			}
			if !strings.Contains(got, redacted) {
				t.Errorf("%s 没有 %s：%s", c.mt, redacted, got)
			}
			if !bytes.Equal(orig, keep) {
				t.Errorf("%s 入参被修改", c.mt)
			}
		}
		if got := string(redact("application/json", []byte(jsonDoc))); !strings.Contains(got, `"api_key":"[REDACTED]"`) || !strings.Contains(got, `"outer":{`) {
			t.Errorf("字段名或结构没有保留：%s", got)
		}
		if got := string(redact("text/plain", []byte("plain words stay\n"))); got != "plain words stay\n" {
			t.Errorf("普通文本被改动：%q", got)
		}
		bin := []byte{0xff, 0xfe, 's', 'k', '-', 'x', 0x00}
		if got := redact("application/octet-stream", bin); !bytes.Equal(got, bin) {
			t.Errorf("二进制内容被改动：%v", got)
		}
	})

	t.Run("B0606-T4 嵌套对象与多行值", func(t *testing.T) {
		doc := `{"api_key":{"v":"SENTINEL_NESTED_OBJ","in":{"x":"SENTINEL_DEEP"}},"tokens":["SENTINEL_NESTED_ARR",{"y":"SENTINEL_ARR_OBJ"}],"ok":"keep"}`
		got := redact("application/json", []byte(doc))
		for _, s := range []string{"SENTINEL_NESTED_OBJ", "SENTINEL_DEEP", "SENTINEL_NESTED_ARR", "SENTINEL_ARR_OBJ"} {
			if bytes.Contains(got, []byte(s)) {
				t.Errorf("嵌套值泄露 %q：%s", s, got)
			}
		}
		if !json.Valid(got) || !bytes.Contains(got, []byte(`"api_key":"[REDACTED]"`)) || !bytes.Contains(got, []byte(`"ok":"keep"`)) {
			t.Errorf("字段名或结构没有保留：%s", got)
		}
		for _, mark := range []string{"|", ">-", "|2+"} {
			y := "a:\n  password: " + mark + "\n    SENTINEL_LINE_ONE\n\n    SENTINEL_LINE_TWO\n  next: keep\n"
			out := string(redact("text/yaml", []byte(y)))
			if strings.Contains(out, "SENTINEL_LINE") {
				t.Errorf("块值 %s 泄露：%q", mark, out)
			}
			if !strings.Contains(out, "password: "+mark+"\n") || !strings.Contains(out, "\n  next: keep\n") || strings.Count(out, "\n") != strings.Count(y, "\n") {
				t.Errorf("块值 %s 字段或换行结构没有保留：%q", mark, out)
			}
		}
	})
}
