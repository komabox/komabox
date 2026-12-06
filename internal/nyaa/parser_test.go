package nyaa

import "testing"

func TestParseTitle(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantSeries string
		wantGroup  string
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
