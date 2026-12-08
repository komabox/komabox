// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestParseTitle(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantSeries string
		wantGroup  string
		wantEd     string
		wantVol    string
		wantVolEnd string
		wantChap   string
		wantChapEn string
		wantFormat string
		wantDig    bool
		wantArc    bool
		wantBatch  bool
	}{
		{
			name:       "single volume digital cbz",
			input:      "[ExampleGroup] Sample Series Vol. 01 (2025) (Digital) (CBZ).cbz",
			wantSeries: "Sample Series",
			wantGroup:  "ExampleGroup",
			wantVol:    "1",
			wantFormat: "cbz",
			wantDig:    true,
			wantArc:    true,
		},
		{
			name:       "volume batch range",
			input:      "[ScanTeam] Test Anthology v01-v05 [Digital] [CBR]",
			wantSeries: "Test Anthology",
			wantGroup:  "ScanTeam",
			wantVol:    "1",
			wantVolEnd: "5",
			wantFormat: "cbr",
			wantDig:    true,
			wantArc:    true,
			wantBatch:  true,
		},
		{
			name:       "chapter range",
			input:      "Example Chronicles Ch. 001-012 (Web) [AlphaSubs]",
			wantSeries: "Example Chronicles",
			wantGroup:  "AlphaSubs",
			wantChap:   "1",
			wantChapEn: "12",
			wantBatch:  true,
		},
		{
			name:       "bare chapter number",
			input:      "[TeamTwo] Generic Adventure - 042.5.zip",
			wantSeries: "Generic Adventure",
			wantGroup:  "TeamTwo",
			wantChap:   "42.5",
			wantFormat: "zip",
			wantArc:    true,
		},
		{
			name:       "title number not mistaken for chapter",
			input:      "[TeamThree] Fictional Story No. 8 (2024)",
			wantSeries: "Fictional Story No. 8",
			wantGroup:  "TeamThree",
			wantChap:   "",
		},
		{
			name:       "bare chapter range with dual title",
			input:      "[AlphaSubs] Romaji Sample Title - English Sample Title 082-095 (Web)",
			wantSeries: "Romaji Sample Title - English Sample Title",
			wantGroup:  "AlphaSubs",
			wantChap:   "82",
			wantChapEn: "95",
			wantBatch:  true,
		},
		{
			name:       "year range not mistaken for chapter",
			input:      "[AlphaSubs] Sample Chronicle 2018-2024",
			wantSeries: "Sample Chronicle 2018-2024",
			wantGroup:  "AlphaSubs",
		},
		{
			name:       "edition extracted from title and ignored as group",
			input:      "Sample Series - Grimoire Edition Vol. 01 (Digital) [ScanTeam]",
			wantSeries: "Sample Series",
			wantGroup:  "ScanTeam",
			wantEd:     "Grimoire Edition",
			wantVol:    "1",
			wantDig:    true,
		},
		{
			name:       "bracketed edition not mistaken for group",
			input:      "Sample Series (Deluxe Edition) v02",
			wantSeries: "Sample Series",
			wantEd:     "Deluxe Edition",
			wantVol:    "2",
		},
		{
			name:       "trailing round-bracket group after release flags",
			input:      "Sample Series v01 (2019) (Digital) (F) (Team-Empire).cbz",
			wantSeries: "Sample Series",
			wantGroup:  "Team-Empire",
			wantVol:    "1",
			wantFormat: "cbz",
			wantDig:    true,
			wantArc:    true,
		},
		{
			name:       "trailing square-bracket group after F2 flag",
			input:      "Sample Series v01 (2019) (Digital) (F2) [Team-Empire].cbz",
			wantSeries: "Sample Series",
			wantGroup:  "Team-Empire",
			wantVol:    "1",
			wantFormat: "cbz",
			wantDig:    true,
			wantArc:    true,
		},
		{
			name:       "trailing group preferred over leading tag",
			input:      "[Note] Sample Series Vol. 01 (Digital) (2025) (TeamTwo).cbz",
			wantSeries: "Sample Series",
			wantGroup:  "TeamTwo",
			wantVol:    "1",
			wantFormat: "cbz",
			wantDig:    true,
			wantArc:    true,
		},
		{
			name:       "release flag alone without group yields empty group",
			input:      "Sample Series v01 (2019) (Digital) (F2).cbz",
			wantSeries: "Sample Series",
			wantVol:    "1",
			wantFormat: "cbz",
			wantDig:    true,
			wantArc:    true,
		},
		{
			name:       "bare chapter range with version tag not mistaken for volume",
			input:      "[AlphaSubs] Sample Series 187-230 [v2] (Web)",
			wantSeries: "Sample Series",
			wantGroup:  "AlphaSubs",
			wantChap:   "187",
			wantChapEn: "230",
			wantBatch:  true,
		},
		{
			name:       "bare chapter range after plus separator and bracketed chapter tag",
			input:      "[AlphaSubs] Sample Series + 187-230 (c187-230) [Web]",
			wantSeries: "Sample Series",
			wantGroup:  "AlphaSubs",
			wantChap:   "187",
			wantChapEn: "230",
			wantBatch:  true,
		},
		{
			name:       "bare chapter range after comma without space",
			input:      "[AlphaSubs] Sample Series ,062-097 (Web)",
			wantSeries: "Sample Series",
			wantGroup:  "AlphaSubs",
			wantChap:   "62",
			wantChapEn: "97",
			wantBatch:  true,
		},
		{
			name:       "volume range plus bare chapter range",
			input:      "Sample Series v01-20 + 187-230 (2020-2025) (Digital) (TeamOne)",
			wantSeries: "Sample Series",
			wantGroup:  "TeamOne",
			wantVol:    "1",
			wantVolEnd: "20",
			wantChap:   "187",
			wantChapEn: "230",
			wantDig:    true,
			wantBatch:  true,
		},
		{
			name:       "epub bracket tag detected",
			input:      "[NovelGroup] Sample Series Vol. 01-05 (Digital) [EPUB]",
			wantSeries: "Sample Series",
			wantGroup:  "NovelGroup",
			wantVol:    "1",
			wantVolEnd: "5",
			wantFormat: "epub",
			wantDig:    true,
			wantBatch:  true,
		},
		{
			name:       "pdf bracket tag detected",
			input:      "[NovelGroup] Sample Series Vol. 01 (PDF)",
			wantSeries: "Sample Series",
			wantGroup:  "NovelGroup",
			wantVol:    "1",
			wantFormat: "pdf",
		},
		{
			name:       "substring epub inside word not misdetected",
			input:      "[ScanTeam] Sample Republic Vol. 01",
			wantSeries: "Sample Republic",
			wantGroup:  "ScanTeam",
			wantVol:    "1",
			wantFormat: "",
		},
		{
			name:       "mixed cbz and epub tag prefers cbz",
			input:      "[ScanTeam] Sample Series Vol. 01 (CBZ) (EPUB)",
			wantSeries: "Sample Series",
			wantGroup:  "ScanTeam",
			wantVol:    "1",
			wantFormat: "cbz",
			wantArc:    true,
		},
		{
			name:       "chapter range as single volume compilation",
			input:      "Sample Series: Side Story 001-007 as v01 (Digital-Compilation) (GroupA)",
			wantSeries: "Sample Series: Side Story",
			wantGroup:  "GroupA",
			wantEd:     "Compilation",
			wantVol:    "1",
			wantChap:   "1",
			wantChapEn: "7",
			wantDig:    true,
			wantBatch:  true,
		},
		{
			name:       "chapter range as volume range plus trailing chapter range",
			input:      "Sample Series 054-074 as v11-14 + 074-075 (Digital-Compilation) (GroupA)",
			wantSeries: "Sample Series",
			wantGroup:  "GroupA",
			wantEd:     "Compilation",
			wantVol:    "11",
			wantVolEnd: "14",
			wantChap:   "74",
			wantChapEn: "75",
			wantDig:    true,
			wantBatch:  true,
		},
		{
			name:       "art book treated as edition",
			input:      "Sample Series Art Book (2025) (Digital) (GroupA)",
			wantSeries: "Sample Series",
			wantGroup:  "GroupA",
			wantEd:     "Art Book",
			wantDig:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseTitle(tc.input)
			if got.SeriesTitle != tc.wantSeries {
				t.Errorf("SeriesTitle = %q, want %q", got.SeriesTitle, tc.wantSeries)
			}
			if got.Group != tc.wantGroup {
				t.Errorf("Group = %q, want %q", got.Group, tc.wantGroup)
			}
			if got.Edition != tc.wantEd {
				t.Errorf("Edition = %q, want %q", got.Edition, tc.wantEd)
			}
			if got.Volume != tc.wantVol || got.VolumeEnd != tc.wantVolEnd {
				t.Errorf("Volume = (%q, %q), want (%q, %q)", got.Volume, got.VolumeEnd, tc.wantVol, tc.wantVolEnd)
			}
			if got.Chapter != tc.wantChap || got.ChapterEnd != tc.wantChapEn {
				t.Errorf("Chapter = (%q, %q), want (%q, %q)", got.Chapter, got.ChapterEnd, tc.wantChap, tc.wantChapEn)
			}
			if got.Format != tc.wantFormat {
				t.Errorf("Format = %q, want %q", got.Format, tc.wantFormat)
			}
			if got.IsDigital != tc.wantDig || got.IsArchive != tc.wantArc || got.IsBatch != tc.wantBatch {
				t.Errorf("flags = (dig=%v arc=%v batch=%v), want (%v %v %v)",
					got.IsDigital, got.IsArchive, got.IsBatch, tc.wantDig, tc.wantArc, tc.wantBatch)
			}
		})
	}
}

