//go:build darwin

// macOS implementation of Injector: copy the text onto NSPasteboard, post a
// synthesized Cmd+V to the focused app, then restore the user's previous
// clipboard contents ~250 ms later.

package inject

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>

// genie_ax_trusted reports whether the current process has Accessibility
// permission. CGEventPost silently no-ops without it, so we check up front
// to surface a real error instead of pasting nothing.
static int genie_ax_trusted(void) {
    return AXIsProcessTrusted() ? 1 : 0;
}

// genie_save_clipboard returns the current clipboard string content (or "").
// Caller must free() the returned char*.
static const char* genie_save_clipboard(void) {
    NSPasteboard* pb = [NSPasteboard generalPasteboard];
    NSString* s = [pb stringForType:NSPasteboardTypeString];
    if (s == nil) {
        return strdup("");
    }
    return strdup([s UTF8String]);
}

// genie_set_clipboard replaces the clipboard contents with the given UTF-8 string.
static void genie_set_clipboard(const char* utf8) {
    NSString* s = [NSString stringWithUTF8String:utf8];
    NSPasteboard* pb = [NSPasteboard generalPasteboard];
    [pb clearContents];
    [pb setString:s forType:NSPasteboardTypeString];
}

static void genie_post_key(CGKeyCode key, CGEventFlags flags) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    CGEventRef down = CGEventCreateKeyboardEvent(src, key, true);
    CGEventSetFlags(down, flags);
    CGEventSetIntegerValueField(down, kCGEventSourceUserData, 0x47454E49);
    CGEventRef up = CGEventCreateKeyboardEvent(src, key, false);
    CGEventSetFlags(up, flags);
    CGEventSetIntegerValueField(up, kCGEventSourceUserData, 0x47454E49);

    CGEventPost(kCGAnnotatedSessionEventTap, down);
    CGEventPost(kCGAnnotatedSessionEventTap, up);

    if (down) CFRelease(down);
    if (up) CFRelease(up);
    if (src) CFRelease(src);
}

static void genie_paste(void) {
    genie_post_key((CGKeyCode)kVK_ANSI_V, kCGEventFlagMaskCommand);
}

static void genie_select_all(void) {
    genie_post_key((CGKeyCode)kVK_ANSI_A, kCGEventFlagMaskCommand);
}

static void genie_backspace(void) {
    genie_post_key((CGKeyCode)kVK_Delete, 0);
}

static void genie_return(void) {
    genie_post_key((CGKeyCode)kVK_Return, 0);
}

static void genie_key_with_flags(uint16_t keyCode, int shift, int cmd) {
    CGEventFlags flags = 0;
    if (shift) flags |= kCGEventFlagMaskShift;
    if (cmd)   flags |= kCGEventFlagMaskCommand;
    genie_post_key((CGKeyCode)keyCode, flags);
}

static void genie_ctrl_key(CGKeyCode key) {
    genie_post_key(key, kCGEventFlagMaskControl);
}

static const char* genie_frontmost_bundle_id(void) {
    NSRunningApplication* app = [[NSWorkspace sharedWorkspace] frontmostApplication];
    NSString* bid = app.bundleIdentifier;
    if (bid == nil) {
        return strdup("");
    }
    return strdup([bid UTF8String]);
}
*/
import "C"

import (
	"errors"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"
)

// ErrNotTrusted is returned when Cmd+V can't be synthesized because the
// process lacks Accessibility permission. Recoverable from the Settings UI
// via the "Reset access" button.
var ErrNotTrusted = errors.New("Accessibility permission missing — Cmd+V can't be synthesized. Open Settings → Permissions → Reset access.")

type macInjector struct {
	mu sync.Mutex
	// gen is bumped on every Type call. The deferred restore goroutine only
	// touches the clipboard if its captured generation still matches — so back-
	// to-back Type calls can't race each other into corrupting the saved value.
	gen          uint64
	savedAt      uint64 // gen at the time `saved` was captured; 0 means unset
	saved        string
	lastBundleID string
	curRunes     int
	prevRunes    int
}

var terminalBundleIDs = map[string]bool{
	"com.mitchellh.ghostty":   true,
	"com.apple.Terminal":      true,
	"com.googlecode.iterm2":   true,
	"net.kovidgoyal.kitty":    true,
	"org.alacritty":           true,
	"com.github.wez.wezterm":  true,
	"co.zeit.hyper":           true,
	"org.tabby":               true,
}

func frontmostBundleID() string {
	c := C.genie_frontmost_bundle_id()
	defer C.free(unsafe.Pointer(c))
	return C.GoString(c)
}

// New returns a macOS clipboard-paste injector.
func New() Injector { return &macInjector{} }

