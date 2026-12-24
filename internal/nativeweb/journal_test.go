// 本文件验证运行日志抑制正常心跳、保护诊断端点、按整条JSONL分段及保留既有记录；只使用临时目录和合成会话。
package nativeweb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neiwangtong-gateway/internal/nativeproto"
)

// TestJournalSkipsRoutineHeartbeats 验证正常1016不会持续写盘，诊断事件和最终结果仍可追溯。
func TestJournalSkipsRoutineHeartbeats(t *testing.T) {
	manager, fake := testManager(t)
	manager.factory = func(_ Config, _ *journal, _ func(nativeproto.IncomingMessage) error) (session, error) {
		return &heartbeatSession{fake}, nil
	}
	if err := manager.Start(manager.State().Name); err != nil {
		t.Fatal(err)
	}
	awaitPhase(t, manager, "online")
	manager.Stop()
	awaitPhase(t, manager, "offline")
	paths, err := filepath.Glob(filepath.Join(manager.config.DataDir, "session-*.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("运行日志应有一份：%d %v", len(paths), err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(data), `"command":1016`); count != 1 {
		t.Fatalf("1016 日志应只保留诊断事件，实际 %d 行", count)
	}
	for _, want := range []string{`"error":"合成心跳异常"`, `"stage":"protocol_ready"`, `"event":"result"`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("丢失记录 %s", want)
		}
	}
}

type heartbeatSession struct{ *fakeSession }

// Run 先向observe推送正常的1016阶段和一条含错误的诊断事件，再沿用合成会话的生命周期；传回观察错误，无网络操作。
func (s *heartbeatSession) Run(ctx context.Context, observe func(nativeproto.ClientEvent) error) (nativeproto.ClientResult, error) {
	for i := 0; i < 2; i++ {
		for _, stage := range []string{"send_planned", "transport_acknowledged", "control_received"} {
			if err := observe(nativeproto.ClientEvent{Stage: stage, Command: nativeproto.CommandHeartbeat}); err != nil {
				return nativeproto.ClientResult{}, err
			}
		}
	}
	if err := observe(nativeproto.ClientEvent{Stage: "control_received", Command: nativeproto.CommandHeartbeat, Error: "合成心跳异常"}); err != nil {
		return nativeproto.ClientResult{}, err
	}
	return s.fakeSession.Run(ctx, observe)
}

// TestJournalKeepsPeerENetPrivate 验证失败端点只写会话日志，已认证的网页状态仍能看见失败但不能看见端点。
func TestJournalKeepsPeerENetPrivate(t *testing.T) {
	manager, fake := testManager(t)
	const endpoint = "192.0.2.42:19012"
	manager.factory = func(_ Config, _ *journal, _ func(nativeproto.IncomingMessage) error) (session, error) {
		return &peerFailureSession{fakeSession: fake, endpoint: endpoint}, nil
	}
	handler := testHandler(t, manager)
	if response := performRequest(handler, http.MethodPost, "/api/session/start", `{}`); response.Code != http.StatusAccepted {
		t.Fatalf("上线：%d %s", response.Code, response.Body.String())
	}
	awaitPhase(t, manager, "online")
	response := performRequest(handler, http.MethodGet, "/api/state", "")
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, `"stage":"peer_failed"`) || strings.Contains(body, `"peer_enet"`) || strings.Contains(body, endpoint) {
		t.Fatalf("网页状态应保留失败事件但不公开端点：%d %s", response.Code, body)
	}
	manager.Stop()
	awaitPhase(t, manager, "offline")
	paths, err := filepath.Glob(filepath.Join(manager.config.DataDir, "session-*.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("运行日志应有一份：%d %v", len(paths), err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var event nativeproto.ClientEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Stage == "peer_failed" && event.PeerIndex == 61 && event.PeerENet == endpoint {
			return
		}
	}
	t.Fatal("私有日志缺少失败连接的端点")
}

type peerFailureSession struct {
	*fakeSession
	endpoint string
}

// Run 发出一条含合成端点的失败事件后沿用合成会话生命周期；返回回调或会话错误，不连接网络。
func (s *peerFailureSession) Run(ctx context.Context, observe func(nativeproto.ClientEvent) error) (nativeproto.ClientResult, error) {
	event := nativeproto.ClientEvent{Stage: "peer_failed", PeerIndex: 61, PeerENet: s.endpoint, Error: "合成连接失败"}
	if err := observe(event); err != nil {
		return nativeproto.ClientResult{}, err
	}
	return s.fakeSession.Run(ctx, observe)
}

// TestJournalRotatesOnLineBoundaries 验证达到边界后才分段、跨段保序且超出分段大小的单条记录不会被截断。
func TestJournalRotatesOnLineBoundaries(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "session-synthetic.jsonl")
	j, err := newJournal(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.close() })
	j.limit = 8 // 两条单字符JSON字符串（各含换行）恰好填满首段。
	for _, value := range []string{"a", "b", "c", "长正文不能断行", "d"} {
		if err := j.write(value); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := filepath.Glob(filepath.Join(dir, "session-*.jsonl"))
	if err != nil || len(paths) != 4 {
		t.Fatalf("预期四段日志，实际 %v：%v", paths, err)
	}
	want := [][]string{{"a", "b"}, {"c"}, {"长正文不能断行"}, {"d"}}
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var expected strings.Builder
		for _, line := range want[i] {
			if err := json.NewEncoder(&expected).Encode(line); err != nil {
				t.Fatal(err)
			}
		}
		if string(data) != expected.String() {
			t.Fatalf("第%d段内容 %q，预期 %q", i, data, expected.String())
		}
	}
}

// TestJournalDoesNotOverwriteNextPart 验证下一段文件名已占用时明确失败，不覆盖文件或改名继续写。
func TestJournalDoesNotOverwriteNextPart(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "session-synthetic.jsonl")
	occupied := filepath.Join(dir, "session-synthetic.part-000001.jsonl")
	if err := os.WriteFile(occupied, []byte("既有记录"), 0600); err != nil {
		t.Fatal(err)
	}
	j, err := newJournal(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.close() })
	j.limit = 4
	if err := j.write("a"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"b", "c"} {
		if err := j.write(value); !errors.Is(err, os.ErrExist) {
			t.Fatalf("应返回分段文件冲突：%v", err)
		}
	}
	for path, want := range map[string]string{base: "\"a\"\n", occupied: "既有记录"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("既有文件变化：%q %v", data, err)
		}
	}
	paths, err := filepath.Glob(filepath.Join(dir, "session-*.jsonl"))
	if err != nil || len(paths) != 2 {
		t.Fatalf("分段失败不应改名重试：%v %v", paths, err)
	}
}
