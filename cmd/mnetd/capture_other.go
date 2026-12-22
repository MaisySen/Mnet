//go:build !linux

package main

import (
	"context"
	"errors"

	"fintex.au/mnet/internal/session"
)

func newCapturer(stateDir string) (session.Capturer, error) {
	return nil, errors.New("no screen capture backend on this platform yet")
}

func hostCapturer(ctx context.Context, recording bool) (open func(context.Context, string) (session.Capturer, error), stop func()) {
	return func(_ context.Context, stateDir string) (session.Capturer, error) { return newCapturer(stateDir) }, func() {}
}

func newInjector() (session.Injector, error) {
	return nil, errors.New("no input injection backend on this platform yet")
}
