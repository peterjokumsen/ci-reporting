package sonarlocal

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// CandidateSnapshot is an immutable, invocation-owned worktree of the exact
// committed candidate plus normalized coverage evidence.
type CandidateSnapshot struct {
	Root      string
	CommitSHA string
	Token     string
	Manifest  SnapshotManifest
}

// SnapshotManifest binds committed source contents, relevant configuration and
// raw/normalized coverage evidence to an isolated snapshot invocation.
type SnapshotManifest struct {
	CommitSHA     string
	ConfigDigest  string
	GitFileSHA256 string
	Sources       []SnapshotSourceFile
	Reports       []SnapshotReportEvidence
}

// SnapshotSourceFile records one committed tree entry verified in the snapshot
// and bound to its immutable Git tree object and blob content.
type SnapshotSourceFile struct {
	Path          string
	Kind          string
	Mode          string
	GitObjectID   string
	GitBlobSHA256 string
	Bytes         int64
	SHA256        string
	LinkTarget    string
}

type snapshotTreeEntry struct {
	Mode     string
	ObjectID string
	Path     string
	Kind     string
}

// SnapshotReportEvidence distinguishes raw prepared report bytes from the
// normalized report bytes actually present in the scanner snapshot.
type SnapshotReportEvidence struct {
	Language         string
	Format           string
	Path             string
	RawBytes         int64
	RawSHA256        string
	NormalizedBytes  int64
	NormalizedSHA256 string
}

const (
	snapshotSourceRegular = "regular"
	snapshotSourceSymlink = "symlink"
)

// WorkspaceSnapshotter creates, verifies and removes isolated candidate
// worktrees used for scanner execution so ignored/untracked files cannot leak
// into analysis.
type WorkspaceSnapshotter interface {
	Create(ctx context.Context, repoRoot, commitSHA string, reports []CoverageReport, config Config) (CandidateSnapshot, error)
	Verify(ctx context.Context, repoRoot string, snapshot CandidateSnapshot, reports []CoverageReport, config Config, allowedGenerated []string) error
	Remove(ctx context.Context, repoRoot string, snapshot CandidateSnapshot) error
}

// GitWorktreeSnapshotter creates temporary detached Git worktrees at the exact
// candidate commit and copies normalized, validated coverage evidence into them.
type GitWorktreeSnapshotter struct{}

const (
	snapshotParentRelative    = "dist/sonar-local/snapshots"
	snapshotSourceResource    = "committed snapshot source"
	snapshotCoverageSourceRes = "coverage source path"
	snapshotRootResource      = "snapshot root"
)

var (
	goCoverageRecordPattern = regexp.MustCompile(`^(.+):([0-9]+\.[0-9]+,[0-9]+\.[0-9]+ [0-9]+ [0-9]+)$`)
	modulePathPattern       = regexp.MustCompile(`^module\s+([^\s]+)\s*$`)
	snapshotObjectIDPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// Create adds a detached worktree at commitSHA and copies declared coverage
// reports into it after normalizing/validating their source paths against the
// committed snapshot. The worktree contains only committed files plus evidence.
func (GitWorktreeSnapshotter) Create(ctx context.Context, repoRoot, commitSHA string, reports []CoverageReport, config Config) (CandidateSnapshot, error) {
	sha, ok := NormalizeSHA(commitSHA)
	if !ok {
		return CandidateSnapshot{}, errors.New("candidate commit SHA is invalid")
	}
	fsRoot, snapshot, err := prepareSnapshotWorktree(ctx, repoRoot, sha)
	if err != nil {
		return CandidateSnapshot{}, err
	}
	defer func() { _ = fsRoot.Close() }()
	cleanup := true
	defer func() {
		if cleanup {
			_ = (GitWorktreeSnapshotter{}).Remove(context.Background(), fsRoot.rootPath, snapshot)
		}
	}()
	manifest, err := buildSnapshotManifest(ctx, fsRoot, snapshot, reports, config)
	if err != nil {
		return CandidateSnapshot{}, err
	}
	snapshot.Manifest = manifest
	cleanup = false
	return snapshot, nil
}

func prepareSnapshotWorktree(ctx context.Context, repoRoot, sha string) (*repoFS, CandidateSnapshot, error) {
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return nil, CandidateSnapshot{}, err
	}
	success := false
	defer func() {
		if !success {
			_ = fsRoot.Close()
		}
	}()
	dir, err := createSnapshotDirectory(fsRoot)
	if err != nil {
		return nil, CandidateSnapshot{}, err
	}
	token, err := newSnapshotToken()
	if err != nil {
		_ = os.Remove(dir)
		return nil, CandidateSnapshot{}, err
	}
	snapshot := CandidateSnapshot{Root: dir, CommitSHA: sha, Token: token}
	if err := writeSnapshotMarker(dir+".owner", token); err != nil {
		_ = os.Remove(dir)
		return nil, CandidateSnapshot{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = (GitWorktreeSnapshotter{}).Remove(context.Background(), fsRoot.rootPath, snapshot)
		}
	}()
	if err := populateSnapshotWorktree(ctx, fsRoot.rootPath, dir, sha); err != nil {
		return nil, CandidateSnapshot{}, err
	}
	success = true
	cleanup = false
	return fsRoot, snapshot, nil
}

func createSnapshotDirectory(fsRoot *repoFS) (string, error) {
	if err := fsRoot.mkdirAll("snapshot parent", snapshotParentRelative); err != nil {
		return "", err
	}
	parentPath, err := fsRoot.resolveExisting("snapshot parent", snapshotParentRelative)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parentPath, "candidate-")
	if err != nil {
		return "", fmt.Errorf("create snapshot directory: %w", err)
	}
	return dir, nil
}

func populateSnapshotWorktree(ctx context.Context, repoRoot, dir, sha string) error {
	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("prepare snapshot directory: %w", err)
	}
	if err := runSnapshotGit(ctx, repoRoot, "worktree", "add", "--detach", "--no-checkout", "--quiet", dir, sha); err != nil {
		return fmt.Errorf("create candidate worktree: %w", err)
	}
	head, err := snapshotHead(ctx, dir)
	if err != nil {
		return fmt.Errorf("verify candidate worktree HEAD: %w", err)
	}
	if head != sha {
		return fmt.Errorf("candidate worktree HEAD %q does not match %s", head, sha)
	}
	if err := materializeSnapshotTree(ctx, dir, sha); err != nil {
		return fmt.Errorf("materialize candidate snapshot: %w", err)
	}
	if err := runSnapshotGit(ctx, dir, "read-tree", sha); err != nil {
		return fmt.Errorf("initialize candidate snapshot index: %w", err)
	}
	return nil
}

