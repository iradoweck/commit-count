package main

import "testing"

// TestPresetsAreWellFormed catches the most common mistakes in hand-edited
// presets.go PRs: an empty title or stray empty location strings. (The
// "worldwide" preset intentionally has no locations so it matches everyone, so
// an empty include slice is allowed.)
func TestPresetsAreWellFormed(t *testing.T) {
	if len(PRESETS) == 0 {
		t.Fatal("no presets defined")
	}

	for name, preset := range PRESETS {
		if name == "" {
			t.Error("found preset with empty map key")
		}
		if PresetTitle(name) == "" {
			t.Errorf("preset %q has empty title", name)
		}
		for _, loc := range preset.include {
			if loc == "" {
				t.Errorf("preset %q has an empty include location", name)
			}
		}
		for _, loc := range preset.exclude {
			if loc == "" {
				t.Errorf("preset %q has an empty exclude location", name)
			}
		}
	}
}

// TestPresetChecksumIsStable ensures the checksum used to detect preset changes
// is non-empty and deterministic for a given preset.
func TestPresetChecksumIsStable(t *testing.T) {
	for name := range PRESETS {
		sum := PresetChecksum(name)
		if sum == "" {
			t.Errorf("preset %q has empty checksum", name)
		}
		if again := PresetChecksum(name); sum != again {
			t.Errorf("preset %q checksum not stable: %q != %q", name, sum, again)
		}
	}
}
