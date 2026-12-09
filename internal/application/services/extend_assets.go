package services

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	assetMaxDepth         = 12
	assetMaxNameLen       = 128
	assetMaxUploadBytes   = 512 << 20 // 512 MiB
	assetMaxUnzipBytes    = 2 << 30   // 2 GiB
	assetMaxUnzipEntries  = 20000
	assetMaxTreeEntries   = 20000
	assetScanMaxFileBytes = 2 << 20 // 2 MiB
)

var (
	assetSegmentRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

	// assetExtAllowlist is every file type an asset may be created, written, uploaded,
	// unzipped or renamed to. Existing files of other types stay listed and deletable.
	assetExtAllowlist = map[string]struct{}{
		".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".webp": {}, ".avif": {}, ".svg": {}, ".ico": {},
		".woff": {}, ".woff2": {}, ".ttf": {}, ".otf": {},
		".css": {}, ".js": {}, ".json": {}, ".txt": {}, ".md": {}, ".csv": {}, ".pdf": {},
		".wasm": {}, ".data": {}, ".unityweb": {}, ".glb": {}, ".mp3": {}, ".ogg": {},
		".zip": {},
	}

	assetTextExts = map[string]struct{}{
		".js": {}, ".css": {}, ".json": {}, ".txt": {},
		".md": {}, ".svg": {}, ".csv": {},
	}

	ErrAssetNotFound      = errors.New("asset not found")
	ErrAssetNotText       = errors.New("not a text asset")
	ErrAssetInvalidPath   = errors.New("invalid asset path")
	ErrAssetForbidden     = errors.New("operation forbidden on this path")
	ErrAssetExists        = errors.New("asset already exists")
	ErrAssetTooLarge      = errors.New("payload too large")
	ErrAssetInUse         = errors.New("asset is referenced")
	ErrAssetTreeTooLarge  = errors.New("asset tree exceeds limit")
	ErrAssetUnzipRejected = errors.New("unzip rejected")
)

// AssetNode is one entry in GET /extend/assets/tree.
type AssetNode struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime string `json:"mtime"`
	IsDir bool   `json:"isDir"`
}

// AssetReference is one hit from the section-7 asset reference scan.
type AssetReference struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// AssetInUseError carries 409 reference rows.
type AssetInUseError struct {
	References []AssetReference
}

func (e *AssetInUseError) Error() string {
	return ErrAssetInUse.Error()
}

func (e *AssetInUseError) Unwrap() error {
	return ErrAssetInUse
}

// ExtendAssetService manages files under config/<tenant>/custom.
type ExtendAssetService struct {
	logger  *logging.ChanneledLogger
	history *ExtendHistoryService
}

// NewExtendAssetService creates the asset manager singleton.
func NewExtendAssetService(logger *logging.ChanneledLogger) *ExtendAssetService {
	return &ExtendAssetService{logger: logger}
}

// SetHistory attaches design-history snapshots for writes.
func (s *ExtendAssetService) SetHistory(h *ExtendHistoryService) {
	s.history = h
}

// assetWrite is one asset about to be written or removed: its path under the asset
// root and its path on disk.
type assetWrite struct {
	rel string
	abs string
}

// snapshot captures the current version of every file in one history write. A capture
// that fails is returned, so the caller changes nothing.
func (s *ExtendAssetService) snapshot(tenantID string, files ...assetWrite) error {
	if s.history == nil || len(files) == 0 {
		return nil
	}
	items := make([]SnapshotItem, 0, len(files))
	for _, f := range files {
		ns, err := HistoryNsAsset(f.rel)
		if err != nil {
			return err
		}
		items = append(items, SnapshotItem{NS: ns, Abs: f.abs})
	}
	return s.history.SnapshotBatch(tenantID, items)
}

func probeMarkerName(tenantID string) string {
	return "t8k-probe-" + tenantID
}

func (s *ExtendAssetService) root(tenantID string) string {
	return AssetRoot(config.BackendPath, tenantID)
}

