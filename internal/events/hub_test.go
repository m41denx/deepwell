package events

import (
	"sync"
	"testing"
	"time"
)

func TestHubPubSub(t *testing.T) {
	hub := NewHub()
	ch1, unsub1 := hub.Subscribe()
	ch2, unsub2 := hub.Subscribe()
	defer unsub2()

	if hub.SubscriberCount() != 2 {
		t.Fatalf("SubscriberCount = %d, want 2", hub.SubscriberCount())
	}

	want := Event{Type: EventProgress, Payload: map[string]any{"job_id": 1, "bytes_done": 1024}}
	hub.Publish(want)

	for i, ch := range []<-chan Event{ch1, ch2} {
		select {
		case got := <-ch:
			if got.Type != want.Type {
				t.Errorf("sub %d got type %q, want %q", i, got.Type, want.Type)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub %d timed out waiting for event", i)
		}
	}

	// Unsubscribe is idempotent and closes the channel.
	unsub1()
	unsub1()

	if hub.SubscriberCount() != 1 {
		t.Fatalf("SubscriberCount after unsub = %d, want 1", hub.SubscriberCount())
	}
	if _, open := <-ch1; open {
		t.Error("expected unsubscribed channel to be closed")
	}

	// Remaining subscriber still receives subsequent events.
	hub.Publish(Event{Type: EventJob, Payload: "done"})
	select {
	case got := <-ch2:
		if got.Type != EventJob {
			t.Errorf("got type %q, want %q", got.Type, EventJob)
		}
	case <-time.After(time.Second):
		t.Fatal("sub 2 timed out waiting for second event")
	}
}

func TestHubNonBlockingOnSlowSubscriber(t *testing.T) {
	hub := NewHubWithBuffer(2)
	slowCh, unsubSlow := hub.Subscribe()
	defer unsubSlow()
	fastCh, unsubFast := hub.Subscribe()
	defer unsubFast()

	// Publish more events than the buffer without reading from slowCh.
	for i := 0; i < 20; i++ {
		hub.Publish(Event{Type: EventActivity, Payload: i})
	}

	// Slow subscriber received at most buffer capacity without blocking Publish.
	count := 0
	for {
		select {
		case <-slowCh:
			count++
		default:
			goto doneSlow
		}
	}
doneSlow:
	if count != 2 {
		t.Errorf("slow subscriber buffered %d events, want 2", count)
	}

	// Fast subscriber also did not stall.
	if len(fastCh) != 2 {
		t.Errorf("fast subscriber buffered %d events, want 2", len(fastCh))
	}
}

func TestHubConcurrentPublishAndUnsubscribe(t *testing.T) {
	hub := NewHub()

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ch, unsub := hub.Subscribe()
			defer unsub()
			for j := 0; j < 50; j++ {
				hub.Publish(Event{Type: EventProgress, Payload: id*100 + j})
				select {
				case <-ch:
				default:
				}
			}
		}(i)
	}
	wg.Wait()

	if hub.SubscriberCount() != 0 {
		t.Errorf("SubscriberCount = %d, want 0 after all goroutines unsubscribed", hub.SubscriberCount())
	}
}
