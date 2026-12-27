package cache

import (
	"errors"
	"testing"
	"time"
)

func TestGetLoadsOnceUntilInvalidated(t *testing.T) {
	c := New[string, int](time.Minute)
	loads := 0
	load := func() (int, error) { loads++; return loads, nil }

	for i := 0; i < 3; i++ {
		if v, _ := c.Get("a", load); v != 1 {
			t.Fatalf("read %d: got %d, want the first loaded value", i, v)
		}
	}
	c.Invalidate("a")
	if v, _ := c.Get("a", load); v != 2 {
		t.Fatalf("after Invalidate: got %d, want a fresh load", v)
	}
}

func TestGetReloadsAfterTTL(t *testing.T) {
	c := New[string, int](time.Nanosecond)
	loads := 0
	load := func() (int, error) { loads++; return loads, nil }
	c.Get("a", load)
	time.Sleep(time.Millisecond)
	if v, _ := c.Get("a", load); v != 2 {
		t.Fatalf("expired value was served: got %d", v)
	}
}

func TestErrorsAreNotCached(t *testing.T) {
	c := New[string, int](time.Minute)
	if _, err := c.Get("a", func() (int, error) { return 0, errors.New("db down") }); err == nil {
		t.Fatal("load error was swallowed")
	}
	if v, err := c.Get("a", func() (int, error) { return 7, nil }); err != nil || v != 7 {
		t.Fatalf("got %d, %v after recovery", v, err)
	}
}

// A slow read that started before a write must not put the old value back.
func TestInvalidateDuringLoadIsNotOverwritten(t *testing.T) {
	c := New[string, string](time.Minute)
	c.Get("a", func() (string, error) {
		c.Invalidate("a") // the write lands while this read is in progress
		return "old", nil
	})
	if v, _ := c.Get("a", func() (string, error) { return "new", nil }); v != "new" {
		t.Fatalf("stale value was cached: got %q", v)
	}
}
