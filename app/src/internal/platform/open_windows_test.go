//go:build windows

package platform

import (
	"reflect"
	"testing"
)

func TestParseWindowsOpenCommandPreservesFragment(t *testing.T) {
	url := "file:///M:/Telegram/TG%20Library/index.html#chat=chat_%E5%B0%8F%E6%81%A9_2024"
	cases := []struct {
		name     string
		cmd      string
		wantExe  string
		wantArgs []string
	}{
		{
			name:     "firefox nightly",
			cmd:      `"C:\Program Files\Firefox Nightly\firefox.exe" -osint -url "%1"`,
			wantExe:  `C:\Program Files\Firefox Nightly\firefox.exe`,
			wantArgs: []string{"-osint", "-url", url},
		},
		{
			name:     "chrome single argument",
			cmd:      `"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument %1`,
			wantExe:  `C:\Program Files\Google\Chrome\Application\chrome.exe`,
			wantArgs: []string{"--single-argument", url},
		},
		{
			name:     "edge with dash separator",
			cmd:      `"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe" -- "%1"`,
			wantExe:  `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			wantArgs: []string{"--", url},
		},
		{
			name:     "no placeholder appends url",
			cmd:      `"C:\Apps\browser.exe" --new-tab`,
			wantExe:  `C:\Apps\browser.exe`,
			wantArgs: []string{"--new-tab", url},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exe, args, ok := parseWindowsOpenCommand(tc.cmd, url)
			if !ok {
				t.Fatalf("expected ok=true for %q", tc.cmd)
			}
			if exe != tc.wantExe {
				t.Fatalf("exe = %q, want %q", exe, tc.wantExe)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Fatalf("args = %#v, want %#v", args, tc.wantArgs)
			}
		})
	}
}
