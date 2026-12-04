//go:build linux

package linux

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// desktopEntry is the subset of a .desktop file we use.
type desktopEntry struct {
	id        string // file name without .desktop, e.g. org.mozilla.firefox
	name      string
	noDisplay bool
	wmClass   string
	exec      string
}

var (
	desktopMu    sync.Mutex
	desktopCache = map[string]*desktopEntry{}
)

func parseDesktopFile(path string) *desktopEntry {
	desktopMu.Lock()
	defer desktopMu.Unlock()
	if e, ok := desktopCache[path]; ok {
		return e
	}
	e := &desktopEntry{id: strings.TrimSuffix(filepath.Base(path), ".desktop")}
	desktopCache[path] = e
	f, err := os.Open(path)
	if err != nil {
		return e
	}
	defer f.Close()
	lang := localeLang()
	inEntry := false
	var localized string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "Name":
			e.name = v
		case "Name[" + lang + "]":
			localized = v
		case "NoDisplay":
			e.noDisplay = v == "true"
		case "StartupWMClass":
			e.wmClass = v
		case "Exec":
			e.exec = v
		}
	}
	if localized != "" {
		e.name = localized
	}
	return e
}

func localeLang() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			v, _, _ = strings.Cut(v, ".")
			v, _, _ = strings.Cut(v, "_")
			return v
		}
	}
	return ""
}

type procInfo struct {
	pid      int32
	comm     string
	exe      string
	ppid     int32
	started  *time.Time
	desktop  string // GIO_LAUNCHED_DESKTOP_FILE when this process is the launched app
	flatpak  string // Flatpak app id
	snapName string
}

var bootTime = func() time.Time {
	data, err := os.ReadFile("/proc/stat")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "btime ") {
				if s, err := strconv.ParseInt(strings.TrimSpace(line[6:]), 10, 64); err == nil {
					return time.Unix(s, 0)
				}
			}
		}
	}
	return time.Time{}
}()

func readProc(pid int32) (procInfo, bool) {
	dir := "/proc/" + strconv.Itoa(int(pid))
	comm, err := os.ReadFile(dir + "/comm")
	if err != nil {
		return procInfo{}, false
	}
	p := procInfo{pid: pid, comm: strings.TrimSpace(string(comm))}
	p.exe, _ = os.Readlink(dir + "/exe")
	if stat, err := os.ReadFile(dir + "/stat"); err == nil {
		// Field 22 (starttime) comes after the ")" that closes comm.
		if i := bytes.LastIndexByte(stat, ')'); i > 0 {
			fields := strings.Fields(string(stat[i+1:]))
			if len(fields) > 1 {
				if pp, err := strconv.Atoi(fields[1]); err == nil {
					p.ppid = int32(pp)
				}
			}
			if len(fields) > 19 && !bootTime.IsZero() {
				if ticks, err := strconv.ParseInt(fields[19], 10, 64); err == nil {
					t := bootTime.Add(time.Duration(ticks) * time.Second / 100)
					p.started = &t
				}
			}
		}
	}
	if env, err := os.ReadFile(dir + "/environ"); err == nil {
		var file, filePID string
		for _, kv := range bytes.Split(env, []byte{0}) {
			switch {
			case bytes.HasPrefix(kv, []byte("GIO_LAUNCHED_DESKTOP_FILE=")):
				file = string(kv[len("GIO_LAUNCHED_DESKTOP_FILE="):])
			case bytes.HasPrefix(kv, []byte("GIO_LAUNCHED_DESKTOP_FILE_PID=")):
				filePID = string(kv[len("GIO_LAUNCHED_DESKTOP_FILE_PID="):])
			case bytes.HasPrefix(kv, []byte("FLATPAK_ID=")):
				p.flatpak = string(kv[len("FLATPAK_ID="):])
			case bytes.HasPrefix(kv, []byte("SNAP_NAME=")):
				p.snapName = string(kv[len("SNAP_NAME="):])
			}
		}
		if file != "" && filePID == strconv.Itoa(int(pid)) {
			p.desktop = file
		}
	}
	// Apps started from a terminal (e.g. `zed .`) carry no GIO variables: match
	// their executable against installed .desktop files instead. Helper
	// processes re-running the parent's binary (crash handlers) are skipped.
	if p.desktop == "" && p.flatpak == "" && p.exe != "" {
		if parentExe, _ := os.Readlink("/proc/" + strconv.Itoa(int(p.ppid)) + "/exe"); parentExe != p.exe {
			p.desktop = desktopForExe(p.exe)
		}
	}
	return p, true
}

