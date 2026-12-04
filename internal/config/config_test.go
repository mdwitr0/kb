package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mdwitr0/kb/internal/config"
	kberrors "github.com/mdwitr0/kb/internal/errors"
)

func TestFindRootAndLoadSave(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "services", "api", "internal")
	require.NoError(t, os.MkdirAll(nested, 0o755))

	_, err := config.FindRoot(nested)
	assert.ErrorIs(t, err, kberrors.ErrConfigNotFound)

	cfg := config.Default("demo")
	require.NoError(t, config.Save(root, cfg))

	found, err := config.FindRoot(nested)
	require.NoError(t, err)
	assert.Equal(t, root, found)

	loaded, err := config.Load(root)
	require.NoError(t, err)
	assert.Equal(t, "demo", loaded.Project)
	assert.True(t, loaded.HasDomain("platform"))
}

func TestLoadValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		yamlRaw string
		wantErr error
	}{
		{
			name:    "unknown field rejected",
			yamlRaw: "project: demo\nunknown_key: 123\n",
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name:    "empty domains rejected",
			yamlRaw: "project: demo\ndomains: []\n",
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name: "duplicate domain rejected",
			yamlRaw: `project: demo
domains:
  - id: ads
    title: Ads
  - id: ads
    title: Duplicate
`,
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name: "invalid domain id with path traversal rejected",
			yamlRaw: `project: demo
domains:
  - id: "../evil"
    title: Evil
`,
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name: "path traversal in kb_dir rejected",
			yamlRaw: `project: demo
kb_dir: "../escape"
domains:
  - id: ads
    title: Ads
`,
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name: "unsupported doublestar in extra_canon glob rejected",
			yamlRaw: `project: demo
extra_canon:
  - glob: "docs/**/*.md"
    kind: reference
domains:
  - id: ads
    title: Ads
`,
			wantErr: kberrors.ErrInvalidConfig,
		},
		{
			name: "invalid extra_canon kind rejected",
			yamlRaw: `project: demo
extra_canon:
  - glob: "docs/*.md"
    kind: invalid_kind
domains:
  - id: ads
    title: Ads
`,
			wantErr: kberrors.ErrInvalidConfig,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, config.FileName), []byte(tt.yamlRaw), 0o644))
			_, err := config.Load(dir)
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}
