package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

// Shared plumbing for the plugin-framework set resources.

const privateVersionsKey = "versions"

var objectAsOptions = basetypes.ObjectAsOptions{}

// privateGetter / privateSetter match the framework's private state
// accessors on requests and responses.
type privateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}
type privateSetter interface {
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// Entity versions are kept in private state (not visible in plans): they
// change on every update and are only needed for ifVersionMatch.
func getVersions(ctx context.Context, p privateGetter) map[string]int64 {
	out := map[string]int64{}
	if p == nil {
		return out
	}
	b, _ := p.GetKey(ctx, privateVersionsKey)
	if len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func setVersions(ctx context.Context, p privateSetter, v map[string]int64) diag.Diagnostics {
	b, _ := json.Marshal(v)
	return p.SetKey(ctx, privateVersionsKey, b)
}

func ifVersionMatchFor(c *client.Client, versions map[string]int64, key string) interface{} {
	n := versions[key]
	if c.VersionConflictStrategy == client.VersionStrategyLatest || n <= 0 {
		return client.IfVersionMatchLatest
	}
	return n
}

func versionOf(body map[string]interface{}) (int64, bool) {
	if v, ok := body["_version"].(float64); ok {
		return int64(v), true
	}
	return 0, false
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func configureClient(req resource.ConfigureRequest, resp *resource.ConfigureResponse) *client.Client {
	if req.ProviderData == nil {
		return nil
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *client.Client, got %T. This is a provider bug; please report it.", req.ProviderData))
		return nil
	}
	return c
}

// --- value helpers ---

func known(v interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !v.IsNull() && !v.IsUnknown()
}

// strFromServer maps an API string to state, keeping "null" when Terraform
// does not manage the attribute and the server value is empty.
func strFromServer(prior types.String, server interface{}) types.String {
	s, _ := server.(string)
	if s == "" {
		if prior.IsNull() || prior.ValueString() == "" {
			return prior
		}
		return types.StringNull()
	}
	return types.StringValue(s)
}

// customFieldsFromServer keeps only the keys managed in prior state. The
// prior string is kept when it is JSON-equivalent, so formatting from
// configuration does not cause diffs.
func customFieldsFromServer(prior types.String, server interface{}) types.String {
	if prior.IsNull() || prior.IsUnknown() {
		return prior
	}
	priorMap, err := parseJSONObject(prior.ValueString())
	if err != nil {
		return prior
	}
	all, _ := server.(map[string]interface{})
	managed := map[string]interface{}{}
	for k := range priorMap {
		if v, ok := all[k]; ok && v != nil {
			managed[k] = v
		}
	}
	if jsonEqual(priorMap, managed) {
		return prior
	}
	return types.StringValue(rawJSON(managed))
}

func jsonEqual(a, b interface{}) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	var x, y interface{}
	_ = json.Unmarshal(ab, &x)
	_ = json.Unmarshal(bb, &y)
	return reflect.DeepEqual(x, y)
}

// customFieldsDiff returns the customFields body for an update: changed and
// added keys with their values, removed keys as null. ok=false if nothing
// changed.
func customFieldsDiff(oldS, newS types.String) (map[string]interface{}, bool, error) {
	oldM, _ := parseJSONObject(oldS.ValueString())
	newM, err := parseJSONObject(newS.ValueString())
	if err != nil {
		return nil, false, fmt.Errorf("custom_fields contains invalid JSON: %w", err)
	}
	out := map[string]interface{}{}
	for k, v := range newM {
		if ov, ok := oldM[k]; !ok || !jsonEqual(ov, v) {
			out[k] = v
		}
	}
	for k := range oldM {
		if _, ok := newM[k]; !ok {
			out[k] = nil
		}
	}
	return out, len(out) > 0, nil
}

// putString adds an attribute to a create body when set.
func putString(body map[string]interface{}, apiKey string, v types.String) {
	if known(v) && v.ValueString() != "" {
		body[apiKey] = v.ValueString()
	}
}

// diffString adds a changed attribute to an update body. A removed value is
// sent as clear (nil for nullable fields); skipClear leaves it untouched for
// fields the API cannot clear.
func diffString(body map[string]interface{}, apiKey string, oldV, newV types.String, skipClear bool) {
	o, n := oldV.ValueString(), newV.ValueString()
	if o == n {
		return
	}
	if n == "" {
		if !skipClear {
			body[apiKey] = nil
		}
		return
	}
	body[apiKey] = n
}

// --- unique_by adoption through /batch/expand ---

// uniqueSignature extracts the uniqueBy values from a request body.
func uniqueSignature(uniqueBy []string, body map[string]interface{}) string {
	parts := make([]string, 0, len(uniqueBy))
	for _, f := range uniqueBy {
		var v interface{}
		switch {
		case strings.HasPrefix(f, "customFields."):
			cf, _ := body["customFields"].(map[string]interface{})
			v = cf[strings.TrimPrefix(f, "customFields.")]
		case strings.Contains(f, "."):
			continue // derived fields such as source.rootWorkspace are not in the body
		default:
			v = body[f]
		}
		parts = append(parts, fmt.Sprintf("%s=%v", f, v))
	}
	sort.Strings(parts)
	return strings.Join(parts, "&")
}

type adoption struct {
	ID             string
	IfVersionMatch interface{}
}

// resolveUpserts dry-runs upserts with /batch/expand to learn which new
// items match existing entities. It returns key -> adoption for matched
// items; unmatched items are created. Running upserts through expand (rather
// than sending them) lets the final request mix creates, updates and deletes
// in one transaction, which the Batch API does not allow together with
// upserts, and maps results back to keys (upsert results for updated
// entities carry no batchId).
func resolveUpserts(ctx context.Context, c *client.Client, entity string, uniqueBy []string, bodies map[string]map[string]interface{}) (map[string]adoption, error) {
	if len(bodies) == 0 {
		return map[string]adoption{}, nil
	}
	sigToKey := map[string]string{}
	keys := make([]string, 0, len(bodies))
	for k := range bodies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ops := &client.BatchOperations{}
	for _, k := range keys {
		sig := uniqueSignature(uniqueBy, bodies[k])
		if other, dup := sigToKey[sig]; dup {
			return nil, fmt.Errorf("%s keys %q and %q have the same unique_by values (%s); give each key a different value", entity, other, k, sig)
		}
		sigToKey[sig] = k
		ops.Upsert = append(ops.Upsert, client.BatchUpsert{BatchID: k, UniqueBy: uniqueBy, Body: bodies[k]})
	}
	req := &client.BatchRequest{}
	if entity == "component" {
		req.Components = ops
	} else {
		req.References = ops
	}
	exp, err := c.BatchExpand(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("resolving unique_by with /batch/expand: %w", err)
	}
	res := exp.Components
	if entity != "component" {
		res = exp.References
	}
	out := map[string]adoption{}
	if res == nil {
		return out, nil
	}
	seen := map[string]string{}
	for _, u := range res.Update {
		key, ok := sigToKey[uniqueSignature(uniqueBy, u.Body)]
		if !ok {
			return nil, fmt.Errorf("could not map adopted %s %s back to a key; this is a provider bug, please report it", entity, u.ID)
		}
		if other, dup := seen[u.ID]; dup {
			return nil, fmt.Errorf("%s keys %q and %q both match existing %s %s; give them different unique_by values or remove one", entity, other, key, entity, u.ID)
		}
		seen[u.ID] = key
		out[key] = adoption{ID: u.ID, IfVersionMatch: u.IfVersionMatch}
	}
	return out, nil
}

// warnAdoptions previews unique_by adoption at plan time (2.7): it dry-runs the
// upserts of new keys with /batch/expand and adds a plan warning that lists
// the keys that will adopt an existing entity instead of creating one. It
// does not change the plan (planned ids stay unknown), because a match can
// change between plan and apply; apply resolves adoption again. Failures are
// reported as warnings because apply repeats the check and fails there.
func warnAdoptions(ctx context.Context, c *client.Client, entity string, uniqueBy []string, bodies map[string]map[string]interface{}, diags *diag.Diagnostics) {
	if summary, detail, ok := adoptionWarning(ctx, c, entity, uniqueBy, bodies); ok {
		diags.AddWarning(summary, detail)
	}
}

// adoptionWarning returns the text of the unique_by adoption warning shared
// by the set resources and the single resources (see adoptPreviewServer).
// ok is false when there is nothing to warn about.
func adoptionWarning(ctx context.Context, c *client.Client, entity string, uniqueBy []string, bodies map[string]map[string]interface{}) (summary, detail string, ok bool) {
	if c == nil || len(uniqueBy) == 0 || len(bodies) == 0 {
		return "", "", false
	}
	adopted, err := resolveUpserts(ctx, c, entity, uniqueBy, bodies)
	if err != nil {
		return "Could not preview unique_by adoption", withHint(err) + "\n\nApply checks unique_by again.", true
	}
	if len(adopted) == 0 {
		return "", "", false
	}
	lines := make([]string, 0, len(adopted))
	for _, k := range sortedKeys(adopted) {
		lines = append(lines, fmt.Sprintf("%s -> existing %s %s", k, entity, adopted[k].ID))
	}
	return fmt.Sprintf("unique_by will adopt existing %ss", entity),
		fmt.Sprintf("Applying this plan adopts %d existing %s(s) instead of creating new ones, and overwrites their fields with this configuration:\n  %s",
			len(adopted), entity, strings.Join(lines, "\n  ")), true
}

// batchFailureDetail explains a failed batch write. The Batch API is
// transactional, so an error response means nothing changed, unless the
// outcome is unknown (timeout, network error, 5xx): then the whole batch may
// have been applied, and entities it created are not in Terraform state.
func batchFailureDetail(err error) string {
	var unknown *client.OutcomeUnknownError
	if errors.As(err, &unknown) {
		return err.Error() + "\n\nThe Batch API is transactional: either all or none of the changes were applied. " +
			"If they were applied, entities created by this apply exist in Ardoq but are not in Terraform state; " +
			"delete them, or adopt them with unique_by, before applying again. " +
			"For very large sets, consider raising timeout_seconds."
	}
	return withHint(err) + "\n\nThe Batch API is transactional: no changes were made."
}

// --- concurrent GETs ---

// getMany fetches entities by id with limited concurrency. Missing (404)
// entities are absent from the result.
func getMany(ctx context.Context, c *client.Client, basePath string, ids []string) (map[string]map[string]interface{}, error) {
	out := map[string]map[string]interface{}{}
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			e, err := c.GetEntity(ctx, basePath, id)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == 404 {
					return
				}
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			out[id] = e
		}()
	}
	wg.Wait()
	return out, firstErr
}

// batchResultIndex maps a batch result to keys: created items by batchId,
// updated items by id.
func batchResultIndex(res client.BatchResult, idToKey map[string]string) (ids map[string]string, versions map[string]int64) {
	ids = map[string]string{}
	versions = map[string]int64{}
	for _, it := range res.Created {
		if it.BatchID == "" {
			continue
		}
		ids[it.BatchID] = it.ID
		if v, ok := versionOf(it.Body); ok {
			versions[it.BatchID] = v
		}
	}
	for _, it := range res.Updated {
		if k, ok := idToKey[it.ID]; ok {
			ids[k] = it.ID
			if v, ok := versionOf(it.Body); ok {
				versions[k] = v
			}
		}
	}
	return ids, versions
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
