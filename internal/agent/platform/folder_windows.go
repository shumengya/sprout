package platform

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	coCreateInstance    = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	createShellItem     = shell32.NewProc("SHCreateItemFromParsingName")
	postMessage         = user32.NewProc("PostMessageW")
	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

// 对应 shobjidl_core.h 的 IFileDialog 和 IShellItem，保留未用方法的槽位。
type folderDialog struct {
	vtbl *struct {
		_                                                              [2]uintptr
		release, show                                                  uintptr
		_                                                              [5]uintptr
		setOptions, getOptions, setDefaultFolder, setFolder, getFolder uintptr
		_                                                              [3]uintptr
		setTitle                                                       uintptr
		_                                                              [2]uintptr
		getResult                                                      uintptr
	}
}
type shellItem struct {
	vtbl *struct {
		_              [2]uintptr
		release        uintptr
		_              [2]uintptr
		getDisplayName uintptr
	}
}

func (item *shellItem) path() (string, error) {
	const fileSystemPath = 0x80058000 // SIGDN_FILESYSPATH
	var path *uint16
	hr, _, _ := syscall.SyscallN(item.vtbl.getDisplayName, uintptr(unsafe.Pointer(item)), fileSystemPath, uintptr(unsafe.Pointer(&path)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("读取文件夹路径失败：0x%08x", uint32(hr))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}

func newFolderDialog(cwd string) (*folderDialog, error) {
	const inprocServer = 1
	var dialog *folderDialog
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, inprocServer, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("创建 Windows 文件夹选择窗口失败：0x%08x", uint32(hr))
	}
	const noChangeDir, pickFolders, forceFileSystem, pathMustExist = 0x8, 0x20, 0x40, 0x800
	var options uint32
	hr, _, _ = syscall.SyscallN(dialog.vtbl.getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options)))
	if int32(hr) >= 0 {
		hr, _, _ = syscall.SyscallN(dialog.vtbl.setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options|noChangeDir|pickFolders|forceFileSystem|pathMustExist))
	}
	if int32(hr) < 0 {
		syscall.SyscallN(dialog.vtbl.release, uintptr(unsafe.Pointer(dialog)))
		return nil, fmt.Errorf("设置文件夹选择模式失败：0x%08x", uint32(hr))
	}
	title, _ := windows.UTF16PtrFromString("选择文件夹")
	syscall.SyscallN(dialog.vtbl.setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title)))
	// 当前项目已移走时，仍能从系统默认位置选择新目录。
	var start *shellItem
	initial, _ := windows.UTF16PtrFromString(cwd)
	hr, _, _ = createShellItem.Call(uintptr(unsafe.Pointer(initial)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&start)))
	if int32(hr) >= 0 {
		syscall.SyscallN(dialog.vtbl.setFolder, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(start)))
		syscall.SyscallN(start.vtbl.release, uintptr(unsafe.Pointer(start)))
	}
	return dialog, nil
}

// PickFolder 的 COM 对象和消息循环必须始终在同一个 STA 线程上。
func PickFolder(cwd string, closed <-chan struct{}) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return "", fmt.Errorf("初始化 Windows 文件夹选择窗口：%w", err)
	}
	defer windows.CoUninitialize()
	dialog, err := newFolderDialog(cwd)
	if err != nil {
		return "", err
	}
	defer syscall.SyscallN(dialog.vtbl.release, uintptr(unsafe.Pointer(dialog)))
	// Web 服务可单独重启。不能把模态窗口及它的浏览器所有者留在旧实例里。
	done := make(chan struct{})
	defer close(done)
	go closeFolderOnShutdown(windows.GetCurrentThreadId(), closed, done)
	hr, _, _ := syscall.SyscallN(dialog.vtbl.show, uintptr(unsafe.Pointer(dialog)), uintptr(windows.GetForegroundWindow()))
	if uint32(hr) == 0x800704c7 {
		return "", nil
	} // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	var item *shellItem
	if int32(hr) >= 0 {
		hr, _, _ = syscall.SyscallN(dialog.vtbl.getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item)))
	}
	if int32(hr) < 0 {
		return "", fmt.Errorf("选择文件夹失败：0x%08x", uint32(hr))
	}
	defer syscall.SyscallN(item.vtbl.release, uintptr(unsafe.Pointer(item)))
	return item.path()
}

func closeFolderOnShutdown(thread uint32, closed, done <-chan struct{}) {
	select {
	case <-done:
		return
	case <-closed:
	}
	// 关闭信号可能早于 Show 创建窗口，只给本次选择器所在线程的对话框发 WM_CLOSE。
	for {
		var gui windows.GUIThreadInfo
		gui.Size = uint32(unsafe.Sizeof(gui))
		if windows.GetGUIThreadInfo(thread, &gui) == nil && gui.Active != 0 {
			if tid, _ := windows.GetWindowThreadProcessId(gui.Active, nil); tid == thread {
				postMessage.Call(uintptr(gui.Active), 0x0010, 0, 0)
			}
		}
		select {
		case <-done:
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}
