// 本文件以独占创建、按大小分段、逐条Sync保存运行事实和发送摘要，并对日志应用总容量上限。
package nativeweb

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"neiwangtong-gateway/internal/nativeproto"
)

// 8 MiB让单段便于读取和归档，同时避免常驻连接频繁创建新文件。
const journalSegmentBytes = 8 * 1024 * 1024

type journal struct {
	mu        sync.Mutex
	file      *os.File
	basePath  string
	part      int
	size      int64
	limit     int64
	retention journalRetention
}

func newJournal(path string) (*journal, error) {
	file, err := openJournalPart(path)
	if err != nil {
		return nil, err
	}
	return &journal{file: file, basePath: strings.TrimSuffix(path, ".jsonl"), limit: journalSegmentBytes,
		retention: journalRetention{limit: journalTotalBytes}}, nil
}

func openJournalPart(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("独占创建运行记录: %w", err)
	}
	return file, nil
}

func (j *journal) writeEvent(event nativeproto.ClientEvent) error {
	if event.Command == nativeproto.CommandHeartbeat && event.Error == "" {
		switch event.Stage {
		case "send_planned", "transport_acknowledged", "control_received":
			return nil // 例行心跳仍进内存状态；异常与结束原因继续落盘。
		}
	}
	return j.write(event)
}

func (j *journal) write(value any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	bytes := int64(len(line))
	if bytes > j.retention.limit {
		return fmt.Errorf("单条运行记录超过会话日志总容量 %d 字节", j.retention.limit)
	}
	// 在完整记录之间分段；超过单段阈值但未超过总预算的单条记录独占一段。
	if j.size > 0 && (j.size+bytes > j.limit || j.size+bytes > j.retention.limit) {
		if err := j.rotate(); err != nil {
			return err
		}
	}
	if err := j.retention.reserve(j.file.Name(), bytes); err != nil {
		return err
	}
	n, err := j.file.Write(line)
	j.size += int64(n)
	j.retention.used += int64(n)
	if err != nil {
		return err
	}
	return j.file.Sync()
}

// rotate 由持锁的write调用；独占创建确定的下一段，不覆盖旧记录或换名重试。
func (j *journal) rotate() error {
	next, err := openJournalPart(fmt.Sprintf("%s.part-%06d.jsonl", j.basePath, j.part+1))
	if err != nil {
		return err
	}
	if err := j.file.Close(); err != nil {
		return errors.Join(err, next.Close())
	}
	j.file, j.part, j.size = next, j.part+1, 0
	return nil
}

func (j *journal) close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.file.Close()
}

// saveDirectory 每次上线保存一份新快照，保留历史和失败文件；没有静默覆盖或失败后回退。
func saveDirectory(path string, directory *nativeproto.Directory) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	writeErr := directory.Write(file)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	return errors.Join(writeErr, file.Close())
}
