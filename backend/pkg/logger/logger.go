package logger

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
)

type Logger struct {
	repo   domain.AppLogRepository
	source string
}

func New(repo domain.AppLogRepository, source string) *Logger {
	return &Logger{repo: repo, source: source}
}

func (l *Logger) Info(ctx context.Context, msg string, meta ...map[string]interface{}) {
	l.write(ctx, "info", msg, meta)
}

func (l *Logger) Warn(ctx context.Context, msg string, meta ...map[string]interface{}) {
	l.write(ctx, "warn", msg, meta)
}

func (l *Logger) Error(ctx context.Context, msg string, meta ...map[string]interface{}) {
	l.write(ctx, "error", msg, meta)
}

// firstMeta returns the single optional metadata map passed to Info/Warn/Error
// (nil when absent).
func firstMeta(meta []map[string]interface{}) map[string]interface{} {
	if len(meta) > 0 {
		return meta[0]
	}
	return nil
}

func (l *Logger) write(ctx context.Context, level, msg string, meta []map[string]interface{}) {
	// Redaction happens here, once, so no caller can leak a credential and no
	// log sink (stdout or the database) ever sees one.
	msg = Redact(msg)
	requestID := RequestIDFrom(ctx)

	// Always write to stdout
	if requestID != "" {
		log.Printf("[%s] [%s] %s request_id=%s", level, l.source, msg, requestID)
	} else {
		log.Printf("[%s] [%s] %s", level, l.source, msg)
	}

	// Write to DB if repo available
	if l.repo == nil {
		return
	}

	fields := map[string]interface{}{}
	for k, v := range firstMeta(meta) {
		if s, ok := v.(string); ok {
			v = Redact(s)
		}
		fields[k] = v
	}
	if requestID != "" {
		fields["request_id"] = requestID
	}

	var metadata json.RawMessage
	if len(fields) > 0 {
		encoded, err := json.Marshal(fields)
		if err == nil {
			metadata = json.RawMessage(Redact(string(encoded)))
		}
	}

	src := l.source
	entry := &domain.AppLog{
		Level:     level,
		Message:   msg,
		Source:    &src,
		Metadata:  metadata,
		CreatedAt: time.Now(),
	}

	// Non-blocking DB write
	go func() {
		_ = l.repo.Create(context.Background(), entry)
	}()
}
