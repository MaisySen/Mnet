//go:build !windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"fintex.au/mnet/internal/localapi"
)

// stopLocalAPI starts the local API, stops it once it is ready, and gives
// how long the stop took. started, if there is one, is waited for first.
func stopLocalAPI(t *testing.T, d *Daemon, started <-chan struct{}) time.Duration {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan error, 1)
	done := make(chan error, 1)
	go func() { done <- d.ServeLocalAPIContext(ctx, ready) }()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no readiness")
	}
	if started != nil {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("viewer step never started")
		}
	}
	at := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(viewerStopWait + 10*time.Second):
		t.Fatal("the local API did not stop")
	}
	return time.Since(at)
}

func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Once the local API has stopped, its viewer step writes nothing more: who
// stopped it may remove the state directory, or start another daemon on it.
func TestLocalAPIStoppedWritesNothingAfterwards(t *testing.T) {
	// The step at its worst: the stop finds it in the middle of a write.
	dir := localAPITestDir(t)
	d, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var finished atomic.Bool
	d.testKeepViewer = func(ctx context.Context, _ *localapi.Capabilities, _ time.Duration, _ func(string, ...any)) {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(dir, "late"), nil, 0o600); err != nil {
			t.Error(err)
		}
		finished.Store(true)
	}
	stopLocalAPI(t, d, started)
	if !finished.Load() {
		t.Error("the local API stopped before its viewer step had")
	}

	// The real step, stopped as soon as the API is ready.
	for range 20 {
		dir := localAPITestDir(t)
		d, err := New(Config{StateDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		stopLocalAPI(t, d, nil)
		before := namesIn(t, dir)
		time.Sleep(10 * time.Millisecond)
		if after := namesIn(t, dir); !slices.Equal(before, after) {
			t.Fatalf("written after the stop: %v became %v", before, after)
		}
	}
}

// A viewer file operation can block for as long as another program likes.
// The daemon's stop waits for it only a moment.
func TestLocalAPIStopWaitsOnlyBrieflyForABlockedViewerStep(t *testing.T) {
	d, err := New(Config{StateDir: localAPITestDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	started, release, left := make(chan struct{}), make(chan struct{}), make(chan struct{})
	d.testKeepViewer = func(context.Context, *localapi.Capabilities, time.Duration, func(string, ...any)) {
		defer close(left)
		close(started)
		<-release
	}
	defer func() { close(release); <-left }()
	if took := stopLocalAPI(t, d, started); took < viewerStopWait || took > viewerStopWait+5*time.Second {
		t.Fatalf("the stop took %s with a blocked viewer step, want about %s", took, viewerStopWait)
	}
}
