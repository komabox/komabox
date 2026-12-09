// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestAniListSearchAndMatch(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{
  "data": {
    "Page": {
      "media": [
        {
          "id": 1001,
          "status": "FINISHED",
          "description": "Unrelated story.",
          "genres": ["Comedy"],
          "synonyms": ["Another Title"],
          "title": { "romaji": "Other Series", "english": "Other Series", "native": "" },
          "coverImage": { "extraLarge": "https://img.example.test/other.jpg" }
        },
        {
          "id": 2002,
          "status": "RELEASING",
          "description": "Synthetic adventure series.",
          "genres": ["Action", "Fantasy"],
          "synonyms": ["Sample Chronicles"],
          "title": { "romaji": "Sample Series", "english": "Sample Series", "native": "" },
          "coverImage": { "extraLarge": "https://img.example.test/sample.jpg" }
        }
      ]
    }
  }
}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	matched, score, err := client.MatchTitle(context.Background(), "Sample Series")
	if err != nil {
		t.Fatalf("MatchTitle failed: %v", err)
	}
	if matched.AniListID != 2002 || score < 0.99 {
		t.Fatalf("unexpected match: %+v score=%.3f", matched, score)
	}

	synMatched, synScore, err := client.MatchTitle(context.Background(), "Sample Chronicles")
	if err != nil {
		t.Fatalf("MatchTitle synonym failed: %v", err)
	}
	if synMatched.AniListID != 2002 || synScore < 0.99 {
		t.Fatalf("expected synonym match 2002, got %+v score=%.3f", synMatched, synScore)
	}
}

