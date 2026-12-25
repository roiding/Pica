package provider

import (
	"testing"
	"time"
)

func TestDevicePollKeepsItsFloor(t *testing.T) {
	old := devicePollFloor
	devicePollFloor = time.Second
	defer func() { devicePollFloor = old }()
	for in, want := range map[int]time.Duration{0: time.Second, -1: time.Second, 1: time.Second, 5: 5 * time.Second} {
		if got := devicePoll(in); got != want {
			t.Errorf("interval %d: %s, want %s", in, got, want)
		}
	}
}
