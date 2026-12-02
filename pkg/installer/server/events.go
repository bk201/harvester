package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

const (
	// maxEvents is how many events are kept for clients that connect late
	// or reconnect. An install logs a few thousand lines.
	maxEvents = 50000
	// subscriberBuffer is how many events a slow client may lag behind
	// before its stream is closed; it then reconnects with Last-Event-ID.
	subscriberBuffer  = 1024
	keepaliveInterval = 15 * time.Second
)

// broker numbers events, keeps the recent ones and sends them to the
// subscribers whose filter matches.
type broker struct {
	mu      sync.Mutex
	lastID  int64
	history []v1.Event
	max     int
	subs    map[*subscriber]struct{}
}

type subscriber struct {
	ch     chan v1.Event
	filter func(v1.Event) bool
}

func newBroker(maxHistory int) *broker {
	return &broker{max: maxHistory, subs: map[*subscriber]struct{}{}}
}

// publish assigns the next ID to e and sends it.
func (b *broker) publish(e v1.Event) v1.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastID++
	e.ID = b.lastID
	b.history = append(b.history, e)
	if len(b.history) > b.max {
		b.history = b.history[len(b.history)-b.max:]
	}
	for sub := range b.subs {
		if !sub.filter(e) {
			continue
		}
		select {
		case sub.ch <- e:
		default:
			// Too slow: end its stream, it can resume from its last ID.
			delete(b.subs, sub)
			close(sub.ch)
		}
	}
	return e
}

// subscribe returns the kept events after the ID that match filter, and a
// subscriber for the following ones.
func (b *broker) subscribe(after int64, filter func(v1.Event) bool) ([]v1.Event, *subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var past []v1.Event
	for _, e := range b.history {
		if e.ID > after && filter(e) {
			past = append(past, e)
		}
	}
	sub := &subscriber{ch: make(chan v1.Event, subscriberBuffer), filter: filter}
	b.subs[sub] = struct{}{}
	return past, sub
}

func (b *broker) unsubscribe(sub *subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[sub]; ok {
		delete(b.subs, sub)
		close(sub.ch)
	}
}

// serveEvents streams the events that match filter as Server-Sent Events,
// starting after the Last-Event-ID header or the `after` query parameter.
func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request, filter func(v1.Event) bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("streaming is not supported"))
		return
	}
	after := int64(0)
	if id := r.Header.Get("Last-Event-ID"); id != "" {
		after, _ = strconv.ParseInt(id, 10, 64)
	} else if id := r.URL.Query().Get("after"); id != "" {
		after, _ = strconv.ParseInt(id, 10, 64)
	}

	past, sub := s.events.subscribe(after, filter)
	defer s.events.unsubscribe(sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	for _, e := range past {
		if err := writeEvent(w, e); err != nil {
			return
		}
	}
	flusher.Flush()

	keepalive := time.NewTicker(keepaliveInterval)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case e, ok := <-sub.ch:
			if !ok {
				return
			}
			if err := writeEvent(w, e); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, e v1.Event) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Type, data)
	return err
}

func eventTypes(types ...string) func(v1.Event) bool {
	return func(e v1.Event) bool {
		for _, t := range types {
			if e.Type == t {
				return true
			}
		}
		return false
	}
}
