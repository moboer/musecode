package kernel

import "sync"

type Event struct {
	Topic string
	Data  map[string]any
}

type Handler func(Event)

// EventBus is an in-process pub/sub. Subscriptions are owned by a plugin so
// Disable can remove all of them (zero side effects while disabled).
type EventBus struct {
	mu   sync.RWMutex
	subs map[string]map[string][]Handler // topic -> pluginID -> handlers
}

func NewEventBus() *EventBus { return &EventBus{subs: map[string]map[string][]Handler{}} }

func (b *EventBus) Subscribe(pluginID, topic string, h Handler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.subs[topic]
	if !ok {
		m = map[string][]Handler{}
		b.subs[topic] = m
	}
	m[pluginID] = append(m[pluginID], h)
}

func (b *EventBus) UnsubscribeAll(pluginID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for topic, m := range b.subs {
		delete(m, pluginID)
		if len(m) == 0 {
			delete(b.subs, topic)
		}
	}
}

func (b *EventBus) Publish(topic string, data map[string]any) {
	b.mu.RLock()
	var hs []Handler
	for _, list := range b.subs[topic] {
		hs = append(hs, list...)
	}
	b.mu.RUnlock()
	ev := Event{Topic: topic, Data: data}
	for _, h := range hs {
		func() {
			defer func() { _ = recover() }()
			h(ev)
		}()
	}
}
