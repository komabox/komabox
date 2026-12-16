// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

func newLibraryTestRouter(t *testing.T, st *store.Store) http.Handler {
	t.Helper()
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cat := catalog.NewService(st, nil, stubEnricher{})
	return withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:  testRuntime(t, cfg),
		Store:    st,
		Catalog:  cat,
		Metadata: stubEnricher{},
	}))
}

func TestAdminLibraryListEditAndReset(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "library-api.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "5151515151515151515151515151515151515151"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "Unmatched Indie Story Vol. 01",
		Category: "3_1",
		Size:     100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     h1,
		State:        "completed",
		External:     true,
		Pinned:       true,
		BytesDone:    100,
		LastAccessed: 100,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}
	router := newLibraryTestRouter(t, st)

	putSeries := httptest.NewRequest(http.MethodPut, "/admin/api/library/series", bytes.NewBufferString(`{
		"normalizedTitles":["Unmatched Indie Story","unmatched indie story"],
		"anilistId":555,
		"displayTitle":"Custom Title",
		"customCoverUrl":"https://img.example.test/cover.jpg"
	}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, putSeries)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving series, got %d body=%s", rec.Code, rec.Body.String())
	}
	mapping, err := st.GetTitleMapping(ctx, "unmatched indie story")
	if err != nil || mapping == nil {
		t.Fatalf("expected saved mapping, got %+v err=%v", mapping, err)
	}
	if !mapping.ManualOverride || mapping.AniListID != 555 || mapping.DisplayTitle != "Custom Title" || mapping.CustomCoverURL != "https://img.example.test/cover.jpg" {
		t.Fatalf("unexpected saved mapping: %+v", mapping)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/admin/api/library?scope=local", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing library, got %d body=%s", rec.Code, rec.Body.String())
	}
	var page catalog.LibraryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("unmarshal library page: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("expected one library group, got %+v", page)
	}
	item := page.Items[0]
	if item.ID != "al:555" || item.Title != "Sample Series" || item.TorrentCount != 1 || !item.ManualOverride || !item.HasMapping {
		t.Fatalf("unexpected library group: %+v", item)
	}

	catReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/category", bytes.NewBufferString(`{"category":""}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, catReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating category, got %d body=%s", rec.Code, rec.Body.String())
	}
	gotTorrent, err := st.GetTorrentByInfoHash(ctx, h1)
	if err != nil || gotTorrent == nil || gotTorrent.Category != "" {
		t.Fatalf("expected empty stored category, got %+v err=%v", gotTorrent, err)
	}
	badCatReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/category", bytes.NewBufferString(`{"category":"bad"}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badCatReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid category, got %d body=%s", rec.Code, rec.Body.String())
	}

	resetReq := httptest.NewRequest(http.MethodDelete, "/admin/api/library/series/mapping", bytes.NewBufferString(`{"normalizedTitles":["unmatched indie story"]}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, resetReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting mapping, got %d body=%s", rec.Code, rec.Body.String())
	}
	if gone, err := st.GetTitleMapping(ctx, "unmatched indie story"); err != nil || gone != nil {
		t.Fatalf("expected mapping deleted, got %+v err=%v", gone, err)
	}
}

func TestAdminLibraryReleaseOverrides(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "library-api-releases.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "6161616161616161616161616161616161616161"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "[GroupA] Sample Series v01 (CBZ)",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, h1, []store.TorrentFileRecord{{
		InfoHash:     h1,
		FileIndex:    0,
		Path:         "Sample Series v01.cbz",
		Size:         100,
		ParsedVolume: "1",
		IsArchive:    true,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	router := newLibraryTestRouter(t, st)

	getReq := httptest.NewRequest(http.MethodGet, "/admin/api/library/torrents/"+h1+"/releases", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing releases, got %d body=%s", rec.Code, rec.Body.String())
	}
	var list catalog.ReleaseUnitsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal release units: %v", err)
	}
	if len(list.Units) != 1 || list.Units[0].ReleaseKey != "file:0" || list.Units[0].Volume != "1" {
		t.Fatalf("unexpected release units: %+v", list)
	}

	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/releases", bytes.NewBufferString(`{"releaseKey":"file:0","volume":"12","chapter":null}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating release, got %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 relisting releases, got %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal release units after update: %v", err)
	}
	if list.Units[0].VolumeOverride != "12" || !list.Units[0].VolumeOverrideSet || list.Units[0].Volume != "12" || list.Units[0].ChapterOverrideSet {
		t.Fatalf("expected updated override, got %+v", list.Units[0])
	}

	badReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/releases", bytes.NewBufferString(`{"releaseKey":"file:0","volume":"bad","chapter":""}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid volume, got %d body=%s", rec.Code, rec.Body.String())
	}

	missingReq := httptest.NewRequest(http.MethodGet, "/admin/api/library/torrents/ffffffffffffffffffffffffffffffffffffffff/releases", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, missingReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown torrent, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminLibraryTorrentMatchOverride(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "library-api-torrent-match.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "8181818181818181818181818181818181818181"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: h1, State: "completed", External: true, Pinned: true, BytesDone: 100, LastAccessed: 100,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}
	router := newLibraryTestRouter(t, st)

	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/match", bytes.NewBufferString(`{"anilistId":777}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving torrent match, got %d body=%s", rec.Code, rec.Body.String())
	}
	mapping, err := st.GetTorrentMapping(ctx, h1)
	if err != nil || mapping == nil || mapping.AniListID != 777 {
		t.Fatalf("expected stored torrent mapping, got %+v err=%v", mapping, err)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/admin/api/library?scope=local", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing library, got %d body=%s", rec.Code, rec.Body.String())
	}
	var page catalog.LibraryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("unmarshal library page: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "al:777" || len(page.Items[0].Torrents) != 1 {
		t.Fatalf("unexpected library page: %+v", page)
	}
	torrent := page.Items[0].Torrents[0]
	if torrent.AniListID != 777 || !torrent.HasTorrentOverride {
		t.Fatalf("expected torrent override fields, got %+v", torrent)
	}

	unmatchReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/match", bytes.NewBufferString(`{"anilistId":0}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, unmatchReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 unmatching torrent, got %d body=%s", rec.Code, rec.Body.String())
	}
	if mapping, err := st.GetTorrentMapping(ctx, h1); err != nil || mapping == nil || mapping.AniListID != 0 {
		t.Fatalf("expected explicit unmatched mapping, got %+v err=%v", mapping, err)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, getReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 relisting library, got %d body=%s", rec.Code, rec.Body.String())
	}
	var unmatchedPage catalog.LibraryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &unmatchedPage); err != nil {
		t.Fatalf("unmarshal unmatched library page: %v", err)
	}
	if unmatchedPage.Total != 1 || len(unmatchedPage.Items) != 1 || unmatchedPage.Items[0].ID == "al:777" || len(unmatchedPage.Items[0].Torrents) != 1 {
		t.Fatalf("unexpected unmatched library page: %+v", unmatchedPage)
	}
	if torrent := unmatchedPage.Items[0].Torrents[0]; torrent.AniListID != 0 || !torrent.HasTorrentOverride {
		t.Fatalf("expected explicit unmatched torrent fields, got %+v", torrent)
	}

	badReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/"+h1+"/match", bytes.NewBufferString(`{"anilistId":-1}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative anilistId, got %d body=%s", rec.Code, rec.Body.String())
	}
	missingReq := httptest.NewRequest(http.MethodPut, "/admin/api/library/torrents/ffffffffffffffffffffffffffffffffffffffff/match", bytes.NewBufferString(`{"anilistId":777}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, missingReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown torrent, got %d body=%s", rec.Code, rec.Body.String())
	}

	resetReq := httptest.NewRequest(http.MethodDelete, "/admin/api/library/torrents/"+h1+"/match", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, resetReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting torrent match, got %d body=%s", rec.Code, rec.Body.String())
	}
	if gone, err := st.GetTorrentMapping(ctx, h1); err != nil || gone != nil {
		t.Fatalf("expected torrent mapping deleted, got %+v err=%v", gone, err)
	}
}

func TestAdminLibraryAllScopeMappingOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "library-api-all.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "browse only sample",
		AniListID:       555,
		ManualOverride:  false,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	router := newLibraryTestRouter(t, st)

	allReq := httptest.NewRequest(http.MethodGet, "/admin/api/library?scope=all", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, allReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 all scope, got %d body=%s", rec.Code, rec.Body.String())
	}
	var all catalog.LibraryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatalf("unmarshal all page: %v", err)
	}
	if all.Total != 1 || len(all.Items) != 1 || all.Items[0].ID != "al:555" || all.Items[0].TorrentCount != 0 || !all.Items[0].HasMapping {
		t.Fatalf("unexpected all scope page: %+v", all)
	}

	localReq := httptest.NewRequest(http.MethodGet, "/admin/api/library?scope=local", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, localReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 local scope, got %d body=%s", rec.Code, rec.Body.String())
	}
	var local catalog.LibraryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &local); err != nil {
		t.Fatalf("unmarshal local page: %v", err)
	}
	if local.Total != 0 {
		t.Fatalf("expected mapping-only entry absent from local scope, got %+v", local)
	}

	resetReq := httptest.NewRequest(http.MethodDelete, "/admin/api/library/series/mapping", bytes.NewBufferString(`{"normalizedTitles":["browse only sample"]}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, resetReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting auto mapping, got %d body=%s", rec.Code, rec.Body.String())
	}
	if gone, err := st.GetTitleMapping(ctx, "browse only sample"); err != nil || gone != nil {
		t.Fatalf("expected auto mapping deleted, got %+v err=%v", gone, err)
	}
}