func (s *ExtendAssetService) ensureRoot(tenantID string) (string, error) {
	root := s.root(tenantID)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("create asset root: %w", err)
	}
	marker := filepath.Join(root, probeMarkerName(tenantID))
	if _, err := os.Stat(marker); os.IsNotExist(err) {
		if err := os.WriteFile(marker, nil, 0o644); err != nil {
			return "", fmt.Errorf("write probe marker: %w", err)
		}
	} else if err != nil {
		return "", err
	}
	return root, nil
}

func validateAssetRelPath(rel string) error {
	if rel == "" || rel == "." {
		return fmt.Errorf("%w: empty path", ErrAssetInvalidPath)
	}
	if filepath.IsAbs(rel) {
		return fmt.Errorf("%w: absolute path", ErrAssetInvalidPath)
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("%w: path escape", ErrAssetInvalidPath)
	}
	parts := strings.Split(cleaned, "/")
	if len(parts) > assetMaxDepth {
		return fmt.Errorf("%w: max depth %d", ErrAssetInvalidPath, assetMaxDepth)
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return fmt.Errorf("%w: bad segment", ErrAssetInvalidPath)
		}
		if strings.HasPrefix(p, ".") {
			return fmt.Errorf("%w: segment must not start with .", ErrAssetInvalidPath)
		}
		if len(p) > assetMaxNameLen {
			return fmt.Errorf("%w: name too long", ErrAssetInvalidPath)
		}
		if !assetSegmentRe.MatchString(p) {
			return fmt.Errorf("%w: invalid segment %q", ErrAssetInvalidPath, p)
		}
	}
	return nil
}

// validateAssetFileType refuses a file name whose extension is not on
// assetExtAllowlist, including a name with no extension. It applies to files being
// created, written, uploaded, unzipped or renamed to, never to directories or to
// reading, listing and deleting what exists.
func validateAssetFileType(rel string) error {
	ext := strings.ToLower(filepath.Ext(filepath.ToSlash(rel)))
	if _, ok := assetExtAllowlist[ext]; !ok {
		if ext == "" {
			return fmt.Errorf("%w: a file needs an allowed extension", ErrAssetInvalidPath)
		}
		return fmt.Errorf("%w: file type %s not allowed", ErrAssetInvalidPath, ext)
	}
	return nil
}

func isTextAsset(rel string) bool {
	_, ok := assetTextExts[strings.ToLower(filepath.Ext(rel))]
	return ok
}

func (s *ExtendAssetService) resolve(tenantID, rel string) (root, abs string, err error) {
	if err := validateAssetRelPath(rel); err != nil {
		return "", "", err
	}
	root, err = s.ensureRoot(tenantID)
	if err != nil {
		return "", "", err
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if cleaned == probeMarkerName(tenantID) {
		return root, "", fmt.Errorf("%w: probe marker", ErrAssetForbidden)
	}
	abs, err = ResolveUnderRoot(root, cleaned)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrAssetInvalidPath, err)
	}
	return root, abs, nil
}

// Tree lists the asset tree, omitting the probe marker.
func (s *ExtendAssetService) Tree(tenantID string) ([]AssetNode, error) {
	root, err := s.ensureRoot(tenantID)
	if err != nil {
		return nil, err
	}
	probe := probeMarkerName(tenantID)
	var nodes []AssetNode
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == probe || strings.HasPrefix(relSlash, probe+"/") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		nodes = append(nodes, AssetNode{
			Name:  d.Name(),
			Path:  relSlash,
			Size:  info.Size(),
			Mtime: info.ModTime().UTC().Format(time.RFC3339),
			IsDir: d.IsDir(),
		})
		if len(nodes) > assetMaxTreeEntries {
			return ErrAssetTreeTooLarge
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return nodes, nil
}

// GetFile returns text content for a text asset.
func (s *ExtendAssetService) GetFile(tenantID, rel string) (string, error) {
	_, abs, err := s.resolve(tenantID, rel)
	if err != nil {
		return "", err
	}
	if !isTextAsset(rel) {
		return "", ErrAssetNotText
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrAssetNotFound
		}
		return "", err
	}
	if info.IsDir() {
		return "", ErrAssetNotFound
	}
	if info.Size() > assetScanMaxFileBytes {
		return "", fmt.Errorf("%w: file exceeds read limit", ErrAssetTooLarge)
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", ErrAssetNotText
	}
	return string(b), nil
}

