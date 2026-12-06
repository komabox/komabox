package p2p

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/store"
)

func writeSampleCBZ(t *testing.T, dst string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("png-data")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPermanentStorageScanAdoptAndCacheQuotaEviction(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	permDir := filepath.Join(tmp, "permanent")
	if err := os.MkdirAll(permDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Place an external series folder in Permanent Storage.
	extFolder := filepath.Join(permDir, "[ScanTeam] Sample Series")
	if err := os.MkdirAll(extFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleCBZ(t, filepath.Join(extFolder, "Sample Series v01.cbz"))

	st, err := store.Open(filepath.Join(tmp, "p2p.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = cacheDir
	cfg.PermanentStorageDir = permDir
	cfg.P2PDiskQuotaBytes = 1000

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	scanRes, err := mgr.ScanPermanentStorage(ctx)
	if err != nil {
		t.Fatalf("ScanPermanentStorage failed: %v", err)
	}
	if scanRes.AdoptedEntries != 1 {
		t.Fatalf("expected 1 adopted entry, got %+v", scanRes)
	}

	// Open the adopted permanent release directly without network.
	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 status entry, got %+v err=%v", statuses, err)
	}
	permHash := statuses[0].InfoHash
	arc, _, err := mgr.OpenRelease(ctx, permHash, "", nil, 0, "")
	if err != nil {
		t.Fatalf("OpenRelease on permanent storage failed: %v", err)
	}
	if arc.PageCount() != 1 {
		t.Fatalf("expected 1 page, got %d", arc.PageCount())
	}
	_ = arc.Close()

	// Add two cache-tier torrents exceeding quota (1000 bytes):
	// oldest unpinned cache entry must be evicted, while permanent & pinned entries must remain untouched.
	evictDir := filepath.Join(cacheDir, "Old Cache Release")
	_ = os.MkdirAll(evictDir, 0o755)
	_ = os.WriteFile(filepath.Join(evictDir, "dummy.cbz"), []byte("x"), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		State:        "seeding",
		StorageTier:  config.StorageTierCache,
		StoragePath:  evictDir,
		BytesDone:    800,
		Pinned:       false,
		LastAccessed: 100,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		State:        "seeding",
		StorageTier:  config.StorageTierCache,
		StoragePath:  filepath.Join(cacheDir, "Pinned Cache Release"),
		BytesDone:    800,
		Pinned:       true,
		LastAccessed: 50,
	})

	if err := mgr.EnforceCacheQuota(ctx); err != nil {
		t.Fatalf("EnforceCacheQuota failed: %v", err)
	}

	if got, _ := st.GetP2PTorrent(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); got != nil {
		t.Fatalf("expected oldest unpinned cache torrent to be evicted")
	}
	if _, statErr := os.Stat(evictDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected evicted cache folder to be deleted, err=%v", statErr)
	}
	if got, _ := st.GetP2PTorrent(ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); got == nil {
		t.Fatalf("pinned cache torrent must not be evicted")
	}
	if got, _ := st.GetP2PTorrent(ctx, permHash); got == nil {
		t.Fatalf("permanent storage torrent must never be evicted")
	}

	permState := mgr.CheckReleaseAvailability(ctx, permHash, 0, "")
	if permState.Availability != catalog.AvailLocal {
		t.Fatalf("expected adopted permanent torrent to report local, got %+v", permState)
	}
}

func bencodeTestStr(s string) string {
	return fmt.Sprintf("%d:%s", len(s), s)
}

func TestOpenReleaseProgressScopedToSelectedFile(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	filesList := "l" +
		"d6:lengthi32e4:pathl" + bencodeTestStr("v01.cbr") + "ee" +
		"d6:lengthi64e4:pathl" + bencodeTestStr("v02.cbr") + "ee" +
		"e"
	pieces := "01234567890123456789" + "01234567890123456789" + "01234567890123456789" // 3 * 20 bytes
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeTestStr("Sample Batch") +
		"12:piece lengthi32e" +
		"6:pieces" + bencodeTestStr(pieces) +
		"e"
	rawMetainfo := []byte("d4:info" + infoDict + "e")
	sum := sha1.Sum([]byte(infoDict))
	infoHash := hex.EncodeToString(sum[:])

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, status, err := mgr.OpenRelease(ctx, infoHash, "", rawMetainfo, 0, "")
	if !errors.Is(err, ErrTransferInProgress) {
		t.Fatalf("expected ErrTransferInProgress, got %v", err)
	}
	if status.TotalBytes != 32 || status.BytesDone != 0 || status.Progress != 0 {
		t.Fatalf("expected file-scoped status (total=32, done=0, progress=0), got %+v", status)
	}

	// ListStatus remains torrent-wide for dashboard monitoring.
	statuses, err := mgr.ListStatus(context.Background())
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 torrent status, got %+v err=%v", statuses, err)
	}
	if statuses[0].TotalBytes != 96 {
		t.Fatalf("expected torrent-wide total bytes 96, got %d", statuses[0].TotalBytes)
	}

	// Selected file 0 reports downloading while unselected sibling file 1 remains empty.
	selState := mgr.CheckReleaseAvailability(context.Background(), infoHash, 0, "")
	if selState.Availability != catalog.AvailDownloading {
		t.Fatalf("expected selected file 0 to report downloading, got %+v", selState)
	}
	unselState := mgr.CheckReleaseAvailability(context.Background(), infoHash, 1, "")
	if unselState.Availability != "" {
		t.Fatalf("expected unselected file 1 to have empty local availability, got %+v", unselState)
	}
}
