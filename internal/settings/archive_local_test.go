package settings

import "testing"

// The archive on this computer's disk is this computer's own: sync, a
// Restore or a backup file never turns it on, or off, at another
// (CyberCaius on Discord).
func TestRequestArchiveLocalIsThisComputers(t *testing.T) {
	from := Settings{RequestArchiveLocal: true, RequestArchiveLocalMB: 64}
	from.KeepOwn(Settings{})
	if from.RequestArchiveLocal || from.RequestArchiveLocalMB != 0 {
		t.Fatalf("another computer's local archive came in: %+v", from)
	}
	from.KeepOwn(Settings{RequestArchiveLocal: true, RequestArchiveLocalMB: 8})
	if !from.RequestArchiveLocal || from.RequestArchiveLocalMB != 8 {
		t.Fatalf("this computer's own was lost: %+v", from)
	}
}
