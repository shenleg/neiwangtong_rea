// 本文件验证会话日志总容量及清理范围，只操作临时目录的合成日志。
package nativeweb

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// writeRetentionFixture 创建指定字节大小的合成文件；创建、定长或关闭失败时终止测试。
func writeRetentionFixture(t *testing.T, dir, name string, bytes int64) string {
	t.Helper()
	path := filepath.Join(dir, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(file.Truncate(bytes), file.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestJournalRetentionOnStart 验证真实管理器首次写入会清理超限旧日志，仅删除满足容量所需的最旧文件。
func TestJournalRetentionOnStart(t *testing.T) {
	manager, _ := testManager(t)
	dir := manager.config.DataDir
	oldest := writeRetentionFixture(t, dir, "session-20200101T000000.000000000Z-11111111111111111111111111111111.jsonl", 124<<20)
	for _, name := range []string{
		"session-20200101T000000.000000000Z-11111111111111111111111111111111.part-000001.jsonl",
		"session-20210101T000000.000000000Z-22222222222222222222222222222222.jsonl",
		"directory-20210101.json", "auth.json", "identity", "session-not-a-web-log.jsonl",
	} {
		path := writeRetentionFixture(t, dir, name, 4<<20)
		t.Cleanup(func() {
			if info, err := os.Stat(path); err != nil || info.Size() != 4<<20 {
				t.Errorf("不应清理或修改 %s：%v", name, err)
			}
		})
	}
	if err := manager.Start(manager.State().Name); err != nil {
		t.Fatal(err)
	}
	awaitPhase(t, manager, "online")
	manager.Stop()
	awaitPhase(t, manager, "offline")
	if _, err := os.Stat(oldest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("超额旧日志没有被清理：%v", err)
	}
}

// TestJournalRetentionDuringWrites 验证写到总上限不提前删除；仅在下条会超限时回收已关闭的段。
func TestJournalRetentionDuringWrites(t *testing.T) {
	dir := t.TempDir()
	const stem = "session-20200101T000000.000000000Z-11111111111111111111111111111111"
	base := filepath.Join(dir, stem+".jsonl")
	j, err := newJournal(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.close() })
	j.limit, j.retention.limit = 8, 12 // 每条单字符 JSON 字符串连换行占 4 字节。
	for _, value := range []string{"a", "b", "c"} {
		if err := j.write(value); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(base); err != nil || info.Size() != 8 {
		t.Fatalf("恰好达到总容量时应保留首段：%v", err)
	}
	if err := j.write("a record too large for total budget"); err == nil {
		t.Fatal("不可容纳的单条记录应明确返回错误")
	}
	if info, err := os.Stat(base); err != nil || info.Size() != 8 {
		t.Fatalf("不可容纳的记录不应触发删除：%v", err)
	}
	if err := j.write("d"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("超限时应删除已关闭首段：%v", err)
	}
	active, err := os.ReadFile(filepath.Join(dir, stem+".part-000001.jsonl"))
	if err != nil || string(active) != "\"c\"\n\"d\"\n" {
		t.Fatalf("当前段应完整保留：%q %v", active, err)
	}
}

// TestJournalRetentionProtectsActiveSegment 验证系统时钟回拨使当前段排在最前时，清理仍只删除已关闭的段。
func TestJournalRetentionProtectsActiveSegment(t *testing.T) {
	dir := t.TempDir()
	closed := writeRetentionFixture(t, dir, "session-20210101T000000.000000000Z-11111111111111111111111111111111.jsonl", 8)
	active := filepath.Join(dir, "session-20200101T000000.000000000Z-22222222222222222222222222222222.jsonl")
	j, err := newJournal(active)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.close() })
	j.retention.limit = 12
	for _, value := range []string{"a", "b"} {
		if err := j.write(value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(closed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("应回收已关闭段：%v", err)
	}
	data, err := os.ReadFile(active)
	if err != nil || string(data) != "\"a\"\n\"b\"\n" {
		t.Fatalf("当前段不能因排序靠前而被删除：%q %v", data, err)
	}
}
