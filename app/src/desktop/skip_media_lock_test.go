package main

import "testing"

func TestSkipMediaMethodsBypassGlobalArchiveMutex(t *testing.T) {
	for _, method := range []string{"skipMediaItems", "restoreSkippedMedia"} {
		if archiveMutation(method) {
			t.Fatalf("%s should not acquire global archiveMu (must remain usable while a sync plan is running)", method)
		}
		if !needsOpenLibrary(method) {
			t.Fatalf("%s must stay in needsOpenLibrary so remote reconnect and library key checks remain enforced", method)
		}
	}
}
