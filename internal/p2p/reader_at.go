// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"sync"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/archive"
)

const (
	zipHeadBytes          int64 = 1024 * 1024
	zipTailBytes          int64 = 128 * 1024
	p2pReadAheadSize      int64 = 512 * 1024
	maxIdleTorrentReaders       = 8
)

type torrentReaderSlot struct {
	reader torrent.Reader
	pos    int64
}

// torrentFileReaderAt adapts a torrent.File into a concurrent io.ReaderAt with head/tail piece prioritization for ZIP/CBZ.
type torrentFileReaderAt struct {
	file   *torrent.File
	mu     sync.Mutex
	ctx    context.Context
	idle   []*torrentReaderSlot
	active map[*torrentReaderSlot]struct{}
	closed bool
}

func newTorrentFileReaderAt(ctx context.Context, t *torrent.Torrent, f *torrent.File) *torrentFileReaderAt {
	prioritizeZIPTailAndHead(t, f)
	rdr := f.NewReader()
	rdr.SetReadahead(p2pReadAheadSize)
	if ctx != nil {
		rdr.SetContext(ctx)
	}
	return &torrentFileReaderAt{
		file:   f,
		ctx:    ctx,
		idle:   []*torrentReaderSlot{{reader: rdr, pos: -1}},
		active: make(map[*torrentReaderSlot]struct{}),
	}
}

func zipTailPieceRange(t *torrent.Torrent, f *torrent.File) (beginTailPiece, endTailPiece int, ok bool) {
	info := t.Info()
	if info == nil || info.PieceLength <= 0 || f.Length() <= 0 {
		return 0, 0, false
	}
	pieceLen := info.PieceLength
	fileStart := f.Offset()
	fileEnd := fileStart + f.Length()
	tailStart := fileEnd - zipTailBytes
	if tailStart < fileStart {
		tailStart = fileStart
	}
	beginTailPiece = max(0, int(tailStart/pieceLen))
	endTailPiece = min(t.NumPieces()-1, int((fileEnd-1)/pieceLen))
	if endTailPiece < beginTailPiece {
		return 0, 0, false
	}
	return beginTailPiece, endTailPiece, true
}

func zipTailPiecesComplete(t *torrent.Torrent, f *torrent.File) bool {
	begin, end, ok := zipTailPieceRange(t, f)
	if !ok {
		return false
	}
	for p := begin; p <= end; p++ {
		ps := t.PieceState(p)
		if !ps.Ok || !ps.Complete {
			return false
		}
	}
	return true
}

func prioritizeZIPTailAndHead(t *torrent.Torrent, f *torrent.File) {
	f.SetPriority(torrent.PiecePriorityNormal)
	info := t.Info()
	if info == nil || info.PieceLength <= 0 || f.Length() <= 0 {
		return
	}
	pieceLen := info.PieceLength
	fileStart := f.Offset()
	fileEnd := fileStart + f.Length()

	// Elevate head pieces covering the opening page(s) of the archive.
	headEnd := fileStart + zipHeadBytes
	if headEnd > fileEnd {
		headEnd = fileEnd
	}
	beginHeadPiece := int(fileStart / pieceLen)
	endHeadPiece := int((headEnd - 1) / pieceLen)
	for p := beginHeadPiece; p <= endHeadPiece && p < t.NumPieces(); p++ {
		if p >= 0 {
			t.Piece(p).SetPriority(torrent.PiecePriorityHigh)
		}
	}

	// Elevate tail piece(s) covering the ZIP Central Directory and EOCD with PiecePriorityNow.
	if beginTail, endTail, ok := zipTailPieceRange(t, f); ok {
		for p := beginTail; p <= endTail; p++ {
			t.Piece(p).SetPriority(torrent.PiecePriorityNow)
		}
	}
}

// SetContext updates all pooled readers' cancellation context (e.g. detaching from the initial grace window).
func (r *torrentFileReaderAt) SetContext(ctx context.Context) {
	r.mu.Lock()
	r.ctx = ctx
	readers := make([]torrent.Reader, 0, len(r.idle)+len(r.active))
	for _, slot := range r.idle {
		readers = append(readers, slot.reader)
	}
	for slot := range r.active {
		readers = append(readers, slot.reader)
	}
	r.mu.Unlock()

	for _, rdr := range readers {
		rdr.SetContext(ctx)
	}
}

