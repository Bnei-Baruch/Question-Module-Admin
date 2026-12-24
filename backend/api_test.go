package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	broker "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

func startBroker(t *testing.T, addr string) (*broker.Server, string, func()) {
	t.Helper()
	if addr == "" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = l.Addr().String()
		l.Close()
	}
	b := broker.New(nil)
	b.AddHook(new(auth.AllowHook), nil)
	if err := b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr})); err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() { b.Close() })
	t.Cleanup(stop)
	return b, addr, stop
}

func openStore(t *testing.T, addr string) *Store {
	t.Helper()
	s := NewStore(mqtt.NewClientOptions().AddBroker("tcp://"+addr).SetClientID("qst"), "questions")
	if err := s.Load(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.client.Disconnect(0) })
	return s
}

type testEnv struct {
	t      *testing.T
	api    *API
	h      http.Handler
	issuer string
	key    *rsa.PrivateKey
}

func setup(t *testing.T) (*testEnv, string) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "a", Algorithm: "RS256", Use: "sig"}}})
	}))
	t.Cleanup(idp.Close)
	_, addr, _ := startBroker(t, "")
	api := &API{store: openStore(t, addr), auth: NewAuth([]string{idp.URL}, []string{"gxy_user"}, nil), events: []string{"galaxy", "webinar"},
		translate: func(_ context.Context, s string) (string, error) { return "HE:" + s, nil }, staticDir: t.TempDir()}
	return &testEnv{t, api, api.Handler(), idp.URL, key}, addr
}

func (e *testEnv) token(key *rsa.PrivateKey, issuer, sub string, ttl time.Duration, roles ...string) string {
	if roles == nil {
		roles = []string{"gxy_user"} // an approved user
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "a"}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := jwt.Signed(signer).Claims(jwt.Claims{Issuer: issuer, Subject: sub, Expiry: jwt.NewNumericDate(time.Now().Add(ttl))}).
		Claims(map[string]any{"given_name": "Name", "family_name": "Of " + sub, "realm_access": map[string]any{"roles": roles}}).Serialize()
	return raw
}

func (e *testEnv) raw(path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/"+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *testEnv) post(path, user, body string, status int) []byte {
	e.t.Helper()
	w := e.raw(path, e.token(e.key, e.issuer, user, time.Hour), body)
	if w.Code != status {
		e.t.Fatalf("%s %s: got %d %s, want %d", path, body, w.Code, w.Body, status)
	}
	return w.Body.Bytes()
}

func (e *testEnv) ask(user, text, extra string) Question {
	e.t.Helper()
	var q Question
	json.Unmarshal(e.post("ask", user, `{"serialUserId":"forged","question":{"content":"`+text+`"},"user":{"id":"x","name":"N","gender":"male","galaxyRoom":"R"}`+extra+`}`, 200), &q)
	return q
}

func (e *testEnv) list(event string) []Question {
	e.t.Helper()
	var l []Question
	json.Unmarshal(e.post("getQuestions", "op", `{"event":"`+event+`"}`, 200), &l)
	return l
}

