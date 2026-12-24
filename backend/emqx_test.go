package main

import (
	"fmt"
	"os"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// TestRealBroker checks what the in-process broker cannot: retained messages, limits and
// permissions of the real EMQX. It is skipped unless QST_TEST_MQTT_URL is set.
// It works in its own topics under qst-test/, never in questions/, and cleans up.
func TestRealBroker(t *testing.T) {
	url := os.Getenv("QST_TEST_MQTT_URL")
	if url == "" {
		t.Skip("QST_TEST_MQTT_URL is not set")
	}
	prefix := "qst-test/" + newID()
	quiet := 1500 * time.Millisecond // as in main
	open := func(name string) *Store {
		t.Helper()
		opts := mqtt.NewClientOptions().AddBroker(url).SetClientID("qst-test-" + name + "-" + newID()).
			SetUsername(os.Getenv("QST_TEST_MQTT_USER")).SetPassword(os.Getenv("QST_TEST_MQTT_PASSWORD"))
		s := NewStore(opts, prefix)
		loaded := make(chan error, 1)
		go func() { loaded <- s.Load(quiet) }()
		select {
		case err := <-loaded:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("cannot connect: check the address, user and password")
		}
		return s
	}
	all := func(Question) bool { return true }

	a := open("a")
	defer func() {
		if err := a.Remove(all); err != nil {
			t.Error("not cleaned up, retained messages are left in "+prefix, err)
		}
		a.client.Disconnect(500)
	}()

	const count = 100 // more than twice the busiest day; every save is a round trip
	start := time.Now()
	for i := range count {
		err := a.Add(Question{ID: fmt.Sprintf("%024x", i), Event: "galaxy", Timestamp: int64(i + 1),
			Question: Content{Content: "Вопрос", Translation: Translation{He: "שאלה"}}})
		if err != nil {
			t.Fatal("publish", i, err)
		}
	}
	t.Logf("%d questions saved in %v", count, time.Since(start))

	// A new client sees only what the broker has really kept.
	start = time.Now()
	b := open("b")
	got := b.List(all)
	t.Logf("%d questions loaded in %v", len(got), time.Since(start))
	b.client.Disconnect(500)
	if len(got) == 0 {
		t.Fatal("the broker accepted the questions but kept none: check the permissions and retained messages")
	}
	if len(got) != count {
		t.Fatalf("loaded %d of %d", len(got), count)
	}

	// A change and a removal must also survive.
	first, last := got[0], got[count-1]
	if err := a.Update(first.ID, func(q *Question) { q.HasBeenRead = true }); err != nil {
		t.Fatal(err)
	}
	if err := a.Remove(func(q Question) bool { return q.ID == last.ID }); err != nil {
		t.Fatal(err)
	}
	c := open("c")
	defer c.client.Disconnect(500)
	if q, _ := c.get(first.ID); !q.HasBeenRead {
		t.Error("the change was not kept")
	}
	if _, ok := c.get(last.ID); ok {
		t.Error("the removed question came back")
	}

	// Big questions: the API accepts up to maxBody.
	big := Question{ID: newID(), Event: "galaxy", Timestamp: time.Now().UnixMilli()}
	big.Question.Content = fmt.Sprintf("%0*d", maxBody-1024, 0)
	big.Question.Translation.He = big.Question.Content
	if err := a.Add(big); err != nil {
		t.Error("a question of the maximum size:", err)
	}
	d := open("d")
	defer d.client.Disconnect(500)
	if _, ok := d.get(big.ID); !ok {
		t.Error("a question of the maximum size was not kept")
	}
}