func buildSnapshotManifest(ctx context.Context, fsRoot *repoFS, snapshot CandidateSnapshot, reports []CoverageReport, config Config) (SnapshotManifest, error) {
	gitFileDigest, err := snapshotGitFileDigest(snapshot.Root)
	if err != nil {
		return SnapshotManifest{}, err
	}
	sources, sourceKinds, err := buildSnapshotSources(ctx, snapshot.Root, snapshot.CommitSHA)
	if err != nil {
		return SnapshotManifest{}, err
	}
	if err := validateSnapshotProjectProperties(snapshot.Root, sources, config); err != nil {
		return SnapshotManifest{}, err
	}
	configDigest, err := snapshotConfigDigest(config)
	if err != nil {
		return SnapshotManifest{}, err
	}
	manifest := SnapshotManifest{
		CommitSHA:     snapshot.CommitSHA,
		ConfigDigest:  configDigest,
		GitFileSHA256: gitFileDigest,
		Sources:       sources,
		Reports:       make([]SnapshotReportEvidence, 0, len(reports)),
	}
	committedRegular := committedRegularSources(sources)
	modulePath := readModulePath(filepath.Join(snapshot.Root, "go.mod"))
	for _, report := range reports {
		evidence, err := writeSnapshotReport(fsRoot, snapshot.Root, report, config, modulePath, sourceKinds, committedRegular)
		if err != nil {
			return SnapshotManifest{}, err
		}
		manifest.Reports = append(manifest.Reports, evidence)
	}
	return manifest, nil
}

func committedRegularSources(sources []SnapshotSourceFile) map[string]bool {
	committed := map[string]bool{}
	for _, source := range sources {
		if source.Kind == snapshotSourceRegular {
			committed[source.Path] = true
		}
	}
	return committed
}

func newSnapshotToken() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", fmt.Errorf("generate snapshot ownership token: %w", err)
	}
	return hex.EncodeToString(buffer[:]), nil
}

func writeSnapshotMarker(path, token string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create snapshot ownership marker: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.WriteString(token + "\n"); err != nil {
		_ = file.Close()
		return fmt.Errorf("write snapshot ownership marker: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close snapshot ownership marker: %w", err)
	}
	cleanup = false
	return nil
}

func snapshotHead(ctx context.Context, worktreeRoot string) (string, error) {
	output, err := runSnapshotGitOutput(ctx, worktreeRoot, gitRevParseCommand, gitVerifyFlag, "HEAD")
	if err != nil {
		return "", err
	}
	sha, ok := NormalizeSHA(string(output))
	if !ok {
		return "", fmt.Errorf("invalid snapshot HEAD %q", strings.TrimSpace(string(output)))
	}
	return sha, nil
}

func snapshotGitFileDigest(worktreeRoot string) (string, error) {
	fsRoot, err := openRepoFS(worktreeRoot)
	if err != nil {
		return "", err
	}
	defer func() { _ = fsRoot.Close() }()
	data, err := fsRoot.readRegularFile("snapshot git metadata", ".git")
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(data, []byte("gitdir: ")) {
		return "", errors.New("snapshot .git file does not reference an isolated worktree git dir")
	}
	return DigestData(data), nil
}

