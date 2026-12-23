// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultProgressInterval is the shortest gap between two progress
// notifications of one call: a pull that emits hundreds of lines a second
// becomes two notifications a second.
const DefaultProgressInterval = 500 * time.Millisecond

// maxProgressMessage bounds the message of one notification.
const maxProgressMessage = 200

// ProgressNotifier sends a progress notification; *mcp.ServerSession is
// one.
type ProgressNotifier interface {
	// NotifyProgress sends params to the client.
	NotifyProgress(ctx context.Context, params *mcp.ProgressNotificationParams) error
}

// Progress reports the progress of one tool call that carried a progress
// token. A nil *Progress (no token) does nothing, so long operations call it
// unconditionally and a call without a token costs one context lookup.
//
// Updates are rate-limited: the first is sent at once, later ones at most
// every interval, and Done always sends the closing one of a stage. The
// values sent strictly increase, as the protocol requires of one token.
//
// A call may run several stages (a handler that reads two progress
// streams): each stage counts from zero and Done ends it, so the next
// stage's values continue above the last one sent.
type Progress struct {
	notifier ProgressNotifier
	token    any
	interval time.Duration

	mu      sync.Mutex
	started bool
	sent    float64   // the last progress value sent
	last    time.Time // when it was sent
	base    float64   // where the current stage starts
}

// NewProgress returns a reporter sending to notifier under token, at most
// once per interval (DefaultProgressInterval when interval is 0; a negative
// interval sends every update, which tests use because a clock as coarse as
// Windows' cannot tell two quick updates apart). A nil token or notifier
// returns nil: nothing to report to.
func NewProgress(notifier ProgressNotifier, token any, interval time.Duration) *Progress {
	if token == nil || notifier == nil {
		return nil
	}
	if interval == 0 {
		interval = DefaultProgressInterval
	}
	return &Progress{notifier: notifier, token: token, interval: interval}
}

type progressKey struct{}

// WithProgress returns ctx carrying p; a nil p returns ctx unchanged.
func WithProgress(ctx context.Context, p *Progress) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, p)
}

// ProgressFrom returns the reporter in ctx, or nil when the call carried no
// progress token.
func ProgressFrom(ctx context.Context) *Progress {
	p, _ := ctx.Value(progressKey{}).(*Progress)
	return p
}

// Active reports whether p sends anything; callers use it to skip building
// messages nobody receives.
func (p *Progress) Active() bool { return p != nil }

// Update reports current units of the stage done out of total (0:
// unknown) with msg, unless the last notification was sent less than an
// interval ago or the value does not exceed what was already sent.
func (p *Progress) Update(ctx context.Context, current, total float64, msg string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	current += p.base
	if total > 0 {
		total += p.base
	}
	if p.started && (current <= p.sent || (p.interval > 0 && time.Since(p.last) < p.interval)) {
		return
	}
	p.send(ctx, current, total, msg)
}

// Done ends the stage with a notification that is always sent: current
// units out of total, or out of current when total is unknown, so a client
// shows completion. When the last update already carried current, the
// value is the next integer above it, keeping the series strictly
// increasing. A later stage continues from there.
func (p *Progress) Done(ctx context.Context, current, total float64, msg string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	current += p.base
	if total > 0 {
		total += p.base
	}
	if p.started && current <= p.sent {
		current = math.Floor(p.sent) + 1
	}
	if total < current {
		total = current
	}
	p.send(ctx, current, total, msg)
	p.base = current
}

// send notifies with p.mu held, so concurrent callers cannot reorder values
// on the wire. A failed notification never fails the call.
func (p *Progress) send(ctx context.Context, current, total float64, msg string) {
	if ctx.Err() != nil {
		return
	}
	p.started, p.sent, p.last = true, current, time.Now()
	params := &mcp.ProgressNotificationParams{
		ProgressToken: p.token,
		Progress:      current,
		Total:         total,
		Message:       progressLine(msg),
	}
	if err := p.notifier.NotifyProgress(ctx, params); err != nil {
		slog.Debug("progress notification not sent", "error", err)
	}
}

// progressLine makes msg, which may carry raw Arcane output (build steps,
// non-JSON stream lines), safe and short for a client: control bytes, ANSI
// sequences and bidi characters removed (NormalizeText), line breaks and
// runs of spaces folded into one space, and the result cut to
// maxProgressMessage runes.
func progressLine(msg string) string {
	return truncateRunes(strings.Join(strings.Fields(NormalizeText(msg)), " "), maxProgressMessage)
}

// truncateRunes cuts s to at most n runes, the last three of them the
// ellipsis.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:max(n-len(ellipsis), 0)]) + ellipsis
}
