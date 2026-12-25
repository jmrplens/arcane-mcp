// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"golang.org/x/time/rate"
)

// sdkDefaultMaxBody is the SDK's request body cap when HTTPOptions sets
// none.
const sdkDefaultMaxBody = 4 << 20

// maxRateBuckets bounds the keys whose buckets are remembered.
const maxRateBuckets = 4096

// keyRates holds the rate limiter of every Arcane key
// (ARCANE_MCP_HTTP_RATE_LIMIT_RPS and _BURST), apart from the pool: a
// key's bucket must not be refilled because its server was reclaimed, or
// presenting a few other keys (free in token mode) would push a server out
// and reset its bucket. A bucket is kept until it has refilled (then a new
// one is the same); at the cap the fullest one goes first, the one whose
// loss gives its key the least.
type keyRates struct {
	limit rate.Limit
	burst int
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*rate.Limiter
}

// newKeyRates returns the per-key limiters, or nil when there is no limit.
func newKeyRates(rps float64, burst int) *keyRates {
	if rps <= 0 {
		return nil
	}
	return &keyRates{limit: rate.Limit(rps), burst: max(burst, 1), now: time.Now, buckets: map[string]*rate.Limiter{}}
}

// reserve takes n tokens of id's bucket, or returns how long until they
// would be there (ok false; never, for more than the burst).
func (k *keyRates) reserve(id string, n int) (wait time.Duration, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	b, found := k.buckets[id]
	if !found {
		if len(k.buckets) >= maxRateBuckets {
			k.makeRoomLocked(now)
		}
		b = rate.NewLimiter(k.limit, k.burst)
		k.buckets[id] = b
	}
	res := b.ReserveN(now, n)
	if !res.OK() {
		return 0, false
	}
	if d := res.DelayFrom(now); d > 0 {
		res.CancelAt(now)
		return d, false
	}
	return 0, true
}

// makeRoomLocked drops the buckets that have refilled, or else the fullest.
func (k *keyRates) makeRoomLocked(now time.Time) {
	var fullest string
	most := -1.0
	for id, b := range k.buckets {
		tokens := b.TokensAt(now)
		if tokens >= float64(k.burst) {
			delete(k.buckets, id)
			continue
		}
		if tokens > most {
			fullest, most = id, tokens
		}
	}
	if len(k.buckets) >= maxRateBuckets {
		delete(k.buckets, fullest)
	}
}

func (k *keyRates) size() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.buckets)
}

// allowRate spends the tokens of a POST to the key whose ID is id (one per
// JSON-RPC request it carries), or refuses r with 429, Retry-After (the
// seconds until they are there) and a JSON-RPC error (-42900) with the
// request's id.
//
// It runs after authentication and after the key's server is found
// (entry), so a refusal made before (a bad credential, a full pool) never
// spends a key's tokens, and on both transports alike. Only requests count:
// a notification or a response the client sends (notifications/initialized,
// cancellations, the answer to an elicitation) is never refused, because a
// client does not retry those and losing one would break its session. A
// batch (protocol revisions that allow one) spends one token per request in
// it, and is refused whole when they are not all there. A body whose first
// maxIDProbeBytes are not a whole message, and is not a batch, counts as one
// request.
func (h *HTTPHandler) allowRate(w http.ResponseWriter, r *http.Request, entry *poolEntry, id string) bool {
	if h.rates == nil || entry == nil || r.Method != http.MethodPost || r.Body == nil {
		return true
	}
	n, parsed := h.peekRequests(r)
	if b, deep := tooDeep(r); deep {
		refuseTooDeep(w, b)
		return false
	}
	if !parsed {
		// What the limit cannot count it does not let through: the SDK
		// would refuse this body as unparsable anyway.
		slog.Warn("HTTP request refused: a batch that is not JSON")
		writeRPCError(w, http.StatusBadRequest, nil, codeParseError, "parse error: the body starts a JSON-RPC batch but is not one")
		return false
	}
	if n == 0 {
		return true
	}
	wait, ok := h.rates.reserve(id, n)
	if ok {
		return true
	}
	message := "rate limit: too many requests with this Arcane API key (ARCANE_MCP_HTTP_RATE_LIMIT_RPS), retry after the time in Retry-After"
	if wait == 0 {
		wait = time.Second
		message = "rate limit: this batch holds more requests than this Arcane API key may make at once (ARCANE_MCP_HTTP_RATE_LIMIT_BURST), so send them in smaller batches"
	}
	slog.Warn("HTTP request refused: the Arcane key's rate limit is spent", "requests", n, "retryAfter", wait)
	w.Header().Set(retryAfterHeader, retryAfter(wait))
	// The body read ahead is put back, so this finds the request's id the
	// way every other refusal does (and closes a connection whose body it
	// does not read whole).
	RefuseWithID(w, r, http.StatusTooManyRequests, message)
	return false
}

