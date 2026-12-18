package client

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Batch API (POST /api/v2/batch). All operations in one request are executed
// within a single transaction: if any operation fails, nothing is changed.
// POST /api/v2/batch/expand performs a dry run and returns the expanded request.

const (
	batchPath       = "/api/v2/batch"
	batchExpandPath = "/api/v2/batch/expand"
)

// IfVersionMatchLatest can be used as BatchUpdate.IfVersionMatch to skip the
// optimistic concurrency check.
const IfVersionMatchLatest = "latest"

type BatchRequest struct {
	Options    *BatchOptions                     `json:"options,omitempty"`
	Aliases    map[string]map[string]interface{} `json:"aliases,omitempty"`
	Components *BatchOperations                  `json:"components,omitempty"`
	References *BatchOperations                  `json:"references,omitempty"`
}

type BatchOptions struct {
	// RespondWithEntities includes the full entity body of created/updated
	// entities in the response.
	RespondWithEntities bool `json:"respondWithEntities,omitempty"`
}

type BatchOperations struct {
	Create []BatchCreate `json:"create,omitempty"`
	Update []BatchUpdate `json:"update,omitempty"`
	Upsert []BatchUpsert `json:"upsert,omitempty"`
	Delete []BatchDelete `json:"delete,omitempty"`
}

type BatchCreate struct {
	BatchID string                 `json:"batchId,omitempty"`
	Body    map[string]interface{} `json:"body"`
}

type BatchUpsert struct {
	BatchID  string                 `json:"batchId,omitempty"`
	UniqueBy []string               `json:"uniqueBy"`
	Body     map[string]interface{} `json:"body"`
}

type BatchUpdate struct {
	ID string `json:"id"`
	// IfVersionMatch is either a positive integer version or "latest".
	IfVersionMatch interface{}            `json:"ifVersionMatch"`
	Body           map[string]interface{} `json:"body"`
}

type BatchDelete struct {
	ID    string                 `json:"id,omitempty"`
	Match map[string]interface{} `json:"match,omitempty"`
}

type BatchResponse struct {
	Components BatchResult `json:"components"`
	References BatchResult `json:"references"`
}

type BatchResult struct {
	Created []BatchResultItem `json:"created"`
	Updated []BatchResultItem `json:"updated"`
	Deleted []BatchResultItem `json:"deleted"`
}

type BatchResultItem struct {
	ID      string                 `json:"id"`
	BatchID string                 `json:"batchId,omitempty"`
	Body    map[string]interface{} `json:"body,omitempty"`
}

// FindUpserted locates the result of a create/upsert operation. Upserts are
// reported under either "created" or "updated". The API documents batchId only
// on created items, so if no batchId matches and the result contains exactly
// one created/updated item, that item is returned.
func (r BatchResult) FindUpserted(batchID string) (item BatchResultItem, created bool, err error) {
	if batchID != "" {
		for _, it := range r.Created {
			if it.BatchID == batchID {
				return it, true, nil
			}
		}
		for _, it := range r.Updated {
			if it.BatchID == batchID {
				return it, false, nil
			}
		}
	}
	switch {
	case len(r.Created) == 1 && len(r.Updated) == 0:
		return r.Created[0], true, nil
	case len(r.Updated) == 1 && len(r.Created) == 0:
		return r.Updated[0], false, nil
	}
	return BatchResultItem{}, false, fmt.Errorf("Ardoq's batch response does not contain a result for %q (created=%d, updated=%d); run terraform plan to check the state, and report it as a provider bug if it keeps happening",
		batchID, len(r.Created), len(r.Updated))
}

// Batch executes a batch request transactionally.
func (c *Client) Batch(ctx context.Context, req *BatchRequest) (*BatchResponse, error) {
	var out BatchResponse
	if err := c.doWithTimeout(ctx, http.MethodPost, batchPath, nil, req, &out, c.batchTimeout(req)); err != nil {
		return nil, err
	}
	return &out, nil
}

// BatchExpand performs a dry run: upserts are resolved to create/update and
// match-deletes to concrete ids. Nothing is written.
func (c *Client) BatchExpand(ctx context.Context, req *BatchRequest) (*BatchRequest, error) {
	var out BatchRequest
	if err := c.doWithTimeout(ctx, http.MethodPost, batchExpandPath, nil, req, &out, c.batchTimeout(req)); err != nil {
		return nil, err
	}
	return &out, nil
}

// Batch requests are not size-limited by the API (measured 2026-12-01 in the
// sandbox: 3,000 component creates took ~5 s; /batch/expand accepted 20,000),
// but their duration grows with the number of operations. The per-request
// timeout is the configured timeout plus perBatchOperation per operation,
// capped at maxBatchTimeout.
const (
	perBatchOperation = 10 * time.Millisecond
	maxBatchTimeout   = 15 * time.Minute
)

// Operations counts the operations in a batch request.
func (r *BatchRequest) Operations() int {
	n := 0
	for _, ops := range []*BatchOperations{r.Components, r.References} {
		if ops != nil {
			n += len(ops.Create) + len(ops.Update) + len(ops.Upsert) + len(ops.Delete)
		}
	}
	return n
}

func (c *Client) batchTimeout(req *BatchRequest) time.Duration {
	t := c.timeout + time.Duration(req.Operations())*perBatchOperation
	if t > maxBatchTimeout {
		t = maxBatchTimeout
	}
	if t < c.timeout {
		t = c.timeout
	}
	return t
}
