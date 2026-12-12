// Package wssteer tracks a steering submission at a WebSocket lease boundary.
// The socket pump, its SSE adapter and the downstream consumer advance their
// own copies in order: either side can be several buffered frames ahead.
package wssteer

import (
	"errors"
	"strings"

	"github.com/tidwall/gjson"
)

// A Lease is protected by its owner's lock. Only one submission is outstanding
// at a time. The parent finishing is not the end of an accepted submission.
type Lease struct {
	Parent   string
	ID       string
	Terminal bool
}

type Step uint8

const (
	Pass      Step = iota
	Hold           // keep reading, including past the parent terminal
	Successor      // response.created commits the queued input
	End            // failed after the parent's terminal
)

var errSequence = errors.New("unexpected WebSocket steering event sequence")

func (l *Lease) Advance(kind string, frame []byte) (Step, error) {
	if l.Parent == "" {
		if strings.HasPrefix(kind, "response.steer.") {
			return Pass, errSequence
		}
		return Pass, nil
	}
	switch kind {
	case "response.steer.accepted", "response.steer.failed":
		steer := gjson.GetBytes(frame, "steer")
		id := steer.Get("id")
		if parent := steer.Get("previous_response_id"); parent.Type != gjson.String || parent.String() != l.Parent || (l.ID != "" && id.String() != l.ID) {
			return Pass, errSequence
		}
		if kind == "response.steer.accepted" {
			if l.ID != "" || id.Type != gjson.String || id.String() == "" || len(id.String()) > 1024 {
				return Pass, errSequence
			}
			l.ID = id.String()
			return Hold, nil
		}
		ended := l.Terminal
		*l = Lease{}
		if ended {
			return End, nil
		}
	case "response.completed", "response.incomplete", "response.done":
		if l.Terminal || gjson.GetBytes(frame, "response.id").String() != l.Parent {
			return Pass, errSequence
		}
		l.Terminal = true
		return Hold, nil
	case "response.created":
		id := gjson.GetBytes(frame, "response.id")
		parent := gjson.GetBytes(frame, "response.previous_response_id")
		if !l.Terminal || l.ID == "" || id.Type != gjson.String || id.String() == "" || len(id.String()) > 1024 || id.String() == l.Parent || (parent.String() != "" && parent.String() != l.Parent) {
			return Pass, errSequence
		}
		*l = Lease{}
		return Successor, nil
	case "response.failed", "error":
		// A generation failure may leave control messages in flight. The
		// transport must retire the socket instead of pooling it again.
		return Pass, errSequence
	default:
		if strings.HasPrefix(kind, "response.steer.") || (l.Terminal && strings.HasPrefix(kind, "response.") && kind != "response.metadata") {
			return Pass, errSequence
		}
	}
	return Pass, nil
}
