package provider

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/ankek/terraform-provider-ardoq/internal/client"
)

func TestAPIHint(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string // substring; "" means no hint
	}{
		{"401", &client.APIError{StatusCode: 401}, "ARDOQ_API_TOKEN"},
		{"403", &client.APIError{StatusCode: 403}, "permissions"},
		{"404", &client.APIError{StatusCode: 404}, "Check that the id exists"},
		{"409", &client.APIError{StatusCode: 409}, "version_conflict_strategy"},
		{"422", &client.APIError{StatusCode: 422}, "type ids"},
		{"429", &client.APIError{StatusCode: 429}, "-parallelism=1"},
		{"503", &client.APIError{StatusCode: 503}, "server error"},
		{"wrapped", fmt.Errorf("resolving: %w", &client.APIError{StatusCode: 401}), "ARDOQ_API_TOKEN"},
		{"network", &url.Error{Op: "Post", URL: "https://x", Err: errors.New("dial tcp: no such host")}, "base_url"},
		{"outcome unknown has its own text", &client.OutcomeUnknownError{Err: &client.APIError{StatusCode: 502}}, ""},
		{"plain error", errors.New("no component matched the filters"), ""},
	}
	for _, c := range cases {
		got := apiHint(c.err)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: apiHint = %q, want it to contain %q", c.name, got, c.want)
		}
	}
}
