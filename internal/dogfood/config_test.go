package dogfood

import "testing"

func TestConfigIsValidAndMapsDogfoodArtifacts(t *testing.T) {
	config := Config()
	if len(config.Artifacts) != 7 {
		t.Fatalf("artifact mappings = %+v", config.Artifacts)
	}
	found := false
	for _, mapping := range config.Artifacts {
		if mapping.Name == "viewer-screenshots" && mapping.Path == "viewer-screenshots" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing viewer-screenshots mapping: %+v", config.Artifacts)
	}
	if config.Visual == nil || config.Visual.ArtifactName != "viewer-screenshots" || len(config.Visual.Workflows) != 1 {
		t.Fatalf("visual config = %+v", config.Visual)
	}
}
