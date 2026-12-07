package service

import (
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

func (r *progressReporter) reader(source io.Reader) io.Reader {
	return &progressReader{source: source, reporter: r}
}

func (r *progressReporter) writer(destination io.Writer) io.Writer {
	return &progressWriter{destination: destination, reporter: r}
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
	source   io.Reader
	reporter *progressReporter
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	read, err := r.source.Read(buffer)
	r.reporter.add(read)
	return read, err
}

type progressWriter struct {
	destination io.Writer
	reporter    *progressReporter
}

func (w *progressWriter) Write(buffer []byte) (int, error) {
	written, err := w.destination.Write(buffer)
	w.reporter.add(written)
	return written, err
}
