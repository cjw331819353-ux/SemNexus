package connectors

import (
	"regexp"
	"strings"
)

// globMatch 實現 Python fnmatch 語義的通配匹配：* 匹配任意字符（含 /），? 匹配單個字符，
// [...] 為字符集（[!...] 取反）。foldCase 為 true 時忽略大小寫（用於表名：Oracle 默認大寫）。
func globMatch(pattern, name string, foldCase bool) bool {
	var b strings.Builder
	if foldCase {
		b.WriteString("(?i)")
	}
	b.WriteString("^")
	rs := []rune(pattern)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			j := i + 1
			if j < len(rs) && rs[j] == '!' {
				j++
			}
			if j < len(rs) && rs[j] == ']' {
				j++
			}
			for j < len(rs) && rs[j] != ']' {
				j++
			}
			if j >= len(rs) { // 沒有閉合，按字面量處理
				b.WriteString(`\[`)
				continue
			}
			class := string(rs[i+1 : j])
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(name)
}

// anyMatch 判斷名稱是否匹配任一模式。
func anyMatch(patterns []string, name string, foldCase bool) bool {
	for _, p := range patterns {
		if globMatch(p, name, foldCase) {
			return true
		}
	}
	return false
}