// PutFile writes text content (creates parents).
func (s *ExtendAssetService) PutFile(tenantID, rel, content string) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	_, abs, err := s.resolve(tenantID, rel)
	if err != nil {
		return err
	}
	if err := validateAssetFileType(rel); err != nil {
		return err
	}
	if !isTextAsset(rel) {
		return ErrAssetNotText
	}
	if err := s.snapshot(tenantID, assetWrite{rel, abs}); err != nil {
		return err
	}
	return utilities.WriteFileAtomic(abs, []byte(content), 0o644)
}

// Mkdir creates a directory under the asset root.
func (s *ExtendAssetService) Mkdir(tenantID, rel string) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	_, abs, err := s.resolve(tenantID, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	return nil
}

// Rename moves from → to under the asset root.
func (s *ExtendAssetService) Rename(tenantID, from, to string) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	_, fromAbs, err := s.resolve(tenantID, from)
	if err != nil {
		return err
	}
	_, toAbs, err := s.resolve(tenantID, to)
	if err != nil {
		return err
	}
	fromInfo, err := os.Stat(fromAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrAssetNotFound
		}
		return err
	}
	if !fromInfo.IsDir() {
		if err := validateAssetFileType(to); err != nil {
			return err
		}
	}
	if _, err := os.Stat(toAbs); err == nil {
		return ErrAssetExists
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
		return err
	}
	if err := s.snapshot(tenantID, assetWrite{from, fromAbs}, assetWrite{to, toAbs}); err != nil {
		return err
	}
	return os.Rename(fromAbs, toAbs)
}

// Delete removes a file or directory after the reference scan unless force=1.
// Directory deletes never accept force when referenced.
func (s *ExtendAssetService) Delete(tenantID, rel string, force bool) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	_, abs, err := s.resolve(tenantID, rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrAssetNotFound
		}
		return err
	}
	refs, err := s.FindReferences(tenantID, rel)
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		if info.IsDir() || !force {
			return &AssetInUseError{References: refs}
		}
	}
	if info.IsDir() {
		entries, err := os.ReadDir(abs)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return fmt.Errorf("%w: directory not empty", ErrAssetForbidden)
		}
	}
	if err := s.snapshot(tenantID, assetWrite{rel, abs}); err != nil {
		return err
	}
	return os.Remove(abs)
}

// FindReferences scans allowlisted source for /custom/<rel> (or /custom/<dir>/).
func (s *ExtendAssetService) FindReferences(tenantID, rel string) ([]AssetReference, error) {
	if err := validateAssetRelPath(rel); err != nil {
		return nil, err
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	needle := "/custom/" + cleaned
	root, err := s.ensureRoot(tenantID)
	if err != nil {
		return nil, err
	}
	abs, err := ResolveUnderRoot(root, cleaned)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAssetInvalidPath, err)
	}
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		needle = "/custom/" + cleaned + "/"
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	} else if strings.HasSuffix(cleaned, "/") {
		needle = "/custom/" + strings.TrimSuffix(cleaned, "/") + "/"
	}

	sourceRoot := SourceRoot(config.BackendPath)
	if !ExtendEnabled(config.BackendPath) {
		return nil, nil
	}
	var refs []AssetReference
	scanFile := func(absPath, relFromSource string) error {
		info, err := os.Stat(absPath)
		if err != nil {
			return err
		}
		if info.IsDir() || info.Size() > assetScanMaxFileBytes {
			return nil
		}
		f, err := os.Open(absPath)
		if err != nil {
			return err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		buf := make([]byte, 0, 64*1024)
		scanner.Buffer(buf, assetScanMaxFileBytes)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			if !utf8.ValidString(line) {
				continue
			}
			if strings.Contains(line, needle) {
				refs = append(refs, AssetReference{
					File: filepath.ToSlash(relFromSource),
					Line: lineNo,
					Text: strings.TrimSpace(line),
				})
			}
		}
		return scanner.Err()
	}

	customRoot := filepath.Join(sourceRoot, "src", "custom")
	if err := walkSourceFiles(customRoot, "src/custom", scanFile); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	codehooksRoot := filepath.Join(sourceRoot, "src", "pages", "codehooks")
	if err := walkSourceFiles(codehooksRoot, "src/pages/codehooks", scanFile); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	pagesRoot := filepath.Join(sourceRoot, "src", "pages")
	entries, err := os.ReadDir(pagesRoot)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if IsPlatformDirectory(name) {
			continue
		}
		dirAbs := filepath.Join(pagesRoot, name)
		relPrefix := filepath.ToSlash(filepath.Join("src/pages", name))
		if err := walkSourceFiles(dirAbs, relPrefix, scanFile); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

