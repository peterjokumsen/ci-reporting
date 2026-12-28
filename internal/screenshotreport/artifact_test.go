package screenshotreport

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeArtifactZip(t *testing.T, sourceDir, target string) {
	t.Helper()
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	err = filepath.WalkDir(sourceDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		header.Method = zip.Deflate
		headerWriter, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		source, err := os.Open(path)
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(headerWriter, source)
		return err
	})
	if err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func extractArtifactZip(t *testing.T, archive, targetDir string) {
	t.Helper()
	reader, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, file := range reader.File {
		destination := filepath.Join(targetDir, filepath.FromSlash(file.Name))
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(destination, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			t.Fatal(err)
		}
		source, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		destinationFile, err := os.Create(destination)
		if err != nil {
			source.Close()
			t.Fatal(err)
		}
		if _, err := io.Copy(destinationFile, source); err != nil {
			source.Close()
			destinationFile.Close()
			t.Fatal(err)
		}
		if err := source.Close(); err != nil {
			destinationFile.Close()
			t.Fatal(err)
		}
		if err := destinationFile.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArtifactHandoffPreservesNightlyAndRetainsRecentPRs(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "index.html"), []byte("viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "version.json"), []byte(`{"version":"v0.1.0","manifestSchemaVersion":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(root, "current")
	writePNG(t, filepath.Join(current, "consumer-app", "desktop", "ready.png"), testWhite)
	reportDir := filepath.Join(root, "report")
	expected := []ExpectedScenario{{
		Platform: PlatformWeb,
		App:      "consumer-app",
		Device:   "desktop",
		State:    "ready",
		Theme:    "light",
	}}
	if _, err := BuildWebReport(BuildOptions{
		Current:     current,
		AppDir:      appDir,
		Output:      reportDir,
		Expected:    expected,
		GeneratedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	writeDashboardReport(t, reportDir, dashboardDocument("Handoff report", sha, "success", "success"))

	reportArchive := filepath.Join(root, "ci-report.zip")
	writeArtifactZip(t, reportDir, reportArchive)
	downloadedReport := filepath.Join(root, "downloaded-report")
	extractArtifactZip(t, reportArchive, downloadedReport)
	if _, err := os.Stat(filepath.Join(downloadedReport, ManifestFileName)); err != nil {
		t.Fatalf("manifest missing after artifact extraction: %v", err)
	}
	if _, err := os.Stat(filepath.Join(downloadedReport, DashboardFileName)); err != nil {
		t.Fatalf("dashboard missing after artifact extraction: %v", err)
	}

	site := filepath.Join(root, "site-0")
	if err := AssembleSite(AssembleOptions{
		Report:    downloadedReport,
		Output:    site,
		Kind:      "nightly",
		UpdatedAt: time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	for pr := 1; pr <= 3; pr++ {
		next := filepath.Join(root, "site-"+string(rune('0'+pr)))
		if err := AssembleSite(AssembleOptions{
			Site:      site,
			Report:    downloadedReport,
			Output:    next,
			Kind:      "pr",
			PRNumber:  pr,
			UpdatedAt: time.Date(2026, 12, 28, 1, pr, 0, 0, time.UTC),
		}); err != nil {
			t.Fatal(err)
		}
		site = next
	}

	siteArchive := filepath.Join(root, "site.zip")
	writeArtifactZip(t, site, siteArchive)
	restoredSite := filepath.Join(root, "restored-site")
	extractArtifactZip(t, siteArchive, restoredSite)
	finalSite := filepath.Join(root, "site-final")
	if err := AssembleSite(AssembleOptions{
		Site:      restoredSite,
		Report:    downloadedReport,
		Output:    finalSite,
		Kind:      "pr",
		PRNumber:  4,
		MaxPRs:    2,
		UpdatedAt: time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"nightly", filepath.Join("pr", "4"), filepath.Join("pr", "3")} {
		if _, err := os.Stat(filepath.Join(finalSite, kept, MetaFileName)); err != nil {
			t.Errorf("expected report %s to be preserved: %v", kept, err)
		}
	}
	for _, pruned := range []string{filepath.Join("pr", "1"), filepath.Join("pr", "2")} {
		if _, err := os.Stat(filepath.Join(finalSite, pruned)); !os.IsNotExist(err) {
			t.Errorf("expected report %s to be pruned", pruned)
		}
	}
	index, err := os.ReadFile(filepath.Join(finalSite, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(index)
	for _, want := range []string{"nightly/", "pr/4/", "pr/3/", "PR #4 — Handoff report"} {
		if !strings.Contains(text, want) {
			t.Errorf("root index missing %q", want)
		}
	}
	for _, unwanted := range []string{"pr/1/", "pr/2/"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("root index should not include pruned %q", unwanted)
		}
	}

	nightlyUpdated := filepath.Join(root, "site-nightly-updated")
	if err := AssembleSite(AssembleOptions{
		Site:      finalSite,
		Report:    downloadedReport,
		Output:    nightlyUpdated,
		Kind:      "nightly",
		MaxPRs:    2,
		UpdatedAt: time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	for _, preserved := range []string{"nightly", filepath.Join("pr", "4"), filepath.Join("pr", "3")} {
		if _, err := os.Stat(filepath.Join(nightlyUpdated, preserved, MetaFileName)); err != nil {
			t.Errorf("nightly update should preserve %s: %v", preserved, err)
		}
	}
	meta := loadReportMeta(filepath.Join(nightlyUpdated, "nightly"))
	if meta.UpdatedAt != "2026-12-28T03:00:00Z" || meta.Title != "Handoff report" {
		t.Fatalf("nightly metadata not updated: %+v", meta)
	}
}
