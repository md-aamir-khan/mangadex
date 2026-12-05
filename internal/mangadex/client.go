package mangadex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAPITimeout     = 30 * time.Second
	defaultImageTimeout   = 60 * time.Second
	defaultMaxRetries     = 5
	defaultBaseRetryDelay = time.Second
	defaultMaxRetryDelay  = 30 * time.Second
	defaultRequestDelay   = 250 * time.Millisecond
	maxErrorBodySnippet   = 512
)

// Client talks to the MangaDex REST API and At-Home image servers.
type Client struct {
	baseURL        string
	apiClient      *http.Client
	imageClient    *http.Client
	userAgent      string
	maxRetries     int
	baseRetryDelay time.Duration
	maxRetryDelay  time.Duration
	requestDelay   time.Duration
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the MangaDex API base URL (useful for testing).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient sets the HTTP client used for API requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.apiClient = hc
		}
	}
}

// WithImageHTTPClient sets the HTTP client used for image downloads.
func WithImageHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.imageClient = hc
		}
	}
}

// WithUserAgent sets the User-Agent header sent on all requests.
func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if ua != "" {
			c.userAgent = ua
		}
	}
}

// WithMaxRetries configures the number of retries after an initial failed attempt.
func WithMaxRetries(n int) Option {
	return func(c *Client) {
		if n >= 0 {
			c.maxRetries = n
		}
	}
}

// WithBaseRetryDelay sets the initial backoff delay between retries.
func WithBaseRetryDelay(d time.Duration) Option {
	return func(c *Client) {
		if d >= 0 {
			c.baseRetryDelay = d
		}
	}
}

// WithRequestDelay sets the polite delay applied after successful API calls.
func WithRequestDelay(d time.Duration) Option {
	return func(c *Client) {
		if d >= 0 {
			c.requestDelay = d
		}
	}
}

// NewClient creates a MangaDex Client with sensible defaults.
func NewClient(opts ...Option) *Client {
	c := &Client{
		baseURL:        DefaultBaseURL,
		apiClient:      &http.Client{Timeout: defaultAPITimeout},
		imageClient:    &http.Client{Timeout: defaultImageTimeout},
		userAgent:      DefaultUserAgent,
		maxRetries:     defaultMaxRetries,
		baseRetryDelay: defaultBaseRetryDelay,
		maxRetryDelay:  defaultMaxRetryDelay,
		requestDelay:   defaultRequestDelay,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// GetFeed fetches one page of chapters for mangaID ordered by volume and chapter ascending.
func (c *Client) GetFeed(ctx context.Context, mangaID string, opts FeedOptions) (*FeedPage, error) {
	if strings.TrimSpace(mangaID) == "" {
		return nil, errors.New("manga ID must not be empty")
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultFeedLimit
	}
	lang := opts.Language
	if lang == "" {
		lang = DefaultLanguage
	}
	ratings := opts.ContentRatings
	if len(ratings) == 0 {
		ratings = DefaultContentRatings
	}

	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(opts.Offset))
	q.Add("translatedLanguage[]", lang)
	q.Add("includes[]", "scanlation_group")
	q.Set("order[volume]", "asc")
	q.Set("order[chapter]", "asc")
	for _, rating := range ratings {
		q.Add("contentRating[]", rating)
	}

	endpoint := fmt.Sprintf("%s/manga/%s/feed?%s", c.baseURL, url.PathEscape(mangaID), q.Encode())

	body, err := c.getJSON(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("fetch manga feed: %w", err)
	}

	var raw feedResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode manga feed response: %w", err)
	}

	chapters := make([]Chapter, 0, len(raw.Data))
	for _, item := range raw.Data {
		if item.Type != "chapter" {
			continue
		}
		if item.Attributes.ExternalURL != "" || item.Attributes.Pages <= 0 {
			continue
		}
		chapters = append(chapters, Chapter{
			ID:              item.ID,
			Volume:          item.Attributes.Volume,
			Chapter:         item.Attributes.Chapter,
			Title:           item.Attributes.Title,
			Language:        item.Attributes.TranslatedLanguage,
			Pages:           item.Attributes.Pages,
			ScanlationGroup: extractScanlationGroup(item.Relationships),
		})
	}

	return &FeedPage{
		Chapters: chapters,
		RawCount: len(raw.Data),
		Total:    raw.Total,
		Limit:    raw.Limit,
		Offset:   raw.Offset,
	}, nil
}

// GetAtHomeServer fetches the dynamic MangaDex@Home server info for a chapter.
func (c *Client) GetAtHomeServer(ctx context.Context, chapterID string) (*AtHomeServer, error) {
	if strings.TrimSpace(chapterID) == "" {
		return nil, errors.New("chapter ID must not be empty")
	}

	endpoint := fmt.Sprintf("%s/at-home/server/%s?forcePort443=false", c.baseURL, url.PathEscape(chapterID))

	body, err := c.getJSON(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("fetch at-home server for chapter %s: %w", chapterID, err)
	}

	var raw atHomeResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode at-home server response for chapter %s: %w", chapterID, err)
	}

	if raw.BaseURL == "" || raw.Chapter.Hash == "" {
		return nil, fmt.Errorf("incomplete at-home server response for chapter %s", chapterID)
	}

	return &AtHomeServer{
		BaseURL: raw.BaseURL,
		Hash:    raw.Chapter.Hash,
		Files:   raw.Chapter.Data,
	}, nil
}

