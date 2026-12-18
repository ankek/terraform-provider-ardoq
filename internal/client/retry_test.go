package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func countingServer(t *testing.T, status int, delay time.Duration) (*Client, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "token", "", "test", 200*time.Millisecond, 2)
	if err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

// A batch write that fails with 5xx may have been committed: no retry.
func TestBatchNotRetriedOn5xx(t *testing.T) {
	c, calls := countingServer(t, http.StatusBadGateway, 0)
	_, err := c.Batch(context.Background(), &BatchRequest{Components: &BatchOperations{Create: []BatchCreate{{Body: map[string]interface{}{}}}}})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) {
		t.Fatalf("expected OutcomeUnknownError, got %v", err)
	}
	if *calls != 1 {
		t.Fatalf("batch was sent %d times, want 1", *calls)
	}
}

// A batch write that times out may have been committed: no retry.
func TestBatchNotRetriedOnTimeout(t *testing.T) {
	c, calls := countingServer(t, http.StatusOK, 2*time.Second)
	_, err := c.Batch(context.Background(), &BatchRequest{})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) {
		t.Fatalf("expected OutcomeUnknownError, got %v", err)
	}
	if *calls != 1 {
		t.Fatalf("batch was sent %d times, want 1", *calls)
	}
}

// Cancelling a batch mid-flight (Ctrl-C) leaves its outcome unknown.
func TestBatchCancelledIsOutcomeUnknown(t *testing.T) {
	c, calls := countingServer(t, http.StatusOK, 2*time.Second)
	c.timeout = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := c.Batch(ctx, &BatchRequest{})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) || *calls != 1 {
		t.Fatalf("want one call and OutcomeUnknownError, got %d calls, err %v", *calls, err)
	}
}

// A 2xx batch response that cannot be decoded: applied, result unknown.
func TestBatchUndecodableResponseIsOutcomeUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "token", "", "test", time.Second, 2)
	_, err := c.Batch(context.Background(), &BatchRequest{})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) {
		t.Fatalf("expected OutcomeUnknownError, got %v", err)
	}
}

// REST create is not idempotent either.
func TestCreateNotRetriedOn5xx(t *testing.T) {
	c, calls := countingServer(t, http.StatusServiceUnavailable, 0)
	_, err := c.CreateEntity(context.Background(), "/api/v2/components", map[string]interface{}{})
	var unknown *OutcomeUnknownError
	if !errors.As(err, &unknown) || *calls != 1 {
		t.Fatalf("want one call and OutcomeUnknownError, got %d calls, err %v", *calls, err)
	}
}

// 429 means the request was rejected before running: safe to retry.
func TestBatchRetriedOn429(t *testing.T) {
	c, calls := countingServer(t, http.StatusTooManyRequests, 0)
	_, err := c.Batch(context.Background(), &BatchRequest{})
	var unknown *OutcomeUnknownError
	if errors.As(err, &unknown) {
		t.Fatalf("429 should not be an unknown outcome: %v", err)
	}
	if *calls != 3 {
		t.Fatalf("expected 1 call + 2 retries, got %d", *calls)
	}
}

// Reads and the expand dry run are still retried on 5xx.
func TestSafeRequestsRetriedOn5xx(t *testing.T) {
	c, calls := countingServer(t, http.StatusBadGateway, 0)
	if _, err := c.GetEntity(context.Background(), "/api/v2/components", "x"); err == nil {
		t.Fatal("expected error")
	}
	if *calls != 3 {
		t.Fatalf("GET: expected 3 calls, got %d", *calls)
	}
	atomic.StoreInt32(calls, 0)
	if _, err := c.BatchExpand(context.Background(), &BatchRequest{}); err == nil {
		t.Fatal("expected error")
	}
	if *calls != 3 {
		t.Fatalf("expand: expected 3 calls, got %d", *calls)
	}
}

func TestBatchTimeoutScalesWithOperations(t *testing.T) {
	c := &Client{timeout: 30 * time.Second}
	small := &BatchRequest{Components: &BatchOperations{Create: make([]BatchCreate, 10)}}
	if got := c.batchTimeout(small); got != 30*time.Second+100*time.Millisecond {
		t.Fatalf("small batch timeout %v", got)
	}
	big := &BatchRequest{
		Components: &BatchOperations{Create: make([]BatchCreate, 5000), Delete: make([]BatchDelete, 1000)},
		References: &BatchOperations{Upsert: make([]BatchUpsert, 4000)},
	}
	if big.Operations() != 10000 {
		t.Fatalf("operations = %d", big.Operations())
	}
	if got := c.batchTimeout(big); got != 130*time.Second {
		t.Fatalf("big batch timeout %v", got)
	}
	huge := &BatchRequest{Components: &BatchOperations{Create: make([]BatchCreate, 1_000_000)}}
	if got := c.batchTimeout(huge); got != maxBatchTimeout {
		t.Fatalf("huge batch timeout %v, want cap %v", got, maxBatchTimeout)
	}
}
