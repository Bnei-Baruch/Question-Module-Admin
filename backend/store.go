package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

var (
	errNotFound    = errors.New("question was not found")
	errUnavailable = errors.New("message broker is unavailable")
)

const publishTimeout = 5 * time.Second

// Store holds the questions. The broker is the storage: every question is a retained message
// in <prefix>/<event>/<id>, and the map is a copy of them. This service is the only writer.
type Store struct {
	client mqtt.Client
	prefix string
	ready  chan error // result of the first subscription

	write sync.Mutex // serializes changes; held while publishing

	mu           sync.Mutex // guards the fields below; never held while publishing
	questions    map[string]Question
	deleted      map[string]time.Time // so that a late retained message does not bring a question back
	lastRetained time.Time
	subs         map[chan Change]string // event of every open admin page
}

// Change is a new state of a question, or its removal.
type Change struct {
	Question *Question `json:"question,omitempty"`
	Removed  string    `json:"removed,omitempty"`
}

func NewStore(opts *mqtt.ClientOptions, prefix string) *Store {
	s := &Store{prefix: prefix, questions: map[string]Question{}, deleted: map[string]time.Time{}, subs: map[chan Change]string{}, ready: make(chan error, 1)}
	var connected atomic.Bool // has been connected before
	opts.SetOrderMatters(false).
		SetAutoReconnect(true).
		SetConnectTimeout(5 * time.Second). // 30 by default: too long without questions if an attempt hangs
		SetConnectRetry(true).
		SetConnectRetryInterval(2 * time.Second).
		SetMaxReconnectInterval(10 * time.Second).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { slog.Warn("mqtt connection lost", "err", err) }).
		SetOnConnectHandler(func(c mqtt.Client) {
			slog.Info("mqtt connected")
			err := subscribe(c, prefix+"/+/+", s.onMessage)
			if err != nil {
				slog.Error("mqtt subscribe", "err", err)
			}
			if connected.Swap(true) {
				// The broker may have lost its retained messages, or missed our last ones.
				s.republish()
			} else {
				s.ready <- err
			}
		})
	s.client = mqtt.NewClient(opts)
	return s
}

// subscribe also reports a refusal: the broker answers it with a code that paho does not check.
func subscribe(c mqtt.Client, topic string, h mqtt.MessageHandler) error {
	t := c.Subscribe(topic, 1, h)
	if t.Wait(); t.Error() != nil {
		return t.Error()
	}
	if t.(*mqtt.SubscribeToken).Result()[topic] > 2 {
		return errors.New("the broker does not allow to subscribe to " + topic)
	}
	return nil
}

// checkPublish makes sure that our messages are delivered. The broker confirms a message even if
// it drops it for lack of permission (MQTT 3.1.1), so questions would be lost silently.
func (s *Store) checkPublish() error {
	topic := s.topic("check", newID())
	echo := make(chan struct{}, 1)
	s.client.AddRoute(topic, func(mqtt.Client, mqtt.Message) {
		select {
		case echo <- struct{}{}:
		default:
		}
	})
	s.client.Publish(topic, 1, false, "check")
	select {
	case <-echo:
		return nil
	case <-time.After(publishTimeout):
		return errors.New("the broker does not allow to publish to " + s.prefix + "/+/+")
	}
}

// Load connects and waits until the broker has stopped sending retained questions.
// MQTT has no "end of retained messages" mark. A question that arrives later is still added.
func (s *Store) Load(quiet time.Duration) error {
	if t := s.client.Connect(); t.Wait() && t.Error() != nil {
		return t.Error()
	}
	if err := <-s.ready; err != nil {
		return err
	}
	if err := s.checkPublish(); err != nil {
		return err
	}
	s.mu.Lock()
	s.lastRetained = time.Now()
	s.mu.Unlock()
	for {
		s.mu.Lock()
		left := quiet - time.Since(s.lastRetained)
		n := len(s.questions)
		s.mu.Unlock()
		if left <= 0 {
			slog.Info("questions loaded", "count", n)
			return nil
		}
		time.Sleep(left)
	}
}

func (s *Store) Connected() bool { return s.client.IsConnectionOpen() }

func (s *Store) topic(event, id string) string { return s.prefix + "/" + event + "/" + id }

