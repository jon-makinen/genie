// Package pipeline wires the recorder -> VAD -> whisper -> magic-word filter
// -> text injector together. It owns the recording lifecycle: Start opens the
// mic, Stop closes it, ToggleRequested flips between the two.
package pipeline

import (
	"errors"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"genie/internal/audio"
	"genie/internal/clean"
	"genie/internal/config"
	"genie/internal/inject"
	"genie/internal/transcribe"
	"genie/internal/vad"
)

// StateListener observes recording transitions for UI/tray glue.
type StateListener func(recording bool)

// ErrorListener observes user-visible errors from the running pipeline (e.g.
// inject failures). Listeners are invoked synchronously, so they must not
// block.
type ErrorListener func(err error)

var ErrRecording = errors.New("already recording")

type Source interface {
	Start() error
	Stop()
	Frames() <-chan audio.Frame
}

// Pipeline is the top-level orchestrator. It is safe to call Toggle/Start/Stop
// from any goroutine.
type Pipeline struct {
	store    *config.Store
	whisper  *transcribe.Whisper
	injector inject.Injector
	recorder *audio.Recorder

	mu        sync.Mutex
	recording bool
	stopping  bool
	stopCh    chan struct{}
	doneCh    chan struct{}

	listenersMu sync.Mutex
	listeners   []StateListener
	errListeners []ErrorListener
}

// New constructs a Pipeline. The whisper model and recorder must already be
// initialised; the recorder is reused across recording sessions.
func New(store *config.Store, whisper *transcribe.Whisper, injector inject.Injector, recorder *audio.Recorder) *Pipeline {
	return &Pipeline{store: store, whisper: whisper, injector: injector, recorder: recorder}
}

// OnState registers a state listener. Listeners are invoked synchronously.
func (p *Pipeline) OnState(fn StateListener) {
	p.listenersMu.Lock()
	defer p.listenersMu.Unlock()
	p.listeners = append(p.listeners, fn)
}

// OnError registers a listener for non-fatal user-visible errors.
func (p *Pipeline) OnError(fn ErrorListener) {
	p.listenersMu.Lock()
	defer p.listenersMu.Unlock()
	p.errListeners = append(p.errListeners, fn)
}

// Recording reports whether the pipeline is currently capturing audio.
func (p *Pipeline) Recording() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.recording
}

// Toggle flips between recording and idle.
func (p *Pipeline) Toggle() {
	if p.Recording() {
		p.Stop()
	} else {
		_ = p.Start()
	}
}

// Start opens the mic and begins transcribing. Idempotent.
func (p *Pipeline) Start() error {
	if err := p.StartFrom(p.recorder, p.injector); err != ErrRecording {
		return err
	}
	return nil
}

// StartFrom takes ownership of src only on success; on error the caller must close it.
func (p *Pipeline) StartFrom(src Source, out inject.Injector) error {
	p.mu.Lock()
	if p.recording {
		p.mu.Unlock()
		return ErrRecording
	}

	if err := src.Start(); err != nil {
		p.mu.Unlock()
		return err
	}
	splitter, err := vad.NewSplitter(360)
	if err != nil {
		src.Stop()
		p.mu.Unlock()
		return err
	}

	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	p.recording = true
	p.stopCh = stopCh
	p.doneCh = doneCh
	p.mu.Unlock()

	out.NewSession()
	p.notify(true)
	go p.run(src, out, splitter, stopCh, doneCh)
	return nil
}

// Stop halts the pipeline and waits for the worker to exit. Safe to call
// multiple times; concurrent callers all wait on the same teardown.
func (p *Pipeline) Stop() {
	p.mu.Lock()
	if !p.recording {
		p.mu.Unlock()
		return
	}
	first := !p.stopping
	p.stopping = true
	stop := p.stopCh
	done := p.doneCh
	p.mu.Unlock()

	if first {
		close(stop)
	}
	<-done
}

func (p *Pipeline) run(src Source, out inject.Injector, splitter *vad.Splitter, stopCh, doneCh chan struct{}) {
	var magicStopped atomic.Bool
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for u := range splitter.Utterances() {
			if magicStopped.Load() {
				continue
			}
			p.handleUtterance(out, u.Samples, &magicStopped)
		}
	}()

	defer func() {
		src.Stop()
		splitter.Close()
		<-workerDone
		if c, ok := out.(io.Closer); ok {
			_ = c.Close()
		}
		p.mu.Lock()
		p.recording = false
		p.stopping = false
		p.mu.Unlock()
		p.notify(false)
		close(doneCh)
	}()

	frames := src.Frames()
	for {
		select {
		case <-stopCh:
			return
		case f, ok := <-frames:
			if !ok {
				return
			}
			splitter.Push(f)
		}
	}
}

