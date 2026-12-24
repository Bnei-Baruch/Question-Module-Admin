package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	feedPeriod = 4 * time.Hour
	maxBody    = 256 << 10
	heartbeat  = 10 * time.Second
)

type API struct {
	store     *Store
	auth      *Auth
	translate func(ctx context.Context, text string) (string, error)
	events    []string // the first one is used when a client does not send the event
	staticDir string
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"msg": msg})
}

func writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeError(w, http.StatusServiceUnavailable, err.Error())
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body")
		return false
	}
	return true
}

// event checks the event name. It is part of the topic, so only configured names are allowed.
func (a *API) event(w http.ResponseWriter, name string) (string, bool) {
	if name == "" {
		return a.events[0], true
	}
	if !slices.Contains(a.events, name) {
		writeError(w, http.StatusBadRequest, "unknown event")
		return "", false
	}
	return name, true
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/ask", a.auth.User(a.ask))
	mux.HandleFunc("POST /api/feed", a.auth.User(a.feed))
	mux.HandleFunc("POST /api/getQuestions", a.auth.Operator(a.getQuestions))
	mux.HandleFunc("POST /api/questionAction", a.auth.Operator(a.questionAction))
	mux.HandleFunc("GET /api/config", a.auth.Operator(a.config))
	mux.HandleFunc("GET /api/live", a.auth.Operator(a.live))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.HandleFunc("GET /health_check", func(w http.ResponseWriter, _ *http.Request) {
		if !a.store.Connected() {
			writeError(w, http.StatusServiceUnavailable, errUnavailable.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/", a.static)
	return cors(mux)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Max-Age", "3600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// static serves the admin. Unknown paths get index.html: they are routes of the page.
func (a *API) static(w http.ResponseWriter, r *http.Request) {
	path := filepath.Join(a.staticDir, filepath.Clean("/"+r.URL.Path))
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		w.Header().Set("Cache-Control", "no-cache")
		path = filepath.Join(a.staticDir, "index.html")
	}
	http.ServeFile(w, r, path)
}

func (a *API) config(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"events": a.events})
}

func (a *API) ask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Event    string `json:"event"`
		AskForMe *bool  `json:"askForMe"`
		Question struct {
			Content string `json:"content"`
		} `json:"question"`
		User Author `json:"user"`
	}
	if !readBody(w, r, &body) {
		return
	}
	event, ok := a.event(w, body.Event)
	if !ok {
		return
	}
	// Who asks is known from the token, what the client sends is ignored.
	body.User.SerialUserID, body.User.Name = claimsOf(r).Sub, claimsOf(r).FullName()
	for _, check := range []struct {
		bad bool
		msg string
	}{
		{body.Question.Content == "", "question content was not found"},
		{body.User.Name == "", "user name was not found in the token"},
		{body.User.Gender == "", "user gender was not found"},
		{body.User.Gender != "male" && body.User.Gender != "female", `wrong user gender enum should be "male" or "female"`},
		{body.User.GalaxyRoom == "", "user galaxy room was not found"},
	} {
		if check.bad {
			writeError(w, http.StatusBadRequest, check.msg)
			return
		}
	}

	q := Question{
		ID:        newID(),
		Event:     event,
		Timestamp: time.Now().UnixMilli(),
		AskForMe:  body.AskForMe == nil || *body.AskForMe,
		// Until it is translated, operators see the original text.
		Question:               Content{Content: body.Question.Content, Translation: Translation{He: body.Question.Content}},
		User:                   body.User,
		BroadcastOrderingIndex: -1,
	}

	if err := a.store.Add(q); err != nil {
		writeStoreError(w, err)
		return
	}
	go a.translateQuestion(q)
	writeJSON(w, http.StatusOK, q)
}