func walkSourceFiles(absRoot, relPrefix string, fn func(abs, rel string) error) error {
	return filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		return fn(path, filepath.ToSlash(filepath.Join(relPrefix, rel)))
	})
}

// multipartRelPath returns the Content-Disposition filename as sent by the client.
// mime/multipart.Part.FileName strips directories (RFC 7578); folder uploads need the
// full relative path (webkitRelativePath), so parse the header without Base().
func multipartRelPath(part *multipart.Part) string {
	v := part.Header.Get("Content-Disposition")
	if v == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(v)
	if err != nil {
		return ""
	}
	return params["filename"]
}

// UploadFromMultipart reads all file parts; each part filename is the relative path.
// Every part is checked and received into a staging folder first. Only when all are in
// is history recorded, in one write, and are the files moved into place, so an upload
// in which any file is refused or fails to arrive writes nothing.
func (s *ExtendAssetService) UploadFromMultipart(tenantID string, mr *multipart.Reader) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	if _, err := s.ensureRoot(tenantID); err != nil {
		return err
	}
	// Beside the asset root, on the same file system, and never served.
	stageParent := historyRoot(tenantID)
	if err := os.MkdirAll(stageParent, 0o755); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(stageParent, ".upload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	type stagedUpload struct {
		assetWrite
		tmp string
	}
	var staged []stagedUpload
	remaining := int64(assetMaxUploadBytes)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := multipartRelPath(part)
		if name == "" {
			_ = part.Close()
			continue
		}
		rel := filepath.ToSlash(name)
		tmp := filepath.Join(stageDir, fmt.Sprintf("%d", len(staged)))
		abs, err := s.stageUpload(tenantID, rel, tmp, part, &remaining)
		_ = part.Close()
		if err != nil {
			return err
		}
		staged = append(staged, stagedUpload{assetWrite{rel, abs}, tmp})
	}

	files := make([]assetWrite, len(staged))
	for i, u := range staged {
		files[i] = u.assetWrite
	}
	if err := s.snapshot(tenantID, files...); err != nil {
		return err
	}
	for _, u := range staged {
		if err := os.MkdirAll(filepath.Dir(u.abs), 0o755); err != nil {
			return err
		}
		if err := os.Rename(u.tmp, u.abs); err != nil {
			return err
		}
	}
	return nil
}

