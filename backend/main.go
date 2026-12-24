package main

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func env(name, def string) string { return cmp.Or(strings.TrimSpace(os.Getenv(name)), def) }

func envList(name, def string) []string {
	var list []string
	for _, s := range strings.Split(env(name, def), ",") {
		if s = strings.TrimSpace(s); s != "" {
			list = append(list, s)
		}
	}
	return list
}

func main() {
	events := envList("EVENTS", "galaxy,webinar")
	for _, e := range events {
		if strings.ContainsAny(e, "/+#") {
			slog.Error("bad event name", "event", e)
			os.Exit(1)
		}
	}
	prefix := env("TOPIC_PREFIX", "questions")

	store := NewStore(mqtt.NewClientOptions().
		AddBroker(env("MQTT_URL", "tcp://localhost:1883")).
		SetClientID(env("MQTT_CLIENT_ID", "qst")).
		SetUsername(env("MQTT_USER", "")).
		SetPassword(env("MQTT_PASSWORD", "")), prefix)
	if err := store.Load(1500 * time.Millisecond); err != nil {
		slog.Error("mqtt connect", "err", err)
		os.Exit(1)
	}
	go func() {
		for {
			store.Expire(24 * time.Hour)
			time.Sleep(10 * time.Minute)
		}
	}()

	api := &API{
		store:     store,
		auth:      NewAuth(envList("OIDC_ISSUERS", "https://accounts.kab.info/auth/realms/main"), envList("USER_ROLES", "gxy_user"), envList("ADMIN_ROLES", "")),
		translate: googleTranslate(env("TRANSLATE_URL", googleTranslateURL), env("GOOGLE_TRANSLATE_API_KEY", "")),
		events:    events,
		staticDir: env("STATIC_DIR", "dist"),
	}
	server := &http.Server{Addr: ":" + env("PORT", "2200"), Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second}
	server.RegisterOnShutdown(store.CloseSubscribers)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		slog.Info("stopping")
		timeout, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()

	slog.Info("listening", "addr", server.Addr, "events", events)
	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		slog.Error("http", "err", err)
		os.Exit(1)
	}
	store.client.Disconnect(500)
}
