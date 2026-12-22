package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sync"

	"github.com/gen2brain/malgo"
)

const (
	// SampleRate is what whisper expects.
	SampleRate = 16000
	// FrameMs sized so 16kHz * 30ms / 1000 = 480 samples — the WebRTC VAD frame size.
	FrameMs = 30
	// SamplesPerFrame is convenience for downstream consumers.
	SamplesPerFrame = SampleRate * FrameMs / 1000
)

// Frame is a chunk of int16 PCM samples (mono, 16kHz, ~30ms).
type Frame []int16

// Recorder captures microphone audio and emits 30ms PCM int16 frames on Frames().
type Recorder struct {
	ctx          *malgo.AllocatedContext
	device       *malgo.Device
	frames       chan Frame
	mu           sync.Mutex
	buf          []int16
	preferredUID string
	running      bool
}

// NewRecorder allocates a malgo context. Call Close when done.
func NewRecorder() (*Recorder, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, func(message string) {})
	if err != nil {
		return nil, fmt.Errorf("init malgo context: %w", err)
	}
	return &Recorder{ctx: ctx, frames: make(chan Frame, 128)}, nil
}

func (r *Recorder) SetPreferredDevice(uid string) {
	r.mu.Lock()
	r.preferredUID = uid
	r.mu.Unlock()
}

// Frames returns a read-only channel of mic frames. Closed when the recorder
// stops or fails.
func (r *Recorder) Frames() <-chan Frame { return r.frames }

func (r *Recorder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return nil
	}

	resolved := ResolveInput(r.preferredUID)

	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatS16
	cfg.Capture.Channels = 1
	cfg.SampleRate = SampleRate
	cfg.PerformanceProfile = malgo.LowLatency
	cfg.PeriodSizeInMilliseconds = 20
	cfg.Alsa.NoMMap = 1

	if resolved.UID != "" {
		if devices, err := r.ctx.Devices(malgo.Capture); err == nil {
			for i := range devices {
				if malgoDeviceUID(devices[i].ID) == resolved.UID {
					idPtr := devices[i].ID.Pointer()
					defer freeCBytes(idPtr)
					cfg.Capture.DeviceID = idPtr
					break
				}
			}
		}
	}

	device, err := malgo.InitDevice(r.ctx.Context, cfg, malgo.DeviceCallbacks{
		Data: r.onData,
	})
	if err != nil {
		return fmt.Errorf("init capture device: %w", err)
	}
	if err := device.Start(); err != nil {
		device.Uninit()
		return fmt.Errorf("start capture device: %w", err)
	}
	r.device = device
	r.running = true
	return nil
}

// Stop halts capture, flushes any partial frame, and drains stale frames so
// the next Start begins from a clean buffer.
func (r *Recorder) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running {
		return
	}
	r.device.Uninit()
	r.device = nil
	r.running = false
	r.buf = r.buf[:0]
	for {
		select {
		case <-r.frames:
		default:
			return
		}
	}
}

// Close releases all resources. The Frames channel is closed.
func (r *Recorder) Close() {
	r.Stop()
	if r.ctx != nil {
		_ = r.ctx.Uninit()
		r.ctx.Free()
		r.ctx = nil
	}
	close(r.frames)
}

// onData is the malgo capture callback: bytes are little-endian int16.
func (r *Recorder) onData(_, in []byte, frameCount uint32) {
	if frameCount == 0 || len(in) < 2 {
		return
	}
	n := len(in) / 2
	r.mu.Lock()
	for i := 0; i < n; i++ {
		r.buf = append(r.buf, int16(binary.LittleEndian.Uint16(in[i*2:])))
	}
	consumed := 0
	for len(r.buf)-consumed >= SamplesPerFrame {
		frame := make(Frame, SamplesPerFrame)
		copy(frame, r.buf[consumed:consumed+SamplesPerFrame])
		consumed += SamplesPerFrame
		select {
		case r.frames <- frame:
		default:
			// Drop frame on backpressure rather than block the audio thread.
		}
	}
	if consumed > 0 {
		rem := copy(r.buf, r.buf[consumed:])
		r.buf = r.buf[:rem]
	}
	r.mu.Unlock()
}

func malgoDeviceUID(id malgo.DeviceID) string {
	end := bytes.IndexByte(id[:], 0)
	if end < 0 {
		return string(id[:])
	}
	return string(id[:end])
}

// Int16ToFloat32 normalizes PCM samples to [-1, 1] for whisper.
func Int16ToFloat32(in []int16) []float32 {
	out := make([]float32, len(in))
	for i, s := range in {
		out[i] = float32(s) / float32(math.MaxInt16)
	}
	return out
}