func listSnapshotTree(ctx context.Context, snapshotRoot, sha string) ([]snapshotTreeEntry, error) {
	output, err := runSnapshotGitOutput(ctx, snapshotRoot, "ls-tree", "-r", "-z", "--full-tree", sha)
	if err != nil {
		return nil, fmt.Errorf("list committed snapshot tree: %w", err)
	}
	entries := make([]snapshotTreeEntry, 0)
	seen := map[string]bool{}
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		entry, err := parseSnapshotTreeRecord(record)
		if err != nil {
			return nil, err
		}
		if seen[entry.Path] {
			return nil, fmt.Errorf("duplicate committed snapshot path %q", entry.Path)
		}
		seen[entry.Path] = true
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func parseSnapshotTreeRecord(record []byte) (snapshotTreeEntry, error) {
	tab := bytes.IndexByte(record, '\t')
	if tab <= 0 || tab == len(record)-1 {
		return snapshotTreeEntry{}, errors.New("committed snapshot tree entry is malformed")
	}
	meta := strings.Fields(string(record[:tab]))
	if len(meta) != 3 {
		return snapshotTreeEntry{}, errors.New("committed snapshot tree entry metadata is malformed")
	}
	mode, entryType, objectID, relative := meta[0], meta[1], meta[2], string(record[tab+1:])
	if entryType != "blob" {
		return snapshotTreeEntry{}, fmt.Errorf("unsupported committed snapshot entry %q type %q", relative, entryType)
	}
	if !snapshotObjectIDPattern.MatchString(objectID) {
		return snapshotTreeEntry{}, fmt.Errorf("unsupported committed snapshot object id %q", objectID)
	}
	if _, err := cleanRepoRelativePath("committed snapshot path", relative); err != nil {
		return snapshotTreeEntry{}, err
	}
	if err := validateSafeRepositoryPath("committed snapshot path", relative); err != nil {
		return snapshotTreeEntry{}, err
	}
	kind := ""
	switch mode {
	case "100644", "100755":
		kind = snapshotSourceRegular
	case "120000":
		kind = snapshotSourceSymlink
	default:
		return snapshotTreeEntry{}, fmt.Errorf("unsupported committed snapshot entry mode %q for %q", mode, relative)
	}
	return snapshotTreeEntry{Mode: mode, ObjectID: objectID, Path: relative, Kind: kind}, nil
}

func materializeSnapshotTree(ctx context.Context, snapshotRoot, sha string) error {
	entries, err := listSnapshotTree(ctx, snapshotRoot, sha)
	if err != nil {
		return err
	}
	fsRoot, err := openRepoFS(snapshotRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	for _, entry := range entries {
		blob, err := runSnapshotGitOutput(ctx, snapshotRoot, "cat-file", "blob", entry.ObjectID)
		if err != nil {
			return fmt.Errorf("read committed snapshot blob %s for %q: %w", entry.ObjectID, entry.Path, err)
		}
		if err := writeSnapshotTreeEntry(fsRoot, entry, blob); err != nil {
			return err
		}
	}
	return nil
}

func writeSnapshotTreeEntry(fsRoot *repoFS, entry snapshotTreeEntry, blob []byte) error {
	clean, err := cleanRepoRelativePath(snapshotSourceResource, entry.Path)
	if err != nil {
		return err
	}
	directory := filepath.Dir(clean)
	if directory != "." {
		if err := fsRoot.mkdirAll("snapshot source directory", filepath.ToSlash(directory)); err != nil {
			return err
		}
	}
	switch entry.Mode {
	case "100644", "100755":
		permissions := os.FileMode(0o644)
		if entry.Mode == "100755" {
			permissions = 0o755
		}
		file, err := fsRoot.root.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_EXCL, permissions)
		if err != nil {
			return fmt.Errorf("materialize committed snapshot source %q: %w", entry.Path, err)
		}
		_, writeErr := file.Write(blob)
		closeErr := file.Close()
		if writeErr != nil {
			return fmt.Errorf("write committed snapshot source %q: %w", entry.Path, writeErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close committed snapshot source %q: %w", entry.Path, closeErr)
		}
		if entry.Mode == "100755" {
			if err := fsRoot.root.Chmod(clean, permissions); err != nil {
				return fmt.Errorf("set committed snapshot source mode %q: %w", entry.Path, err)
			}
		}
	case "120000":
		target := string(blob)
		if err := validateSnapshotSymlinkTarget(entry.Path, target); err != nil {
			return err
		}
		if err := fsRoot.root.Symlink(target, clean); err != nil {
			return fmt.Errorf("materialize committed snapshot symlink %q: %w", entry.Path, err)
		}
	default:
		return fmt.Errorf("unsupported committed snapshot entry mode %q for %q", entry.Mode, entry.Path)
	}
	return nil
}

func buildSnapshotSources(ctx context.Context, snapshotRoot, sha string) ([]SnapshotSourceFile, map[string]string, error) {
	entries, err := listSnapshotTree(ctx, snapshotRoot, sha)
	if err != nil {
		return nil, nil, err
	}
	fsRoot, err := openRepoFS(snapshotRoot)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = fsRoot.Close() }()
	sources := make([]SnapshotSourceFile, 0, len(entries))
	kinds := map[string]string{}
	for _, entry := range entries {
		blob, err := runSnapshotGitOutput(ctx, snapshotRoot, "cat-file", "blob", entry.ObjectID)
		if err != nil {
			return nil, nil, fmt.Errorf("read committed snapshot blob %s for %q: %w", entry.ObjectID, entry.Path, err)
		}
		source, err := snapshotSourceEntry(fsRoot, entry, blob)
		if err != nil {
			return nil, nil, err
		}
		sources = append(sources, source)
		kinds[entry.Path] = entry.Kind
	}
	return sources, kinds, nil
}

func snapshotSourceEntry(fsRoot *repoFS, entry snapshotTreeEntry, blob []byte) (SnapshotSourceFile, error) {
	source := SnapshotSourceFile{
		Path:          entry.Path,
		Kind:          entry.Kind,
		Mode:          entry.Mode,
		GitObjectID:   entry.ObjectID,
		GitBlobSHA256: DigestData(blob),
	}
	switch entry.Mode {
	case "100644", "100755":
		info, clean, err := fsRoot.lstat(snapshotSourceResource, entry.Path)
		if err != nil {
			return SnapshotSourceFile{}, err
		}
		if !info.Mode().IsRegular() {
			return SnapshotSourceFile{}, fmt.Errorf("committed snapshot source %q is not a regular file", entry.Path)
		}
		if runtime.GOOS != "windows" {
			actualExecutable := info.Mode().Perm()&0o111 != 0
			if actualExecutable != (entry.Mode == "100755") {
				return SnapshotSourceFile{}, fmt.Errorf("committed snapshot source %q mode does not match Git tree", entry.Path)
			}
		}
		data, err := fsRoot.root.ReadFile(clean)
		if err != nil {
			return SnapshotSourceFile{}, fmt.Errorf("read committed snapshot source %q: %w", entry.Path, err)
		}
		if !bytes.Equal(data, blob) {
			return SnapshotSourceFile{}, fmt.Errorf("committed snapshot source %q content does not match Git blob %s", entry.Path, entry.ObjectID)
		}
		source.Bytes = int64(len(data))
		source.SHA256 = DigestData(data)
		return source, nil
	case "120000":
		info, clean, err := fsRoot.lstatFinalAllowSymlink("committed snapshot symlink", entry.Path)
		if err != nil {
			return SnapshotSourceFile{}, err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return SnapshotSourceFile{}, fmt.Errorf("committed snapshot symlink %q is not a symbolic link", entry.Path)
		}
		target, err := fsRoot.root.Readlink(clean)
		if err != nil {
			return SnapshotSourceFile{}, fmt.Errorf("read committed snapshot symlink %q: %w", entry.Path, err)
		}
		if target != string(blob) {
			return SnapshotSourceFile{}, fmt.Errorf("committed snapshot symlink %q target does not match Git blob %s", entry.Path, entry.ObjectID)
		}
		if err := validateSnapshotSymlinkTarget(entry.Path, target); err != nil {
			return SnapshotSourceFile{}, err
		}
		source.LinkTarget = target
		return source, nil
	default:
		return SnapshotSourceFile{}, fmt.Errorf("unsupported committed snapshot entry mode %q for %q", entry.Mode, entry.Path)
	}
}

func validateSnapshotSymlinkTarget(relative, target string) error {
	if target == "" || strings.ContainsRune(target, '\x00') || filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return fmt.Errorf("committed snapshot symlink %q has unsafe target %q", relative, target)
	}
	joined := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(filepath.FromSlash(relative)), filepath.FromSlash(target))))
	if joined == ".." || strings.HasPrefix(joined, "../") || filepath.IsAbs(joined) {
		return fmt.Errorf("committed snapshot symlink %q escapes the repository: %q", relative, target)
	}
	return nil
}

func validateSnapshotProjectProperties(snapshotRoot string, sources []SnapshotSourceFile, config Config) error {
	found := false
	for _, source := range sources {
		if source.Path != ProjectPropertiesPath {
			continue
		}
		found = true
		if source.Kind != snapshotSourceRegular {
			return fmt.Errorf("%s in committed snapshot is not a regular file", ProjectPropertiesPath)
		}
	}
	if !found {
		return nil
	}
	data, err := ReadRepositoryFile(snapshotRoot, ProjectPropertiesPath)
	if err != nil {
		return err
	}
	properties, err := ParseProjectProperties(string(data))
	if err != nil {
		return err
	}
	if config.Organization != "" && properties["sonar.organization"] != config.Organization {
		return errors.New("committed sonar-project.properties organization does not match runtime configuration")
	}
	if config.ProjectKey != "" && properties["sonar.projectKey"] != config.ProjectKey {
		return errors.New("committed sonar-project.properties project key does not match runtime configuration")
	}
	return nil
}