// stageUpload checks one uploaded file's path and type and receives its bytes into tmp.
// It returns the path the file will be moved to.
func (s *ExtendAssetService) stageUpload(tenantID, rel, tmp string, r io.Reader, remaining *int64) (string, error) {
	_, abs, err := s.resolve(tenantID, rel)
	if err != nil {
		return "", err
	}
	if err := validateAssetFileType(rel); err != nil {
		return "", err
	}
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()

	var written int64
	buf := make([]byte, 32*1024)
	for {
		nr, readErr := r.Read(buf)
		if nr > 0 {
			if written+int64(nr) > *remaining {
				return "", ErrAssetTooLarge
			}
			nw, werr := out.Write(buf[:nr])
			written += int64(nw)
			if werr != nil {
				return "", werr
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	*remaining -= written
	if err := out.Close(); err != nil {
		return "", err
	}
	return abs, nil
}

// Unzip expands an already-uploaded zip at path into target.
//
// The first pass checks every entry and writes nothing, so a refused zip leaves nothing
// behind, not even the target folder. Then history is recorded in one write, and the
// second pass writes each file through a temp file of its own, so an I/O error part-way
// leaves only whole files.
func (s *ExtendAssetService) Unzip(tenantID, zipRel, targetRel string, keep bool) error {
	lock := assetTreeLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	_, zipAbs, err := s.resolve(tenantID, zipRel)
	if err != nil {
		return err
	}
	root, err := s.ensureRoot(tenantID)
	if err != nil {
		return err
	}
	targetClean := filepath.ToSlash(filepath.Clean(targetRel))
	if targetRel == "" || targetRel == "." {
		targetClean = "."
	} else {
		if err := validateAssetRelPath(targetRel); err != nil {
			return err
		}
	}
	targetAbs := root
	if targetClean != "." {
		_, targetAbs, err = s.resolve(tenantID, targetClean)
		if err != nil {
			return err
		}
	}

	zr, err := zip.OpenReader(zipAbs)
	if err != nil {
		return err
	}
	defer zr.Close()

	if len(zr.File) > assetMaxUnzipEntries {
		return fmt.Errorf("%w: too many entries", ErrAssetUnzipRejected)
	}
	// Every file entry must be an allowed type before anything is unpacked.
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if name == "" || strings.HasSuffix(name, "/") || f.FileInfo().IsDir() {
			continue
		}
		if err := validateAssetFileType(name); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrAssetUnzipRejected, name, err)
		}
	}

	type unzipEntry struct {
		assetWrite
		file  *zip.File
		isDir bool
	}
	var entries []unzipEntry
	var files []assetWrite
	var totalUncompressed int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink entry", ErrAssetUnzipRejected)
		}
		name := filepath.ToSlash(f.Name)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		cleaned := filepath.Clean(name)
		if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.IsAbs(cleaned) {
			return fmt.Errorf("%w: zip-slip", ErrAssetUnzipRejected)
		}
		totalUncompressed += int64(f.UncompressedSize64)
		if totalUncompressed > assetMaxUnzipBytes {
			return fmt.Errorf("%w: uncompressed size", ErrAssetUnzipRejected)
		}
		destRel := filepath.ToSlash(cleaned)
		if targetClean != "." {
			destRel = filepath.ToSlash(filepath.Join(targetClean, cleaned))
		}
		if err := validateAssetRelPath(destRel); err != nil {
			return fmt.Errorf("%w: %v", ErrAssetUnzipRejected, err)
		}
		destAbs, err := ResolveUnderRoot(root, destRel)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrAssetUnzipRejected, err)
		}
		// Ensure dest stays under targetAbs
		relToTarget, err := filepath.Rel(targetAbs, destAbs)
		if err != nil || relToTarget == ".." || strings.HasPrefix(relToTarget, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: zip-slip target", ErrAssetUnzipRejected)
		}
		entry := unzipEntry{assetWrite{destRel, destAbs}, f, f.FileInfo().IsDir()}
		entries = append(entries, entry)
		if !entry.isDir {
			files = append(files, entry.assetWrite)
		}
	}

	if err := s.snapshot(tenantID, files...); err != nil {
		return err
	}

	if err := os.MkdirAll(targetAbs, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if e.isDir {
			if err := os.MkdirAll(e.abs, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := unzipFile(e.file, e.abs); err != nil {
			return err
		}
	}
	if !keep {
		_ = os.Remove(zipAbs)
	}
	return nil
}

// unzipFile writes one zip entry to dst through a temp file beside it.
func unzipFile(f *zip.File, dst string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := utilities.CreateAtomic(dst, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(rc, assetMaxUnzipBytes+1)); err != nil {
		out.Abort()
		return err
	}
	return out.Replace()
}
