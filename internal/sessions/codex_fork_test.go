package sessions

import (
	"testing"
	"time"
)

func TestUUIDV7Time(t *testing.T) {
	at, ok := uuidV7Time("019d186b-a100-7aaa-8bbb-cccdddeeefff")
	if !ok || !at.Equal(time.Date(2026, 3, 23, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("%v %v", at, ok)
	}
	if _, ok := uuidV7Time("4f2c1a7e-0000-4000-8000-000000000000"); ok {
		t.Fatal("a v4 id has no time")
	}
}
