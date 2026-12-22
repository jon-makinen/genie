package hotkey

import "genie/internal/keycode"

type Kind string

const (
	KindKey      Kind = "key"
	KindMouse    Kind = "mouse"
	KindModifier Kind = "modifier"
)

type Action uint8

const (
	ActionToggle Action = 0
	ActionSubmit Action = 1
)

type Binding struct {
	Action Action
	Kind   Kind
	Code   uint16
	Button int
	Cmd    bool
	Ctrl   bool
	Shift  bool
	Alt    bool
}

type Toggler interface {
	Events() <-chan struct{}
	Submits() <-chan struct{}
	SetBindings(bindings []Binding) error
	SetEnabled(enabled bool)
	EnsureStarted() error
	StartCapture() (<-chan Binding, error)
	CancelCapture()
	Active() bool
	Close()
}

func FormatBindingLabel(b Binding) string {
	return keycode.FormatLabel(string(b.Kind), b.Code, b.Button, b.Cmd, b.Ctrl, b.Shift, b.Alt)
}