func (s *Store) onMessage(_ mqtt.Client, m mqtt.Message) {
	// Messages that are not retained are echoes of our own.
	if !m.Retained() || len(m.Payload()) == 0 {
		return
	}
	parts := strings.Split(strings.TrimPrefix(m.Topic(), s.prefix+"/"), "/")
	var q Question
	if err := json.Unmarshal(m.Payload(), &q); err != nil || len(parts) != 2 || q.ID != parts[1] || q.Event != parts[0] {
		slog.Error("bad retained question", "topic", m.Topic(), "err", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRetained = time.Now()
	if _, gone := s.deleted[q.ID]; gone {
		return
	}
	if _, known := s.questions[q.ID]; !known {
		s.questions[q.ID] = q
		s.notify(q.Event, Change{Question: &q})
	}
}

func (s *Store) publish(topic string, payload []byte) error {
	if !s.client.IsConnectionOpen() {
		return errUnavailable
	}
	t := s.client.Publish(topic, 1, true, payload)
	if !t.WaitTimeout(publishTimeout) || t.Error() != nil {
		slog.Error("mqtt publish", "topic", topic, "err", t.Error())
		return errUnavailable
	}
	return nil
}

// put publishes the question and, once the broker has it, updates the copy. Needs s.write.
func (s *Store) put(q Question) error {
	payload, err := json.Marshal(q)
	if err != nil {
		return err
	}
	if err := s.publish(s.topic(q.Event, q.ID), payload); err != nil {
		return err
	}
	s.mu.Lock()
	if s.questions[q.ID] != q {
		s.questions[q.ID] = q
		s.notify(q.Event, Change{Question: &q})
	}
	s.mu.Unlock()
	return nil
}

// remove deletes the question. Needs s.write.
func (s *Store) remove(q Question) error {
	if err := s.publish(s.topic(q.Event, q.ID), nil); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.questions, q.ID)
	s.deleted[q.ID] = time.Now()
	s.notify(q.Event, Change{Removed: q.ID})
	s.mu.Unlock()
	return nil
}

// notify needs s.mu. A page that is too slow is disconnected, it will open the list again.
func (s *Store) notify(event string, c Change) {
	for ch, e := range s.subs {
		if e != event {
			continue
		}
		select {
		case ch <- c:
		default:
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// Subscribe returns the current questions that match and a channel with every later change of
// the event. The channel is closed when the subscriber has to start again.
func (s *Store) Subscribe(event string, match func(Question) bool) ([]Question, chan Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan Change, 256)
	s.subs[ch] = event
	return s.list(match), ch
}

func (s *Store) Unsubscribe(ch chan Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[ch]; ok {
		delete(s.subs, ch)
		close(ch)
	}
}

// CloseSubscribers ends the open streams, otherwise they would hold the shutdown.
func (s *Store) CloseSubscribers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		delete(s.subs, ch)
		close(ch)
	}
}

func (s *Store) republish() {
	s.write.Lock()
	defer s.write.Unlock()
	for _, q := range s.List(func(Question) bool { return true }) {
		if s.put(q) != nil {
			return // the next connect will do it
		}
	}
}

func (s *Store) Add(q Question) error {
	s.write.Lock()
	defer s.write.Unlock()
	return s.put(q)
}

func (s *Store) get(id string) (Question, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.questions[id]
	return q, ok
}

func (s *Store) Update(id string, change func(*Question)) error {
	s.write.Lock()
	defer s.write.Unlock()
	q, ok := s.get(id)
	if !ok {
		return errNotFound
	}
	before := q
	if change(&q); q == before {
		return nil
	}
	return s.put(q)
}

// Swap exchanges the places of two questions in the broadcast queue.
func (s *Store) Swap(a, b string) error {
	s.write.Lock()
	defer s.write.Unlock()
	qa, okA := s.get(a)
	qb, okB := s.get(b)
	if !okA || !okB {
		return errNotFound
	}
	qa.BroadcastOrderingIndex, qb.BroadcastOrderingIndex = qb.BroadcastOrderingIndex, qa.BroadcastOrderingIndex
	if err := s.put(qa); err != nil {
		return err
	}
	return s.put(qb)
}

// Remove deletes all the questions that match.
func (s *Store) Remove(match func(Question) bool) error {
	s.write.Lock()
	defer s.write.Unlock()
	for _, q := range s.List(match) {
		if err := s.remove(q); err != nil {
			return err
		}
	}
	return nil
}

// List returns the questions that match, oldest first.
func (s *Store) List(match func(Question) bool) []Question {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(match)
}

func (s *Store) list(match func(Question) bool) []Question {
	list := []Question{}
	for _, q := range s.questions {
		if match(q) {
			list = append(list, q)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Timestamp != list[j].Timestamp {
			return list[i].Timestamp < list[j].Timestamp
		}
		return list[i].ID < list[j].ID
	})
	return list
}

// Expire removes the questions older than ttl.
func (s *Store) Expire(ttl time.Duration) {
	limit := time.Now().Add(-ttl).UnixMilli()
	if err := s.Remove(func(q Question) bool { return q.Timestamp < limit }); err != nil {
		slog.Error("expire questions", "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, at := range s.deleted {
		if time.Since(at) > ttl {
			delete(s.deleted, id)
		}
	}
}
