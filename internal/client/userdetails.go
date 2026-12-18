package client

import (
	"bytes"
	"encoding/json"
)

// UserDetailKeys are the user names and emails Ardoq returns in the `_meta`
// object of every entity. With Client.OmitUserDetails they are removed from
// all responses before decoding, so they never reach Terraform state.
var UserDetailKeys = []string{"createdByName", "createdByEmail", "lastModifiedByName", "lastModifiedByEmail"}

// scrubUserDetails removes UserDetailKeys from every `_meta` object in a JSON
// document. Bodies without such keys, or that are not valid JSON, are returned
// unchanged.
func scrubUserDetails(b []byte) []byte {
	if !bytes.Contains(b, []byte("ByName")) && !bytes.Contains(b, []byte("ByEmail")) {
		return b
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // keep numbers exactly as sent
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return b
	}
	if !removeUserDetails(v) {
		return b
	}
	out, err := json.Marshal(v)
	if err != nil {
		return b
	}
	return out
}

func removeUserDetails(v interface{}) (changed bool) {
	switch t := v.(type) {
	case map[string]interface{}:
		if meta, ok := t["_meta"].(map[string]interface{}); ok {
			for _, k := range UserDetailKeys {
				if _, ok := meta[k]; ok {
					delete(meta, k)
					changed = true
				}
			}
		}
		for _, child := range t {
			if removeUserDetails(child) {
				changed = true
			}
		}
	case []interface{}:
		for _, child := range t {
			if removeUserDetails(child) {
				changed = true
			}
		}
	}
	return changed
}
