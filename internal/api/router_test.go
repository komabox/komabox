package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/metadata"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type stubEnricher struct{}

func (stubEnricher) SearchManga(_ context.Context, _ string, _ int) ([]metadata.SeriesMetadata, error) {
	return nil, nil
}
func (stubEnricher) GetMangaByID(_ context.Context, id int) (metadata.SeriesMetadata, error) {
	return metadata.SeriesMetadata{AniListID: id, Title: "Sample Series"}, nil
}
func (stubEnricher) MatchTitle(_ context.Context, title string) (metadata.SeriesMetadata, float64, error) {
	if nyaa.NormalizeTitle(title) == "sample series" {
		return metadata.SeriesMetadata{AniListID: 777, Title: "Sample Series"}, 1.0, nil
	}
	return metadata.SeriesMetadata{}, 0, nil
}

func TestAPIRoutesAndAuth(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/501">[GroupA] Sample Series Vol. 01 (CBZ)</a></td>
		<td><a href="/download/501.torrent">dl</a><a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>15</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.APIToken = "secret-token"
	cfg.NyaaURL = "https://mirror.example.test"
	router := NewRouter(cfg, st, cat)

	// /healthz remains accessible without token.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}

	// /api/v1/browse requires auth when APIToken is configured.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse?sort=seeders&category=3_1&page=1", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/browse, got %d body=%s", rec.Code, rec.Body.String())
	}

	var browseResp catalog.BrowseResult
	if err := json.Unmarshal(rec.Body.Bytes(), &browseResp); err != nil {
		t.Fatalf("unmarshal browse response: %v", err)
	}
	if len(browseResp.Items) != 1 || browseResp.Items[0].ID != "al:777" {
		t.Fatalf("unexpected browse items: %+v", browseResp.Items)
	}

	// Manga detail and releases endpoints.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777", nil)
	req.Header.Set("X-API-Token", "secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/manga/al:777, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777/releases?uncached=p2p", nil)
	req.Header.Set("X-API-Token", "secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on releases, got %d body=%s", rec.Code, rec.Body.String())
	}
}
