// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package storage owns Komabox's Local Torrent Storage (TorrentDir): path confinement,
// partial-file recovery, completion checks, explicit adoption, startup pruning, integrity
// analysis/cleanup, pin-based retention, and real-disk LRU eviction without BitTorrent coupling.
package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

// IsSafeRelSubpath reports whether raw is a relative subpath free of absolute prefixes,
// backslashes, null bytes, or parent-directory ("..") traversal segments.
func IsSafeRelSubpath(raw string) bool {
	if raw == "" || strings.ContainsRune(raw, '\x00') || strings.ContainsRune(raw, '\\') {
		return false
	}
	if strings.HasPrefix(raw, "/") || (len(raw) >= 2 && raw[1] == ':') {
		return false
	}
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// RecordTrustsDiskCompletion reports whether a record's files can be trusted as complete
// based on size alone. Adopted libraries and debrid downloads are written in full,
// while P2P storage preallocates full-length files before pieces are downloaded.
func RecordTrustsDiskCompletion(rec *store.P2PTorrentRecord) bool {
	if rec == nil {
		return false
	}
	return rec.External || strings.EqualFold(strings.TrimSpace(rec.Source), "debrid")
}

// IsStoredReleaseLocal checks whether a release unit exists and matches expected size on disk,
// promoting completed .part leftovers when the record is not actively downloading.
func IsStoredReleaseLocal(ctx context.Context, st *store.Store, baseDir string, rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if rec == nil || strings.TrimSpace(rec.StoragePath) == "" {
		return false
	}
	if _, err := os.Stat(rec.StoragePath); err != nil {
		return false
	}
	// Promote completed ".part" leftovers unless this process is still writing them.
	recoverPartials := !strings.EqualFold(strings.TrimSpace(rec.State), "downloading")
	return LocalKnownPathExists(baseDir, rec.StoragePath, fileIndex, dirPrefix, st, ctx, rec.InfoHash, recoverPartials)
}

// IsSyntheticExternalHash reports whether hash corresponds to an adopted directory/archive
// with neither a Nyaa ID nor stored .torrent metainfo (i.e. unrecoverable if deleted).
func IsSyntheticExternalHash(ctx context.Context, st *store.Store, hash string) bool {
	if st == nil {
		return false
	}
	meta, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || meta == nil {
		return false
	}
	return meta.NyaaID == 0 && len(meta.RawMetainfo) == 0
}

// TorrentRootExistsOnDisk checks whether storagePath or its single-file .part sidecar exists.
func TorrentRootExistsOnDisk(storagePath string) bool {
	if _, err := os.Stat(storagePath); err == nil {
		return true
	}
	if _, err := os.Stat(storagePath + ".part"); err == nil {
		return true
	}
	return false
}

// StorageMissing reports whether a pinned completed/seeding/missing torrent's root disappeared from disk.
func StorageMissing(storagePath, state string, pinned bool) bool {
	if !pinned || strings.TrimSpace(storagePath) == "" {
		return false
	}
	switch state {
	case "completed", "seeding", "missing":
	default:
		return false
	}
	return !TorrentRootExistsOnDisk(storagePath)
}

// DirExists reports whether p exists and is a directory.
func DirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// FileExists reports whether p exists and is a regular file (not a directory).
func FileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ResolveContainedPath resolves symlinks and ensures target stays strictly inside baseDir
// (or equal to baseDir when allowEqual is true).
func ResolveContainedPath(baseDir, target string, allowEqual bool) (string, bool) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(target) == "" {
		return "", false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	if evalBase, evalErr := filepath.EvalSymlinks(absBase); evalErr == nil {
		absBase = evalBase
	}
	evalTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(absBase, evalTarget)
	if err != nil {
		return "", false
	}
	if rel == "." {
		return evalTarget, allowEqual
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return evalTarget, true
}

// resolvePathAllowMissing resolves symlinks on the deepest existing ancestor of absPath
// and appends the non-existent suffix cleanly.
func resolvePathAllowMissing(absPath string) (string, bool) {
	cur := filepath.Clean(absPath)
	var tail []string
	for {
		if evalCur, evalErr := filepath.EvalSymlinks(cur); evalErr == nil {
			resolved := evalCur
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), true
		} else if !os.IsNotExist(evalErr) {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// ResolveContainedNewPath verifies that target (which may not exist on disk yet) stays strictly
// inside baseDir after resolving symlinks on the deepest existing ancestors of both paths.
func ResolveContainedNewPath(baseDir, target string) (string, bool) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(target) == "" {
		return "", false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	resolvedBase, ok := resolvePathAllowMissing(absBase)
	if !ok {
		return "", false
	}
	resolvedTarget, ok := resolvePathAllowMissing(absTarget)
	if !ok {
		return "", false
	}
	rel, relErr := filepath.Rel(resolvedBase, resolvedTarget)
	if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return resolvedTarget, true
}

// ResolveContainedSubpath validates rawRel with IsSafeRelSubpath, strips any matching rootName prefix,
// and ensures the joined path stays strictly inside storageRoot (even if not yet created on disk).
func ResolveContainedSubpath(storageRoot, rootName, rawRel string) (string, bool) {
	if !IsSafeRelSubpath(rawRel) {
		return "", false
	}
	rel := StripRootPrefix(rawRel, rootName)
	if rel == "" {
		base := filepath.Base(filepath.FromSlash(rawRel))
		if !IsSafeRelSubpath(base) {
			return "", false
		}
		rel = base
	} else if !IsSafeRelSubpath(rel) {
		return "", false
	}
	return ResolveContainedNewPath(storageRoot, filepath.Join(storageRoot, filepath.FromSlash(rel)))
}

// LocalKnownPathExists checks whether a stored archive file or loose-image folder exists on disk
// inside baseDir and matches expected sizes.
func LocalKnownPathExists(baseDir, storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string, recoverPartials bool) bool {
	_, ok := resolveLocalKnownTarget(baseDir, storagePath, fileIndex, dirPrefix, st, ctx, hash, recoverPartials)
	return ok
}

type localKnownTarget struct {
	path  string
	isDir bool
}

func resolveLocalKnownTarget(baseDir, storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string, recoverPartials bool) (localKnownTarget, bool) {
	resolvedStorage, ok := ResolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return localKnownTarget{}, false
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return localKnownTarget{}, false
	}
	var files []store.TorrentFileRecord
	if st != nil {
		files, _ = st.GetTorrentFiles(ctx, hash)
	}
	if !info.IsDir() {
		if len(files) > 0 && fileIndex >= 0 {
			if target, found := FindTorrentFile(files, fileIndex); found {
				if FileMatchesSize(resolvedStorage, target.Size) {
					return localKnownTarget{path: resolvedStorage, isDir: false}, true
				}
				return localKnownTarget{}, false
			}
		}
		if info.Size() > 0 && fileIndex <= 0 {
			return localKnownTarget{path: resolvedStorage, isDir: false}, true
		}
		return localKnownTarget{}, false
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	if dirPrefix != "" {
		candidate, dirOK := LocalDirPath(baseDir, resolvedStorage, dirPrefix)
		if !dirOK || !DirExists(candidate) {
			return localKnownTarget{}, false
		}
		normDir := StripRootPrefix(dirPrefix, rootName)
		if len(files) == 0 {
			return localKnownTarget{path: candidate, isDir: true}, true
		}
		matched := 0
		for _, f := range files {
			if !IsSafeRelSubpath(f.Path) {
				continue
			}
			rel := StripRootPrefix(f.Path, rootName)
			if !nyaa.IsImagePath(rel) || !PathWithinDir(rel, normDir) {
				continue
			}
			matched++
			if recoverPartials {
				RecoverCompletedPartialInRoot(resolvedStorage, rel, f.Size)
			}
			targetFile, fileOK := ResolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
			if !fileOK || !FileMatchesSize(targetFile, f.Size) {
				return localKnownTarget{}, false
			}
		}
		if matched == 0 {
			return localKnownTarget{}, false
		}
		return localKnownTarget{path: candidate, isDir: true}, true
	}
	if st == nil || fileIndex < 0 || len(files) == 0 {
		return localKnownTarget{path: resolvedStorage, isDir: true}, true
	}
	target, found := FindTorrentFile(files, fileIndex)
	if !found || !IsSafeRelSubpath(target.Path) {
		return localKnownTarget{}, false
	}
	rel := StripRootPrefix(target.Path, rootName)
	if recoverPartials {
		RecoverCompletedPartialInRoot(resolvedStorage, rel, target.Size)
	}
	targetPath, fileOK := ResolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
	if !fileOK || !FileMatchesSize(targetPath, target.Size) {
		return localKnownTarget{}, false
	}
	return localKnownTarget{path: targetPath, isDir: false}, true
}

// StripRootPrefix trims a leading "<rootName>/" prefix from a torrent-relative path.
func StripRootPrefix(rel, rootName string) string {
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	rootName = strings.Trim(filepath.ToSlash(rootName), "/")
	if rootName == "" || rootName == "." {
		return rel
	}
	if rel == rootName {
		return ""
	}
	if strings.HasPrefix(rel, rootName+"/") {
		return strings.TrimPrefix(rel, rootName+"/")
	}
	return rel
}

// LocalDirPath resolves a torrent loose-image subdirectory contained within storagePath.
func LocalDirPath(baseDir, storagePath, dirPrefix string) (string, bool) {
	resolvedStorage, ok := ResolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return "", false
	}
	if dirPrefix == "" || dirPrefix == "." {
		return resolvedStorage, true
	}
	if !IsSafeRelSubpath(dirPrefix) {
		return "", false
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	normDir := StripRootPrefix(dirPrefix, rootName)
	if normDir == "" || normDir == "." {
		return resolvedStorage, true
	}
	if !IsSafeRelSubpath(normDir) {
		return "", false
	}
	candidate := filepath.Join(resolvedStorage, filepath.FromSlash(normDir))
	return ResolveContainedPath(resolvedStorage, candidate, true)
}

// PathWithinDir reports whether rel equals or sits beneath dirPrefix.
func PathWithinDir(rel, dirPrefix string) bool {
	prefix := strings.Trim(filepath.ToSlash(dirPrefix), "/")
	if prefix == "" || prefix == "." {
		return true
	}
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// FileMatchesSize checks whether p is a non-directory file matching expected bytes (or >0 if expected <= 0).
func FileMatchesSize(p string, expected int64) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if expected <= 0 {
		return st.Size() > 0
	}
	return st.Size() == expected
}

// RecoverCompletedPartialInRoot promotes a leftover "<root>/<rel>.part" to
// "<root>/<rel>" when the partial already holds the complete file. Interrupted
// debrid downloads leave these behind: every byte was written, but the process
// exited before the final rename.
func RecoverCompletedPartialInRoot(root, rel string, expected int64) {
	if root == "" || rel == "" || rel == "." || expected <= 0 {
		return
	}
	final := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Stat(final); err == nil {
		return
	}
	parent, ok := ResolveContainedPath(root, filepath.Dir(final), true)
	if !ok {
		return
	}
	final = filepath.Join(parent, filepath.Base(final))
	part := final + ".part"
	st, err := os.Stat(part)
	if err != nil || st.IsDir() || st.Size() != expected {
		return
	}
	if err := os.Rename(part, final); err == nil {
		logger.Info("promoted completed partial file", "path", final, "size", expected)
	}
}

// OpenFromKnownPath opens a local archive or loose-image directory from a verified stored path.
func OpenFromKnownPath(baseDir, storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string) (archive.PageArchive, bool) {
	target, ok := resolveLocalKnownTarget(baseDir, storagePath, fileIndex, dirPrefix, st, ctx, hash, false)
	if !ok {
		return nil, false
	}
	if target.isDir {
		arc, err := archive.OpenDir(target.path)
		return arc, err == nil
	}
	return OpenArchiveByExt(target.path)
}

// PopulateLocalModTimes fills ModTime on each file record from the on-disk file under storagePath.
func PopulateLocalModTimes(baseDir, storagePath string, files []store.TorrentFileRecord) {
	if baseDir == "" || strings.TrimSpace(storagePath) == "" || len(files) == 0 {
		return
	}
	resolvedStorage, ok := ResolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return
	}
	if !info.IsDir() {
		mt := info.ModTime().Unix()
		for i := range files {
			files[i].ModTime = mt
		}
		return
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	for i := range files {
		if !IsSafeRelSubpath(files[i].Path) {
			continue
		}
		rel := StripRootPrefix(files[i].Path, rootName)
		target, fileOK := ResolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
		if !fileOK {
			continue
		}
		if st, statErr := os.Stat(target); statErr == nil && !st.IsDir() {
			files[i].ModTime = st.ModTime().Unix()
		}
	}
}

// OpenArchiveByExt opens a local ZIP/CBZ or RAR/CBR archive based on extension.
func OpenArchiveByExt(p string) (archive.PageArchive, bool) {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".cbz", ".zip":
		arc, err := archive.OpenLocalZIP(p)
		return arc, err == nil
	case ".cbr", ".rar":
		arc, err := archive.OpenRAR(p)
		return arc, err == nil
	default:
		return nil, false
	}
}

// PathSize returns total regular-file bytes at p (single file or recursive directory walk).
func PathSize(p string) int64 {
	p = strings.TrimSpace(p)
	if p == "" {
		return 0
	}
	info, err := os.Stat(p)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// RecordStorageSize measures a tracked torrent root, falling back to its .part sidecar
// when a single-file torrent is still downloading.
func RecordStorageSize(storagePath string) int64 {
	if strings.TrimSpace(storagePath) == "" {
		return 0
	}
	if _, err := os.Stat(storagePath); err == nil {
		return PathSize(storagePath)
	}
	return PathSize(storagePath + ".part")
}
