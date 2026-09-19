// Command telegram-emulator serves the subset of the Telegram Bot API that
// Blueprint uses, so dev and e2e runs never talk to api.telegram.org.
//
// Point the app at it with TELEGRAM_API_URL=http://localhost:8899 (see
// docker-compose.yml and scripts/dev_stack.sh). Captured messages are kept in
// memory and can be inspected at GET /_messages.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	botID       = int64(100000001)
	botUsername = "blueprint_dev_bot"
	maxUpdates  = 1000
)

type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type telegramUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

type telegramMessage struct {
	MessageID int64        `json:"message_id"`
	Date      int64        `json:"date"`
	Chat      chat         `json:"chat"`
	From      telegramUser `json:"from"`
	Text      string       `json:"text"`
}

type telegramUpdate struct {
	UpdateID int64            `json:"update_id"`
	Message  *telegramMessage `json:"message,omitempty"`
}

type emulator struct {
	mu      sync.Mutex
	nextID  int64
	updates []telegramUpdate
}

func newEmulator() *emulator {
	return &emulator{nextID: 1}
}

// send records an outgoing message and returns it with Telegram's shape.
func (e *emulator) send(chatID int64, text string) telegramMessage {
	e.mu.Lock()
	defer e.mu.Unlock()

	msg := telegramMessage{
		MessageID: e.nextID,
		Date:      time.Now().Unix(),
		Chat:      chat{ID: chatID, Type: "private"},
		From:      telegramUser{ID: botID, IsBot: true, FirstName: "Blueprint Dev Bot", Username: botUsername},
		Text:      text,
	}
	e.nextID++
	e.updates = append(e.updates, telegramUpdate{UpdateID: msg.MessageID, Message: &msg})
	if len(e.updates) > maxUpdates {
		e.updates = e.updates[len(e.updates)-maxUpdates:]
	}

	log.Printf("sendMessage chat_id=%d text=%q", chatID, text)
	return msg
}

func (e *emulator) messages() []telegramUpdate {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]telegramUpdate(nil), e.updates...)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func ok(w http.ResponseWriter, result any) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

func fail(w http.ResponseWriter, status int, description string) {
	writeJSON(w, status, map[string]any{"ok": false, "description": description})
}

// botMethod splits "/bot<token>/<method>" into its parts.
func botMethod(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "bot") || parts[0] == "bot" {
		return "", false
	}
	return parts[1], true
}

// chatIDParam accepts the numeric and textual chat_id forms Telegram allows.
// Non-numeric ids (e.g. "@channel") map to a stable negative id.
func chatIDParam(raw string) int64 {
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return id
	}
	var hash uint64
	for _, b := range []byte(raw) {
		hash = hash*31 + uint64(b)
	}
	return -int64(hash % 1_000_000_000)
}

// params merges query, form and JSON bodies: Telegram clients send any of them.
func params(r *http.Request) (map[string]string, error) {
	out := map[string]string{}
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	for key, values := range r.Form {
		if len(values) > 0 {
			out[key] = values[0]
		}
	}

	contentType := r.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		return out, nil
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("invalid JSON body: %w", err)
	}
	for key, value := range body {
		switch typed := value.(type) {
		case string:
			out[key] = typed
		case float64:
			out[key] = strconv.FormatInt(int64(typed), 10)
		}
	}
	return out, nil
}

func (e *emulator) handler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		ok(w, true)
		return
	case "/_messages":
		updates := e.messages()
		writeJSON(w, http.StatusOK, map[string]any{"count": len(updates), "messages": updates})
		return
	}

	method, isBotPath := botMethod(r.URL.Path)
	if !isBotPath {
		fail(w, http.StatusNotFound, "Not Found")
		return
	}

	switch method {
	case "getMe":
		ok(w, telegramUser{ID: botID, IsBot: true, FirstName: "Blueprint Dev Bot", Username: botUsername})
	case "sendMessage":
		p, err := params(r)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		chatID, text := p["chat_id"], p["text"]
		if chatID == "" || text == "" {
			fail(w, http.StatusBadRequest, "chat_id and text are required")
			return
		}
		ok(w, e.send(chatIDParam(chatID), text))
	case "getUpdates":
		// ponytail: no long polling; add the timeout wait when a bot consumer
		// that relies on it lands in the repo.
		offset := int64(0)
		if raw := r.URL.Query().Get("offset"); raw != "" {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
				offset = parsed
			}
		}
		pending := make([]telegramUpdate, 0, len(e.updates))
		for _, update := range e.messages() {
			if update.UpdateID >= offset {
				pending = append(pending, update)
			}
		}
		ok(w, pending)
	case "setWebhook", "deleteWebhook":
		ok(w, true)
	default:
		fail(w, http.StatusNotFound, fmt.Sprintf("method %q is not implemented", method))
	}
}

func main() {
	addr := flag.String("addr", "", "listen address (default :$PORT or :8899)")
	flag.Parse()

	if *addr == "" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8899"
		}
		*addr = ":" + port
	}

	emulator := newEmulator()
	mux := http.NewServeMux()
	mux.HandleFunc("/", emulator.handler)

	log.Printf("telegram emulator listening on %s (messages: /_messages)", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatalf("telegram emulator: %v", err)
	}
}
