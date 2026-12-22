package audio

import (
	"encoding/binary"
	"io"
	"sync"
)

type halfCloser interface {
	io.Reader
	CloseRead() error
}

type Stream struct {
	conn   halfCloser
	frames chan Frame
	done   chan struct{}
	once   sync.Once
}

func NewStream(conn halfCloser) *Stream {
	return &Stream{conn: conn, frames: make(chan Frame, 128), done: make(chan struct{})}
}

func (s *Stream) Frames() <-chan Frame { return s.frames }

func (s *Stream) Start() error {
	go s.read()
	return nil
}

// Stop leaves the write side open, so text recognized last can still be sent back.
func (s *Stream) Stop() {
	s.once.Do(func() {
		close(s.done)
		_ = s.conn.CloseRead()
	})
}

func (s *Stream) read() {
	defer close(s.frames)
	var raw [SamplesPerFrame * 2]byte
	for {
		if _, err := io.ReadFull(s.conn, raw[:]); err != nil {
			return
		}
		frame := make(Frame, SamplesPerFrame)
		for i := range frame {
			frame[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
		}
		select {
		case s.frames <- frame:
		case <-s.done:
			return
		}
	}
}
