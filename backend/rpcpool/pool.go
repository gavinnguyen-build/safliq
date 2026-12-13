// Package rpcpool spreads devnet JSON-RPC calls over several endpoints in
// turn, and moves to the next one when an endpoint rate-limits or fails to
// answer. Public devnet RPCs return 429 under the keeper's load (decisions.md
// 2026-12-13). Devnet only: the mainnet reads keep their own client (SPEC 3).
package rpcpool

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gagliardetto/solana-go/rpc"
	"github.com/gagliardetto/solana-go/rpc/jsonrpc"
)

// AttemptTimeout bounds one call on one endpoint. Without it a stalled
// endpoint holds the keeper for the HTTP client's 5-minute default.
var AttemptTimeout = 20 * time.Second

// Pool implements rpc.JSONRPCClient over several endpoints.
type Pool struct {
	urls    []string
	clients []rpc.JSONRPCClient
	next    atomic.Uint64
}

// New builds a pool from a comma-separated list of endpoint URLs.
func New(list string) *Pool {
	p := &Pool{}
	for _, u := range strings.Split(list, ",") {
		if u = strings.TrimSpace(u); u != "" {
			p.urls = append(p.urls, u)
			p.clients = append(p.clients, jsonrpc.NewClient(u))
		}
	}
	return p
}

// Client wraps the pool as a solana-go client.
func Client(list string) *rpc.Client { return rpc.NewWithCustomRPCClient(New(list)) }

// Len is the number of endpoints.
func (p *Pool) Len() int { return len(p.clients) }

// Retryable reports whether another endpoint may succeed: rate limits,
// gateway errors and transport failures. RPC errors about the request itself
// (a failed simulation, a missing account) are returned as they are.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	var he *jsonrpc.HTTPError
	if errors.As(err, &he) && (he.Code == http.StatusTooManyRequests || he.Code >= 500) {
		return true
	}
	var re *jsonrpc.RPCError
	if errors.As(err, &re) && (re.Code == 429 || re.Code == -32029 || re.Code == -32005) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	s := strings.ToLower(err.Error())
	for _, k := range []string{"429", "too many requests", "rate limit", "connection reset", "could not decode body", "eof", "timeout", "502", "503", "504"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// each runs f on the endpoints, starting at the next one in turn, until one
// answers without a retryable error.
func (p *Pool) each(ctx context.Context, f func(context.Context, rpc.JSONRPCClient) error) error {
	if len(p.clients) == 0 {
		return errors.New("rpcpool: no endpoint")
	}
	start := int(p.next.Add(1) - 1)
	var err error
	for i := range p.clients {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		actx, cancel := context.WithTimeout(ctx, AttemptTimeout)
		err = f(actx, p.clients[(start+i)%len(p.clients)])
		cancel()
		// A timeout of this attempt only (the caller's context still live)
		// moves on to the next endpoint like a rate limit does.
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if !Retryable(err) {
			return err
		}
	}
	return err
}

func (p *Pool) CallForInto(ctx context.Context, out any, method string, params []any) error {
	return p.each(ctx, func(ctx context.Context, c rpc.JSONRPCClient) error { return c.CallForInto(ctx, out, method, params) })
}

func (p *Pool) CallWithCallback(ctx context.Context, method string, params []any, cb func(*http.Request, *http.Response) error) error {
	return p.each(ctx, func(ctx context.Context, c rpc.JSONRPCClient) error {
		return c.CallWithCallback(ctx, method, params, cb)
	})
}

func (p *Pool) CallBatch(ctx context.Context, reqs jsonrpc.RPCRequests) (jsonrpc.RPCResponses, error) {
	var out jsonrpc.RPCResponses
	err := p.each(ctx, func(ctx context.Context, c rpc.JSONRPCClient) error {
		var e error
		out, e = c.CallBatch(ctx, reqs)
		return e
	})
	return out, err
}
