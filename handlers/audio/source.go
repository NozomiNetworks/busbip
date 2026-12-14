package audio

import (
	"io"
	"math"
	"sync"
)

// SineSource is a SampleSource that generates a continuous sine tone. The
// phase carries over between Read calls, so consecutive packets form an
// unbroken waveform. It is not safe for concurrent use.
type SineSource struct {
	Freq       float64 // tone frequency in Hz
	Amplitude  float64 // peak amplitude, 0..1 of full scale
	SampleRate int
	BitDepth   int
	Channels   int // every channel carries the same tone

	phase float64 // radians, kept in [0, 2*pi)
}

// NewSineSource creates a SineSource at half of full scale.
func NewSineSource(freq float64, sampleRate, bitDepth, channels int) *SineSource {
	return &SineSource{
		Freq:       freq,
		Amplitude:  0.5,
		SampleRate: sampleRate,
		BitDepth:   bitDepth,
		Channels:   channels,
	}
}

// Read fills p with as many whole frames as fit.
func (s *SineSource) Read(p []byte) int {
	bytesPerSample := s.BitDepth / 8
	frame := bytesPerSample * s.Channels
	if frame == 0 || s.SampleRate <= 0 {
		return 0
	}
	frames := len(p) / frame
	fullScale := float64(int64(1)<<(s.BitDepth-1) - 1)
	step := 2 * math.Pi * s.Freq / float64(s.SampleRate)

	off := 0
	for i := 0; i < frames; i++ {
		v := int64(math.Round(s.Amplitude * fullScale * math.Sin(s.phase)))
		for ch := 0; ch < s.Channels; ch++ {
			putSample(p[off:], v, bytesPerSample)
			off += bytesPerSample
		}
		s.phase = math.Mod(s.phase+step, 2*math.Pi)
	}
	return off
}

// putSample writes v as a little-endian signed integer of n bytes.
func putSample(p []byte, v int64, n int) {
	for b := 0; b < n; b++ {
		p[b] = byte(v >> (8 * b))
	}
}

// ReaderSource is a SampleSource that plays raw PCM read from an io.Reader,
// such as a file or stdin. A background goroutine reads ahead into a bounded
// buffer so that a slow or bursty reader never blocks the USB data path; when
// the buffer runs dry the microphone sends silence. Once the reader returns
// an error (including io.EOF) the source stays silent.
type ReaderSource struct {
	frameSize int

	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	limit  int
	closed bool
	err    error
}

// NewReaderSource starts reading r in the background. frameSize is the size
// in bytes of one sample frame (BitDepth/8 * Channels); Read only ever returns
// whole frames so the stream stays aligned across packets. bufSize bounds how
// far ahead of playback the source reads; the reader is blocked while the
// buffer is full.
func NewReaderSource(r io.Reader, frameSize, bufSize int) *ReaderSource {
	if frameSize < 1 {
		frameSize = 1
	}
	if bufSize < frameSize {
		bufSize = frameSize
	}
	s := &ReaderSource{frameSize: frameSize, limit: bufSize}
	s.cond = sync.NewCond(&s.mu)
	go s.fill(r)
	return s
}

func (s *ReaderSource) fill(r io.Reader) {
	chunk := make([]byte, 4096)
	for {
		s.mu.Lock()
		for len(s.buf) >= s.limit && !s.closed {
			s.cond.Wait()
		}
		closed := s.closed
		space := s.limit - len(s.buf)
		s.mu.Unlock()
		if closed {
			return
		}

		n, err := r.Read(chunk[:min(space, len(chunk))])

		s.mu.Lock()
		s.buf = append(s.buf, chunk[:n]...)
		if err != nil {
			s.err = err
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

// Read copies buffered audio into p without blocking and returns the number
// of bytes copied, always a multiple of the frame size.
func (s *ReaderSource) Read(p []byte) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := min(len(p), len(s.buf))
	n -= n % s.frameSize
	copy(p, s.buf[:n])
	s.buf = s.buf[n:]
	s.cond.Signal()
	return n
}

// Err returns the error that stopped the background reader, if any.
func (s *ReaderSource) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close stops the background reader. A goroutine blocked inside the
// underlying reader's Read returns once that call completes.
func (s *ReaderSource) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cond.Broadcast()
}
