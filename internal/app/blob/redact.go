package blob

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// redacted 是替换后的占位（G.12-R7）。
const redacted = "[REDACTED]"

var (
	// 敏感键名后的值：带引号的值保留引号，不带引号的值到行尾、逗号或右括号为止；对象、数组值交给内层规则。
	kvRe = regexp.MustCompile(`(?i)("?[A-Za-z0-9_.\-]*(?:key|secret|token|password|authorization|cookie)[A-Za-z0-9_.\-]*"?[ \t]*[:=][ \t]*)("(?:[^"\\\r\n]|\\.)*"|'[^'\r\n]*'|[^\s"'{\[][^\r\n,}\]]*)`)
	// 凭据前缀及其后连续的非空值。
	prefixRe = regexp.MustCompile(`(?:\bBearer [^\s"',;]+|\bsk-[^\s"',;]+|\bAIza[^\s"',;]+)`)
	// 长度 ≥ 32 的候选随机串（可有末尾 =），再由 looksRandom 判定。
	randRe = regexp.MustCompile(`[A-Za-z0-9_+/\-]{32,}=*`)
	hexRe  = regexp.MustCompile(`^[0-9A-Fa-f]{32,}$`)
	// 敏感键后的对象或数组值：整段替换（评审 #13）。
	containerRe = regexp.MustCompile(`(?i)("?[A-Za-z0-9_.\-]*(?:key|secret|token|password|authorization|cookie)[A-Za-z0-9_.\-]*"?[ \t]*[:=][ \t]*)([{\[])`)
	// 敏感键后的 YAML 块标量起始行（评审 #19）。
	blockRe     = regexp.MustCompile(`(?i)^([ \t]*)(?:- )?"?[A-Za-z0-9_.\-]*(?:key|secret|token|password|authorization|cookie)[A-Za-z0-9_.\-]*"?[ \t]*:[ \t]*[|>][0-9+\-]*[ \t]*\r?$`)
	blockMarkRe = regexp.MustCompile(`^[|>][0-9+\-]*[ \t]*$`)
)

// isText：text/*、JSON、YAML、Markdown 或合法 UTF-8 内容按文本脱敏（B.06.06 §6 第 2 条）。
func isText(mediaType string, b []byte) bool {
	mt := strings.ToLower(mediaType)
	if strings.HasPrefix(mt, "text/") || strings.Contains(mt, "json") ||
		strings.Contains(mt, "yaml") || strings.Contains(mt, "markdown") {
		return true
	}
	return utf8.Valid(b)
}

// redact 返回脱敏后的新字节；非文本内容原样返回（§6 第 3 条）。不修改入参。
func redact(mediaType string, b []byte) []byte {
	if !isText(mediaType, b) {
		out := make([]byte, len(b))
		copy(out, b)
		return out
	}
	s := redactText(string(b))
	return []byte(s)
}

func redactText(s string) string {
	s = redactBlocks(s)
	s = redactContainers(s)
	s = kvRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := kvRe.FindStringSubmatch(m)
		val := sub[2]
		switch {
		case blockMarkRe.MatchString(val):
			return m // 块标量标记保留，内容已由 redactBlocks 替换
		case strings.HasPrefix(val, `"`):
			return sub[1] + `"` + redacted + `"`
		case strings.HasPrefix(val, `'`):
			return sub[1] + `'` + redacted + `'`
		}
		return sub[1] + redacted
	})
	s = prefixRe.ReplaceAllString(s, redacted)
	return randRe.ReplaceAllStringFunc(s, func(m string) string {
		if looksRandom(m) {
			return redacted
		}
		return m
	})
}

// redactBlocks 把敏感键 YAML 块标量下缩进更深的每一行替换为占位，保留缩进、换行和行数。
func redactBlocks(s string) string {
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); i++ {
		m := blockRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		base := len(m[1])
		for i+1 < len(lines) {
			l := lines[i+1]
			t := strings.TrimLeft(l, " \t")
			if strings.TrimRight(t, "\r") == "" {
				i++
				continue
			}
			ind := len(l) - len(t)
			if ind <= base {
				break
			}
			cr := ""
			if strings.HasSuffix(l, "\r") {
				cr = "\r"
			}
			lines[i+1] = l[:ind] + redacted + cr
			i++
		}
	}
	return strings.Join(lines, "\n")
}

// redactContainers 把敏感键后的对象或数组值（括号配平）整段替换为 "[REDACTED]"。
func redactContainers(s string) string {
	var b strings.Builder
	for {
		loc := containerRe.FindStringSubmatchIndex(s)
		if loc == nil {
			b.WriteString(s)
			return b.String()
		}
		open := loc[4]
		b.WriteString(s[:open])
		b.WriteString(`"` + redacted + `"`)
		s = s[matchClose(s, open):]
	}
}

// matchClose 返回从 i 处括号起配平后的结束位置；跳过双引号字符串；不配平时到结尾。
func matchClose(s string, i int) int {
	depth, inStr := 0, false
	for j := i; j < len(s); j++ {
		c := s[j]
		if inStr {
			switch c {
			case '\\':
				j++
			case '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return len(s)
}

// looksRandom：至少三类字符（大写、小写、数字、符号），或整体是十六进制串（§6 第 2 条）。
func looksRandom(m string) bool {
	core := strings.TrimRight(m, "=")
	if len(core) < 32 {
		return false
	}
	if hexRe.MatchString(core) {
		return true
	}
	var up, low, dig, sym bool
	for _, c := range core {
		switch {
		case c >= 'A' && c <= 'Z':
			up = true
		case c >= 'a' && c <= 'z':
			low = true
		case c >= '0' && c <= '9':
			dig = true
		default:
			sym = true
		}
	}
	n := 0
	for _, ok := range []bool{up, low, dig, sym} {
		if ok {
			n++
		}
	}
	return n >= 3
}
