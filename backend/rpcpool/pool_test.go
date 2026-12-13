package rpcpool

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gagliardetto/solana-go/rpc"
)

func TestPoolMovesPastRateLimit(t *testing.T) {
	var limited, ok atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":429,"message":"Connection rate limits exceeded"},"id":1}`))
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok.Add(1)
		w.Write([]byte(`{"jsonrpc":"2.0","result":42,"id":1}`))
	}))
	defer good.Close()
	c := rpc.NewWithCustomRPCClient(New(bad.URL + "," + good.URL))
	for i := 0; i < 4; i++ {
		slot, err := c.GetSlot(context.Background(), rpc.CommitmentConfirmed)
		if err != nil || slot != 42 {
			t.Fatalf("call %d: slot %d err %v", i, slot, err)
		}
	}
	if ok.Load() != 4 {
		t.Fatalf("good endpoint answered %d of 4", ok.Load())
	}
	if limited.Load() == 0 || limited.Load() == 4 {
		t.Fatalf("calls should alternate start endpoints; rate-limited endpoint hit %d times", limited.Load())
	}
}

func TestPoolReturnsRequestErrors(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32002,"message":"Transaction simulation failed"},"id":1}`))
	}))
	defer srv.Close()
	c := rpc.NewWithCustomRPCClient(New(srv.URL + "," + srv.URL))
	if _, err := c.GetSlot(context.Background(), rpc.CommitmentConfirmed); err == nil {
		t.Fatal("expected the request error")
	}
	if hits.Load() != 1 {
		t.Fatalf("a request error must not be retried elsewhere: %d hits", hits.Load())
	}
}

func TestPoolMovesPastStalledEndpoint(t *testing.T) {
	AttemptTimeout = 300 * time.Millisecond
	defer func() { AttemptTimeout = 20 * time.Second }()
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer stall.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"jsonrpc":"2.0","result":7,"id":1}`))
	}))
	defer good.Close()
	p := New(stall.URL + "," + good.URL)
	c := rpc.NewWithCustomRPCClient(p)
	t0 := time.Now()
	slot, err := c.GetSlot(context.Background(), rpc.CommitmentConfirmed)
	if err != nil || slot != 7 {
		t.Fatalf("slot %d err %v", slot, err)
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("took %v: the stalled endpoint was not abandoned", d)
	}
}