func TestAniListMatchDualLanguageTitle(t *testing.T) {
	var queries []string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Variables struct {
					Search string `json:"search"`
				} `json:"variables"`
			}
			_ = json.Unmarshal(raw, &payload)
			queries = append(queries, payload.Variables.Search)

			// Simulate AniList returning empty on combined dual title, and matching on a split segment.
			media := `[]`
			if strings.EqualFold(payload.Variables.Search, "Romaji Sample Title") ||
				strings.EqualFold(payload.Variables.Search, "English Sample Title") {
				media = `[{
          "id": 4004,
          "status": "RELEASING",
          "description": "Synthetic dual-title test.",
          "genres": ["Fantasy"],
          "synonyms": [],
          "title": { "romaji": "Romaji Sample Title", "english": "English Sample Title", "native": "" },
          "coverImage": { "extraLarge": "https://img.example.test/dual.jpg" }
        }]`
			}
			body := `{"data":{"Page":{"media":` + media + `}}}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	matched, score, err := client.MatchTitle(context.Background(), "Romaji Sample Title - English Sample Title")
	if err != nil {
		t.Fatalf("MatchTitle failed: %v", err)
	}
	if matched.AniListID != 4004 || score < DefaultMatchThreshold {
		t.Fatalf("expected dual-title match 4004 >= %.2f, got %+v score=%.3f", DefaultMatchThreshold, matched, score)
	}
	if len(queries) < 2 {
		t.Fatalf("expected fallback segment query after combined query missed, got queries=%v", queries)
	}
}

func TestAniListGetMangaByID(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{
  "data": {
    "Media": {
      "id": 3003,
      "status": "RELEASING",
      "description": "Test synopsis",
      "genres": ["Drama"],
      "synonyms": [],
      "title": { "romaji": "Test Anthology", "english": "", "native": "" },
      "coverImage": { "large": "https://img.example.test/anthology.jpg" }
    }
  }
}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	got, err := client.GetMangaByID(context.Background(), 3003)
	if err != nil {
		t.Fatalf("GetMangaByID failed: %v", err)
	}
	if got.AniListID != 3003 || got.Title != "Test Anthology" || got.CoverURL != "https://img.example.test/anthology.jpg" {
		t.Fatalf("unexpected manga metadata: %+v", got)
	}
}

func TestAniListMatchPrefersMangaOverNovel(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{
  "data": {
    "Page": {
      "media": [
        {
          "id": 5001,
          "status": "FINISHED",
          "format": "NOVEL",
          "description": "Light novel entry.",
          "genres": ["Fantasy"],
          "synonyms": [],
          "title": { "romaji": "Sample Series", "english": "Sample Series", "native": "" },
          "coverImage": { "large": "https://img.example.test/novel.jpg" }
        },
        {
          "id": 5002,
          "status": "RELEASING",
          "format": "MANGA",
          "description": "Manga adaptation entry.",
          "genres": ["Fantasy"],
          "synonyms": [],
          "title": { "romaji": "Sample Series", "english": "Sample Series", "native": "" },
          "coverImage": { "large": "https://img.example.test/manga.jpg" }
        }
      ]
    }
  }
}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	matched, score, err := client.MatchTitle(context.Background(), "Sample Series")
	if err != nil {
		t.Fatalf("MatchTitle failed: %v", err)
	}
	if matched.AniListID != 5002 || matched.Format != "MANGA" || score < 0.99 {
		t.Fatalf("expected MANGA 5002 to beat NOVEL 5001, got %+v score=%.3f", matched, score)
	}
}

func TestAniListMatchPrefersMangaOverOneShot(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{
  "data": {
    "Page": {
      "media": [
        {
          "id": 6001,
          "status": "FINISHED",
          "format": "ONE_SHOT",
          "description": "Pilot one-shot entry.",
          "genres": ["Romance"],
          "synonyms": [],
          "title": { "romaji": "Sample Series", "english": "Sample Series", "native": "" },
          "coverImage": { "large": "https://img.example.test/oneshot.jpg" }
        },
        {
          "id": 6002,
          "status": "FINISHED",
          "format": "MANGA",
          "description": "Serialized manga entry.",
          "genres": ["Romance"],
          "synonyms": [],
          "title": { "romaji": "Sample Series", "english": "Sample Series", "native": "" },
          "coverImage": { "large": "https://img.example.test/manga.jpg" }
        }
      ]
    }
  }
}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	matched, score, err := client.MatchTitle(context.Background(), "Sample Series")
	if err != nil {
		t.Fatalf("MatchTitle failed: %v", err)
	}
	if matched.AniListID != 6002 || matched.Format != "MANGA" || score < 0.99 {
		t.Fatalf("expected MANGA 6002 to beat ONE_SHOT 6001, got %+v score=%.3f", matched, score)
	}
}

func TestAniListMatchOneShotCueAndFallback(t *testing.T) {
	candidates := []SeriesMetadata{
		{AniListID: 7001, Title: "Sample Series", Format: "MANGA"},
		{AniListID: 7002, Title: "Sample Series", Format: "ONE_SHOT"},
	}
	matched, score := MatchBest("Sample Series (One-Shot)", candidates)
	if matched.AniListID != 7002 || matched.Format != "ONE_SHOT" || score < 0.99 {
		t.Fatalf("expected explicit one-shot cue to prefer ONE_SHOT 7002, got %+v score=%.3f", matched, score)
	}

	standalone, standaloneScore := MatchBest("Sample Series", []SeriesMetadata{
		{AniListID: 7002, Title: "Sample Series", Format: "ONE_SHOT"},
	})
	if standalone.AniListID != 7002 || standaloneScore < DefaultMatchThreshold {
		t.Fatalf("expected standalone ONE_SHOT to still clear threshold, got %+v score=%.3f", standalone, standaloneScore)
	}
}

func TestAniListMatchTitlesBatchSingleRequest(t *testing.T) {
	var requests int
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			body := `{
  "data": {
    "q0": {
      "media": [
        {
          "id": 8001,
          "status": "RELEASING",
          "format": "MANGA",
          "title": { "romaji": "Alpha Chronicles", "english": "Alpha Chronicles", "native": "" },
          "coverImage": { "large": "https://img.example.test/alpha.jpg" }
        }
      ]
    },
    "q1": {
      "media": [
        {
          "id": 8002,
          "status": "FINISHED",
          "format": "MANGA",
          "title": { "romaji": "Beta Anthology", "english": "Beta Anthology", "native": "" },
          "coverImage": { "large": "https://img.example.test/beta.jpg" }
        }
      ]
    },
    "q2": { "media": [] }
  }
}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	res := client.MatchTitlesBatch(context.Background(), []string{
		"Alpha Chronicles",
		"Beta Anthology",
		"Unmatched Story",
	})

	if requests != 1 {
		t.Fatalf("expected 1 batched HTTP request for 3 titles, got %d", requests)
	}
	if r := res["Alpha Chronicles"]; r.Err != nil || r.Metadata.AniListID != 8001 {
		t.Fatalf("unexpected Alpha Chronicles match: %+v", r)
	}
	if r := res["Beta Anthology"]; r.Err != nil || r.Metadata.AniListID != 8002 {
		t.Fatalf("unexpected Beta Anthology match: %+v", r)
	}
	if r := res["Unmatched Story"]; r.Err != nil || r.Metadata.AniListID != 0 {
		t.Fatalf("expected Unmatched Story to stay unmatched, got %+v", r)
	}
}

func TestAniListRateLimitCooldown(t *testing.T) {
	var requests int
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header: http.Header{
					"Content-Type": []string{"application/json"},
					"Retry-After":  []string{"60"},
				},
				Body: io.NopCloser(bytes.NewBufferString(`{"errors":[{"message":"Too Many Requests."}]}`)),
			}, nil
		}),
	}

	client := NewAniListClient("https://graphql.example.test", "komabox-test/0.1", httpClient)
	if _, err := client.SearchManga(context.Background(), "Sample Series", 5); err == nil {
		t.Fatalf("expected error on 429 response")
	}
	// Second call during 60s cooldown should fail fast without sending another HTTP request.
	if _, err := client.SearchManga(context.Background(), "Another Series", 5); err == nil {
		t.Fatalf("expected fast-fail cooldown error")
	}
	if requests != 1 {
		t.Fatalf("expected second request to be skipped during 429 cooldown, got %d HTTP calls", requests)
	}
}
