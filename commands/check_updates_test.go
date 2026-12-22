package commands

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUpdateCheckRequestsHaveATimeout(t *testing.T) {
	originalTransport, originalVersion := http.DefaultTransport, CurrentCLIVersion
	t.Cleanup(func() {
		http.DefaultTransport, CurrentCLIVersion = originalTransport, originalVersion
		versionAlreadyChecked = false
	})

	hasDeadline := map[string]bool{}
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_, hasDeadline[r.URL.Host] = r.Context().Deadline()
		body := `{"format": "notes"}`
		if r.URL.Host == "api.github.com" {
			body = `[{"name": "v9999.0.0", "assets": [{
				"name": "cli-message.json",
				"browser_download_url": "https://assets.example/cli-message.json"
			}]}]`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	CurrentCLIVersion = "v1.0.0"
	versionAlreadyChecked = false
	CheckVersion(true, false)

	assert.Equal(t, map[string]bool{"api.github.com": true, "assets.example": true}, hasDeadline)
}