func snapshotConfigDigest(config Config) (string, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("encode snapshot configuration evidence: %w", err)
	}
	return DigestData(data), nil
}

func writeSnapshotReport(repoFSRoot *repoFS, snapshotRoot string, report CoverageReport, config Config, modulePath string, sourceKinds map[string]string, committedRegular map[string]bool) (SnapshotReportEvidence, error) {
	if report.Status != CoverageStatusAvailable {
		return SnapshotReportEvidence{}, fmt.Errorf("coverage report %s is %s", report.Language, report.Status)
	}
	if err := validateRelativePath("coverage report path", report.Path); err != nil {
		return SnapshotReportEvidence{}, err
	}
	if err := validateSafeRepositoryPath("coverage report path", report.Path); err != nil {
		return SnapshotReportEvidence{}, err
	}
	if err := ValidateCoverageLanguageFormat(report.Language, report.Format); err != nil {
		return SnapshotReportEvidence{}, err
	}
	if _, conflicts := sourceKinds[report.Path]; conflicts {
		return SnapshotReportEvidence{}, fmt.Errorf("coverage report path %s conflicts with committed snapshot source", report.Path)
	}
	raw, err := repoFSRoot.readRegularFile("raw coverage report", report.Path)
	if err != nil {
		return SnapshotReportEvidence{}, fmt.Errorf("read coverage report %s: %w", report.Path, err)
	}
	if int64(len(raw)) != report.Bytes || DigestData(raw) != report.SHA256 {
		return SnapshotReportEvidence{}, fmt.Errorf("coverage report %s changed before snapshot", report.Path)
	}
	workingDir, err := coverageCommandWorkingDirectory(config, report)
	if err != nil {
		return SnapshotReportEvidence{}, err
	}
	normalized, err := normalizeCoverageReportForSnapshot(raw, report.Format, snapshotRoot, repoFSRoot.rootPath, workingDir, modulePath)
	if err != nil {
		return SnapshotReportEvidence{}, fmt.Errorf("normalize coverage report %s: %w", report.Path, err)
	}
	if err := validateNormalizedCoverageSources(report.Format, normalized, modulePath, committedRegular); err != nil {
		return SnapshotReportEvidence{}, fmt.Errorf("validate normalized coverage report %s: %w", report.Path, err)
	}
	snapshotFS, err := openRepoFS(snapshotRoot)
	if err != nil {
		return SnapshotReportEvidence{}, err
	}
	defer func() { _ = snapshotFS.Close() }()
	if err := snapshotFS.writeAtomic("normalized coverage report", report.Path, normalized, 0o644); err != nil {
		return SnapshotReportEvidence{}, err
	}
	return SnapshotReportEvidence{
		Language:         report.Language,
		Format:           report.Format,
		Path:             report.Path,
		RawBytes:         report.Bytes,
		RawSHA256:        report.SHA256,
		NormalizedBytes:  int64(len(normalized)),
		NormalizedSHA256: DigestData(normalized),
	}, nil
}

func validateNormalizedCoverageSources(format string, normalized []byte, modulePath string, committed map[string]bool) error {
	switch format {
	case FormatGoCoverprofile:
		return validateNormalizedGoSources(normalized, modulePath, committed)
	case FormatLCOV:
		return validateNormalizedLCOVSources(normalized, committed)
	case FormatCobertura:
		return validateNormalizedCoberturaSources(normalized, committed)
	default:
		return fmt.Errorf("unsupported coverage format %q", format)
	}
}

func requireCommittedCoverageSource(relative string, committed map[string]bool) error {
	clean, err := cleanRepoRelativePath(snapshotCoverageSourceRes, relative)
	if err != nil {
		return err
	}
	slash := filepath.ToSlash(clean)
	if !committed[slash] {
		return fmt.Errorf("coverage source path %q is not a committed regular snapshot file", relative)
	}
	return nil
}

func validateNormalizedGoSources(normalized []byte, modulePath string, committed map[string]bool) error {
	lines := strings.Split(strings.ReplaceAll(string(normalized), "\r\n", "\n"), "\n")
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if index == 0 || trimmed == "" {
			continue
		}
		match := goCoverageRecordPattern.FindStringSubmatch(trimmed)
		if match == nil {
			return fmt.Errorf("invalid normalized Go coverage record %q", trimmed)
		}
		source := strings.TrimSpace(match[1])
		if modulePath != "" {
			if !strings.HasPrefix(source, modulePath+"/") {
				return fmt.Errorf("normalized Go coverage source %q is outside module %q", source, modulePath)
			}
			source = strings.TrimPrefix(source, modulePath+"/")
		}
		if err := requireCommittedCoverageSource(source, committed); err != nil {
			return err
		}
	}
	return nil
}

func validateNormalizedLCOVSources(normalized []byte, committed map[string]bool) error {
	scanner := bufio.NewScanner(bytes.NewReader(normalized))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "SF:") {
			continue
		}
		if err := requireCommittedCoverageSource(strings.TrimSpace(strings.TrimPrefix(line, "SF:")), committed); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read normalized LCOV: %w", err)
	}
	return nil
}

func validateNormalizedCoberturaSources(normalized []byte, committed map[string]bool) error {
	decoder := xml.NewDecoder(bytes.NewReader(normalized))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("parse normalized Cobertura XML: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "class" {
			continue
		}
		for _, attr := range start.Attr {
			if attr.Name.Local != "filename" {
				continue
			}
			if err := requireCommittedCoverageSource(strings.TrimSpace(attr.Value), committed); err != nil {
				return err
			}
		}
	}
}

// Verify revalidates ownership, exact snapshot HEAD, committed source bytes,
// configuration binding, raw/normalized report evidence and unexpected files.
func (GitWorktreeSnapshotter) Verify(ctx context.Context, repoRoot string, snapshot CandidateSnapshot, reports []CoverageReport, config Config, allowedGenerated []string) error {
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	_, rootPath, sha, err := validateSnapshotRoot(fsRoot, snapshot)
	if err != nil {
		return err
	}
	if err := verifySnapshotBinding(ctx, rootPath, snapshot.Manifest, sha, config); err != nil {
		return err
	}
	return verifySnapshotContents(rootPath, snapshot.Manifest, reports, allowedGenerated)
}

