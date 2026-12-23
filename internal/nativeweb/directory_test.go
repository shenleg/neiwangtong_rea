// 本文件验证通讯录单快照的替换、去重和升级兼容，只使用合成联系人和临时目录。
package nativeweb

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"neiwangtong-gateway/internal/nativeproto"
)

const directoryTestOwnID = "00112233445566778899aabbccddeeff"

// directoryFixture 为指定的联系人顺序构造同身份快照，资料非法时终止测试。
func directoryFixture(t *testing.T, contacts ...nativeproto.Contact) *nativeproto.Directory {
	t.Helper()
	directory, err := nativeproto.NewDirectory(directoryTestOwnID, contacts)
	if err != nil {
		t.Fatal(err)
	}
	return directory
}

// legacyDirectoryFixture 将快照写入指定的旧版文件；编码或写入失败时终止测试。
func legacyDirectoryFixture(t *testing.T, dir, name string, directory *nativeproto.Directory) {
	t.Helper()
	var content strings.Builder
	if err := directory.Write(&content); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestDirectorySnapshotUpdatesOnlyOnChange 验证旧快照可只读恢复，资料不变不迁移，变化时只替换固定文件。
func TestDirectorySnapshotUpdatesOnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, directoryFile)
	alice := nativeproto.Contact{UserID: "synthetic-a", Name: "合成甲", Discovery: netip.MustParseAddrPort("127.0.0.2:9011")}
	bob := nativeproto.Contact{UserID: "synthetic-b", Name: "合成乙", Discovery: netip.MustParseAddrPort("127.0.0.3:9011")}
	legacyDirectoryFixture(t, dir, "directory-0001.json", directoryFixture(t, alice))
	legacyDirectoryFixture(t, dir, "directory-0002-00000001.json", directoryFixture(t, bob, alice))
	legacyPath := filepath.Join(dir, "directory-0002-00000001.json")
	legacyBefore, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}

	initial, err := loadDirectory(dir, directoryTestOwnID)
	if err != nil || !slices.Equal(initial.ListContacts(), []nativeproto.Contact{bob, alice}) {
		t.Fatalf("未恢复最新旧版快照：%v", err)
	}
	observe := directoryObserver(dir, initial)
	if err := observe(directoryFixture(t, alice, bob)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("仅改变排列顺序不应生成固定快照：%v", err)
	}

	alice.Name = "新名称"
	if err := observe(directoryFixture(t, alice, bob)); err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadDirectory(dir, directoryTestOwnID)
	if err != nil || !slices.Equal(loaded.ListContacts(), []nativeproto.Contact{alice, bob}) {
		t.Fatalf("未优先恢复固定快照：%v", err)
	}
	// 模拟再次上线：从持久化基线比较，不能把重连时的相同资料当成新增。
	observe = directoryObserver(dir, loaded)
	if err := observe(directoryFixture(t, alice, bob)); err != nil {
		t.Fatal(err)
	}
	unchanged, err := os.Stat(path)
	if err != nil || !os.SameFile(first, unchanged) || !first.ModTime().Equal(unchanged.ModTime()) {
		t.Fatalf("相同内容不应重写或替换文件：%v", err)
	}

	bob.Discovery = netip.MustParseAddrPort("127.0.0.3:9012")
	if err := observe(directoryFixture(t, alice, bob)); err != nil {
		t.Fatal(err)
	}
	updated, err := os.Stat(path)
	if err != nil || os.SameFile(first, updated) {
		t.Fatalf("资料变化应替换文件而不是就地改写：%v", err)
	}
	loaded, err = loadDirectory(dir, directoryTestOwnID)
	if err != nil || !slices.Equal(loaded.ListContacts(), []nativeproto.Contact{alice, bob}) {
		t.Fatalf("替换后未恢复新的发现端点：%v", err)
	}
	legacyAfter, err := os.ReadFile(legacyPath)
	if err != nil || !slices.Equal(legacyBefore, legacyAfter) {
		t.Fatalf("旧快照不应被覆盖：%v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
		t.Fatalf("应只有固定快照和两份原有旧文件：%v %v", entries, err)
	}
}

// TestDirectorySnapshotRejectsCorruption 验证新版与旧版选中的快照损坏时均不静默回退。
func TestDirectorySnapshotRejectsCorruption(t *testing.T) {
	for _, name := range []string{"directory-0002.json", directoryFile} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			legacyDirectoryFixture(t, dir, "directory-0001.json", directoryFixture(t))
			if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"contacts":`), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadDirectory(dir, directoryTestOwnID); err == nil {
				t.Fatal("选中的快照损坏时不应回退到旧快照")
			}
		})
	}
}

// TestDirectorySnapshotRequiresIdentity 验证只读启动不会把遗留通讯录当成新安装或其他身份的通讯录。
func TestDirectorySnapshotRequiresIdentity(t *testing.T) {
	for _, name := range []string{"directory-0001.json", directoryFile} {
		t.Run(name, func(t *testing.T) {
			manager, _ := testManager(t)
			config := manager.config
			legacyDirectoryFixture(t, config.DataDir, name, directoryFixture(t))
			if _, err := New(config); err == nil || !strings.Contains(err.Error(), "所属身份缺失") {
				t.Fatalf("通讯录无身份时应拒绝启动：%v", err)
			}
			if _, err := loadDirectory(config.DataDir, "ffeeddccbbaa99887766554433221100"); err == nil {
				t.Fatal("通讯录不属于指定身份时应拒绝加载")
			}
		})
	}
}

// TestDirectorySnapshotOnReplaceFailure 验证无法替换正式路径时错误向上传递，不遗留临时快照，也不推进已保存基线。
func TestDirectorySnapshotOnReplaceFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, directoryFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	observe := directoryObserver(dir, directoryFixture(t))
	next := directoryFixture(t, nativeproto.Contact{UserID: "synthetic-a", Name: "合成甲", Discovery: netip.MustParseAddrPort("127.0.0.2:9011")})
	if err := observe(next); err == nil {
		t.Fatal("正式路径被占用时应报告替换失败")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("失败后只应保留原有目录：%v %v", entries, err)
	}
	if err := os.Rename(path, filepath.Join(dir, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := observe(next); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadDirectory(dir, directoryTestOwnID)
	if err != nil || !slices.Equal(loaded.ListContacts(), next.ListContacts()) {
		t.Fatalf("成功替换后应能恢复联系人：%v", err)
	}
}
