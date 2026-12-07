package service

import (
	"bytes"
	"context"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func TestProgressReporterTracksReads(t *testing.T) {
	var reports []struct {
		path        string
		transferred int64
		total       int64
		speed       float64
	}
	reporter := newProgressReporter("Documents/report.txt", 7, func(path string, transferred, total int64, speed float64) {
		reports = append(reports, struct {
			path        string
			transferred int64
			total       int64
			speed       float64
		}{path: path, transferred: transferred, total: total, speed: speed})
	})

	content, err := io.ReadAll(reporter.reader(context.Background(), strings.NewReader("content"), nil))
	if err != nil {
		t.Fatal(err)
	}
	reporter.complete()
	if string(content) != "content" {
		t.Fatalf("content = %q", content)
	}
	if len(reports) == 0 {
		t.Fatal("expected at least one progress report")
	}
	last := reports[len(reports)-1]
	if last.path != "Documents/report.txt" || last.transferred != 7 || last.total != 7 || last.speed < 0 {
		t.Fatalf("last report = %#v", last)
	}
}

func TestProgressReporterTracksWrites(t *testing.T) {
	var transferred int64
	reporter := newProgressReporter("report.txt", 4, func(_ string, current, _ int64, _ float64) {
		transferred = current
	})
	var destination bytes.Buffer

	written, err := reporter.writer(context.Background(), &destination, nil).Write([]byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	reporter.complete()
	if written != 4 || destination.String() != "data" || transferred != 4 {
		t.Fatalf("written = %d, destination = %q, transferred = %d", written, destination.String(), transferred)
	}
}

func TestProgressReporterUsesRecentSpeedWindow(t *testing.T) {
	startedAt := time.Unix(100, 0)
	var speeds []float64
	reporter := &progressReporter{
		relativePath: "report.txt",
		total:        100,
		startedAt:    startedAt,
		progress: func(_ string, _, _ int64, speed float64) {
			speeds = append(speeds, speed)
		},
		samples: []transferSample{{at: startedAt}},
	}
	reporter.transferred = 100
	reporter.report(startedAt.Add(500 * time.Millisecond))
	reporter.report(startedAt.Add(1500 * time.Millisecond))

	if len(speeds) != 2 {
		t.Fatalf("report count = %d, want 2", len(speeds))
	}
	if math.Abs(speeds[0]-200) > 0.001 {
		t.Fatalf("active speed = %f, want 200", speeds[0])
	}
	if speeds[1] != 0 {
		t.Fatalf("idle speed = %f, want 0", speeds[1])
	}
}