// translateQuestion runs after the question is saved, so a failed translation cannot lose it.
func (a *API) translateQuestion(q Question) {
	var text string
	var err error
	for attempt := range 3 {
		time.Sleep(time.Duration(attempt) * 2 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		text, err = a.translate(ctx, q.Question.Content)
		cancel()
		if err == nil {
			break
		}
		slog.Error("translate", "id", q.ID, "attempt", attempt+1, "err", err)
	}
	if err != nil {
		return
	}
	err = a.store.Update(q.ID, func(cur *Question) {
		if cur.Question.Translation.He == q.Question.Content { // not edited by an operator yet
			cur.Question.Translation.He = text
		}
	})
	if err != nil {
		slog.Error("save translation", "id", q.ID, "err", err)
	}
}

// feed: the user's own questions and the approved questions of others, newest first.
func (a *API) feed(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Event string `json:"event"`
	}
	if !readBody(w, r, &body) {
		return
	}
	event, ok := a.event(w, body.Event)
	if !ok {
		return
	}
	user := claimsOf(r).Sub
	from := time.Now().Add(-feedPeriod).UnixMilli()
	feed := a.store.List(func(q Question) bool {
		return q.Event == event && q.Timestamp > from &&
			(q.User.SerialUserID == user || q.ApprovedForBroadcast && !q.Discard)
	})
	slices.Reverse(feed)
	writeJSON(w, http.StatusOK, map[string]any{"feed": feed})
}

func (a *API) getQuestions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Event string `json:"event"`
	}
	if !readBody(w, r, &body) {
		return
	}
	event, ok := a.event(w, body.Event)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, a.store.List(openIn(event)))
}

// openIn matches the questions of the event that operators still have to deal with.
func openIn(event string) func(Question) bool {
	return func(q Question) bool {
		return q.Event == event && !q.Clear && !q.HasBeenAsked && !q.Discard
	}
}

// live streams JSON lines to the admin: {"questions": [...]} first, then every Change.
// Empty lines are sent to notice a broken connection.
func (a *API) live(w http.ResponseWriter, r *http.Request) {
	event, ok := a.event(w, r.URL.Query().Get("event"))
	if !ok {
		return
	}
	questions, changes := a.store.Subscribe(event, openIn(event))
	defer a.store.Unsubscribe(changes)

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no") // nginx must not hold the stream
	out, enc := http.NewResponseController(w), json.NewEncoder(w)
	send := func(write func() error) bool {
		out.SetWriteDeadline(time.Now().Add(heartbeat))
		return write() == nil && out.Flush() == nil
	}
	if !send(func() error { return enc.Encode(map[string]any{"questions": questions}) }) {
		return
	}

	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	// The page comes back with a renewed token.
	expired := time.NewTimer(time.Until(time.Unix(claimsOf(r).Exp, 0)))
	defer expired.Stop()
	for {
		sent := true
		select {
		case <-r.Context().Done():
			return
		case <-expired.C:
			return
		case <-beat.C:
			sent = send(func() error { _, err := w.Write([]byte("\n")); return err })
		case c, open := <-changes:
			if !open {
				return
			}
			sent = send(func() error { return enc.Encode(c) })
		}
		if !sent {
			return
		}
	}
}

func (a *API) questionAction(w http.ResponseWriter, r *http.Request) {
	type ref struct {
		QuestionID string `json:"questionId"`
	}
	var body struct {
		Action     string `json:"action"`
		Event      string `json:"event"`
		QuestionID string `json:"questionId"`
		Index      int64  `json:"index"`
		Text       string `json:"text"`
		Source     ref    `json:"source"`
		Target     ref    `json:"target"`
	}
	if !readBody(w, r, &body) {
		return
	}

	update := func(change func(*Question)) error { return a.store.Update(body.QuestionID, change) }
	var err error
	switch body.Action {
	case "markQuestionAsRead":
		err = update(func(q *Question) { q.HasBeenRead = true })
	case "discardQuestion":
		err = update(func(q *Question) { q.Discard = true })
	case "approvedForBroadcast":
		if body.Index <= 0 {
			body.Index = time.Now().UnixMilli()
		}
		err = update(func(q *Question) { q.ApprovedForBroadcast, q.BroadcastOrderingIndex = true, body.Index })
	case "disapprovedForBroadcast":
		err = update(func(q *Question) { q.ApprovedForBroadcast, q.BroadcastOrderingIndex = false, -1 })
	case "hasBeenAsked":
		err = update(func(q *Question) { q.HasBeenAsked = true })
	case "editTranslation":
		err = update(func(q *Question) { q.Question.Translation.He = body.Text })
	case "broadcastOrder":
		err = a.store.Swap(body.Source.QuestionID, body.Target.QuestionID)
	case "clearAll":
		event, ok := a.event(w, body.Event)
		if !ok {
			return
		}
		err = a.store.Remove(func(q Question) bool { return q.Event == event })
	default:
		writeError(w, http.StatusBadRequest, "unknown action")
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	slog.Info("action", "action", body.Action, "id", body.QuestionID, "by", claimsOf(r).Sub)
	writeJSON(w, http.StatusOK, struct{}{})
}
