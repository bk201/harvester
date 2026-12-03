package engine

import (
	"regexp"
	"strconv"
	"strings"
)

// InstallStages are the stages of an install, in order, as Progress reports
// them. Installs that skip a stage (configuring an installed node, images
// loaded after the first boot) go from the last stage seen to the end.
var InstallStages = []string{
	"Checking the configuration",
	"Installing the operating system",
	"Copying images",
	"Loading images",
	"Finishing",
}

// stageWeights are the parts of the overall progress, in percent, that the
// stages take; loading images takes the longest.
var stageWeights = []float64{5, 25, 15, 50, 5}

var (
	// ansiCodes are the color codes in the output of elemental.
	ansiCodes = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// Lines of elemental, which harv-install runs first.
	elementalLine = regexp.MustCompile(`^(INFO|DEBU|WARN)\[`)
	importingLine = regexp.MustCompile(`^Importing image archive (\d+)/(\d+):`)
	importedLine  = regexp.MustCompile(`^Imported .* in \d+ seconds\.`)
)

// Progress follows the stages of an install from the output of the
// install commands (harv-install and elemental).
type Progress struct {
	stage    int
	fraction float64
	// archive and archives count the image archives being imported.
	archive, archives int
}

// Observe reads a line of the install output. It returns true when the
// stage or the progress changed.
func (p *Progress) Observe(line string) bool {
	line = strings.TrimSpace(ansiCodes.ReplaceAllString(line, ""))
	before := p.Percent()
	stage := p.stage
	switch {
	case p.stage < 1 && elementalLine.MatchString(line):
		p.enter(1)
	case strings.HasPrefix(line, "Detecting drives"):
		p.enter(2)
	case strings.HasPrefix(line, "Loading images."):
		p.enter(3)
	case importingLine.MatchString(line):
		m := importingLine.FindStringSubmatch(line)
		p.enter(3)
		p.archive, _ = strconv.Atoi(m[1])
		p.archives, _ = strconv.Atoi(m[2])
		p.setFraction(float64(p.archive-1) / float64(p.archives))
	case importedLine.MatchString(line) && p.stage == 3 && p.archives > 0:
		p.setFraction(float64(p.archive) / float64(p.archives))
	case strings.HasPrefix(line, "Stop containerd"):
		p.enter(4)
	}
	return p.stage != stage || p.Percent() != before
}

// enter moves to a later stage; output never moves it back.
func (p *Progress) enter(stage int) {
	if stage > p.stage {
		p.stage = stage
		p.fraction = 0
	}
}

func (p *Progress) setFraction(f float64) {
	if f > p.fraction && f <= 1 {
		p.fraction = f
	}
}

// Stage returns the name of the current stage.
func (p *Progress) Stage() string {
	return InstallStages[p.stage]
}

// Percent returns the overall progress, from 0 to 99; the install is
// complete only when it ends successfully.
func (p *Progress) Percent() int {
	done := 0.0
	for _, w := range stageWeights[:p.stage] {
		done += w
	}
	done += stageWeights[p.stage] * p.fraction
	return min(int(done), 99)
}