type resettableWriter interface {
	Truncate(size int64) error
	Seek(offset int64, whence int) (int64, error)
}

// DownloadImage streams an image from imageURL into dst with retry handling.
func (c *Client) DownloadImage(ctx context.Context, imageURL string, dst io.Writer) error {
	var lastErr error

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			if err := sleepWithContext(ctx, c.backoffDelay(attempt)); err != nil {
				return err
			}
		}

		resp, retryAfter, retryable, err := c.doOnce(ctx, c.imageClient, imageURL, "")
		if err != nil {
			lastErr = err
			if !retryable || ctx.Err() != nil {
				return err
			}
			if retryAfter > 0 {
				if err := sleepWithContext(ctx, retryAfter); err != nil {
					return err
				}
			}
			continue
		}

		_, copyErr := io.Copy(dst, resp.Body)
		closeErr := resp.Body.Close()

		if copyErr == nil && closeErr == nil {
			return nil
		}

		if copyErr != nil {
			lastErr = fmt.Errorf("read image body %s: %w", imageURL, copyErr)
		} else {
			lastErr = fmt.Errorf("close image body %s: %w", imageURL, closeErr)
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Only retry a mid-stream failure if we can safely reset dst to empty.
		rw, ok := dst.(resettableWriter)
		if !ok {
			return lastErr
		}
		if err := rw.Truncate(0); err != nil {
			return lastErr
		}
		if _, err := rw.Seek(0, io.SeekStart); err != nil {
			return lastErr
		}
	}

	return fmt.Errorf("download image %s failed after %d retries: %w", imageURL, c.maxRetries, lastErr)
}

func (c *Client) getJSON(ctx context.Context, endpoint string) ([]byte, error) {
	resp, err := c.doWithRetry(ctx, c.apiClient, endpoint, "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	if c.requestDelay > 0 {
		if err := sleepWithContext(ctx, c.requestDelay); err != nil {
			return nil, err
		}
	}

	return body, nil
}

func (c *Client) doWithRetry(ctx context.Context, hc *http.Client, endpoint, accept string) (*http.Response, error) {
	var lastErr error

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		resp, retryAfter, retryable, err := c.doOnce(ctx, hc, endpoint, accept)
		if err == nil {
			return resp, nil
		}

		lastErr = err
		if !retryable || attempt == c.maxRetries || ctx.Err() != nil {
			return nil, lastErr
		}

		delay := c.backoffDelay(attempt + 1)
		if retryAfter > delay {
			delay = retryAfter
		}
		if err := sleepWithContext(ctx, delay); err != nil {
			return nil, err
		}
	}

	return nil, lastErr
}

func (c *Client) doOnce(ctx context.Context, hc *http.Client, endpoint, accept string) (*http.Response, time.Duration, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("User-Agent", c.userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := hc.Do(req)
	if err != nil {
		retryable := ctx.Err() == nil
		return nil, 0, retryable, err
	}

	if resp.StatusCode == http.StatusOK {
		return resp, 0, false, nil
	}

	snippetBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySnippet))
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	httpErr := &HTTPError{
		StatusCode: resp.StatusCode,
		URL:        endpoint,
		Body:       strings.TrimSpace(string(snippetBytes)),
	}

	retryable := resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode >= http.StatusInternalServerError

	retryAfter := parseRetryAfter(resp.Header)
	return nil, retryAfter, retryable, httpErr
}

func (c *Client) backoffDelay(attempt int) time.Duration {
	if c.baseRetryDelay <= 0 {
		return 0
	}
	delay := c.baseRetryDelay << (attempt - 1)
	if delay > c.maxRetryDelay || delay < 0 {
		return c.maxRetryDelay
	}
	return delay
}

func parseRetryAfter(h http.Header) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
		if t, err := http.ParseTime(v); err == nil {
			if d := time.Until(t); d > 0 {
				return d
			}
		}
	}

	// MangaDex returns Unix epoch seconds in X-RateLimit-Retry-After.
	if v := strings.TrimSpace(h.Get("X-RateLimit-Retry-After")); v != "" {
		if ts, err := strconv.ParseInt(v, 10, 64); err == nil {
			if ts > 1_000_000_000 {
				if d := time.Until(time.Unix(ts, 0)); d > 0 {
					return d
				}
			} else if ts > 0 {
				return time.Duration(ts) * time.Second
			}
		}
	}

	return 0
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func extractScanlationGroup(rels []relationship) string {
	for _, r := range rels {
		if r.Type == "scanlation_group" && r.Attributes.Name != "" {
			return r.Attributes.Name
		}
	}
	return ""
}