var (
	exeIndexOnce sync.Once
	exeIndex     map[string]string // executable path, or "dir:"+bundle dir -> .desktop path
)

// desktopForExe finds the .desktop file whose Exec runs exe, directly or from
// the same self-contained bundle (~/.local/zed.app/bin/zed starts
// ~/.local/zed.app/libexec/zed-editor).
func desktopForExe(exe string) string {
	exeIndexOnce.Do(buildExeIndex)
	if d, ok := exeIndex[exe]; ok {
		return d
	}
	for dir := filepath.Dir(exe); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if d, ok := exeIndex["dir:"+dir]; ok {
			return d
		}
	}
	return ""
}

func buildExeIndex() {
	exeIndex = map[string]string{}
	home, _ := os.UserHomeDir()
	shared := map[string]bool{"/": true, "/usr": true, "/usr/local": true, "/opt": true, home: true, filepath.Join(home, ".local"): true}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dirs := []string{dataHome}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(dataDirs)...)
	for i := len(dirs) - 1; i >= 0; i-- { // user entries win
		files, _ := filepath.Glob(filepath.Join(dirs[i], "applications", "*.desktop"))
		for _, f := range files {
			e := parseDesktopFile(f)
			bin := execBinary(e.exec)
			if bin == "" || e.noDisplay {
				continue
			}
			if !filepath.IsAbs(bin) {
				if lp, err := exec.LookPath(bin); err == nil {
					bin = lp
				} else {
					continue
				}
			}
			if real, err := filepath.EvalSymlinks(bin); err == nil {
				bin = real
			}
			exeIndex[bin] = f
			if bundle := filepath.Dir(filepath.Dir(bin)); filepath.Base(filepath.Dir(bin)) == "bin" && !shared[bundle] {
				exeIndex["dir:"+bundle] = f
			}
		}
	}
}

// execBinary returns the program of a desktop Exec line, skipping `env VAR=x`.
func execBinary(execLine string) string {
	fields := strings.Fields(execLine)
	for i := 0; i < len(fields); i++ {
		f := strings.Trim(fields[i], `"`)
		if f == "env" || strings.Contains(f, "=") {
			continue
		}
		if f == "flatpak" || f == "snap" || f == "sh" || f == "bash" {
			return ""
		}
		return f
	}
	return ""
}

func listPIDs() []int32 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	var out []int32
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if info, err := os.Stat("/proc/" + e.Name()); err == nil {
			if st, ok := statUID(info); ok && st != uid {
				continue
			}
		}
		out = append(out, int32(n))
	}
	return out
}

// appInfo builds the AppInfo for a process. The app identifier ("bundle ID")
// is the Flatpak ID, the desktop file ID, or the executable name, in that order.
func appInfo(p procInfo, atspiName string, windows int, active bool) core.AppInfo {
	name, id := "", ""
	policy := "accessory"
	switch {
	case p.flatpak != "":
		id = p.flatpak
	case p.desktop != "":
		id = strings.TrimSuffix(filepath.Base(p.desktop), ".desktop")
	}
	if p.desktop != "" {
		e := parseDesktopFile(p.desktop)
		name = e.name
		if !e.noDisplay {
			policy = "regular"
		}
	}
	if id == "" {
		id = p.comm
		if p.exe != "" {
			id = filepath.Base(p.exe)
		}
	}
	if name == "" {
		name = atspiName
	}
	if name == "" {
		name = p.comm
	}
	if windows > 0 {
		policy = "regular"
	} else if p.desktop == "" {
		policy = "prohibited"
	}
	return core.AppInfo{
		PID:                 p.pid,
		LocalizedName:       core.StrPtr(name),
		BundleIdentifier:    core.StrPtr(id),
		ActivationPolicy:    policy,
		IsActive:            active,
		IsHidden:            false,
		IsFinishedLaunching: true,
		LaunchDate:          p.started,
	}
}
