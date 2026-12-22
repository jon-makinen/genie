// Package transcribe wraps whisper.cpp via cgo with a simple
// "transcribe this chunk of float32 PCM" API, plus model loading.
package transcribe

/*
#cgo LDFLAGS: -lwhisper -lggml -lggml-base -lggml-cpu -lm -lstdc++
#cgo linux LDFLAGS: -fopenmp
#cgo darwin LDFLAGS: -lggml-metal -lggml-blas
#cgo darwin LDFLAGS: -framework Accelerate -framework Metal -framework Foundation -framework CoreGraphics
#include <whisper.h>
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

// Whisper holds a loaded model and serializes inference calls.
type Whisper struct {
	mu            sync.Mutex
	ctx           *C.struct_whisper_context
	path          string
	language      string
	initialPrompt string
}

// New loads the GGML model at path. language may be "auto" or an ISO code
// recognized by whisper (e.g. "en", "fi").
func New(path, language string) (*Whisper, error) {
	if path == "" {
		return nil, errors.New("model path is empty")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("stat whisper model: %w", err)
	}
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	ctx := C.whisper_init_from_file_with_params(cPath, C.whisper_context_default_params())
	if ctx == nil {
		return nil, fmt.Errorf("load whisper model: %s", path)
	}
	return &Whisper{ctx: ctx, path: path, language: language}, nil
}

// SetLanguage changes the language used for subsequent transcribe calls.
func (w *Whisper) SetLanguage(lang string) {
	w.mu.Lock()
	w.language = lang
	w.mu.Unlock()
}

func (w *Whisper) SetInitialPrompt(prompt string) {
	w.mu.Lock()
	w.initialPrompt = prompt
	w.mu.Unlock()
}

// Warmup primes the model ahead of first speech.
func (w *Whisper) Warmup() {
	_, _ = w.transcribe(make([]float32, 8000), false)
}

// Transcribe runs Whisper on a chunk of mono 16kHz float32 audio and returns
// the concatenated text. Empty input returns "" without invoking the model.
func (w *Whisper) Transcribe(samples []float32) (string, error) {
	return w.transcribe(samples, true)
}

func (w *Whisper) transcribe(samples []float32, usePrompt bool) (string, error) {
	if len(samples) == 0 {
		return "", nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.ctx == nil {
		return "", errors.New("whisper context is closed")
	}

	params := C.whisper_full_default_params(C.WHISPER_SAMPLING_GREEDY)
	params.n_threads = C.int(threadCount())
	params.translate = false
	params.no_context = true
	params.no_timestamps = false // large-v3-turbo loops if timestamps are suppressed
	params.print_special = false
	params.print_progress = false
	params.print_realtime = false
	params.print_timestamps = false
	params.suppress_nst = true
	params.greedy.best_of = 1
	params.temperature_inc = 0.2 // enables entropy fallback so repetition loops recover
	params.audio_ctx = C.int(pickAudioCtx(len(samples)))

	if w.language != "" && w.language != "auto" {
		cLang := C.CString(w.language)
		defer C.free(unsafe.Pointer(cLang))
		params.language = cLang
	} else {
		params.language = nil
	}

	if usePrompt && w.initialPrompt != "" {
		cPrompt := C.CString(w.initialPrompt)
		defer C.free(unsafe.Pointer(cPrompt))
		params.initial_prompt = cPrompt
	} else {
		params.initial_prompt = nil
	}

	if rc := C.whisper_full(w.ctx, params, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples))); rc != 0 {
		return "", fmt.Errorf("whisper process: error %d", int(rc))
	}

	var b strings.Builder
	n := int(C.whisper_full_n_segments(w.ctx))
	for i := 0; i < n; i++ {
		cText := C.whisper_full_get_segment_text(w.ctx, C.int(i))
		if cText == nil {
			continue
		}
		seg := strings.TrimSpace(C.GoString(cText))
		if seg == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(seg)
	}
	return b.String(), nil
}

// Close releases the model.
func (w *Whisper) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx != nil {
		C.whisper_free(w.ctx)
		w.ctx = nil
	}
	return nil
}

// Must be a multiple of 256 or 0 to match whisper.cpp flash-attn KV padding.
func pickAudioCtx(nSamples int) int {
	needed := nSamples/320 + 32
	ctx := ((needed + 255) / 256) * 256
	if ctx < 768 {
		ctx = 768
	}
	if ctx > 1280 {
		return 0
	}
	return ctx
}

func threadCount() int {
	n := runtime.NumCPU()
	if n > 6 {
		return 6
	}
	if n < 1 {
		return 1
	}
	return n
}
