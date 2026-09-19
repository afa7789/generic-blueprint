package llm

import (
	"errors"
	"io"
)

// EventType is the kind of a streaming event.
type EventType string

const (
	// EventToken carries an incremental chunk of assistant text.
	EventToken EventType = "token"
	// EventDone is the last event of a successful stream. It carries the usage.
	EventDone EventType = "done"
	// EventError terminates a failed stream. Text already emitted is not
	// replayed: the consumer owns what it has received so far.
	EventError EventType = "error"
)

// Event is one element of the token/done/error protocol.
type Event struct {
	Type  EventType
	Text  string
	Usage Usage
	Err   error
}

// Stream is an open streaming completion. Recv returns one event per call and
// io.EOF once the stream is exhausted (after a done or error event). A Stream
// must be closed by the caller.
type Stream interface {
	Recv() (Event, error)
	Close() error
}

// ErrStreamClosed is returned by Recv after Close.
var ErrStreamClosed = errors.New("llm: stream closed")

// sliceStream is the in-memory Stream used by fakes and buffered providers.
type sliceStream struct {
	events []Event
	next   int
	closed bool
}

// NewSliceStream builds a Stream from a fixed event slice. It is exported so
// fakes and recorded fixtures can be replayed without a transport.
func NewSliceStream(events ...Event) Stream {
	return &sliceStream{events: events}
}

func (s *sliceStream) Recv() (Event, error) {
	if s.closed {
		return Event{}, ErrStreamClosed
	}
	if s.next >= len(s.events) {
		return Event{}, io.EOF
	}
	ev := s.events[s.next]
	s.next++
	return ev, nil
}

func (s *sliceStream) Close() error {
	s.closed = true
	return nil
}

// Collect drains a Stream into a Response. It returns the accumulated text and
// usage, and the error carried by an EventError. Text received before an error
// is returned alongside the error so the caller never loses emitted output.
func Collect(s Stream) (string, Usage, error) {
	defer func() { _ = s.Close() }()
	var (
		out   string
		usage Usage
	)
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return out, usage, nil
		}
		if err != nil {
			return out, usage, err
		}
		switch ev.Type {
		case EventToken:
			out += ev.Text
		case EventDone:
			usage = ev.Usage
		case EventError:
			if ev.Err == nil {
				ev.Err = errors.New("llm: stream failed")
			}
			return out, usage, ev.Err
		}
	}
}

// Emit is a Stream that pushes its events lazily through a callback, so a
// provider can deliver chunks as they arrive from the wire rather than
// buffering the whole completion. Terminal events (done/error) end the stream:
// the next Recv returns io.EOF. After Close, Recv returns ErrStreamClosed.
type Emit struct {
	next     func() (Event, error)
	closeFn  func() error
	finished bool
	closed   bool
}

// NewEmit builds a Stream from a pull callback.
func NewEmit(next func() (Event, error), closeFn func() error) *Emit {
	return &Emit{next: next, closeFn: closeFn}
}

func (e *Emit) Recv() (Event, error) {
	if e.closed {
		return Event{}, ErrStreamClosed
	}
	if e.finished {
		return Event{}, io.EOF
	}
	ev, err := e.next()
	if err == nil && (ev.Type == EventDone || ev.Type == EventError) {
		e.finished = true
	}
	return ev, err
}

func (e *Emit) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	if e.closeFn != nil {
		return e.closeFn()
	}
	return nil
}
