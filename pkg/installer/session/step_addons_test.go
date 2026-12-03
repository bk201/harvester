package session

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harvester/harvester/pkg/installer/config"
)

func TestAddons(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := newCreateConfig()
	cfg.Install.Addons = map[string]config.Addon{"rancher_logging": {ValuesContent: "custom: values"}}
	st := &State{}

	page, err := w.Step(cfg, st, StepAddons)
	require.NoError(t, err)
	require.Len(t, page.Fields, 1)
	assert.Empty(t, page.Fields[0].Value, "no addon is enabled by default")
	assert.Equal(t, "rancher-monitoring", page.Fields[0].Options[0].Text)
	assert.Equal(t, "GA", page.Fields[0].Options[0].Detail)

	assert.Contains(t, submit(t, w, cfg, st, StepAddons, map[string]string{"addons": "bogus"})["addons"], "Unknown addon")
	require.Nil(t, submit(t, w, cfg, st, StepAddons, map[string]string{"addons": "rancher_monitoring,rancher_logging"}))
	assert.True(t, cfg.Install.Addons["rancher_monitoring"].Enabled)
	assert.Equal(t, config.Addon{Enabled: true, ValuesContent: "custom: values"}, cfg.Install.Addons["rancher_logging"], "values from a remote config are kept")
	assert.Equal(t, []string{"rancher-monitoring", "rancher-logging"}, enabledAddons(cfg))

	require.Nil(t, submit(t, w, cfg, st, StepAddons, map[string]string{"addons": ""}))
	assert.NotContains(t, cfg.Install.Addons, "rancher_monitoring")
	assert.False(t, cfg.Install.Addons["rancher_logging"].Enabled)

	cfg.Install.Mode = config.ModeJoin
	assert.NotContains(t, w.Steps(cfg, st), StepAddons, "a joining node does not enable addons")
}

// TestAddonsMatchRepository keeps builtinAddons in line with the addons in
// the ISO, under addons/built-in.
func TestAddonsMatchRepository(t *testing.T) {
	dirs, err := filepath.Glob("../../../addons/built-in/*/addon-template.yaml")
	require.NoError(t, err)
	require.NotEmpty(t, dirs)
	keyRe := regexp.MustCompile(`if and \.Addons \.Addons\.([a-z_]+)`)
	stageRe := regexp.MustCompile(`(?m)^stage: (\S+)`)
	type found struct{ key, name, stage string }
	repo := make([]found, 0, len(dirs))
	for _, tmpl := range dirs {
		dir := filepath.Dir(tmpl)
		text, err := os.ReadFile(tmpl)
		require.NoError(t, err)
		meta, err := os.ReadFile(filepath.Join(dir, "metadata.yaml"))
		require.NoError(t, err)
		key, stage := keyRe.FindSubmatch(text), stageRe.FindSubmatch(meta)
		require.NotNil(t, key, tmpl)
		require.NotNil(t, stage, dir)
		repo = append(repo, found{key: string(key[1]), name: filepath.Base(dir), stage: string(stage[1])})
	}
	for _, f := range repo {
		i := slices.IndexFunc(builtinAddons, func(a addon) bool { return a.key == f.key })
		if assert.GreaterOrEqual(t, i, 0, "addon %s is missing from builtinAddons", f.name) {
			assert.Equal(t, f.name, builtinAddons[i].name)
			assert.Equal(t, f.stage, builtinAddons[i].stage, "stage of %s", f.name)
		}
	}
	assert.Len(t, builtinAddons, len(repo), "builtinAddons has addons that are not in addons/built-in")
}
