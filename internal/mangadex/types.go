package mangadex

import (
	"fmt"
	"strings"
)

const (
	DefaultBaseURL   = "https://api.mangadex.org"
	DefaultUserAgent = "mangadex-downloader/1.0"
	DefaultFeedLimit = 50
	DefaultLanguage  = "en"
)

// DefaultContentRatings matches the full set of MangaDex content ratings.
var DefaultContentRatings = []string{
	"safe",
	"suggestive",
	"erotica",
	"pornographic",
}

// FeedOptions configures a manga feed query.
type FeedOptions struct {
	Language       string
	Limit          int
	Offset         int
	ContentRatings []string
}

// Chapter represents normalized chapter metadata from the MangaDex feed.
type Chapter struct {
	ID              string
	Volume          string
	Chapter         string
	Title           string
	Language        string
	Pages           int
	ScanlationGroup string
}

// FeedPage contains a single page of chapters returned by MangaDex.
type FeedPage struct {
	Chapters []Chapter
	RawCount int
	Total    int
	Limit    int
	Offset   int
}

// AtHomeServer holds the dynamic CDN host and page filenames for a chapter.
type AtHomeServer struct {
	BaseURL string
	Hash    string
	Files   []string
}

// ImageURLs returns the ordered list of full page image URLs for the chapter.
func (s *AtHomeServer) ImageURLs() []string {
	base := strings.TrimRight(s.BaseURL, "/")
	urls := make([]string, 0, len(s.Files))
	for _, f := range s.Files {
		urls = append(urls, fmt.Sprintf("%s/data/%s/%s", base, s.Hash, f))
	}
	return urls
}

// HTTPError describes a non-200 HTTP response from MangaDex.
type HTTPError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *HTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("mangadex HTTP %d for %s: %s", e.StatusCode, e.URL, e.Body)
	}
	return fmt.Sprintf("mangadex HTTP %d for %s", e.StatusCode, e.URL)
}

// Wire DTOs for MangaDex JSON responses.

type feedResponse struct {
	Result string        `json:"result"`
	Data   []chapterData `json:"data"`
	Limit  int           `json:"limit"`
	Offset int           `json:"offset"`
	Total  int           `json:"total"`
}

type chapterData struct {
	ID            string            `json:"id"`
	Type          string            `json:"type"`
	Attributes    chapterAttributes `json:"attributes"`
	Relationships []relationship    `json:"relationships"`
}

type chapterAttributes struct {
	Volume             string `json:"volume"`
	Chapter            string `json:"chapter"`
	Title              string `json:"title"`
	TranslatedLanguage string `json:"translatedLanguage"`
	ExternalURL        string `json:"externalUrl"`
	Pages              int    `json:"pages"`
}

type relationship struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"`
	Attributes relationshipAttributes `json:"attributes"`
}

type relationshipAttributes struct {
	Name string `json:"name"`
}

type atHomeResponse struct {
	Result  string        `json:"result"`
	BaseURL string        `json:"baseUrl"`
	Chapter atHomeChapter `json:"chapter"`
}

type atHomeChapter struct {
	Hash string   `json:"hash"`
	Data []string `json:"data"`
}
