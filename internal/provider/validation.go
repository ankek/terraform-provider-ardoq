package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var oidRegex = regexp.MustCompile(`^[0-9a-fA-F]{24}$`)

func validateOID(v interface{}, k string) (ws []string, errors []error) {
	s, ok := v.(string)
	if !ok {
		return nil, []error{fmt.Errorf("%s must be a string", k)}
	}
	if s == "" {
		return nil, nil
	}
	if !oidRegex.MatchString(s) {
		return nil, []error{fmt.Errorf("%s must be a valid Ardoq OID (24 hex chars)", k)}
	}
	return nil, nil
}

// normalizeUniqueByKey converts a unique_by entry written in Terraform style
// (snake_case) or Ardoq API style (camelCase) into the API form.
func normalizeUniqueByKey(k string) string {
	switch {
	case k == "root_workspace":
		return "rootWorkspace"
	case k == "source.root_workspace":
		return "source.rootWorkspace"
	case strings.HasPrefix(k, "custom_fields."):
		return "customFields." + strings.TrimPrefix(k, "custom_fields.")
	}
	return k
}

// normalizeUniqueBy validates a unique_by list against the combinations the
// Ardoq Batch API accepts for the given entity ("component" or "reference")
// and returns it in API form, plus the custom field name if one is used.
func normalizeUniqueBy(entity string, in []string) (out []string, customField string, err error) {
	set := map[string]bool{}
	for _, raw := range in {
		k := normalizeUniqueByKey(strings.TrimSpace(raw))
		if strings.HasPrefix(k, "customFields.") {
			name := strings.TrimPrefix(k, "customFields.")
			if name == "" {
				return nil, "", fmt.Errorf("unique_by: %q is missing the custom field name", raw)
			}
			if customField != "" {
				return nil, "", fmt.Errorf("unique_by: only one custom field may be used; remove the extra custom_fields.<field> entries")
			}
			customField = name
			k = "customFields.*"
		}
		set[k] = true
		out = append(out, normalizeUniqueByKey(strings.TrimSpace(raw)))
	}
	sort.Strings(out)

	var allowed [][]string
	var help string
	switch entity {
	case "component":
		allowed = [][]string{{"name", "rootWorkspace"}, {"customFields.*", "rootWorkspace"}}
		help = `["name", "root_workspace"] or ["custom_fields.<field>", "root_workspace"]`
	case "reference":
		allowed = [][]string{{"source", "type"}, {"target", "type"}, {"source", "target", "type"}, {"customFields.*", "source.rootWorkspace"}}
		help = `["source", "type"], ["target", "type"], ["source", "target", "type"] or ["custom_fields.<field>", "source.root_workspace"]`
	default:
		return nil, "", fmt.Errorf("unique_by is not supported for %s", entity)
	}
	for _, combo := range allowed {
		if len(combo) != len(set) {
			continue
		}
		match := true
		for _, k := range combo {
			if !set[k] {
				match = false
				break
			}
		}
		if match {
			return out, customField, nil
		}
	}
	return nil, "", fmt.Errorf("unique_by %v is not a combination supported by the Ardoq Batch API for %ss; use %s", in, entity, help)
}
