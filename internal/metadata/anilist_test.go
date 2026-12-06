package metadata

import (
	"bytes"
	"context"
	"io"
	"net/http"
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
