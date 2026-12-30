package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tenderly/tenderly-cli/config"
)

func loadProjectConfig(t *testing.T, content string) {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tenderly.yaml"), []byte(content), 0o600))

	// keep config.Init away from the test flags and the real home directory
	args, projectDirectory := os.Args, config.ProjectDirectory
	t.Cleanup(func() { os.Args, config.ProjectDirectory = args, projectDirectory })
	os.Args = args[:1]
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	config.ProjectDirectory = dir
	config.Init()
}

func TestGetProjectConfiguration(t *testing.T) {
	loadProjectConfig(t, `
projects:
  with-networks:
    networks:
      - "1"
      - 5
  no-value:
  commented-out-networks:
    networks:
    # - "1"
  empty-networks:
    networks: []
  other-property:
    description: test
`)

	projects, err := GetProjectConfiguration()
	require.NoError(t, err)

	assert.Equal(t, ProjectConfigurationMap{
		"with-networks":          {Networks: []string{"1", "5"}},
		"no-value":               {},
		"commented-out-networks": {},
		"empty-networks":         {},
		"other-property":         {},
	}, projects)
}