func validateSnapshotRoot(fsRoot *repoFS, snapshot CandidateSnapshot) (string, string, string, error) {
	rootRelative, _, rootPath, err := validateSnapshotLocation(fsRoot, snapshot)
	if err != nil {
		return "", "", "", err
	}
	info, _, err := fsRoot.lstat(snapshotRootResource, rootRelative)
	if err != nil || !info.IsDir() {
		return "", "", "", errors.New("isolated candidate snapshot directory is missing or unsafe")
	}
	sha, ok := NormalizeSHA(snapshot.CommitSHA)
	if !ok {
		return "", "", "", errors.New("snapshot candidate commit SHA is invalid")
	}
	if snapshot.Manifest.CommitSHA != sha {
		return "", "", "", errors.New("snapshot manifest commit does not match candidate commit")
	}
	return rootRelative, rootPath, sha, nil
}

func verifySnapshotBinding(ctx context.Context, rootPath string, manifest SnapshotManifest, sha string, config Config) error {
	head, err := snapshotHead(ctx, rootPath)
	if err != nil {
		return fmt.Errorf("verify isolated snapshot HEAD: %w", err)
	}
	if head != sha {
		return fmt.Errorf("isolated snapshot HEAD %s does not match candidate %s", head, sha)
	}
	if err := verifySnapshotManifestAgainstTree(ctx, rootPath, manifest, sha); err != nil {
		return err
	}
	if err := verifySnapshotIndex(ctx, rootPath, manifest.Sources); err != nil {
		return err
	}
	expectedConfigDigest, err := snapshotConfigDigest(config)
	if err != nil {
		return err
	}
	if manifest.ConfigDigest != expectedConfigDigest {
		return errors.New("isolated snapshot configuration binding changed")
	}
	gitFileDigest, err := snapshotGitFileDigest(rootPath)
	if err != nil {
		return err
	}
	if manifest.GitFileSHA256 != "" && gitFileDigest != manifest.GitFileSHA256 {
		return errors.New("isolated snapshot git metadata changed")
	}
	return nil
}

func verifySnapshotManifestAgainstTree(ctx context.Context, snapshotRoot string, manifest SnapshotManifest, sha string) error {
	entries, err := listSnapshotTree(ctx, snapshotRoot, sha)
	if err != nil {
		return fmt.Errorf("verify immutable snapshot tree: %w", err)
	}
	if len(entries) != len(manifest.Sources) {
		return fmt.Errorf("snapshot manifest source count does not match immutable Git tree at %s", sha)
	}
	expected := make(map[string]SnapshotSourceFile, len(manifest.Sources))
	for _, source := range manifest.Sources {
		if _, duplicate := expected[source.Path]; duplicate {
			return fmt.Errorf("snapshot manifest contains duplicate source %q", source.Path)
		}
		expected[source.Path] = source
	}
	for _, entry := range entries {
		source, ok := expected[entry.Path]
		if !ok {
			return fmt.Errorf("snapshot manifest is missing immutable Git tree entry %q", entry.Path)
		}
		if source.Mode != entry.Mode || source.Kind != entry.Kind || source.GitObjectID != entry.ObjectID {
			return fmt.Errorf("snapshot manifest source %q does not match immutable Git tree at %s", entry.Path, sha)
		}
		delete(expected, entry.Path)
	}
	if len(expected) > 0 {
		paths := make([]string, 0, len(expected))
		for path := range expected {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		return fmt.Errorf("snapshot manifest source %q is not present in immutable Git tree at %s", paths[0], sha)
	}
	return nil
}

func verifySnapshotIndex(ctx context.Context, snapshotRoot string, sources []SnapshotSourceFile) error {
	output, err := runSnapshotGitOutput(ctx, snapshotRoot, "ls-files", "--stage", "-z")
	if err != nil {
		return fmt.Errorf("read isolated snapshot index: %w", err)
	}
	indexed := map[string]string{}
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		entry, err := parseSnapshotIndexRecord(record)
		if err != nil {
			return err
		}
		if _, duplicate := indexed[entry.Path]; duplicate {
			return fmt.Errorf("isolated snapshot index contains duplicate path %q", entry.Path)
		}
		indexed[entry.Path] = entry.Mode + " " + entry.ObjectID
	}
	if len(indexed) != len(sources) {
		return fmt.Errorf("isolated snapshot index has %d entries; expected %d committed sources", len(indexed), len(sources))
	}
	for _, source := range sources {
		expected := source.Mode + " " + source.GitObjectID
		actual, ok := indexed[source.Path]
		if !ok {
			return fmt.Errorf("isolated snapshot index is missing committed source %q", source.Path)
		}
		if actual != expected {
			return fmt.Errorf("isolated snapshot index entry %q does not match immutable Git tree", source.Path)
		}
	}
	return nil
}

func parseSnapshotIndexRecord(record []byte) (snapshotTreeEntry, error) {
	tab := bytes.IndexByte(record, '\t')
	if tab <= 0 || tab == len(record)-1 {
		return snapshotTreeEntry{}, errors.New("isolated snapshot index entry is malformed")
	}
	meta := strings.Fields(string(record[:tab]))
	if len(meta) != 3 || meta[2] != "0" {
		return snapshotTreeEntry{}, errors.New("isolated snapshot index entry metadata is malformed")
	}
	mode, objectID, relative := meta[0], meta[1], string(record[tab+1:])
	if !snapshotObjectIDPattern.MatchString(objectID) {
		return snapshotTreeEntry{}, fmt.Errorf("isolated snapshot index object id %q is invalid", objectID)
	}
	if _, err := cleanRepoRelativePath(snapshotSourceResource, relative); err != nil {
		return snapshotTreeEntry{}, err
	}
	if err := validateSafeRepositoryPath(snapshotSourceResource, relative); err != nil {
		return snapshotTreeEntry{}, err
	}
	kind := snapshotSourceRegular
	if mode == "120000" {
		kind = snapshotSourceSymlink
	} else if mode != "100644" && mode != "100755" {
		return snapshotTreeEntry{}, fmt.Errorf("isolated snapshot index entry %q has unsupported mode %q", relative, mode)
	}
	return snapshotTreeEntry{Mode: mode, ObjectID: objectID, Path: relative, Kind: kind}, nil
}

func verifySnapshotContents(rootPath string, manifest SnapshotManifest, reports []CoverageReport, allowedGenerated []string) error {
	if err := verifySnapshotReports(rootPath, manifest, reports); err != nil {
		return err
	}
	expectedFiles := map[string]string{".git": snapshotSourceRegular}
	for _, source := range manifest.Sources {
		if err := verifySnapshotSource(rootPath, source); err != nil {
			return err
		}
		expectedFiles[source.Path] = source.Kind
	}
	for _, report := range manifest.Reports {
		expectedFiles[report.Path] = snapshotSourceRegular
	}
	return verifySnapshotTree(rootPath, expectedFiles, allowedGenerated)
}