func (p *Pipeline) handleUtterance(out inject.Injector, samples []int16, magicStopped *atomic.Bool) {
	text, err := p.whisper.Transcribe(audio.Int16ToFloat32(samples))
	if err != nil {
		log.Printf("whisper transcribe: %v", err)
		return
	}
	text = clean.StripMarkers(text)
	text = clean.CollapseRepetition(text)
	if text == "" {
		return
	}

	cfg := p.store.Get()
	prefix, magicHit := splitOnMagic(text, cfg.MagicWord)
	if cfg.CleanFillers {
		prefix = clean.CleanFillers(prefix)
	}
	if prefix != "" {
		if matchesClearCommand(prefix, cfg.ClearWord) {
			if err := out.Clear(); err != nil {
				log.Printf("clear: %v", err)
				p.notifyErr(err)
			}
		} else if cfg.VoiceKeys && p.tryVoiceKey(out, prefix) {
		} else {
			if cfg.CodingMode {
				prefix = clean.ApplyCodingSymbols(prefix)
			}
			if prefix != "" {
				if err := out.Type(prefix + " "); err != nil {
					log.Printf("inject: %v", err)
					p.notifyErr(err)
				}
			}
		}
	}
	if magicHit {
		magicStopped.Store(true)
		go p.Stop()
	}
}

func (p *Pipeline) notify(recording bool) {
	p.listenersMu.Lock()
	listeners := append([]StateListener(nil), p.listeners...)
	p.listenersMu.Unlock()
	for _, fn := range listeners {
		fn(recording)
	}
}

func (p *Pipeline) notifyErr(err error) {
	p.listenersMu.Lock()
	listeners := append([]ErrorListener(nil), p.errListeners...)
	p.listenersMu.Unlock()
	for _, fn := range listeners {
		fn(err)
	}
}

// splitOnMagic returns the prefix to inject and whether the magic word was hit.
// Comparison is case-insensitive on word boundaries.
func splitOnMagic(text, magic string) (string, bool) {
	if magic == "" {
		return text, false
	}
	lowered := strings.ToLower(text)
	target := strings.ToLower(magic)
	idx := indexWord(lowered, target)
	if idx < 0 {
		return text, false
	}
	return strings.TrimSpace(text[:idx]), true
}

// indexWord finds target as a whole word (separated by non-letter chars) in
// hay. -1 if not present.
func indexWord(hay, target string) int {
	if target == "" {
		return -1
	}
	start := 0
	for {
		i := strings.Index(hay[start:], target)
		if i < 0 {
			return -1
		}
		i += start
		left := i == 0 || !isWordChar(rune(hay[i-1]))
		end := i + len(target)
		right := end == len(hay) || !isWordChar(rune(hay[end]))
		if left && right {
			return i
		}
		start = i + 1
	}
}

func (p *Pipeline) tryVoiceKey(out inject.Injector, text string) bool {
	key, ok := matchVoiceKey(text)
	if !ok {
		return false
	}
	if err := out.PressKey(key); err != nil {
		log.Printf("press key: %v", err)
		p.notifyErr(err)
	}
	return true
}

func matchesClearCommand(text, clearWord string) bool {
	base := normalizeCommand(clearWord)
	if base == "" {
		return false
	}
	cmd := normalizeCommand(text)
	if cmd == "" {
		return false
	}
	if cmd == base ||
		cmd == base+" it" ||
		cmd == base+" all" ||
		cmd == base+" that" ||
		cmd == base+" this" ||
		cmd == base+" everything" {
		return true
	}
	if base == "delete" {
		switch cmd {
		case "clear it", "clear all", "clear input", "clear that", "clear everything", "scratch that", "erase it", "erase all":
			return true
		}
	}
	return false
}

var voiceKeyCommands = map[string]inject.Key{
	"esc":          inject.KeyEscape,
	"e s c":        inject.KeyEscape,
	"escape":       inject.KeyEscape,
	"press esc":    inject.KeyEscape,
	"press escape": inject.KeyEscape,
	"hit escape":   inject.KeyEscape,

	"enter":       inject.KeyEnter,
	"return":      inject.KeyEnter,
	"send":        inject.KeyEnter,
	"send it":     inject.KeyEnter,
	"submit":      inject.KeyEnter,
	"press enter": inject.KeyEnter,
	"hit enter":   inject.KeyEnter,

	"tab":       inject.KeyTab,
	"press tab": inject.KeyTab,
	"hit tab":   inject.KeyTab,
	"shift tab": inject.KeyShiftTab,
	"back tab":  inject.KeyShiftTab,

	"backspace":   inject.KeyBackspace,
	"back space":  inject.KeyBackspace,
	"spacebar":    inject.KeySpace,
	"space bar":   inject.KeySpace,
	"press space": inject.KeySpace,

	"undo":      inject.KeyUndo,
	"undo that": inject.KeyUndo,

	"arrow up":    inject.KeyUp,
	"up arrow":    inject.KeyUp,
	"arrow down":  inject.KeyDown,
	"down arrow":  inject.KeyDown,
	"arrow left":  inject.KeyLeft,
	"left arrow":  inject.KeyLeft,
	"arrow right": inject.KeyRight,
	"right arrow": inject.KeyRight,
}

func matchVoiceKey(text string) (inject.Key, bool) {
	k, ok := voiceKeyCommands[normalizeCommand(text)]
	return k, ok
}

func normalizeCommand(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) {
			return ' '
		}
		return unicode.ToLower(r)
	}, s)
	return strings.Join(strings.Fields(cleaned), " ")
}

func isWordChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