func TestNormalizeTitle(t *testing.T) {
	if got := NormalizeTitle("[Group] Sample: Series! (2025)"); got != "sample series" {
		t.Fatalf("NormalizeTitle = %q, want %q", got, "sample series")
	}
}

func TestIsUnsupportedFormat(t *testing.T) {
	for _, f := range []string{"epub", ".EPUB", "pdf", "7z", "azw3", "mobi"} {
		if !IsUnsupportedFormat(f) {
			t.Errorf("IsUnsupportedFormat(%q) = false, want true", f)
		}
	}
	for _, f := range []string{"", "cbz", "cbr", "zip", "rar"} {
		if IsUnsupportedFormat(f) {
			t.Errorf("IsUnsupportedFormat(%q) = true, want false", f)
		}
	}
}

func TestParseTitleSyntheticCorpus(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "synthetic_test_cases.json"))
	if err != nil {
		t.Fatalf("read synthetic_test_cases.json: %v", err)
	}
	var corpus struct {
		Cases []struct {
			ID       string `json:"id"`
			Category string `json:"category"`
			Title    string `json:"title"`
			Expected struct {
				SeriesTitle string `json:"series_title"`
				Volume      string `json:"volume"`
				VolumeEnd   string `json:"volume_end"`
				Chapter     string `json:"chapter"`
				ChapterEnd  string `json:"chapter_end"`
				Group       string `json:"group"`
				Edition     string `json:"edition"`
				Format      string `json:"format"`
				IsNonManga  bool   `json:"is_non_manga"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("unmarshal synthetic_test_cases.json: %v", err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("expected non-empty synthetic test corpus")
	}

	for _, tc := range corpus.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			got := ParseTitleWithCategory(tc.Title, tc.Category)
			exp := tc.Expected
			if got.SeriesTitle != exp.SeriesTitle {
				t.Errorf("SeriesTitle = %q, want %q", got.SeriesTitle, exp.SeriesTitle)
			}
			if got.Volume != exp.Volume || got.VolumeEnd != exp.VolumeEnd {
				t.Errorf("Volume = (%q, %q), want (%q, %q)", got.Volume, got.VolumeEnd, exp.Volume, exp.VolumeEnd)
			}
			if got.Chapter != exp.Chapter || got.ChapterEnd != exp.ChapterEnd {
				t.Errorf("Chapter = (%q, %q), want (%q, %q)", got.Chapter, got.ChapterEnd, exp.Chapter, exp.ChapterEnd)
			}
			if got.Group != exp.Group {
				t.Errorf("Group = %q, want %q", got.Group, exp.Group)
			}
			if got.Edition != exp.Edition {
				t.Errorf("Edition = %q, want %q", got.Edition, exp.Edition)
			}
			if got.Format != exp.Format {
				t.Errorf("Format = %q, want %q", got.Format, exp.Format)
			}
			if got.IsNonManga != exp.IsNonManga {
				t.Errorf("IsNonManga = %v, want %v", got.IsNonManga, exp.IsNonManga)
			}
		})
	}
}
