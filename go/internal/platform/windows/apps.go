//go:build windows

package windows

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// appWindow is a visible top-level window attributed to the app that owns it.
type appWindow struct {
	h     hwnd
	pid   int32
	title string
	frame core.Rect
}

func (r rect) core() core.Rect {
	return core.Rect{X: float64(r.Left), Y: float64(r.Top), Width: float64(r.Right - r.Left), Height: float64(r.Bottom - r.Top)}
}

// appWindows lists visible, uncloaked app windows in z-order. UWP apps live in
// an ApplicationFrameHost window whose CoreWindow child belongs to the app.
func appWindows() []appWindow {
	var out []appWindow
	for _, h := range topLevelWindows() {
		if !isVisible(h) || isCloaked(h) {
			continue
		}
		ex := exStyle(h)
		if ex&wsExToolWindow != 0 && ex&wsExAppWindow == 0 {
			continue
		}
		r := windowRect(h)
		if r.Right-r.Left < 2 || r.Bottom-r.Top < 2 {
			continue
		}
		pid, _ := windowPID(h)
		if className(h) == "ApplicationFrameWindow" {
			if cw := findChild(h, "Windows.UI.Core.CoreWindow"); cw != 0 {
				pid, _ = windowPID(cw)
			}
		}
		title := windowText(h)
		if title == "" && owner(h) == 0 && ex&wsExAppWindow == 0 {
			continue
		}
		out = append(out, appWindow{h: h, pid: pid, title: title, frame: r.core()})
	}
	return out
}

type procInfo struct {
	pid     int32
	exe     string
	started *time.Time
}

func listProcesses() map[int32]procInfo {
	out := map[int32]procInfo{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		pid := int32(e.ProcessID)
		out[pid] = procInfo{pid: pid, exe: windows.UTF16ToString(e.ExeFile[:])}
	}
	return out
}

// processDetails reads the full image path and start time.
func processDetails(pid int32) (path string, started *time.Time) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", nil
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
		path = windows.UTF16ToString(buf[:n])
	}
	var c, x, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &x, &k, &u) == nil {
		t := time.Unix(0, c.Nanoseconds())
		started = &t
	}
	return path, started
}

var (
	descMu    sync.Mutex
	descCache = map[string]string{}
)

// fileDescription returns the FileDescription version resource ("Notepad").
func fileDescription(path string) string {
	if path == "" {
		return ""
	}
	descMu.Lock()
	defer descMu.Unlock()
	if d, ok := descCache[path]; ok {
		return d
	}
	d := ""
	defer func() { descCache[path] = d }()
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return d
	}
	data := make([]byte, size)
	if windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&data[0])) != nil {
		return d
	}
	var trans *[2]uint16
	var tlen uint32
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&trans), &tlen) != nil || tlen < 4 {
		return d
	}
	var val *uint16
	var vlen uint32
	key := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, trans[0], trans[1])
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), key, unsafe.Pointer(&val), &vlen) == nil && vlen > 0 {
		d = strings.TrimSpace(windows.UTF16PtrToString(val))
	}
	return d
}

func appInfoFor(pid int32, exe string, windowCount int, active bool) core.AppInfo {
	path, started := processDetails(pid)
	if exe == "" {
		exe = filepath.Base(path)
	}
	id := strings.ToLower(strings.TrimSuffix(exe, filepath.Ext(exe)))
	name := fileDescription(path)
	if name == "" {
		name = strings.TrimSuffix(exe, filepath.Ext(exe))
	}
	policy := "prohibited"
	if windowCount > 0 {
		policy = "regular"
	}
	return core.AppInfo{
		PID:                 pid,
		LocalizedName:       core.StrPtr(name),
		BundleIdentifier:    core.StrPtr(id),
		ActivationPolicy:    policy,
		IsActive:            active,
		IsFinishedLaunching: true,
		LaunchDate:          started,
	}
}
