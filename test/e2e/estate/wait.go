// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Backoff describes an exponential polling schedule: the first retry waits
// Initial, every following one waits Factor times longer, capped at Max.
type Backoff struct {
	Initial time.Duration
	Max     time.Duration
	Factor  float64
}

// DefaultBackoff starts fast (Arcane answers its health endpoint within a
// couple of seconds of the container starting) and settles at two seconds,
// which is the cadence an agent tunnel or environment status changes at.
var DefaultBackoff = Backoff{Initial: 200 * time.Millisecond, Max: 2 * time.Second, Factor: 2}

// Next returns the delay that follows cur. A zero cur yields Initial; the
// result never exceeds Max (when Max is positive) and never shrinks below
// Initial, so a Factor below 1 degrades to a constant interval.
func (b Backoff) Next(cur time.Duration) time.Duration {
	if cur <= 0 {
		return b.Initial
	}
	next := max(time.Duration(float64(cur)*b.Factor), b.Initial)
	if b.Max > 0 && next > b.Max {
		next = b.Max
	}
	return next
}

// Until calls probe until it reports done, returns a non-retryable error, or
// ctx ends. Between attempts it sleeps according to b.
//
// A probe error is treated as "not yet": refused connections, 5xx answers and
// pending states are all normal while the estate comes up. Only ctx decides
// how long that may last; when it expires, Until returns an error that wraps
// ctx.Err() and quotes the last probe error, which is usually the useful part.
// Wrap an error with Permanent to stop retrying immediately.
func Until(ctx context.Context, b Backoff, what string, probe func(context.Context) (bool, error)) error {
	var (
		delay   time.Duration
		lastErr error
	)
	for {
		done, err := probe(ctx)
		if err == nil && done {
			return nil
		}
		if pe, ok := errors.AsType[permanentError](err); ok {
			return fmt.Errorf("%s: %w", what, pe.err)
		}
		if err != nil {
			lastErr = err
		}
		delay = b.Next(delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			if lastErr != nil {
				return fmt.Errorf("%s: %w (last error: %w)", what, ctx.Err(), lastErr)
			}
			return fmt.Errorf("%s: %w", what, ctx.Err())
		case <-timer.C:
		}
	}
}

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent marks err as non-retryable for Until.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err: err}
}
