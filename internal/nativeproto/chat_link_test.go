// 本文件验证1004/3011线上链接片段与可见文字的保真。
package nativeproto

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// TestURLInOutgoingWire 核对两个命令在线上均保留原文及原客户端的链接片段。
func TestURLInOutgoingWire(t *testing.T) {
	const url = "http://192.0.2.4:8788/docs?view=one&order=two#top"
	const prefix = "查看：\n"
	const suffix = "\r\n结束"
	for _, tt := range []struct {
		name    string
		request ChatRequest
	}{
		{"1004", ChatRequest{UserID: "synthetic-user", Text: prefix + url + suffix}},
		{"3011", ChatRequest{GroupID: "synthetic-group", Text: prefix + url + suffix}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chat, _, err := prepareChat(tt.request, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := Decode(bytes.NewReader(chat.wire), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			var content string
			if tt.request.GroupID == "" {
				value, err := DecodeUserMessage(frame)
				if err != nil {
					t.Fatal(err)
				}
				content = value.Content
			} else {
				value, err := DecodeGroupMessage(frame)
				if err != nil {
					t.Fatal(err)
				}
				content = value.Content
			}
			got, err := decodeIncomingText(content)
			if err != nil || got != tt.request.Text {
				t.Fatalf("URL 或上下文被改写: %q, %v", got, err)
			}
			var doc struct {
				Data []map[string]map[string]string `json:"dt"`
			}
			if err := json.Unmarshal([]byte(content), &doc); err != nil {
				t.Fatal(err)
			}
			want := []map[string]map[string]string{
				{"txt": {"t": "normal", "v": prefix}},
				{"lnk": {"v": url}},
				{"txt": {"t": "normal", "v": suffix}},
			}
			if !reflect.DeepEqual(doc.Data, want) {
				t.Fatalf("%s 原文无损，但线上片段为 %v，期望 %v", tt.name, doc.Data, want)
			}
		})
	}
}

// TestTextLinksKeepBoundaries 验证显式HTTP链接的常见正文边界，非链接内容不得被改写。
func TestTextLinksKeepBoundaries(t *testing.T) {
	cases := []struct {
		text  string
		links []string
	}{
		{"查看（HTTPS://example.test:8788/a(b)?x=1&y=2#section），再看http://192.0.2.1:99。", []string{"HTTPS://example.test:8788/a(b)?x=1&y=2#section", "http://192.0.2.1:99"}},
		{"(http://[2001:db8::1]:8788/a) 和 <https://example.test/x>", []string{"http://[2001:db8::1]:8788/a", "https://example.test/x"}},
		{"https://example.test/?x=1\u3000https://example.test/?x=1", []string{"https://example.test/?x=1", "https://example.test/?x=1"}},
		{"ftp://example.test https:///missing-host http://example.test:bad javascript:alert(1) example.test prefixhttp://example.test", nil},
	}
	for _, tt := range cases {
		t.Run(tt.text, func(t *testing.T) {
			content, err := EncodeTextContent(tt.text)
			if err != nil {
				t.Fatal(err)
			}
			visible, err := decodeIncomingText(content)
			if err != nil || visible != tt.text {
				t.Fatalf("原文被改写: %q, %v", visible, err)
			}
			var doc struct {
				Data []map[string]map[string]string `json:"dt"`
			}
			if err := json.Unmarshal([]byte(content), &doc); err != nil {
				t.Fatal(err)
			}
			var links []string
			for _, item := range doc.Data {
				if lnk, ok := item["lnk"]; ok {
					links = append(links, lnk["v"])
				}
			}
			if !reflect.DeepEqual(links, tt.links) {
				t.Fatalf("链接为 %q，期望 %q", links, tt.links)
			}
		})
	}
}