func validateSnapshotLocation(fsRoot *repoFS, snapshot CandidateSnapshot) (string, string, string, error) {
	if strings.TrimSpace(snapshot.Root) == "" {
		return "", "", "", errors.New("snapshot root is missing")
	}
	if strings.TrimSpace(snapshot.Token) == "" {
		return "", "", "", errors.New("snapshot ownership token is missing")
	}
	absolute, err := filepath.Abs(snapshot.Root)
	if err != nil {
		return "", "", "", err
	}
	relative, err := filepath.Rel(fsRoot.rootPath, absolute)
	if err != nil {
		return "", "", "", err
	}
	relative = filepath.ToSlash(relative)
	base := filepath.Base(filepath.FromSlash(relative))
	if filepath.ToSlash(filepath.Dir(filepath.FromSlash(relative))) != snapshotParentRelative || !strings.HasPrefix(base, "candidate-") {
		return "", "", "", errors.New("snapshot root is outside the invocation-owned snapshot directory")
	}
	clean, err := cleanRepoRelativePath(snapshotRootResource, relative)
	if err != nil {
		return "", "", "", err
	}
	marker, err := cleanRepoRelativePath("snapshot ownership marker", snapshotParentRelative+"/"+base+".owner")
	if err != nil {
		return "", "", "", err
	}
	markerData, err := fsRoot.readRegularFile("snapshot ownership marker", filepath.ToSlash(marker))
	if err != nil {
		return "", "", "", fmt.Errorf("snapshot ownership marker is invalid: %w", err)
	}
	if strings.TrimSpace(string(markerData)) != snapshot.Token {
		return "", "", "", errors.New("snapshot ownership marker does not match invocation token")
	}
	return filepath.ToSlash(clean), filepath.ToSlash(marker), filepath.Join(fsRoot.rootPath, clean), nil
}

func verifySnapshotReports(snapshotRoot string, manifest SnapshotManifest, reports []CoverageReport) error {
	if len(manifest.Reports) != len(reports) {
		return errors.New("snapshot normalized report count does not match prepared coverage evidence")
	}
	expectedRaw, err := indexPreparedReports(reports)
	if err != nil {
		return err
	}
	snapshotFS, err := openRepoFS(snapshotRoot)
	if err != nil {
		return err
	}
	defer func() { _ = snapshotFS.Close() }()
	seen := map[string]bool{}
	for _, report := range manifest.Reports {
		if err := verifySnapshotReportEntry(snapshotFS, report, expectedRaw, seen); err != nil {
			return err
		}
	}
	if len(seen) != len(expectedRaw) {
		return errors.New("snapshot reports do not cover all prepared coverage evidence")
	}
	return nil
}

func indexPreparedReports(reports []CoverageReport) (map[string]CoverageReport, error) {
	expected := make(map[string]CoverageReport, len(reports))
	for _, report := range reports {
		key := reportKey(report.Language, report.Format, report.Path)
		if _, exists := expected[key]; exists {
			return nil, fmt.Errorf("duplicate prepared coverage report %s", report.Path)
		}
		expected[key] = report
	}
	return expected, nil
}

func verifySnapshotReportEntry(snapshotFS *repoFS, report SnapshotReportEvidence, expectedRaw map[string]CoverageReport, seen map[string]bool) error {
	key := reportKey(report.Language, report.Format, report.Path)
	raw, ok := expectedRaw[key]
	if !ok {
		return fmt.Errorf("snapshot report %s is not declared by prepared coverage evidence", report.Path)
	}
	if seen[key] {
		return fmt.Errorf("duplicate snapshot report %s", report.Path)
	}
	seen[key] = true
	if raw.Status != CoverageStatusAvailable || raw.Bytes != report.RawBytes || raw.SHA256 != report.RawSHA256 {
		return fmt.Errorf("raw coverage evidence for %s changed after snapshot creation", report.Path)
	}
	data, err := snapshotFS.readRegularFile("normalized coverage report", report.Path)
	if err != nil {
		return fmt.Errorf("read normalized coverage report %s: %w", report.Path, err)
	}
	if int64(len(data)) != report.NormalizedBytes || DigestData(data) != report.NormalizedSHA256 {
		return fmt.Errorf("normalized coverage report %s changed in the isolated snapshot", report.Path)
	}
	if err := ValidateCoverageReportData(report.Format, data); err != nil {
		return fmt.Errorf("normalized coverage report %s is invalid: %w", report.Path, err)
	}
	return nil
}

func reportKey(language, format, path string) string {
	return language + "\x00" + format + "\x00" + path
}

func verifySnapshotSource(snapshotRoot string, source SnapshotSourceFile) error {
	if _, err := cleanRepoRelativePath(snapshotSourceResource, source.Path); err != nil {
		return err
	}
	if source.GitObjectID == "" || source.GitBlobSHA256 == "" {
		return fmt.Errorf("committed snapshot source %s is missing immutable Git identity", source.Path)
	}
	snapshotFS, err := openRepoFS(snapshotRoot)
	if err != nil {
		return err
	}
	defer func() { _ = snapshotFS.Close() }()
	switch source.Kind {
	case snapshotSourceRegular:
		return verifySnapshotRegularSource(snapshotFS, source)
	case snapshotSourceSymlink:
		return verifySnapshotSymlinkSource(snapshotFS, source)
	default:
		return fmt.Errorf("committed snapshot source %s has unsupported kind %q", source.Path, source.Kind)
	}
}

