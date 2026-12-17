// 本文件从原始聊天正文提取 HTTP(S) 链接，按原顺序构造普通文字与原生链接片段。
package nativeproto

import (
	"net/url"
	"regexp"
	"strings"
)

// 中文句读、引号和空白属于正文分隔符；链接内的查询参数、片段和端口则保留。
var httpLinkCandidate = regexp.MustCompile(`(?i)https?://[^\s\p{Z}\p{Cc}<>"'“”‘’。，、；：！？（）《》【】]+`)

func splitTextItems(text string) []textItem {
	var items []textItem
	appendText := func(value string) {
		if value != "" {
			items = append(items, textItem{Text: &textValue{Type: "normal", Value: value}})
		}
	}
	start := 0
	for _, span := range httpLinkCandidate.FindAllStringIndex(text, -1) {
		if span[0] > 0 && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+.-", rune(text[span[0]-1])) {
			continue // 不把另一个 scheme 或英文单词里的子串识别成链接。
		}
		candidate := trimLinkEnd(text[span[0]:span[1]])
		parsed, err := url.Parse(candidate)
		if err != nil || parsed.Hostname() == "" {
			continue
		}
		appendText(text[start:span[0]])
		items = append(items, textItem{Link: &linkValue{Value: candidate}})
		start = span[0] + len(candidate)
	}
	appendText(text[start:])
	return items
}

// 句尾标点和正文包裹符留在普通片段；成对括号保留在 URL 内（含 IPv6 地址的方括号）。
func trimLinkEnd(value string) string {
	round := strings.Count(value, ")") - strings.Count(value, "(")
	square := strings.Count(value, "]") - strings.Count(value, "[")
	for len(value) > 0 {
		switch last := value[len(value)-1]; {
		case last == ')' && round > 0:
			round--
		case last == ']' && square > 0:
			square--
		case strings.ContainsRune(".,;!", rune(last)):
		default:
			return value
		}
		value = value[:len(value)-1]
	}
	return value
}