// jsonSpace is JSON's insignificant whitespace.
const jsonSpace = " \t\r\n"

// peekRequests reads the start of r's body, puts what it read back in front
// of the rest, and returns the number of JSON-RPC requests the body holds,
// counted the way the SDK will read them: the first JSON value of the body
// (anything after it is ignored, as the SDK's decoder does), each message
// classified by jsonrpc.DecodeMessage (field names are case-sensitive
// there, unlike encoding/json's, so "Method" or "ID" keys cannot hide a
// request). A body whose first non-blank byte is '[' is a batch: it is read
// whole, up to the body cap the SDK applies after (past it the SDK refuses
// the body, which then counts as one), and parsed is false when it is not
// an array of JSON values. A single message is classified from its first
// maxIDProbeBytes; a larger one counts as a request.
func (h *HTTPHandler) peekRequests(r *http.Request) (n int, parsed bool) {
	limit := h.opts.MaxBodyBytes
	if limit <= 0 {
		limit = sdkDefaultMaxBody
	}
	src := io.LimitReader(r.Body, limit+1)
	head, _ := io.ReadAll(io.LimitReader(src, maxIDProbeBytes+1))
	// Leading blanks may run past the first read: read on (within the cap)
	// until the first byte that is not one. Only each new chunk is scanned,
	// so a cap-sized run of blanks costs one pass over it.
	start := blanks(head)
	for start == len(head) && len(head) > maxIDProbeBytes && int64(len(head)) <= limit {
		more, _ := io.ReadAll(io.LimitReader(src, maxIDProbeBytes))
		if len(more) == 0 {
			break
		}
		head = append(head, more...)
		start += blanks(more)
	}
	trimmed := head[start:]
	if len(trimmed) > 0 && trimmed[0] == '[' {
		rest, _ := io.ReadAll(src)
		head = append(head, rest...)
		r.Body = &prefixedBody{Reader: io.MultiReader(bytes.NewReader(head), r.Body), Closer: r.Body}
		if int64(len(head)) > limit {
			return 1, true
		}
		return batchRequests(head)
	}
	r.Body = &prefixedBody{Reader: io.MultiReader(bytes.NewReader(head), r.Body), Closer: r.Body}
	if len(trimmed) == 0 || len(head) > maxIDProbeBytes {
		return 1, true
	}
	var first json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(trimmed)).Decode(&first); err != nil {
		return 1, true
	}
	if isRequest(first) {
		return 1, true
	}
	return 0, true
}

// blanks is the length of the run of JSON whitespace b starts with.
func blanks(b []byte) int {
	return len(b) - len(bytes.TrimLeft(b, jsonSpace))
}

// batchRequests counts the requests of the batch body starts with; parsed
// is false when its first JSON value is not an array of JSON values. An
// element the SDK cannot decode counts as a request.
func batchRequests(body []byte) (n int, parsed bool) {
	var elems []json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&elems); err != nil {
		return 0, false
	}
	for _, e := range elems {
		msg, err := jsonrpc.DecodeMessage(e)
		if err != nil {
			n++
			continue
		}
		if req, ok := msg.(*jsonrpc.Request); ok && req.ID.IsValid() {
			n++
		}
	}
	return n, true
}

// isRequest reports whether a single message is a JSON-RPC request (with an
// id), or something the SDK cannot decode, which counts as one.
func isRequest(raw json.RawMessage) bool {
	msg, err := jsonrpc.DecodeMessage(raw)
	if err != nil {
		return true
	}
	req, ok := msg.(*jsonrpc.Request)
	return ok && req.ID.IsValid()
}

// prefixedBody is a request body with its first bytes read ahead.
type prefixedBody struct {
	io.Reader
	io.Closer
}
