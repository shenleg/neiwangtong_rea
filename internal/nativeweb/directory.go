// 本文件负责读取独立节点的通讯录快照，并在联系人资料变化时原子替换当前快照。
package nativeweb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"neiwangtong-gateway/internal/nativeproto"
)

const directoryFile = "directory.json"

// directorySnapshotPath 优先选固定文件；不存在时兼容按文件名排序最新的旧快照。
func directorySnapshotPath(dataDir string) (string, error) {
	current := filepath.Join(dataDir, directoryFile)
	if _, err := os.Lstat(current); !errors.Is(err, os.ErrNotExist) {
		return current, err
	}
	entries, err := os.ReadDir(dataDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// ReadDir 已按名称升序排列，保持旧版的选择规则。
	for i := len(entries) - 1; i >= 0; i-- {
		name := entries[i].Name()
		if strings.HasPrefix(name, "directory-") && strings.HasSuffix(name, ".json") {
			return filepath.Join(dataDir, name), nil
		}
	}
	return "", nil
}

// loadDirectory 只读恢复本身份的联系人；选定快照损坏时不回退或重建。
func loadDirectory(dataDir, ownID string) (*nativeproto.Directory, error) {
	path, err := directorySnapshotPath(dataDir)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nativeproto.NewDirectory(ownID, nil)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	directory, readErr := nativeproto.LoadDirectory(file)
	if err := errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	if directory.OwnUserID() != ownID {
		return nil, fmt.Errorf("联系人快照不属于当前独立身份")
	}
	return directory, nil
}

// directoryObserver 比较同一身份的完整通讯录，不把顺序、格式等差异视为资料变化。
// Host 串行调用返回的函数；保存失败时不推进已保存的联系人基线。
func directoryObserver(dataDir string, initial *nativeproto.Directory) func(*nativeproto.Directory) error {
	previous := sortedContacts(initial)
	return func(directory *nativeproto.Directory) error {
		contacts := sortedContacts(directory)
		if slices.Equal(previous, contacts) {
			return nil
		}
		if err := replaceDirectorySnapshot(dataDir, directory); err != nil {
			return fmt.Errorf("保存联系人快照: %w", err)
		}
		previous = contacts
		return nil
	}
}

func sortedContacts(directory *nativeproto.Directory) []nativeproto.Contact {
	contacts := directory.ListContacts()
	slices.SortFunc(contacts, func(a, b nativeproto.Contact) int { return strings.Compare(a.UserID, b.UserID) })
	return contacts
}

func replaceDirectorySnapshot(dataDir string, directory *nativeproto.Directory) error {
	// 在同一目录完整写入并同步后再替换，避免读者看到部分 JSON，也保留替换前的有效文件。
	file, err := os.CreateTemp(dataDir, ".directory-*")
	if err != nil {
		return err
	}
	writeErr := directory.Write(file)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	err = errors.Join(writeErr, file.Close())
	if err == nil {
		err = os.Rename(file.Name(), filepath.Join(dataDir, directoryFile))
	}
	if err != nil {
		return errors.Join(err, os.Remove(file.Name()))
	}
	return syncDataDirectory(dataDir)
}

// syncDataDirectory 持久化目录项；Windows 不支持对目录使用 File.Sync。
func syncDataDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
