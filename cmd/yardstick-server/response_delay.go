package main

import (
	"context"
	"fmt"
	"time"
)

const maxResponseDelay = 5 * time.Minute

type responseDelayTimer interface {
	Chan() <-chan time.Time
	Stop() bool
}

type responseDelayTimerFactory func(time.Duration) responseDelayTimer

type realResponseDelayTimer struct {
	timer *time.Timer
}

func (t *realResponseDelayTimer) Chan() <-chan time.Time {
	return t.timer.C
}

func (t *realResponseDelayTimer) Stop() bool {
	return t.timer.Stop()
}

func parseResponseDelay(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}

	delay, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("delay must be a valid duration, such as 250ms or 2s: %w", err)
	}
	if delay < 0 {
		return 0, fmt.Errorf("delay must be non-negative (got %q)", raw)
	}
	if delay > maxResponseDelay {
		return 0, fmt.Errorf("delay must be no greater than %s (got %s)", maxResponseDelay, delay)
	}

	return delay, nil
}

func waitForResponseDelay(ctx context.Context, delay time.Duration, newTimer responseDelayTimerFactory) error {
	if delay == 0 {
		return nil
	}

	timer := newTimer(delay)
	defer timer.Stop()

	select {
	case <-timer.Chan():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func newRealResponseDelayTimer(delay time.Duration) responseDelayTimer {
	return &realResponseDelayTimer{timer: time.NewTimer(delay)}
}
