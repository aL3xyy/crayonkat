package status

import (
	"regexp"
	"strings"
	"testing"
)

// Every animation has to follow the switch and the speed in the settings. A
// new one that doesn't is easy to miss by eye, so this reads the pages.
func TestAnimationsFollowTheSettings(t *testing.T) {
	declaration := regexp.MustCompile(`(?:animation|transition)(?:-delay|-duration)?:[^;}]*`)
	fixed := regexp.MustCompile(`(?:^|[\s:,])[\d.]*[1-9]\d*m?s\b`)
	scaled := regexp.MustCompile(`calc\([^;}]*?\*var\(--t\)\)`)
	script := regexp.MustCompile(`(?:^|[^-])duration:\s*[^,}\s]*`)
	files, err := templateFiles.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, f := range files {
		data, err := templateFiles.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, d := range declaration.FindAllString(line, -1) {
				found++
				// A loop, like the pulse of a site that's down, keeps its pace.
				if !strings.Contains(d, "infinite") && fixed.MatchString(scaled.ReplaceAllString(d, "")) {
					t.Errorf("%s:%d: %q ignores the speed, use calc(…*var(--t))", f.Name(), i+1, d)
				}
			}
			for _, d := range script.FindAllString(line, -1) {
				found++
				if !strings.Contains(d, "ckMotion.ms(") {
					t.Errorf("%s:%d: %q ignores the speed, use ckMotion.ms()", f.Name(), i+1, d)
				}
			}
			// The switch decides, and it starts from what the system says.
			if strings.Contains(line, "prefers-reduced-motion") && !strings.Contains(line, "motion setting") {
				t.Errorf("%s:%d asks the system itself, use ckMotion.on()", f.Name(), i+1)
			}
		}
	}
	if found < 60 {
		t.Errorf("only %d animations found, is this still reading the right thing?", found)
	}
}

// A cat that's built from moving layers has a still picture for people who
// turned motion off in their system. The switch in the settings has to show
// the same one, or parts of the cat are missing.
func TestStillCats(t *testing.T) {
	base, err := templateFiles.ReadFile("base.html")
	if err != nil {
		t.Fatal(err)
	}
	still := regexp.MustCompile(`@media \(prefers-reduced-motion:reduce\)\{([^{}]*)\{`)
	found := 0
	for mood, svg := range cats {
		for _, m := range still.FindAllStringSubmatch(string(svg), -1) {
			for _, layer := range strings.Split(m[1], ",") {
				found++
				if !strings.Contains(string(base), ".still "+layer) {
					t.Errorf("cat %q: %s is missing when animations are off", mood, layer)
				}
			}
		}
	}
	if found == 0 {
		t.Error("no still picture found, is this still reading the right thing?")
	}
}
