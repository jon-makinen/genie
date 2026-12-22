package inject

import (
	"encoding/json"
	"io"
)

var remoteKeys = map[Key]string{
	KeyEnter:     "enter",
	KeyEscape:    "esc",
	KeyTab:       "tab",
	KeyShiftTab:  "shift-tab",
	KeyBackspace: "backspace",
	KeyUp:        "up",
	KeyDown:      "down",
	KeyLeft:      "left",
	KeyRight:     "right",
}

type remoteEvent struct {
	Text string `json:"text,omitempty"`
	Key  string `json:"key,omitempty"`
}

// Remote writes one JSON event per line instead of typing on this Mac.
type Remote struct {
	conn io.WriteCloser
}

func NewRemote(conn io.WriteCloser) *Remote { return &Remote{conn: conn} }

func (r *Remote) send(e remoteEvent) error { return json.NewEncoder(r.conn).Encode(e) }

func (r *Remote) Type(text string) error { return r.send(remoteEvent{Text: text}) }

func (r *Remote) Clear() error { return r.send(remoteEvent{Key: "clear"}) }

func (r *Remote) PressEnter() error { return r.PressKey(KeyEnter) }

func (r *Remote) PressKey(k Key) error {
	if k == KeySpace {
		return r.Type(" ")
	}
	if name, ok := remoteKeys[k]; ok {
		return r.send(remoteEvent{Key: name})
	}
	return nil
}

func (r *Remote) NewSession() {}

func (r *Remote) Close() error { return r.conn.Close() }
