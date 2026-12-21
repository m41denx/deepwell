package events

import "sync"

// Event type constants published over the SSE hub.
const (
	EventProgress = "progress"
	EventJob      = "job"
	EventActivity = "activity"
)

const defaultBufferSize = 64

// Event represents a server-sent event broadcast to subscribed clients.
type Event struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// Hub is an in-memory, non-blocking pub/sub event hub for SSE streams.
// Slow subscribers drop events rather than blocking publishers.
type Hub struct {
	mu      sync.RWMutex
	bufSize int
	subs    map[chan Event]struct{}
}

// NewHub returns a new Hub with the default per-subscriber channel buffer.
func NewHub() *Hub {
	return NewHubWithBuffer(defaultBufferSize)
}

// NewHubWithBuffer returns a new Hub with a custom per-subscriber channel buffer size.
func NewHubWithBuffer(bufSize int) *Hub {
	if bufSize <= 0 {
		bufSize = defaultBufferSize
	}
	return &Hub{
		bufSize: bufSize,
		subs:    make(map[chan Event]struct{}),
	}
}

// Subscribe registers a new subscriber and returns a receive-only event channel
// along with an idempotent unsubscribe function that closes the channel.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, h.bufSize)

	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			close(ch)
			h.mu.Unlock()
		})
	}

	return ch, unsubscribe
}

// Publish broadcasts an event to all current subscribers.
// If a subscriber's buffer is full, the event is dropped for that subscriber
// so background workers are never stalled.
func (h *Hub) Publish(e Event) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for ch := range h.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// SubscriberCount returns the number of active subscribers.
func (h *Hub) SubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}
