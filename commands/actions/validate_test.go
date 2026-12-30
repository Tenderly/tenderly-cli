package actions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tenderly/tenderly-cli/config"
)

func TestRunValidationProjectFlag(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tenderly.yaml"), []byte(`
actions:
  account/my-project:
    runtime: v2
    sources: actions
    specs: {}
`), 0o600))

	// keep config.Init away from the test flags and the real home directory
	args, projectDirectory := os.Args, config.ProjectDirectory
	t.Cleanup(func() {
		os.Args, config.ProjectDirectory, actionsProjectName = args, projectDirectory, ""
	})
	os.Args = args[:1]
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	config.ProjectDirectory = dir
	config.Init()

	for _, name := range []string{"account/my-project", "my-project", "My-Project"} {
		actionsProjectName = name
		assert.Equal(t, &validateOutput{Valid: true}, runValidation(), name)
	}

	actionsProjectName = "other"
	assert.Equal(t, []string{"project other not found in tenderly.yaml"}, runValidation().SchemaErrors)
}
