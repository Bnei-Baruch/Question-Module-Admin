package main

import (
	"crypto/rand"
	"encoding/hex"
)

// Question keeps the JSON shape the clients already get from the old service.
type Question struct {
	ID                     string  `json:"_id"`
	Event                  string  `json:"event"`
	Timestamp              int64   `json:"timestamp"` // ms
	AskForMe               bool    `json:"askForMe"`
	Question               Content `json:"question"`
	User                   Author  `json:"user"`
	ApprovedForBroadcast   bool    `json:"approvedForBroadcast"`
	BroadcastOrderingIndex int64   `json:"broadcastOrderingIndex"`
	Clear                  bool    `json:"clear"`
	HasBeenAsked           bool    `json:"hasBeenAsked"`
	Discard                bool    `json:"discard"`
	HasBeenRead            bool    `json:"hasBeenRead"`
}

type Content struct {
	Content     string      `json:"content"`
	Translation Translation `json:"translation"`
}

type Translation struct {
	He string `json:"he"`
}

type Author struct {
	Name         string `json:"name"`
	Gender       string `json:"gender"`
	GalaxyRoom   string `json:"galaxyRoom"`
	SerialUserID string `json:"serialUserId"`
}

func newID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}
