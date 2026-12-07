package service

import (
	"context"
	"io"
	"time"
)

type progressReporter struct {
	relativePath string
	total        int64
	transferred  int64
	startedAt    time.Time
	lastReportAt time.Time
	progress     transferProgress
}

func newProgressReporter(relativePath string, total int64, progress transferProgress) *progressReporter {
	now := time.Now()
	return &progressReporter{
		relativePath: relativePath,
		total:        total,
		startedAt:    now,
		lastReportAt: now,
		progress:     progress,
	}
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
	r.transferred += int64(bytes)
	now := time.Now()
	if r.transferred >= r.total || now.Sub(r.lastReportAt) >= progressReportInterval {
		r.report(now)
	}
}

func (r *progressReporter) complete() {
	r.report(time.Now())
}

func (r *progressReporter) report(now time.Time) {
	if r.progress == nil {
		return
	}
	elapsed := now.Sub(r.startedAt).Seconds()
	bytesPerSecond := 0.0
	if elapsed > 0 {
		bytesPerSecond = float64(r.transferred) / elapsed
	}
	r.progress(r.relativePath, r.transferred, r.total, bytesPerSecond)
	r.lastReportAt = now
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