func (e *testEnv) feed(user string) []Question {
	e.t.Helper()
	var f struct{ Feed []Question }
	json.Unmarshal(e.post("feed", user, `{"serialUserId":"alice"}`, 200), &f)
	return f.Feed
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 750 { // 15 seconds: a hung connection attempt takes 5
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timeout: " + what)
}

func TestToken(t *testing.T) {
	e, _ := setup(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, token := range map[string]string{
		"none": "", "garbage": "abc",
		"expired": e.token(e.key, e.issuer, "u", -time.Hour),
		"key":     e.token(other, e.issuer, "u", time.Hour),
		"issuer":  e.token(e.key, "http://other", "u", time.Hour),
	} {
		for _, p := range []string{"ask", "feed", "getQuestions", "questionAction"} {
			if w := e.raw(p, token, `{"action":"clearAll"}`); w.Code != 401 {
				t.Errorf("%s with token %q: %d", p, name, w.Code)
			}
		}
	}

	e.api.auth.adminRoles = []string{"qst_admin"}
	if w := e.raw("getQuestions", e.token(e.key, e.issuer, "u", time.Hour, "gxy_user"), `{}`); w.Code != 403 {
		t.Error("user without the role:", w.Code)
	}
	if w := e.raw("getQuestions", e.token(e.key, e.issuer, "u", time.Hour, "gxy_user", "qst_admin"), `{}`); w.Code != 200 {
		t.Error("user with the role:", w.Code)
	}
	if w := e.raw("feed", e.token(e.key, e.issuer, "u", time.Hour), `{}`); w.Code != 200 {
		t.Error("feed must not need the role:", w.Code)
	}

	for _, p := range []string{"ask", "feed", "getQuestions", "questionAction"} {
		if w := e.raw(p, e.token(e.key, e.issuer, "u", time.Hour, "new_user", "qst_admin"), `{"action":"clearAll"}`); w.Code != 403 {
			t.Errorf("%s by a user who is not approved: %d", p, w.Code)
		}
	}
	for _, p := range []string{"config", "live"} {
		r := httptest.NewRequest("GET", "/api/"+p, nil)
		r.Header.Set("Authorization", "Bearer "+e.token(e.key, e.issuer, "u", time.Hour, "new_user"))
		w := httptest.NewRecorder()
		if e.h.ServeHTTP(w, r); w.Code != 403 {
			t.Errorf("%s by a user who is not approved: %d", p, w.Code)
		}
	}

	down := NewAuth([]string{"http://127.0.0.1:1"}, nil, nil)
	if _, err := down.verify(context.Background(), e.token(e.key, "http://127.0.0.1:1", "u", time.Hour)); !errors.Is(err, errNoKeys) {
		t.Error("keycloak is down:", err)
	}
}

func TestLifecycle(t *testing.T) {
	e, _ := setup(t)
	one, two := e.ask("alice", "one", ""), e.ask("bob", "two", `,"askForMe":false`)
	if one.User.Name != "Name Of alice" { // the client has sent another one
		t.Fatal("name", one.User.Name)
	}
	if one.User.SerialUserID != "alice" || !one.AskForMe || two.AskForMe || one.Event != "galaxy" {
		t.Fatalf("%+v %+v", one, two)
	}
	eventually(t, "translation", func() bool { return e.list("")[0].Question.Translation.He == "HE:one" })
	if n := len(e.feed("alice")); n != 1 {
		t.Fatal("others' unapproved question is visible", n)
	}
	act := func(body string, status int) { t.Helper(); e.post("questionAction", "op", body, status) }
	act(`{"action":"approvedForBroadcast","index":10,"questionId":"`+one.ID+`"}`, 200)
	act(`{"action":"approvedForBroadcast","index":20,"questionId":"`+two.ID+`"}`, 200)
	if f := e.feed("alice"); len(f) != 2 || f[0].ID != two.ID {
		t.Fatal("feed", f)
	}
	act(`{"action":"broadcastOrder","questionId":"`+one.ID+`","source":{"questionId":"`+one.ID+`"},"target":{"questionId":"`+two.ID+`"}}`, 200)
	act(`{"action":"markQuestionAsRead","questionId":"`+one.ID+`"}`, 200)
	act(`{"action":"editTranslation","text":"fixed","questionId":"`+one.ID+`"}`, 200)
	if q := e.list("")[0]; q.BroadcastOrderingIndex != 20 || !q.HasBeenRead || q.Question.Translation.He != "fixed" {
		t.Fatalf("%+v", q)
	}
	act(`{"action":"disapprovedForBroadcast","questionId":"`+two.ID+`"}`, 200)
	if q := e.list("")[1]; q.ApprovedForBroadcast || q.BroadcastOrderingIndex != -1 {
		t.Fatalf("%+v", q)
	}
	act(`{"action":"hasBeenAsked","questionId":"`+one.ID+`"}`, 200)
	act(`{"action":"discardQuestion","questionId":"`+two.ID+`"}`, 200)
	if len(e.list("")) != 0 || len(e.feed("bob")) != 2 {
		t.Fatal("asked and discarded questions leave the admin but stay in the author's feed")
	}
	act(`{"action":"hasBeenAsked","questionId":"nope"}`, 404)
	act(`{"action":"nope"}`, 400)
	e.post("ask", "alice", `{"question":{"content":"x"},"user":{"name":"N","gender":"?","galaxyRoom":"R"}}`, 400)
}

func TestFullName(t *testing.T) {
	for want, c := range map[string]Claims{
		"Ann Lee": {GivenName: " Ann", FamilyName: "Lee ", Name: "other"},
		"Ann":     {GivenName: "Ann"},
		"A. Lee":  {Name: "A. Lee"},
		"":        {},
	} {
		if got := c.FullName(); got != want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}

func TestEvents(t *testing.T) {
	e, _ := setup(t)
	e.ask("alice", "g", "")
	e.ask("alice", "w", `,"event":"webinar"`)
	if g, w := e.list("galaxy"), e.list("webinar"); len(g) != 1 || len(w) != 1 || w[0].Question.Content != "w" {
		t.Fatal(g, w)
	}
	e.post("questionAction", "op", `{"action":"clearAll","event":"webinar"}`, 200)
	if len(e.list("galaxy")) != 1 || len(e.list("webinar")) != 0 {
		t.Fatal("clearAll must touch only its event")
	}
	e.post("getQuestions", "op", `{"event":"a/#"}`, 400)
}

func TestTranslationFailure(t *testing.T) {
	e, _ := setup(t)
	var calls atomic.Int32
	e.api.translate = func(context.Context, string) (string, error) { calls.Add(1); return "", errors.New("down") }
	e.ask("alice", "one", "")
	eventually(t, "translate call", func() bool { return calls.Load() > 0 })
	if l := e.list(""); len(l) != 1 || l[0].Question.Translation.He != "one" {
		t.Fatal(l)
	}
}

func TestServiceRestart(t *testing.T) {
	e, addr := setup(t)
	kept, gone := e.ask("alice", "kept", ""), e.ask("alice", "gone", "")
	eventually(t, "translations", func() bool {
		l := e.list("")
		return l[0].Question.Translation.He == "HE:kept" && l[1].Question.Translation.He == "HE:gone"
	})
	if err := e.api.store.Remove(func(q Question) bool { return q.ID == gone.ID }); err != nil {
		t.Fatal(err)
	}
	e.api.store.client.Disconnect(100)
	l := openStore(t, addr).List(func(Question) bool { return true })
	if len(l) != 1 || l[0].ID != kept.ID || l[0].Question.Translation.He != "HE:kept" {
		t.Fatal(l)
	}
}

func TestBrokerRestart(t *testing.T) {
	_, addr, stop := startBroker(t, "")
	s := openStore(t, addr)
	if err := s.Add(Question{ID: "1", Event: "galaxy", Timestamp: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	stop()
	eventually(t, "disconnect", func() bool { return !s.Connected() })
	if err := s.Add(Question{ID: "2", Event: "galaxy"}); !errors.Is(err, errUnavailable) {
		t.Fatal("a question must not be accepted without the broker:", err)
	}
	b, _, _ := startBroker(t, addr) // an empty one: it kept nothing on disk
	eventually(t, "questions are published again", func() bool {
		_, ok := b.Topics.Retained.Get("questions/galaxy/1")
		return ok
	})
}

// denyHook refuses to read or to write questions, as EMQX does without permissions in its ACL.
type denyHook struct {
	broker.HookBase
	write bool
}

func (h *denyHook) Provides(b byte) bool {
	return b == broker.OnACLCheck || b == broker.OnConnectAuthenticate
}
func (h *denyHook) OnConnectAuthenticate(*broker.Client, packets.Packet) bool { return true }
func (h *denyHook) OnACLCheck(_ *broker.Client, _ string, write bool) bool    { return write != h.write }

func TestNoPermission(t *testing.T) {
	for _, write := range []bool{false, true} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close()
		b := broker.New(nil)
		b.AddHook(&denyHook{write: write}, nil)
		b.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: addr}))
		if err := b.Serve(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		s := NewStore(mqtt.NewClientOptions().AddBroker("tcp://"+addr).SetClientID("qst"), "questions")
		if err := s.Load(200 * time.Millisecond); err == nil {
			t.Error("the service must not start without permissions, write:", write)
		} else {
			t.Log(err)
		}
		s.client.Disconnect(0)
	}
}

func TestExpire(t *testing.T) {
	_, addr, _ := startBroker(t, "")
	s := openStore(t, addr)
	s.Add(Question{ID: "old", Event: "galaxy", Timestamp: time.Now().Add(-25 * time.Hour).UnixMilli()})
	s.Add(Question{ID: "new", Event: "galaxy", Timestamp: time.Now().UnixMilli()})
	s.Expire(24 * time.Hour)
	if l := s.List(func(Question) bool { return true }); len(l) != 1 || l[0].ID != "new" {
		t.Fatal(l)
	}
}

func TestLive(t *testing.T) {
	e, _ := setup(t)
	e.ask("alice", "one", "")
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	open := func(token string) *http.Response {
		r, _ := http.NewRequest("GET", srv.URL+"/api/live?event=galaxy", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	if c := open("bad").StatusCode; c != 401 {
		t.Fatal("no token:", c)
	}
	in := json.NewDecoder(open(e.token(e.key, e.issuer, "op", time.Hour)).Body)
	next := func() (m struct {
		Questions []Question
		Question  *Question
		Removed   string
	}) {
		t.Helper()
		if err := in.Decode(&m); err != nil {
			t.Fatal(err)
		}
		return
	}
	if m := next(); len(m.Questions) != 1 {
		t.Fatal(m)
	}
	e.ask("alice", "other event", `,"event":"webinar"`)
	two := e.ask("alice", "two", "")
	for {
		m := next()
		if m.Question == nil || m.Question.Event != "galaxy" {
			t.Fatal(m)
		}
		if m.Question.ID == two.ID {
			break
		}
	}
	e.post("questionAction", "op", `{"action":"clearAll"}`, 200)
	for removed := 0; removed < 2; {
		if next().Removed != "" {
			removed++
		}
	}
	e.api.store.CloseSubscribers()
	if err := in.Decode(&struct{}{}); err == nil {
		t.Fatal("the stream must end")
	}

	start := time.Now()
	io.Copy(io.Discard, open(e.token(e.key, e.issuer, "op", 2*time.Second)).Body)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatal("the stream must end with the token", d)
	}
}
