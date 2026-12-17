package actions

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConfiguredProjectSlug(t *testing.T) {
	tests := []struct {
		name     string
		flag     string
		slugs    []string
		wantSlug string
		wantOK   bool
	}{
		{
			name:     "single key without flag",
			slugs:    []string{"Tenderly/krc-claude"},
			wantSlug: "Tenderly/krc-claude",
			wantOK:   true,
		},
		{
			name:  "several keys without flag",
			slugs: []string{"Tenderly/krc-claude", "Tenderly/other"},
		},
		{
			name: "no keys without flag",
		},
		{
			name:     "flag matches full key",
			flag:     "Tenderly/other",
			slugs:    []string{"Tenderly/krc-claude", "Tenderly/other"},
			wantSlug: "Tenderly/other",
			wantOK:   true,
		},
		{
			name:     "flag matches full key ignoring case",
			flag:     "tenderly/KRC-claude",
			slugs:    []string{"Tenderly/krc-claude"},
			wantSlug: "Tenderly/krc-claude",
			wantOK:   true,
		},
		{
			name:     "flag matches project part of one key",
			flag:     "krc-claude",
			slugs:    []string{"Tenderly/krc-claude", "Tenderly/other"},
			wantSlug: "Tenderly/krc-claude",
			wantOK:   true,
		},
		{
			name:     "flag matches key without account",
			flag:     "krc-claude",
			slugs:    []string{"krc-claude"},
			wantSlug: "krc-claude",
			wantOK:   true,
		},
		{
			name:  "flag matches project part of several keys",
			flag:  "krc-claude",
			slugs: []string{"Tenderly/krc-claude", "Other/krc-claude"},
		},
		{
			name:  "flag matches no key",
			flag:  "My Project",
			slugs: []string{"Tenderly/krc-claude"},
		},
		{
			name: "flag without keys",
			flag: "Tenderly/krc-claude",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slug, ok := configuredProjectSlug(tt.flag, tt.slugs)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantSlug, slug)
		})
	}
}