func verifySnapshotRegularSource(snapshotFS *repoFS, source SnapshotSourceFile) error {
	info, clean, err := snapshotFS.lstat(snapshotSourceResource, source.Path)
	if err != nil {
		return fmt.Errorf("committed snapshot source %s is missing or unsafe: %w", source.Path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("committed snapshot source %s was replaced", source.Path)
	}
	if runtime.GOOS != "windows" && (info.Mode().Perm()&0o111 != 0) != (source.Mode == "100755") {
		return fmt.Errorf("committed snapshot source %s mode changed", source.Path)
	}
	data, err := snapshotFS.root.ReadFile(clean)
	if err != nil {
		return fmt.Errorf("committed snapshot source %s is missing or unsafe: %w", source.Path, err)
	}
	digest := DigestData(data)
	if int64(len(data)) != source.Bytes || digest != source.SHA256 || digest != source.GitBlobSHA256 {
		return fmt.Errorf("committed snapshot source %s changed", source.Path)
	}
	return nil
}

func verifySnapshotSymlinkSource(snapshotFS *repoFS, source SnapshotSourceFile) error {
	info, clean, err := snapshotFS.lstatFinalAllowSymlink("committed snapshot symlink", source.Path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("committed snapshot symlink %s was replaced", source.Path)
	}
	target, err := snapshotFS.root.Readlink(clean)
	if err != nil || target != source.LinkTarget {
		return fmt.Errorf("committed snapshot symlink %s target changed", source.Path)
	}
	if DigestData([]byte(target)) != source.GitBlobSHA256 {
		return fmt.Errorf("committed snapshot symlink %s does not match Git blob identity", source.Path)
	}
	return validateSnapshotSymlinkTarget(source.Path, target)
}

func verifySnapshotTree(snapshotRoot string, expectedFiles map[string]string, allowedGenerated []string) error {
	allowedPrefixes, err := cleanSnapshotGeneratedPrefixes(allowedGenerated)
	if err != nil {
		return err
	}
	verifier := snapshotTreeVerifier{
		snapshotRoot:    snapshotRoot,
		expectedFiles:   expectedFiles,
		expectedDirs:    expectedSnapshotDirectories(expectedFiles, allowedPrefixes),
		allowedPrefixes: allowedPrefixes,
		seen:            map[string]bool{},
	}
	if err := filepath.WalkDir(snapshotRoot, verifier.verifyEntry); err != nil {
		return err
	}
	for name := range expectedFiles {
		if !verifier.seen[name] {
			return fmt.Errorf("isolated snapshot is missing expected file %s", name)
		}
	}
	return nil
}

type snapshotTreeVerifier struct {
	snapshotRoot    string
	expectedFiles   map[string]string
	expectedDirs    map[string]bool
	allowedPrefixes []string
	seen            map[string]bool
}

func cleanSnapshotGeneratedPrefixes(allowedGenerated []string) ([]string, error) {
	prefixes := make([]string, 0, len(allowedGenerated))
	for _, prefix := range allowedGenerated {
		if strings.TrimSpace(prefix) == "" {
			continue
		}
		clean, err := cleanRepoRelativePath("allowed snapshot generated path", prefix)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, filepath.ToSlash(clean))
	}
	return prefixes, nil
}

func expectedSnapshotDirectories(expectedFiles map[string]string, allowedPrefixes []string) map[string]bool {
	dirs := map[string]bool{}
	addParents(dirs, expectedFiles)
	for _, prefix := range allowedPrefixes {
		dirs[prefix] = true
		for _, ancestor := range parentDirectories(prefix) {
			dirs[ancestor] = true
		}
	}
	return dirs
}

func (v snapshotTreeVerifier) verifyEntry(path string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	if path == v.snapshotRoot {
		return nil
	}
	relative, err := filepath.Rel(v.snapshotRoot, path)
	if err != nil {
		return err
	}
	relative = filepath.ToSlash(relative)
	if relative == ".git" {
		v.seen[relative] = true
		return nil
	}
	if isAllowedGenerated(relative, v.allowedPrefixes) {
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("isolated snapshot generated path %s is a symbolic link", relative)
		}
		return nil
	}
	if entry.IsDir() {
		if !v.expectedDirs[relative] {
			return fmt.Errorf("isolated snapshot contains unexpected directory %s", relative)
		}
		return nil
	}
	return v.verifyFile(relative, entry)
}

func (v snapshotTreeVerifier) verifyFile(relative string, entry fs.DirEntry) error {
	expectedKind, ok := v.expectedFiles[relative]
	if !ok {
		return fmt.Errorf("isolated snapshot contains unexpected generated or untracked file %s", relative)
	}
	v.seen[relative] = true
	actualKind := snapshotSourceRegular
	if entry.Type()&os.ModeSymlink != 0 {
		actualKind = snapshotSourceSymlink
	}
	if actualKind != expectedKind {
		return fmt.Errorf("isolated snapshot entry %s kind changed", relative)
	}
	if entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
		return nil
	}
	return fmt.Errorf("isolated snapshot entry %s has unsupported file type", relative)
}

func addParents(dirs map[string]bool, files map[string]string) {
	for name := range files {
		for _, parent := range parentDirectories(name) {
			dirs[parent] = true
		}
	}
}

func parentDirectories(relative string) []string {
	var parents []string
	current := filepath.ToSlash(filepath.Dir(filepath.FromSlash(relative)))
	for current != "." && current != "/" && current != "" {
		parents = append(parents, current)
		current = filepath.ToSlash(filepath.Dir(filepath.FromSlash(current)))
	}
	return parents
}

func isAllowedGenerated(relative string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if relative == prefix || strings.HasPrefix(relative, prefix+"/") {
			return true
		}
	}
	return false
}

// Remove deletes only the invocation-owned candidate worktree and marker.
func (GitWorktreeSnapshotter) Remove(ctx context.Context, repoRoot string, snapshot CandidateSnapshot) error {
	if snapshot.Root == "" {
		return nil
	}
	fsRoot, err := openRepoFS(repoRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	rootRelative, markerRelative, rootPath, err := validateSnapshotLocation(fsRoot, snapshot)
	if err != nil {
		return err
	}
	var errs []error
	rootInfo, rootErr := fsRoot.root.Lstat(rootRelative)
	if rootErr == nil {
		if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
			return errors.New("snapshot root is not a safe invocation-owned directory")
		}
		if err := runSnapshotGit(ctx, fsRoot.rootPath, "worktree", "remove", "--force", rootPath); err != nil {
			errs = append(errs, err)
			if removeErr := fsRoot.removeAll(snapshotRootResource, rootRelative); removeErr != nil {
				errs = append(errs, removeErr)
			}
		}
	} else if !errors.Is(rootErr, fs.ErrNotExist) {
		return rootErr
	}
	if err := fsRoot.root.Remove(markerRelative); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("remove snapshot ownership marker: %w", err))
	}
	return errors.Join(errs...)
}

func runSnapshotGit(ctx context.Context, repoRoot string, args ...string) error {
	_, err := runSnapshotGitOutput(ctx, repoRoot, args...)
	return err
}

func runSnapshotGitOutput(ctx context.Context, repoRoot string, args ...string) ([]byte, error) {
	cmd, err := newProvenanceGitCommand(ctx, repoRoot, args...)
	if err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return stdout.Bytes(), nil
}

