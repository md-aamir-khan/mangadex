package mangadex

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(serverURL string) *Client {
	return NewClient(
		WithBaseURL(serverURL),
		WithBaseRetryDelay(time.Millisecond),
		WithRequestDelay(0),
		WithMaxRetries(3),
	)
}

func TestGetFeed_FiltersExternalAndZeroPageChapters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/manga/manga-123/feed" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if got := q.Get("translatedLanguage[]"); got != "en" {
			t.Errorf("expected translatedLanguage[]=en, got %q", got)
		}
		if got := q.Get("limit"); got != "25" {
			t.Errorf("expected limit=25, got %q", got)
		}
		if got := q.Get("offset"); got != "10" {
			t.Errorf("expected offset=10, got %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"result": "ok",
			"limit": 25,
			"offset": 10,
			"total": 42,
			"data": [
				{
					"id": "ch-1",
					"type": "chapter",
					"attributes": {
						"volume": "1",
						"chapter": "1",
						"title": "Start",
						"translatedLanguage": "en",
						"externalUrl": null,
						"pages": 18
					},
					"relationships": [
						{"id": "grp-1", "type": "scanlation_group", "attributes": {"name": "Alpha Scans"}}
					]
				},
				{
					"id": "ch-external",
					"type": "chapter",
					"attributes": {
						"volume": "1",
						"chapter": "2",
						"title": "External",
						"translatedLanguage": "en",
						"externalUrl": "https://example.com/ch2",
						"pages": 0
					}
				},
				{
					"id": "ch-empty",
					"type": "chapter",
					"attributes": {
						"volume": "1",
						"chapter": "3",
						"title": "Empty",
						"translatedLanguage": "en",
						"externalUrl": null,
						"pages": 0
					}
				}
			]
		}`))
	}))
	defer srv.Close()

	client := newTestClient(srv.URL)
	page, err := client.GetFeed(context.Background(), "manga-123", FeedOptions{
		Language: "en",
		Limit:    25,
		Offset:   10,
	})
	if err != nil {
		t.Fatalf("GetFeed returned error: %v", err)
	}

	if page.RawCount != 3 {
		t.Errorf("expected RawCount=3, got %d", page.RawCount)
	}
	if page.Total != 42 {
		t.Errorf("expected Total=42, got %d", page.Total)
	}
	if len(page.Chapters) != 1 {
		t.Fatalf("expected 1 downloadable chapter, got %d", len(page.Chapters))
	}

	ch := page.Chapters[0]
	if ch.ID != "ch-1" || ch.Title != "Start" || ch.ScanlationGroup != "Alpha Scans" || ch.Pages != 18 {
		t.Errorf("unexpected chapter parsed: %+v", ch)
	}
}

func TestGetAtHomeServer_UsesDynamicBaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/at-home/server/ch-uuid-1" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
			"result": "ok",
			"baseUrl": "https://dynamic-node.mangadex.network/",
			"chapter": {
				"hash": "abc123",
				"data": ["1-page.png", "2-page.jpg"]
			}
		}`))
	}))
	defer srv.Close()

	client := newTestClient(srv.URL)
	atHome, err := client.GetAtHomeServer(context.Background(), "ch-uuid-1")
	if err != nil {
		t.Fatalf("GetAtHomeServer returned error: %v", err)
	}

	urls := atHome.ImageURLs()
	want := []string{
		"https://dynamic-node.mangadex.network/data/abc123/1-page.png",
		"https://dynamic-node.mangadex.network/data/abc123/2-page.jpg",
	}
	if len(urls) != len(want) {
		t.Fatalf("expected %d URLs, got %d", len(want), len(urls))
	}
	for i := range want {
		if urls[i] != want[i] {
			t.Errorf("url[%d] = %q, want %q", i, urls[i], want[i])
		}
	}
}

func TestClient_RetriesOn5xxAnd429(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		switch n {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporary failure"))
		default:
			_, _ = w.Write([]byte(`{"result":"ok","baseUrl":"https://cdn.example","chapter":{"hash":"h","data":["a.png"]}}`))
		}
	}))
	defer srv.Close()

	client := newTestClient(srv.URL)
	res, err := client.GetAtHomeServer(context.Background(), "ch-1")
	if err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if res.BaseURL != "https://cdn.example" {
		t.Errorf("unexpected baseUrl: %s", res.BaseURL)
	}
	if attempts.Load() != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts.Load())
	}
}

func TestClient_DoesNotRetryPermanent404(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	}))
	defer srv.Close()

	client := newTestClient(srv.URL)
	_, err := client.GetAtHomeServer(context.Background(), "missing")
	if err == nil {
		t.Fatal("expected error for 404")
	}

	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected HTTPError 404, got %v", err)
	}
	if attempts.Load() != 1 {
		t.Errorf("expected 1 attempt without retry for 404, got %d", attempts.Load())
	}
}

func TestDownloadImage_SuccessAndContextCancel(t *testing.T) {
	payload := []byte("fake-png-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	client := newTestClient(srv.URL)

	var buf bytes.Buffer
	if err := client.DownloadImage(context.Background(), srv.URL+"/img.png", &buf); err != nil {
		t.Fatalf("DownloadImage failed: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), payload) {
		t.Errorf("got %q, want %q", buf.Bytes(), payload)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.DownloadImage(ctx, srv.URL+"/img.png", &buf); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}
