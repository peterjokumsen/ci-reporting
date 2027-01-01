package main

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

var (
	markdownLinkPattern = regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	yamlBlockPattern    = regexp.MustCompile("(?s)```yaml\\r?\\n(.*?)\\r?\\n```")
	headingPattern      = regexp.MustCompile(`^(#{1,6})[ \t]+(.+?)\s*$`)
)

func TestRootReadmeLength(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	content := strings.TrimRight(readContractFile(t, root, "README.md"), "\r\n")
	lines := strings.Count(content, "\n") + 1
	if lines > 80 {
		t.Errorf("README.md has %d lines; expected at most 80", lines)
	}
}

func TestQuickstartDeploymentRequiresTrustedSource(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	content := readContractFile(t, root, "docs/quickstart.md")
	requireText(t, "docs/quickstart.md", content,
		"github.ref == 'refs/heads/main'",
		"github.event.workflow_run.head_repository.full_name == github.repository",
		"needs.report.outputs.kind == 'nightly'",
		"needs.report.outputs.conclusion == 'success'",
		"needs.report.outputs.head_ref == 'main'",
	)
}

func TestMinimalWorkflowSnippetsAreSynchronized(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	canonical := strings.TrimSpace(readContractFile(t, root, "examples/consumer-repo/.github/workflows/minimal-report.yml"))
	for _, relative := range []string{"README.md", "docs/quickstart.md"} {
		content := readContractFile(t, root, relative)
		block := minimalWorkflowSnippet(t, relative, content)
		if block != canonical {
			t.Errorf("%s minimal workflow snippet differs from examples/consumer-repo/.github/workflows/minimal-report.yml", relative)
		}
	}
}

func TestDocumentationLinksAndAnchors(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := []string{
		"README.md",
		"CONTRIBUTING.md",
		"AGENTS.md",
		"web/README.md",
		"examples/consumer-repo/README.md",
		"e2e/README.md",
	}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(absolute string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(absolute) != ".md" {
			return nil
		}
		relative, err := filepath.Rel(root, absolute)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		t.Fatalf("walk docs: %v", err)
	}
	sort.Strings(files)
	anchorCache := map[string]map[string]bool{}
	for _, relative := range files {
		content := readContractFile(t, root, relative)
		for _, link := range markdownLinks(content) {
			checkDocumentationLink(t, root, relative, link, anchorCache)
		}
	}
}

func minimalWorkflowSnippet(t *testing.T, relative, content string) string {
	t.Helper()
	for _, match := range yamlBlockPattern.FindAllStringSubmatch(content, -1) {
		block := strings.TrimSpace(strings.ReplaceAll(match[1], "\r\n", "\n"))
		if strings.Contains(block, "workflow_run:") && strings.Contains(block, "uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@") {
			return block
		}
	}
	t.Fatalf("%s does not contain the minimal reusable-report workflow snippet", relative)
	return ""
}

func markdownLinks(content string) []string {
	var links []string
	inFence := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, match := range markdownLinkPattern.FindAllStringSubmatch(line, -1) {
			target := strings.TrimSpace(match[1])
			if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
				target = strings.TrimSpace(target[1 : len(target)-1])
			}
			if fields := strings.Fields(target); len(fields) > 0 {
				links = append(links, fields[0])
			}
		}
	}
	return links
}

func checkDocumentationLink(t *testing.T, root, source, target string, anchorCache map[string]map[string]bool) {
	t.Helper()
	if target == "" || strings.HasPrefix(target, "//") || regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`).MatchString(target) {
		return
	}
	pathPart, anchor, _ := strings.Cut(target, "#")
	if unescaped, err := url.PathUnescape(pathPart); err == nil {
		pathPart = unescaped
	}
	targetRelative := source
	if pathPart != "" {
		if strings.HasPrefix(pathPart, "/") {
			targetRelative = filepath.ToSlash(strings.TrimPrefix(pathPart, "/"))
		} else {
			targetRelative = filepath.ToSlash(filepath.Join(filepath.Dir(filepath.FromSlash(source)), filepath.FromSlash(pathPart)))
		}
		if _, ok := anchorCache[targetRelative]; !ok {
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(targetRelative)))
			if err != nil {
				t.Errorf("%s links to missing path %q: %v", source, target, err)
				return
			}
			if !info.IsDir() {
				anchorCache[targetRelative] = markdownAnchors(readContractFile(t, root, targetRelative))
			}
		}
	}
	if anchor == "" {
		return
	}
	anchors := anchorCache[targetRelative]
	if anchors == nil {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(targetRelative))); err != nil || info.IsDir() {
			return
		}
		anchors = markdownAnchors(readContractFile(t, root, targetRelative))
		anchorCache[targetRelative] = anchors
	}
	if unescaped, err := url.PathUnescape(anchor); err == nil {
		anchor = unescaped
	}
	if !anchors[strings.ToLower(anchor)] {
		t.Errorf("%s links to missing anchor %q in %s", source, "#"+anchor, targetRelative)
	}
}

func markdownAnchors(content string) map[string]bool {
	result := map[string]bool{}
	counts := map[string]int{}
	inFence := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		match := headingPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		base := headingSlug(match[2])
		slug := base
		if count := counts[base]; count > 0 {
			slug = base + "-" + strconv.Itoa(count)
		}
		counts[base]++
		result[slug] = true
	}
	return result
}

func headingSlug(heading string) string {
	value := strings.ToLower(strings.TrimSpace(heading))
	value = strings.ReplaceAll(value, "`", "")
	var builder strings.Builder
	for _, char := range value {
		switch {
		case unicode.IsLetter(char) || unicode.IsDigit(char) || char == '-' || char == '_':
			builder.WriteRune(char)
		case unicode.IsSpace(char):
			builder.WriteRune('-')
		}
	}
	return builder.String()
}
