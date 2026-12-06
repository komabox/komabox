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

	"github.com/eridil3/komabox/internal/archive"
)

const (
	zipTailBytes     int64 = 128 * 1024
	p2pReadAheadSize int64 = 256 * 1024
)

// torrentFileReaderAt adapts a torrent.File Reader into an io.ReaderAt with tail-piece prioritization for ZIP/CBZ.
type torrentFileReaderAt struct {
	file   *torrent.File
	reader torrent.Reader
	mu     sync.Mutex
	pos    int64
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
		reader: rdr,
		pos:    -1,
	}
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

	// Elevate the first piece of the file.
	firstPiece := int(fileStart / pieceLen)
	if firstPiece >= 0 && firstPiece < t.NumPieces() {
		t.Piece(firstPiece).SetPriority(torrent.PiecePriorityHigh)
	}

	// Elevate tail piece(s) covering the ZIP Central Directory and EOCD with PiecePriorityNow.
	tailStart := fileEnd - zipTailBytes
	if tailStart < fileStart {
		tailStart = fileStart
	}
	beginTailPiece := int(tailStart / pieceLen)
	endTailPiece := int((fileEnd - 1) / pieceLen)
	for p := beginTailPiece; p <= endTailPiece && p < t.NumPieces(); p++ {
		if p >= 0 {
			t.Piece(p).SetPriority(torrent.PiecePriorityNow)
		}
	}
}

// SetContext updates the reader's cancellation context (e.g. detaching from the initial grace window).
func (r *torrentFileReaderAt) SetContext(ctx context.Context) {
	r.mu.Lock()
	r.reader.SetContext(ctx)
	r.mu.Unlock()
}

// ReadAt seeks and reads bytes from the torrent file, blocking until pieces arrive or ctx cancels.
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

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.pos != off {
		if _, err := r.reader.Seek(off, io.SeekStart); err != nil {
			r.pos = -1
			return 0, err
		}
		r.pos = off
	}

	total := 0
	maxRead := len(p)
	if off+int64(maxRead) > fileLen {
		maxRead = int(fileLen - off)
	}
	for total < maxRead {
		n, err := r.reader.Read(p[total:maxRead])
		total += n
		r.pos += int64(n)
		if err != nil {
			if errors.Is(err, io.EOF) && total > 0 {
				break
			}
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

// Close closes the underlying torrent reader.
func (r *torrentFileReaderAt) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reader.Close()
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
	return rdr, name, archive.ContentTypeForFilename(name), nil
}

func (d *torrentDirArchive) Close() error {
	return nil
}
