package call

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tenderly/tenderly-cli/config"
	"github.com/tenderly/tenderly-cli/rest/client"
)

const (
	testActionPath  = "/api/v1/account/acme/project/bots/actions/action/action-id"
	testVersionPath = testActionPath + "/version/version-id"
)

// serveActions answers the given paths and points the CLI to the test server.
func serveActions(t *testing.T, statusCode int, bodies map[string]string) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "test-key", r.Header.Get("x-access-key"))
		body, ok := bodies[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	// Names of files that don't exist, so that the test never reads the config
	// of the user who runs it.
	config.GlobalConfigName = "config-of-the-action-calls-test"
	config.ProjectConfigName = "project-of-the-action-calls-test"
	config.ProjectDirectory = t.TempDir()
	config.Init()
	config.SetGlobalConfig("api_base", server.URL)
	config.SetGlobalConfig(config.AccessKey, "test-key")
	config.SetGlobalConfig(config.AccountID, "acme")
}

func TestGetVersionDeploy(t *testing.T) {
	serveActions(t, http.StatusOK, map[string]string{
		testVersionPath: `{"id":"version-id","trigger":{"type":"new"},"deployRequested":false,"deployError":"the reason"}`,
	})

	version, err := NewActionCalls().GetVersionDeploy("acme/bots", "action-id", "version-id")

	require.NoError(t, err)
	assert.False(t, version.DeployRequested)
	require.NotNil(t, version.DeployError)
	assert.Equal(t, "the reason", *version.DeployError)
}

func TestGetVersionDeployOfProjectWithoutAccount(t *testing.T) {
	serveActions(t, http.StatusOK, map[string]string{
		testVersionPath: `{"deployRequested":true,"deployError":null}`,
	})

	version, err := NewActionCalls().GetVersionDeploy("bots", "action-id", "version-id")

	require.NoError(t, err)
	assert.True(t, version.DeployRequested)
	assert.Nil(t, version.DeployError)
}

func TestGetActionDeploy(t *testing.T) {
	serveActions(t, http.StatusOK, map[string]string{
		testActionPath: `{"id":"action-id","status":"DEPLOYED","version":{"id":"version-id"}}`,
	})

	action, err := NewActionCalls().GetActionDeploy("acme/bots", "action-id")

	require.NoError(t, err)
	assert.True(t, action.IsDeployed("version-id"))
	assert.False(t, action.IsDeployed("another-version"))
}

func TestGetVersionDeployReturnsAPIError(t *testing.T) {
	serveActions(t, http.StatusTooManyRequests, map[string]string{
		testVersionPath: `{"error":{"slug":"too_many_requests","message":"Slow down"}}`,
	})

	_, err := NewActionCalls().GetVersionDeploy("acme/bots", "action-id", "version-id")

	var statusErr *client.StatusError
	require.True(t, errors.As(err, &statusErr))
	assert.Equal(t, http.StatusTooManyRequests, statusErr.StatusCode)
	assert.Equal(t, "too_many_requests", statusErr.Slug)
	assert.Equal(t, "Slow down", statusErr.Message)
}
