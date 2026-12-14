package service

import (
	"context"
	"io"
	"sync"
	"time"
)

const transferSpeedWindow = time.Second

type transferSample struct {
	at          time.Time
	transferred int64
}

type progressReporter struct {
	mu           sync.Mutex
	relativePath string
	total        int64
	transferred  int64
	startedAt    time.Time
	progress     transferProgress
	samples      []transferSample
	stopCh       chan struct{}
	stoppedCh    chan struct{}
	stopOnce     sync.Once
}

func newProgressReporter(relativePath string, total int64, progress transferProgress) *progressReporter {
	return newProgressReporterAt(relativePath, total, 0, progress)
}

// newProgressReporterAt reports progress for a transfer that resumes at
// initial bytes already persisted locally or remotely. Speed samples start at
// initial so the first sample does not count bytes delivered in an earlier
// attempt.
func newProgressReporterAt(relativePath string, total, initial int64, progress transferProgress) *progressReporter {
	now := time.Now()
	reporter := &progressReporter{
		relativePath: relativePath,
		total:        total,
		transferred:  initial,
		startedAt:    now,
		progress:     progress,
		samples:      []transferSample{{at: now, transferred: initial}},
	}
	if progress != nil {
		reporter.stopCh = make(chan struct{})
		reporter.stoppedCh = make(chan struct{})
		go reporter.run()
	}
	return reporter
}

func (r *progressReporter) reader(ctx context.Context, source io.Reader, limiter *bandwidthLimiter) io.Reader {
	return &progressReader{ctx: ctx, source: source, reporter: r, limiter: limiter}
}

func (r *progressReporter) writer(ctx context.Context, destination io.Writer, limiter *bandwidthLimiter) io.Writer {
	return &progressWriter{ctx: ctx, destination: destination, reporter: r, limiter: limiter}
}

func (r *progressReporter) add(bytes int) {
	if bytes <= 0 {
		return
	}
	r.mu.Lock()
	r.transferred += int64(bytes)
	r.mu.Unlock()
}

func (r *progressReporter) complete() {
	r.stop()
	r.report(time.Now())
}

func (r *progressReporter) stop() {
	if r.stopCh == nil {
		return
	}
	r.stopOnce.Do(func() { close(r.stopCh) })
	<-r.stoppedCh
}

func (r *progressReporter) run() {
	ticker := time.NewTicker(progressReportInterval)
	defer ticker.Stop()
	defer close(r.stoppedCh)
	for {
		select {
		case now := <-ticker.C:
			r.report(now)
		case <-r.stopCh:
			return
		}
	}
}

func (r *progressReporter) report(now time.Time) {
	if r.progress == nil {
		return
	}
	r.mu.Lock()
	r.samples = append(r.samples, transferSample{at: now, transferred: r.transferred})
	cutoff := now.Add(-transferSpeedWindow)
	for len(r.samples) > 1 && !r.samples[1].at.After(cutoff) {
		r.samples = r.samples[1:]
	}
	baseline := r.samples[0]
	elapsed := now.Sub(baseline.at).Seconds()
	bytesPerSecond := 0.0
	if elapsed > 0 {
		bytesPerSecond = float64(r.transferred-baseline.transferred) / elapsed
	}
	transferred := r.transferred
	r.mu.Unlock()
	r.progress(r.relativePath, transferred, r.total, bytesPerSecond)
}

type progressReader struct {
	ctx      context.Context
	source   io.Reader
	reporter *progressReporter
	limiter  *bandwidthLimiter
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	read, err := r.source.Read(buffer)
	if read > 0 && r.limiter != nil {
		if limitErr := r.limiter.wait(r.ctx, read); limitErr != nil {
			return 0, limitErr
		}
	}
	r.reporter.add(read)
	return read, err
}

type progressWriter struct {
	ctx         context.Context
	destination io.Writer
	reporter    *progressReporter
	limiter     *bandwidthLimiter
}

func (w *progressWriter) Write(buffer []byte) (int, error) {
	if w.limiter != nil {
		if err := w.limiter.wait(w.ctx, len(buffer)); err != nil {
			return 0, err
		}
	}
	written, err := w.destination.Write(buffer)
	w.reporter.add(written)
	return written, err
}
