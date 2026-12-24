//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32           = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

func Open(target string) error {
	// Windows ShellExecuteW drops #fragment on file:// URLs across common
	// browser associations (notably Firefox/Chrome/Edge). Invoke the user's
	// registered default browser directly so #chat=<slug> arrives intact.
	if strings.HasPrefix(strings.ToLower(target), "file://") && strings.Contains(target, "#") {
		if err := openWithDefaultBrowser(target); err == nil {
			return nil
		}
	}
	return shellExecute(target)
}

func shellExecute(target string) error {
	op, _ := syscall.UTF16PtrFromString("open")
	t, _ := syscall.UTF16PtrFromString(target)
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(t)), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("Windows 无法打开目标（ShellExecute code %d）：%s", r, target)
	}
	return nil
}

func openWithDefaultBrowser(target string) error {
	cmdLine, err := defaultBrowserCommand()
	if err != nil {
		return err
	}
	exe, args, ok := parseWindowsOpenCommand(cmdLine, target)
	if !ok {
		return fmt.Errorf("invalid browser command: %s", cmdLine)
	}
	return exec.Command(exe, args...).Start()
}

func defaultBrowserCommand() (string, error) {
	for _, scheme := range []string{"https", "http"} {
		progID, err := readRegString(syscall.HKEY_CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\`+scheme+`\UserChoice`, "ProgId")
		if err != nil || strings.TrimSpace(progID) == "" {
			continue
		}
		if cmd, err := readRegString(syscall.HKEY_CLASSES_ROOT, strings.TrimSpace(progID)+`\shell\open\command`, ""); err == nil && strings.TrimSpace(cmd) != "" {
			return cmd, nil
		}
	}
	return "", fmt.Errorf("default browser command not found")
}

func readRegString(root syscall.Handle, subKey, valueName string) (string, error) {
	sk, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return "", err
	}
	var handle syscall.Handle
	if err := syscall.RegOpenKeyEx(root, sk, 0, syscall.KEY_READ, &handle); err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(handle)
	var vn *uint16
	if valueName != "" {
		vn, err = syscall.UTF16PtrFromString(valueName)
		if err != nil {
			return "", err
		}
	}
	var typ, n uint32
	if err := syscall.RegQueryValueEx(handle, vn, nil, &typ, nil, &n); err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	buf := make([]uint16, (n+1)/2)
	if err := syscall.RegQueryValueEx(handle, vn, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf), nil
}

// parseWindowsOpenCommand splits a Windows shell\open\command template and
// substitutes %1 with target (preserving #fragment verbatim).
func parseWindowsOpenCommand(cmdLine, target string) (exe string, args []string, ok bool) {
	cmdLine = strings.TrimSpace(cmdLine)
	if cmdLine == "" {
		return "", nil, false
	}
	var tokens []string
	var cur strings.Builder
	inQuote := false
	hasToken := false
	for i := 0; i < len(cmdLine); i++ {
		ch := cmdLine[i]
		switch {
		case ch == '"':
			inQuote = !inQuote
			hasToken = true
		case (ch == ' ' || ch == '\t') && !inQuote:
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	if len(tokens) == 0 || strings.TrimSpace(tokens[0]) == "" {
		return "", nil, false
	}
	exe = tokens[0]
	replaced := false
	for _, tok := range tokens[1:] {
		switch {
		case tok == "%1" || tok == "%L" || tok == "%l":
			args = append(args, target)
			replaced = true
		case strings.Contains(tok, "%1"):
			args = append(args, strings.ReplaceAll(tok, "%1", target))
			replaced = true
		case strings.Contains(tok, "%L"):
			args = append(args, strings.ReplaceAll(tok, "%L", target))
			replaced = true
		case tok == "%*":
			continue
		default:
			args = append(args, tok)
		}
	}
	if !replaced {
		args = append(args, target)
	}
	return exe, args, true
}
