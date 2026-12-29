package client

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/tenderly/tenderly-cli/config"
)

// getTimeout limits one attempt of Get. Without it a connection that hangs
// would block a caller that wants to try again.
const getTimeout = 30 * time.Second

// StatusError is a response with a status code other than 2xx.
type StatusError struct {
	StatusCode int
	Slug       string
	Message    string
}

func (e *StatusError) Error() string {
	if e.Slug == "" {
		return fmt.Sprintf("status code %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("status code %d: %s (%s)", e.StatusCode, e.Message, e.Slug)
}

// Get sends a GET request and returns every failure to the caller. Request
// ends the program on a failure, so it can't be used by a caller that has to
// try again. A response with a status code other than 2xx is a *StatusError.
func Get(path string) ([]byte, error) {
	requestURL := resolveRequestURL(resolveApiBaseURL(), path)
	req, err := http.NewRequest(http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, errors.Wrap(err, "create request")
	}

	req.Header.Set("User-Agent", userAgent)
	if key := config.GetAccessKey(); key != "" {
		req.Header.Set("x-access-key", key)
	} else if token := config.GetToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	logrus.WithField("request_url", requestURL).Debug("Making request")

	httpClient := http.Client{Timeout: getTimeout}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, errors.Wrap(err, "make request")
	}
	defer func() {
		_ = res.Body.Close()
	}()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, errors.Wrap(err, "read response body")
	}
	logrus.WithField("response_body", string(data)).Debug("Got response with body")

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		slug, message := extractApiError(data, res.Status)
		return nil, &StatusError{StatusCode: res.StatusCode, Slug: slug, Message: message}
	}

	return data, nil
}