func (r *torrentFileReaderAt) borrowSlot(off int64) (*torrentReaderSlot, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("torrent reader closed")
	}
	if r.active == nil {
		r.active = make(map[*torrentReaderSlot]struct{})
	}
	for i := len(r.idle) - 1; i >= 0; i-- {
		if r.idle[i].pos == off {
			slot := r.idle[i]
			r.idle = append(r.idle[:i], r.idle[i+1:]...)
			r.active[slot] = struct{}{}
			r.mu.Unlock()
			return slot, nil
		}
	}
	if n := len(r.idle); n > 0 {
		slot := r.idle[n-1]
		r.idle = r.idle[:n-1]
		r.active[slot] = struct{}{}
		r.mu.Unlock()
		return slot, nil
	}
	r.mu.Unlock()

	rdr := r.file.NewReader()
	rdr.SetReadahead(p2pReadAheadSize)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		_ = rdr.Close()
		return nil, errors.New("torrent reader closed")
	}
	if r.ctx != nil {
		rdr.SetContext(r.ctx)
	}
	slot := &torrentReaderSlot{reader: rdr, pos: -1}
	r.active[slot] = struct{}{}
	r.mu.Unlock()
	return slot, nil
}

func (r *torrentFileReaderAt) returnSlot(slot *torrentReaderSlot, discard bool) {
	r.mu.Lock()
	delete(r.active, slot)
	if r.closed || discard || len(r.idle) >= maxIdleTorrentReaders {
		r.mu.Unlock()
		_ = slot.reader.Close()
		return
	}
	r.idle = append(r.idle, slot)
	r.mu.Unlock()
}

// ReadAt seeks and reads bytes from the torrent file concurrently across callers,
// blocking only on the pieces needed for the requested offset range.
func (r *torrentFileReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	fileLen := r.file.Length()
	if off >= fileLen {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	slot, err := r.borrowSlot(off)
	if err != nil {
		return 0, err
	}
	discard := false
	defer func() {
		r.returnSlot(slot, discard)
	}()

	if slot.pos != off {
		if _, err := slot.reader.Seek(off, io.SeekStart); err != nil {
			slot.pos = -1
			discard = true
			return 0, err
		}
		slot.pos = off
	}

	total := 0
	maxRead := len(p)
	if off+int64(maxRead) > fileLen {
		maxRead = int(fileLen - off)
	}
	for total < maxRead {
		n, err := slot.reader.Read(p[total:maxRead])
		total += n
		slot.pos += int64(n)
		if err != nil {
			if errors.Is(err, io.EOF) && total > 0 {
				break
			}
			discard = true
			return total, err
		}
		if n == 0 {
			break
		}
	}
	if total < len(p) && off+int64(total) >= fileLen {
		return total, io.EOF
	}
	return total, nil
}

// Close closes idle underlying torrent readers; any active readers close when their ReadAt finishes.
func (r *torrentFileReaderAt) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	idle := r.idle
	r.idle = nil
	r.mu.Unlock()

	var firstErr error
	for _, slot := range idle {
		if err := slot.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// torrentDirArchive streams loose image files directly from a torrent's selected files.
type torrentDirArchive struct {
	files []*torrent.File
}

func newTorrentDirArchive(files []*torrent.File) (*torrentDirArchive, error) {
	if len(files) == 0 {
		return nil, errors.New("no image files in directory")
	}
	sorted := append([]*torrent.File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].DisplayPath() < sorted[j].DisplayPath()
	})
	return &torrentDirArchive{files: sorted}, nil
}

func (d *torrentDirArchive) PageCount() int {
	return len(d.files)
}

func (d *torrentDirArchive) PageName(index int) (string, error) {
	if index < 0 || index >= len(d.files) {
		return "", fmt.Errorf("page index %d out of range", index)
	}
	return path.Base(d.files[index].DisplayPath()), nil
}

func (d *torrentDirArchive) OpenPage(ctx context.Context, index int) (io.ReadCloser, string, string, error) {
	if index < 0 || index >= len(d.files) {
		return nil, "", "", fmt.Errorf("page index %d out of range", index)
	}
	f := d.files[index]
	f.SetPriority(torrent.PiecePriorityNow)
	rdr := f.NewReader()
	rdr.SetReadahead(p2pReadAheadSize)
	if ctx != nil {
		rdr.SetContext(ctx)
	}
	name := path.Base(f.DisplayPath())
	return archive.WrapSized(rdr, f.Length()), name, archive.ContentTypeForFilename(name), nil
}

func (d *torrentDirArchive) Close() error {
	return nil
}
