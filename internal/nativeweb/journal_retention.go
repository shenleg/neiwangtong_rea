// 本文件为单实例 nwtweb 数据目录的会话日志实施总容量上限，只回收最旧的已关闭日志段。
package nativeweb

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// 128 MiB 为独立于单段大小的会话日志预算，包含升级前按同一格式生成的日志。
const journalTotalBytes = 128 * 1024 * 1024

// 只匹配 Manager 的运行标识和 journal 的分段后缀，不能拿其他 JSONL 或符号链接腾空间。
var sessionLogName = regexp.MustCompile(`^session-[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{32}(\.part-[0-9]{6,})?\.jsonl$`)

type journalRetention struct {
	limit   int64
	used    int64
	scanned bool
}

type closedSegment struct {
	name string
	size int64
}

// reserve 在持有 journal 锁时为完整下一行腾空间。日常写入按实际字节累计，首次写入或预计超限时才扫描目录。
func (r *journalRetention) reserve(path string, bytes int64) error {
	if r.scanned && r.used <= r.limit-bytes {
		return nil
	}
	dir, active := filepath.Split(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("读取会话日志目录: %w", err)
	}
	var used, activeSize int64
	var closed []closedSegment
	// ReadDir 按名称排序：UTC 运行标识由旧到新，同一运行的首段早于其编号分段。
	for _, entry := range entries {
		name := entry.Name()
		if name != active && (!entry.Type().IsRegular() || !sessionLogName.MatchString(name)) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("读取会话日志大小: %w", err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		used += info.Size()
		if name == active {
			activeSize = info.Size()
		} else {
			closed = append(closed, closedSegment{name: name, size: info.Size()})
		}
	}
	if activeSize > r.limit-bytes {
		return fmt.Errorf("当前段无法在会话日志总容量 %d 字节内保存该记录", r.limit)
	}
	for _, segment := range closed {
		if used <= r.limit-bytes {
			break
		}
		if err := os.Remove(filepath.Join(dir, segment.name)); err != nil {
			return fmt.Errorf("清理旧会话日志: %w", err)
		}
		used -= segment.size
	}
	r.used, r.scanned = used, true
	return nil
}
