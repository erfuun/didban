package live

import (
	"sync"
	"testing"
	"time"
)

// take receives one value or fails; the limit only guards against a hang.
func take[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("no value delivered")
		var zero T
		return zero
	}
}

func TestFanoutDropsForSlowSubscriber(t *testing.T) {
	var f Fanout[int]
	ch, unsub := f.Subscribe(1)
	defer unsub()

	for i := 1; i <= 3; i++ {
		f.Publish(i) // must return although nobody reads
	}
	if got := take(t, ch); got != 1 {
		t.Fatalf("first value = %d, want 1", got)
	}
	select {
	case v := <-ch:
		t.Fatalf("unexpected extra value %d", v)
	default:
	}
	if got := f.Dropped(); got != 2 {
		t.Fatalf("Dropped = %d, want 2", got)
	}
}

func TestFanoutDeliversToEverySubscriber(t *testing.T) {
	var f Fanout[string]
	a, unsubA := f.Subscribe(4)
	defer unsubA()
	b, unsubB := f.Subscribe(4)
	defer unsubB()

	f.Publish("x")
	if take(t, a) != "x" || take(t, b) != "x" {
		t.Fatal("both subscribers must receive the value")
	}
}

func TestFanoutUnsubscribeClosesOnceAndStopsDelivery(t *testing.T) {
	var f Fanout[int]
	ch, unsub := f.Subscribe(4)
	unsub()
	unsub() // a second call must not panic on a double close

	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("unexpected value after unsubscribe")
		}
	default:
		t.Fatal("channel must be closed after unsubscribe")
	}
	f.Publish(1) // must not send on the closed channel
	if f.Dropped() != 0 {
		t.Fatalf("an unsubscribed channel must not count drops, got %d", f.Dropped())
	}
}

// Run with -race: Publish and unsubscribe must never meet in a send on a
// closed channel.
func TestFanoutConcurrentPublishAndUnsubscribe(t *testing.T) {
	var f Fanout[int]
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
					f.Publish(i)
				}
			}
		}()
	}
	for range 200 {
		ch, unsub := f.Subscribe(1)
		select {
		case <-ch:
		default:
		}
		unsub()
	}
	close(stop)
	wg.Wait()
}
