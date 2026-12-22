//go:build darwin

package hotkey

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation

#include <stdint.h>

typedef struct {
	uint8_t  action;
	uint8_t  kind;
	uint16_t code;
	int32_t  button;
	uint8_t  mods;
} genie_binding_t;

int  genie_hotkey_start(void);
void genie_hotkey_stop(void);
int  genie_hotkey_active(void);
void genie_hotkey_set_enabled(int enabled);
void genie_hotkey_set_bindings(const genie_binding_t *bindings, int count);
void genie_hotkey_start_capture(uint64_t gen);
void genie_hotkey_cancel_capture(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

const (
	maxBindings = 64

	cKindKey      = 1
	cKindMouse    = 2
	cKindModifier = 3

	cModCmd   = 1 << 0
	cModCtrl  = 1 << 1
	cModShift = 1 << 2
	cModAlt   = 1 << 3
)

var (
	ErrPermissionDenied = errors.New("Accessibility permission missing — global triggers require Accessibility access. Open Settings → Permissions → Grant.")
	ErrClosed           = errors.New("hotkey toggler is closed")
)

type macHotkey struct {
	tapMu  sync.Mutex
	closed bool

	capMu  sync.Mutex
	capGen uint64
	capCh  chan Binding

	events  chan struct{}
	submits chan struct{}
}

var activeInstance atomic.Pointer[macHotkey]

func New(initial []Binding) Toggler {
	m := &macHotkey{
		events:  make(chan struct{}, 8),
		submits: make(chan struct{}, 8),
	}
	activeInstance.Store(m)
	m.SetEnabled(true)
	_ = m.SetBindings(initial)
	_ = m.EnsureStarted()
	return m
}

func (m *macHotkey) Events() <-chan struct{} {
	return m.events
}

func (m *macHotkey) Submits() <-chan struct{} {
	return m.submits
}

func (m *macHotkey) SetBindings(bindings []Binding) error {
	if len(bindings) > maxBindings {
		return fmt.Errorf("too many bindings: %d (max %d)", len(bindings), maxBindings)
	}
	if len(bindings) == 0 {
		C.genie_hotkey_set_bindings(nil, 0)
		return nil
	}

	raw := make([]C.genie_binding_t, len(bindings))
	for i, b := range bindings {
		kind := b.Kind
		if kind == "" {
			kind = KindKey
		}
		var cKind C.uint8_t
		switch kind {
		case KindKey:
			cKind = cKindKey
		case KindMouse:
			cKind = cKindMouse
		case KindModifier:
			cKind = cKindModifier
		default:
			return fmt.Errorf("unknown binding kind: %q", b.Kind)
		}

		var mods C.uint8_t
		if b.Cmd {
			mods |= cModCmd
		}
		if b.Ctrl {
			mods |= cModCtrl
		}
		if b.Shift {
			mods |= cModShift
		}
		if b.Alt {
			mods |= cModAlt
		}

		raw[i] = C.genie_binding_t{
			action: C.uint8_t(b.Action),
			kind:   cKind,
			code:   C.uint16_t(b.Code),
			button: C.int32_t(b.Button),
			mods:   mods,
		}
	}
	C.genie_hotkey_set_bindings(&raw[0], C.int(len(raw)))
	return nil
}

func (m *macHotkey) SetEnabled(enabled bool) {
	if enabled {
		C.genie_hotkey_set_enabled(1)
	} else {
		C.genie_hotkey_set_enabled(0)
	}
}

func (m *macHotkey) EnsureStarted() error {
	m.tapMu.Lock()
	defer m.tapMu.Unlock()

	if m.closed {
		return ErrClosed
	}
	if C.genie_hotkey_active() != 0 {
		return nil
	}
	if C.genie_hotkey_start() == 0 {
		return ErrPermissionDenied
	}
	return nil
}

func (m *macHotkey) Active() bool {
	m.tapMu.Lock()
	defer m.tapMu.Unlock()
	if m.closed {
		return false
	}
	return C.genie_hotkey_active() != 0
}

func (m *macHotkey) StartCapture() (<-chan Binding, error) {
	if err := m.EnsureStarted(); err != nil {
		return nil, err
	}

	m.capMu.Lock()
	defer m.capMu.Unlock()

	if m.capCh != nil {
		close(m.capCh)
		m.capCh = nil
	}
	m.capGen++
	ch := make(chan Binding, 1)
	m.capCh = ch
	C.genie_hotkey_start_capture(C.uint64_t(m.capGen))
	return ch, nil
}

func (m *macHotkey) CancelCapture() {
	m.capMu.Lock()
	defer m.capMu.Unlock()

	C.genie_hotkey_cancel_capture()
	if m.capCh != nil {
		close(m.capCh)
		m.capCh = nil
	}
}

func (m *macHotkey) Close() {
	m.tapMu.Lock()
	m.closed = true
	C.genie_hotkey_stop()
	m.tapMu.Unlock()

	m.CancelCapture()
	activeInstance.CompareAndSwap(m, nil)
}

//export genieHotkeyTriggered
func genieHotkeyTriggered(action C.uint8_t) {
	m := activeInstance.Load()
	if m == nil {
		return
	}
	ch := m.events
	if Action(action) == ActionSubmit {
		ch = m.submits
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

//export genieHotkeyCaptured
func genieHotkeyCaptured(gen C.uint64_t, kind C.uint8_t, code C.uint16_t, button C.int32_t, mods C.uint8_t) {
	m := activeInstance.Load()
	if m == nil {
		return
	}

	var b Binding
	switch kind {
	case cKindKey:
		b.Kind = KindKey
		b.Code = uint16(code)
	case cKindMouse:
		b.Kind = KindMouse
		b.Button = int(button)
	case cKindModifier:
		b.Kind = KindModifier
		b.Code = uint16(code)
	default:
		return
	}
	b.Cmd = (mods & cModCmd) != 0
	b.Ctrl = (mods & cModCtrl) != 0
	b.Shift = (mods & cModShift) != 0
	b.Alt = (mods & cModAlt) != 0

	m.capMu.Lock()
	if m.capCh != nil && m.capGen == uint64(gen) {
		m.capCh <- b
		close(m.capCh)
		m.capCh = nil
	}
	m.capMu.Unlock()
}

//export genieHotkeyCaptureCancelled
func genieHotkeyCaptureCancelled(gen C.uint64_t) {
	m := activeInstance.Load()
	if m == nil {
		return
	}

	m.capMu.Lock()
	if m.capCh != nil && m.capGen == uint64(gen) {
		close(m.capCh)
		m.capCh = nil
	}
	m.capMu.Unlock()
}

var _ Toggler = (*macHotkey)(nil)