func (m *macInjector) Type(text string) error {
	if text == "" {
		return nil
	}
	if C.genie_ax_trusted() == 0 {
		return ErrNotTrusted
	}
	m.mu.Lock()

	m.gen++
	gen := m.gen

	// Only snapshot the clipboard when there isn't already a pending restore.
	// Otherwise the "previous" clipboard is the user's, not the value we just
	// pasted on a prior call.
	if m.savedAt == 0 {
		prevC := C.genie_save_clipboard()
		m.saved = C.GoString(prevC)
		C.free(unsafe.Pointer(prevC))
		m.savedAt = gen
	}

	cstr := C.CString(text)
	C.genie_set_clipboard(cstr)
	C.free(unsafe.Pointer(cstr))

	bid := frontmostBundleID()
	if bid != m.lastBundleID {
		m.lastBundleID = bid
		m.curRunes = 0
		m.prevRunes = 0
	}
	m.curRunes += utf8.RuneCountInString(text)
	m.mu.Unlock()

	time.Sleep(20 * time.Millisecond)
	C.genie_paste()

	go m.restoreAfter(gen, 250*time.Millisecond)
	return nil
}

func (m *macInjector) NewSession() {
	m.mu.Lock()
	if m.curRunes > 0 {
		m.prevRunes = m.curRunes
		m.curRunes = 0
	}
	m.mu.Unlock()
}

func (m *macInjector) Clear() error {
	if C.genie_ax_trusted() == 0 {
		return ErrNotTrusted
	}

	bid := frontmostBundleID()
	m.mu.Lock()
	runes := 0
	if bid == m.lastBundleID {
		if m.curRunes > 0 {
			runes = m.curRunes
		} else {
			runes = m.prevRunes
		}
	}
	m.curRunes = 0
	m.prevRunes = 0
	m.mu.Unlock()

	if terminalBundleIDs[bid] {
		if runes > 1000 {
			runes = 1000
		}
		if runes > 0 {
			for i := 0; i < runes; i++ {
				C.genie_backspace()
				time.Sleep(1500 * time.Microsecond)
			}
			C.genie_ctrl_key(C.CGKeyCode(C.kVK_ANSI_U))
			return nil
		}
		C.genie_ctrl_key(C.CGKeyCode(C.kVK_ANSI_E))
		time.Sleep(10 * time.Millisecond)
		C.genie_ctrl_key(C.CGKeyCode(C.kVK_ANSI_U))
		return nil
	}

	C.genie_select_all()
	time.Sleep(20 * time.Millisecond)
	C.genie_backspace()
	return nil
}

func (m *macInjector) PressEnter() error {
	return m.PressKey(KeyEnter)
}

func (m *macInjector) PressKey(k Key) error {
	if C.genie_ax_trusted() == 0 {
		return ErrNotTrusted
	}
	switch k {
	case KeyEnter:
		m.mu.Lock()
		m.curRunes = 0
		m.prevRunes = 0
		m.mu.Unlock()
		C.genie_return()
	case KeyEscape:
		C.genie_key_with_flags(C.uint16_t(C.kVK_Escape), 0, 0)
	case KeyTab:
		C.genie_key_with_flags(C.uint16_t(C.kVK_Tab), 0, 0)
	case KeyShiftTab:
		C.genie_key_with_flags(C.uint16_t(C.kVK_Tab), 1, 0)
	case KeyBackspace:
		m.mu.Lock()
		if m.curRunes > 0 {
			m.curRunes--
		}
		m.mu.Unlock()
		C.genie_backspace()
	case KeySpace:
		C.genie_key_with_flags(C.uint16_t(C.kVK_Space), 0, 0)
	case KeyUndo:
		C.genie_key_with_flags(C.uint16_t(C.kVK_ANSI_Z), 0, 1)
	case KeyUp:
		C.genie_key_with_flags(C.uint16_t(C.kVK_UpArrow), 0, 0)
	case KeyDown:
		C.genie_key_with_flags(C.uint16_t(C.kVK_DownArrow), 0, 0)
	case KeyLeft:
		C.genie_key_with_flags(C.uint16_t(C.kVK_LeftArrow), 0, 0)
	case KeyRight:
		C.genie_key_with_flags(C.uint16_t(C.kVK_RightArrow), 0, 0)
	}
	return nil
}

func (m *macInjector) restoreAfter(gen uint64, delay time.Duration) {
	time.Sleep(delay)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.gen != gen {
		// A newer Type took over; let its goroutine handle the restore.
		return
	}
	s := C.CString(m.saved)
	C.genie_set_clipboard(s)
	C.free(unsafe.Pointer(s))
	m.saved = ""
	m.savedAt = 0
}

// Compile-time guarantee.
var _ Injector = (*macInjector)(nil)
