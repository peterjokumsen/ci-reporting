package dogfood

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func workflowJobNeeds(t *testing.T, workflow, job string) []string {
	t.Helper()
	lines := strings.Split(workflow, "\n")
	inJob := false
	for _, line := range lines {
		if line == "  "+job+":" {
			inJob = true
			continue
		}
		if !inJob {
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") {
			break
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			break
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "needs:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, "needs:"))
		value = strings.TrimPrefix(value, "[")
		value = strings.TrimSuffix(value, "]")
		var needs []string
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				needs = append(needs, part)
			}
		}
		return needs
	}
	t.Fatalf("job %q needs not found in ci.yml", job)
	return nil
}

func TestConfigGateAndAdaptersMatchCIWorkflow(t *testing.T) {
	root := filepath.Join("..", "..")
	workflowBytes, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(workflowBytes)
	gateNeeds := map[string]bool{}
	for _, job := range workflowJobNeeds(t, workflow, "ci-success") {
		gateNeeds[job] = true
	}
	config := Config()
	if config.Gate == nil {
		t.Fatal("dogfood config must define an explicit gate")
	}
	if config.Gate.Job != "ci-success" {
		t.Fatalf("gate job = %q, want ci-success", config.Gate.Job)
	}
	required := map[string]bool{}
	for _, job := range config.Gate.RequiredJobs {
		required[job.ID] = true
		if !gateNeeds[job.ID] && job.ID != "ci-success" {
			t.Errorf("required gate job %q is not a ci-success dependency", job.ID)
		}
	}
	for job := range gateNeeds {
		if !required[job] {
			t.Errorf("ci-success dependency %q is missing from dogfood requiredJobs", job)
		}
	}
	if !required["ci-success"] {
		t.Error("dogfood requiredJobs must include the ci-success gate")
	}
	for _, adapter := range config.Tests {
		if !gateNeeds[adapter.Job] {
			t.Errorf("test adapter %q job %q is not a required CI job", adapter.ID, adapter.Job)
		}
		if adapter.Producer != "" && !gateNeeds[adapter.Producer] {
			t.Errorf("test adapter %q producer %q is not a required CI job", adapter.ID, adapter.Producer)
		}
	}
	for _, adapter := range config.Coverage {
		if !gateNeeds[adapter.Job] {
			t.Errorf("coverage adapter %q job %q is not a required CI job", adapter.ID, adapter.Job)
		}
	}
	for _, adapter := range config.Tests {
		switch adapter.ID {
		case "go-unit":
			if adapter.Job != "go-test" || adapter.Producer != "go-test" {
				t.Errorf("go-unit job/producer = %q/%q, want go-test/go-test", adapter.Job, adapter.Producer)
			}
		case "web-unit":
			if adapter.Job != "web-test" || adapter.Producer != "web-test" {
				t.Errorf("web-unit job/producer = %q/%q, want web-test/web-test", adapter.Job, adapter.Producer)
			}
		}
	}
	for _, adapter := range config.Coverage {
		switch adapter.ID {
		case "go":
			if adapter.Job != "go-test" {
				t.Errorf("go coverage job = %q, want go-test", adapter.Job)
			}
		case "web":
			if adapter.Job != "web-test" {
				t.Errorf("web coverage job = %q, want web-test", adapter.Job)
			}
		}
	}
}
