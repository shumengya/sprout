package platform

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestNativeFolderDialogOptions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	dir := t.TempDir()
	dialog, err := newFolderDialog(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.SyscallN(dialog.vtbl.release, uintptr(unsafe.Pointer(dialog)))
	var flags uint32
	hr, _, _ := syscall.SyscallN(dialog.vtbl.getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&flags)))
	if int32(hr) < 0 || flags&0x868 != 0x868 {
		t.Fatalf("文件夹模式不正确: hr=%x flags=%x", hr, flags)
	}
	var item *shellItem
	hr, _, _ = syscall.SyscallN(dialog.vtbl.getFolder, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 {
		t.Fatalf("获取初始目录失败: %x", hr)
	}
	defer syscall.SyscallN(item.vtbl.release, uintptr(unsafe.Pointer(item)))
	path, err := item.path()
	if err != nil {
		t.Fatal(err)
	}
	// 系统选择器会把临时目录中的 8.3 短名展开为长名。
	got, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(dir)
	if err != nil || !os.SameFile(got, want) {
		t.Fatalf("初始路径=%q, 预期=%q, err=%v", path, dir, err)
	}
}
