package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProgress(t *testing.T) {
	p := &Progress{}
	assert.Equal(t, InstallStages[0], p.Stage())
	assert.Equal(t, 0, p.Percent())

	steps := []struct {
		line    string
		changed bool
		stage   int
		percent int
	}{
		{"Validating the configuration", false, 0, 0},
		{"\x1b[36mINFO\x1b[0m[2026-12-03T02:17:30Z] Starting elemental version 2.2.1", true, 1, 5},
		{"DEBU[2026-12-03T02:18:14Z] Mounting /run/cos/workingtree/proc to chroot", false, 1, 5},
		{"Formatting /dev/vdb as data disk...", false, 1, 5},
		{"Detecting drives..", true, 2, 30},
		{"Copying RKE2 images to the target location...", false, 2, 30},
		{"Loading images. This may take a few minutes...", true, 3, 45},
		{"Importing image archive 1/4: harvester-extra.tar.zst...", false, 3, 45},
		{"Imported harvester-extra.tar.zst in 2 seconds.", true, 3, 57},
		{"Importing image archive 2/4: harvester-images.tar.zst...", false, 3, 57},
		{"Imported harvester-images.tar.zst in 40 seconds.", true, 3, 70},
		{"INFO[2026-12-03T02:20:00Z] a late elemental line", false, 3, 70},
		{"Importing image archive 4/4: rancher-images.tar.zst...", true, 3, 82},
		{"Imported rancher-images.tar.zst in 30 seconds.", true, 3, 95},
		{"Stop containerd...", true, 4, 95},
		{"Detecting drives..", false, 4, 95},
	}
	for _, s := range steps {
		assert.Equal(t, s.changed, p.Observe(s.line), s.line)
		assert.Equal(t, InstallStages[s.stage], p.Stage(), s.line)
		assert.Equal(t, s.percent, p.Percent(), s.line)
	}
}