func coverageCommandWorkingDirectory(config Config, report CoverageReport) (string, error) {
	for _, command := range config.Coverage.Commands {
		for _, spec := range command.Reports {
			if spec.Path == report.Path && spec.Format == report.Format && spec.Language == report.Language {
				return command.WorkingDirectory, nil
			}
		}
	}
	return "", fmt.Errorf("coverage report %s is not declared in configuration", report.Path)
}

func readModulePath(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if match := modulePathPattern.FindStringSubmatch(line); match != nil {
			return strings.Trim(match[1], `"`)
		}
	}
	return ""
}

func normalizeCoverageReportForSnapshot(data []byte, format, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	var normalized []byte
	var err error
	switch format {
	case FormatGoCoverprofile:
		normalized, err = normalizeGoCoverageSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	case FormatLCOV:
		normalized, err = normalizeLCOVSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	case FormatCobertura:
		normalized, err = normalizeCoberturaSnapshot(data, snapshotRoot, originalRoot, workingDir, modulePath)
	default:
		return nil, fmt.Errorf("unsupported coverage format %q", format)
	}
	if err != nil {
		return nil, err
	}
	if err := ValidateCoverageReportData(format, normalized); err != nil {
		return nil, fmt.Errorf("normalized report is invalid: %w", err)
	}
	return normalized, nil
}

func normalizeGoCoverageSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if index == 0 || trimmed == "" {
			continue
		}
		match := goCoverageRecordPattern.FindStringSubmatch(trimmed)
		if match == nil {
			return nil, fmt.Errorf("invalid Go coverage record %q", trimmed)
		}
		normalizedPath, err := normalizeGoSourcePath(snapshotRoot, originalRoot, workingDir, modulePath, match[1])
		if err != nil {
			return nil, err
		}
		lines[index] = normalizedPath + ":" + match[2]
	}
	output := strings.Join(lines, "\n")
	if strings.HasSuffix(string(data), "\n") && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return []byte(output), nil
}

func normalizeGoSourcePath(snapshotRoot, originalRoot, workingDir, modulePath, raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		return "", errors.New("empty Go coverage source path")
	}
	if modulePath != "" && strings.HasPrefix(raw, modulePath+"/") {
		relative := strings.TrimPrefix(raw, modulePath+"/")
		if err := validateSnapshotSourceExists(snapshotRoot, relative); err != nil {
			return "", err
		}
		return modulePath + "/" + filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative))), nil
	}
	relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw)
	if err != nil {
		return "", err
	}
	if modulePath != "" {
		return modulePath + "/" + relative, nil
	}
	return relative, nil
}

func normalizeLCOVSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	_ = modulePath
	var output strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SF:") {
			raw := strings.TrimSpace(strings.TrimPrefix(trimmed, "SF:"))
			relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw)
			if err != nil {
				return nil, err
			}
			output.WriteString("SF:" + relative + "\n")
			continue
		}
		output.WriteString(line + "\n")
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read LCOV report: %w", err)
	}
	return []byte(output.String()), nil
}

func normalizeCoberturaSnapshot(data []byte, snapshotRoot, originalRoot, workingDir, modulePath string) ([]byte, error) {
	_ = modulePath
	var output bytes.Buffer
	decoder := xml.NewDecoder(bytes.NewReader(data))
	encoder := xml.NewEncoder(&output)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse Cobertura XML: %w", err)
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "class" {
			for index := range start.Attr {
				if start.Attr[index].Name.Local != "filename" {
					continue
				}
				relative, err := resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, start.Attr[index].Value)
				if err != nil {
					return nil, err
				}
				start.Attr[index].Value = relative
				token = start
			}
		}
		if err := encoder.EncodeToken(token); err != nil {
			return nil, fmt.Errorf("encode Cobertura XML: %w", err)
		}
	}
	if err := encoder.Flush(); err != nil {
		return nil, fmt.Errorf("flush Cobertura XML: %w", err)
	}
	return output.Bytes(), nil
}

func resolveSnapshotSourcePath(snapshotRoot, originalRoot, workingDir, raw string) (string, error) {
	relative, err := snapshotRelativeSource(originalRoot, raw)
	if err != nil {
		return "", err
	}
	candidates := []string{relative}
	if workingDir != "" && workingDir != "." {
		candidates = append([]string{filepath.ToSlash(filepath.Join(workingDir, relative))}, candidates...)
	}
	matches := existingSnapshotSources(snapshotRoot, candidates)
	if len(matches) == 0 {
		return "", fmt.Errorf("coverage source path %q is not present in the committed snapshot", raw)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("coverage source path %q is ambiguous across %s", raw, strings.Join(matches, ", "))
	}
	return matches[0], nil
}

func snapshotRelativeSource(originalRoot, raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" || strings.Contains(raw, "\x00") || strings.Contains(raw, "://") {
		return "", fmt.Errorf("coverage source path %q is invalid", raw)
	}
	relative, err := snapshotRawPath(originalRoot, raw)
	if err != nil {
		return "", err
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, "../") || filepath.IsAbs(relative) {
		return "", fmt.Errorf("coverage source path %q escapes repository", raw)
	}
	return relative, nil
}

func snapshotRawPath(originalRoot, raw string) (string, error) {
	if !filepath.IsAbs(raw) && !strings.HasPrefix(raw, "/") {
		return filepath.ToSlash(filepath.Clean(filepath.FromSlash(raw))), nil
	}
	absRoot, err := filepath.Abs(originalRoot)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, filepath.Clean(filepath.FromSlash(raw)))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func existingSnapshotSources(snapshotRoot string, candidates []string) []string {
	var matches []string
	for _, candidate := range candidates {
		if err := validateSnapshotSourceExists(snapshotRoot, candidate); err == nil {
			matches = append(matches, candidate)
		}
	}
	return matches
}

func validateSnapshotSourceExists(snapshotRoot, relative string) error {
	clean, err := cleanRepoRelativePath(snapshotCoverageSourceRes, relative)
	if err != nil {
		return fmt.Errorf("coverage source path %q is unsafe: %w", relative, err)
	}
	slash := filepath.ToSlash(clean)
	if slash == ".git" || strings.HasPrefix(slash, ".git/") {
		return fmt.Errorf("coverage source path %q is unsafe", relative)
	}
	fsRoot, err := openRepoFS(snapshotRoot)
	if err != nil {
		return err
	}
	defer func() { _ = fsRoot.Close() }()
	info, _, err := fsRoot.lstat(snapshotCoverageSourceRes, slash)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("coverage source path %q is missing or not a committed regular file", relative)
	}
	return nil
}
