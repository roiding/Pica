package sessions

import (
	"errors"
	"sync/atomic"
)

// Pica does not offer a client-facing browse, search or restore of an
// agent's native history. Native session readers stop at this gate in every
// Pica build; gateway identity comes from request metadata instead.

// ErrNotRead: no native session file may be read.
var ErrNotRead = errors.New("Pica does not read this agent's session files")

// Reads is the gate every native lister and reader asks before it touches an
// agent's files. Pica does not enable native history reads.
func Reads(string) bool { return nativeReads() }

// allowed is every native reader's second gate, after a lister has asked
// Reads. In the shipped build it drops every file.
func allowed(fs []file) []file {
	if !nativeReads() {
		return nil
	}
	return fs
}

// Found reports no agent sessions in the shipped build: looking for a native
// store is the first step towards reading it.
func Found() []string {
	return nil
}

// OwnOff remains the gateway-mode hook installed by the GUI; the shipped
// Reads gate ignores it because native reads are off in every mode.
var OwnOff atomic.Pointer[func() bool]

func ownOff() bool {
	f := OwnOff.Load()
	return f != nil && (*f)()
}
