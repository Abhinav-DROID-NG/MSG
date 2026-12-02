package clock

import (
	"testing"
	"time"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func TestFakeAfter(t *testing.T) {
	f := NewFake(epoch)
	ch, _ := f.After(time.Minute)
	if f.Waiters() != 1 {
		t.Fatalf("waiters = %d", f.Waiters())
	}
	f.Advance(30 * time.Second)
	select {
	case <-ch:
		t.Fatal("fired early")
	default:
	}
	f.Advance(30 * time.Second)
	select {
	case got := <-ch:
		if !got.Equal(epoch.Add(time.Minute)) {
			t.Fatalf("fired at %v", got)
		}
	default:
		t.Fatal("did not fire")
	}
	if f.Waiters() != 0 {
		t.Fatal("one-shot timer not removed")
	}
	ch, _ = f.After(0)
	if _, ok := <-ch; !ok {
		t.Fatal("zero timer did not fire immediately")
	}
}

func TestFakeAfterStop(t *testing.T) {
	f := NewFake(epoch)
	ch, stop := f.After(time.Second)
	stop()
	stop() // idempotent
	f.Advance(time.Hour)
	select {
	case <-ch:
		t.Fatal("stopped timer fired")
	default:
	}
}

func TestFakeTicker(t *testing.T) {
	f := NewFake(epoch)
	tk := f.NewTicker(10 * time.Minute)
	for i := 1; i <= 3; i++ {
		f.Advance(10 * time.Minute)
		select {
		case got := <-tk.C():
			if want := epoch.Add(time.Duration(i) * 10 * time.Minute); !got.Equal(want) {
				t.Fatalf("tick %d at %v want %v", i, got, want)
			}
		default:
			t.Fatalf("tick %d missing", i)
		}
	}
	if !f.Now().Equal(epoch.Add(30 * time.Minute)) {
		t.Fatalf("Now = %v", f.Now())
	}
	tk.Stop()
	f.Advance(time.Hour)
	select {
	case <-tk.C():
		t.Fatal("stopped ticker fired")
	default:
	}
	defer func() {
		if recover() == nil {
			t.Fatal("zero interval did not panic")
		}
	}()
	f.NewTicker(0)
}

func TestReal(t *testing.T) {
	var c Clock = Real{}
	if d := time.Since(c.Now()); d < 0 || d > time.Second {
		t.Fatalf("Real.Now off by %v", d)
	}
	ch, stop := c.After(time.Millisecond)
	<-ch
	stop()
	tk := c.NewTicker(time.Millisecond)
	<-tk.C()
	tk.Stop()
	if Millis(epoch) != epoch.UnixMilli() {
		t.Fatal("Millis mismatch")
	}
}
