package citest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const packagingTestTag = "v0.0.0-rehearsal"

func makePackagingSelection(t *testing.T, root string) Selection {
	t.Helper()
	selection := Selection{
		SchemaVersion: 1, Mode: selectModePackaging, RunID: testRunID, RunAttempt: 3, HeadSHA: testHeadSHA, RunHeadSHA: testHeadSHA,
	}
	for index, platform := range SonarLocalPlatforms {
		attempt := 1 + index%2
		selection.Artifacts = append(selection.Artifacts, SelectionArtifact{
			ID: int64(200 + index), Name: PackagingArtifactName(platform, attempt),
			Digest: validDigestFor(fmt.Sprintf("%02d", index)), ProducerJob: PackagingProducerJob(platform),
			ProducerAttempt: attempt, Platform: platform,
			JobStartedAt: testTime(10), JobCompletedAt: testTime(50),
		})
	}
	return selection
}

func writePackagingFixture(t *testing.T, root string) Selection {
	t.Helper()
	selection := makePackagingSelection(t, root)
	for _, artifact := range selection.Artifacts {
		dir := filepath.Join(root, artifact.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		archiveName := packagingArchiveName(packagingTestTag, artifact.Platform)
		archive := []byte("archive-" + artifact.Platform)
		digest := sha256.Sum256(archive)
		if err := os.WriteFile(filepath.Join(dir, archiveName), archive, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, archiveName+checksumSuffix), []byte(hex.EncodeToString(digest[:])+"  "+archiveName+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		includesCLI := artifact.Platform == linuxAMD64Platform
		if includesCLI {
			if err := os.WriteFile(filepath.Join(dir, ciReportBinary), []byte("#!/bin/sh\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		metadata := PackagingMetadata{
			SchemaVersion: 1, HeadSHA: testHeadSHA, RunID: testRunID,
			RunAttempt: strconv.Itoa(artifact.ProducerAttempt), Tag: packagingTestTag,
			Platform: artifact.Platform, IncludesCiReport: includesCLI,
		}
		data, err := json.MarshalIndent(metadata, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "metadata.json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return selection
}

func prepareOptionsFixture(input, selectionPath, output string) PreparePackagingOptions {
	return PreparePackagingOptions{
		InputDir: input, SelectionPath: selectionPath, OutputDir: output, Tag: packagingTestTag,
		ExpectedRunID: testRunID, ExpectedHeadSHA: testHeadSHA,
	}
}

func writePackagingSelectionFile(t *testing.T, selection Selection) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := writeSelection(path, selection); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPreparePackagingInputsValidatesSelectionAndStagesFiles(t *testing.T) {
	t.Parallel()
	input := t.TempDir()
	selection := writePackagingFixture(t, input)
	selectionPath := writePackagingSelectionFile(t, selection)
	output := filepath.Join(t.TempDir(), "prebuilt")
	if err := PreparePackagingInputs(prepareOptionsFixture(input, selectionPath, output)); err != nil {
		t.Fatalf("valid packaging inputs failed: %v", err)
	}
	manifestData, err := os.ReadFile(filepath.Join(output, packagingInputsFile))
	if err != nil {
		t.Fatal(err)
	}
	var manifest PackagingInputs
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Platforms) != len(SonarLocalPlatforms) || !manifest.IncludesCiReport || manifest.RunAttempt != "3" {
		t.Fatalf("packaging manifest = %+v", manifest)
	}
	for _, name := range []string{
		packagingArchiveName(packagingTestTag, linuxAMD64Platform),
		packagingArchiveName(packagingTestTag, "windows-amd64") + checksumSuffix,
		ciReportBinary,
	} {
		if _, err := os.Stat(filepath.Join(output, name)); err != nil {
			t.Errorf("missing staged prebuilt file %s: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(output, ciReportBinary)); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("staged ci-report must be executable: mode=%v err=%v", info.Mode(), err)
	}
}

func TestPreparePackagingInputsRejectsInvalidSelectionAndFiles(t *testing.T) {
	t.Parallel()
	tag := packagingTestTag
	rewriteMetadata := func(dir, platform string, mutate func(*PackagingMetadata)) error {
		path := filepath.Join(dir, "metadata.json")
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var metadata PackagingMetadata
		if err := json.Unmarshal(data, &metadata); err != nil {
			return err
		}
		mutate(&metadata)
		out, err := json.MarshalIndent(metadata, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(path, append(out, '\n'), 0o644)
	}
	platformDir := func(root, platform string) string {
		for _, platformValue := range SonarLocalPlatforms {
			if platformValue != platform {
				continue
			}
			for attempt := 1; attempt <= 2; attempt++ {
				path := filepath.Join(root, PackagingArtifactName(platform, attempt))
				if _, err := os.Stat(path); err == nil {
					return path
				}
			}
		}
		return ""
	}
	for name, mutate := range map[string]func(string, string) error{
		"wrong selection mode": func(_, selectionPath string) error {
			var selection Selection
			data, err := os.ReadFile(selectionPath)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &selection); err != nil {
				return err
			}
			selection.Mode = selectModeShards
			return writeSelection(selectionPath, selection)
		},
		"wrong selection sha": func(_, selectionPath string) error {
			var selection Selection
			data, err := os.ReadFile(selectionPath)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &selection); err != nil {
				return err
			}
			selection.HeadSHA = strings.Repeat("b", 40)
			return writeSelection(selectionPath, selection)
		},
		"missing platform directory": func(root, _ string) error {
			return os.RemoveAll(platformDir(root, "darwin-arm64"))
		},
		"unexpected directory": func(root, _ string) error {
			return os.MkdirAll(filepath.Join(root, "unexpected"), 0o755)
		},
		"wrong metadata attempt": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.RunAttempt = "9" })
		},
		"wrong metadata sha": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.HeadSHA = strings.Repeat("b", 40) })
		},
		"wrong metadata run": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.RunID = "99" })
		},
		"wrong metadata tag": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.Tag = "v1.2.3" })
		},
		"wrong metadata platform": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.Platform = "plan9-amd64" })
		},
		"missing metadata": func(root, _ string) error {
			return os.Remove(filepath.Join(platformDir(root, "linux-arm64"), "metadata.json"))
		},
		"malformed metadata": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-arm64"), "metadata.json"), []byte("not-json"), 0o644)
		},
		"unknown metadata field": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-arm64"), "metadata.json"), []byte(`{"schemaVersion":1,"extra":true}`), 0o644)
		},
		"missing archive": func(root, _ string) error {
			return os.Remove(filepath.Join(platformDir(root, "linux-arm64"), packagingArchiveName(tag, "linux-arm64")))
		},
		"missing checksum": func(root, _ string) error {
			return os.Remove(filepath.Join(platformDir(root, "linux-arm64"), packagingArchiveName(tag, "linux-arm64")+checksumSuffix))
		},
		"checksum mismatch": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-arm64"), packagingArchiveName(tag, "linux-arm64")+checksumSuffix), []byte(strings.Repeat("0", 64)+"  "+packagingArchiveName(tag, "linux-arm64")+"\n"), 0o644)
		},
		"malformed checksum": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-arm64"), packagingArchiveName(tag, "linux-arm64")+checksumSuffix), []byte("bad\nline\n"), 0o644)
		},
		"missing ci-report": func(root, _ string) error {
			return os.Remove(filepath.Join(platformDir(root, "linux-amd64"), ciReportBinary))
		},
		"empty ci-report": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-amd64"), ciReportBinary), nil, 0o644)
		},
		"unexpected entry": func(root, _ string) error {
			return os.WriteFile(filepath.Join(platformDir(root, "linux-amd64"), "extra.txt"), []byte("x"), 0o644)
		},
		"non-linux includes cli": func(root, _ string) error {
			return rewriteMetadata(platformDir(root, "darwin-amd64"), "darwin-amd64", func(m *PackagingMetadata) { m.IncludesCiReport = true })
		},
		"linux excludes cli": func(root, _ string) error {
			if err := os.Remove(filepath.Join(platformDir(root, "linux-amd64"), ciReportBinary)); err != nil {
				return err
			}
			return rewriteMetadata(platformDir(root, "linux-amd64"), "linux-amd64", func(m *PackagingMetadata) { m.IncludesCiReport = false })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			input := t.TempDir()
			selection := writePackagingFixture(t, input)
			selectionPath := writePackagingSelectionFile(t, selection)
			if err := mutate(input, selectionPath); err != nil {
				t.Fatal(err)
			}
			if err := PreparePackagingInputs(prepareOptionsFixture(input, selectionPath, filepath.Join(t.TempDir(), "out"))); err == nil {
				t.Fatalf("%s: PreparePackagingInputs should fail", name)
			}
		})
	}
	if err := PreparePackagingInputs(PreparePackagingOptions{}); err == nil {
		t.Fatal("empty prepare options should fail")
	}
	input := t.TempDir()
	selection := writePackagingFixture(t, input)
	selectionPath := writePackagingSelectionFile(t, selection)
	nonEmpty := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(nonEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nonEmpty, "stale"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PreparePackagingInputs(prepareOptionsFixture(input, selectionPath, nonEmpty)); err == nil {
		t.Fatal("non-empty packaging output directory should fail")
	}
}
