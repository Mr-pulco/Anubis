package companion

import (
	"context"
	"encoding/xml"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// NewsItem représente un titre d'actualité du jour ou de la semaine.
type NewsItem struct {
	Title   string `json:"title"`
	Source  string `json:"source"`
	PubDate string `json:"pub_date"`
}

type rssFeed struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title   string `xml:"title"`
			PubDate string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

// NewsFetcher récupère les actualités récentes en français via RSS (avec cache 20 min).
type NewsFetcher struct {
	mu       sync.Mutex
	enabled  bool
	cachedAt time.Time
	items    []NewsItem
	client   *http.Client
	rng      *rand.Rand
}

func NewNewsFetcher() *NewsFetcher {
	return &NewsFetcher{
		client: &http.Client{Timeout: 5 * time.Second},
		rng:    rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (n *NewsFetcher) SetEnabled(on bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.enabled = on
}

func (n *NewsFetcher) IsEnabled() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.enabled
}

// PickHeadline retourne une actualité récente si l'accès Internet est activé.
func (n *NewsFetcher) PickHeadline(ctx context.Context) (NewsItem, bool) {
	n.mu.Lock()
	on := n.enabled
	cached := time.Since(n.cachedAt) < 20*time.Minute && len(n.items) > 0
	var pool []NewsItem
	if cached {
		pool = append(pool, n.items...)
	}
	n.mu.Unlock()

	if !on {
		return NewsItem{}, false
	}

	if !cached {
		items := n.fetchFeeds(ctx)
		if len(items) == 0 {
			return NewsItem{}, false
		}
		n.mu.Lock()
		n.items = items
		n.cachedAt = time.Now()
		pool = append(pool, items...)
		n.mu.Unlock()
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	if len(pool) == 0 {
		return NewsItem{}, false
	}
	return pool[n.rng.Intn(len(pool))], true
}

func (n *NewsFetcher) fetchFeeds(ctx context.Context) []NewsItem {
	urls := []string{
		"https://www.francetvinfo.fr/titres.rss",
		"https://news.google.com/rss?hl=fr&gl=FR&ceid=FR:fr",
		"https://www.numerama.com/feed/",
	}
	var out []NewsItem
	for _, u := range urls {
		items := n.fetchOneRSS(ctx, u, 5)
		out = append(out, items...)
	}
	return out
}

// SearchNews interroge Google News RSS en français pour un sujet donné.
func (n *NewsFetcher) SearchNews(ctx context.Context, query string) []NewsItem {
	query = strings.TrimSpace(query)
	if query == "" {
		return n.fetchFeeds(ctx)
	}
	u := "https://news.google.com/rss/search?q=" + url.QueryEscape(query) + "&hl=fr&gl=FR&ceid=FR:fr"
	return n.fetchOneRSS(ctx, u, 6)
}

func (n *NewsFetcher) fetchOneRSS(ctx context.Context, rawURL string, limit int) []NewsItem {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "AnubisCompanion/1.0")
	resp, err := n.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}
	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil
	}
	src := strings.TrimSpace(feed.Channel.Title)
	if len(src) > 32 {
		src = src[:32]
	}
	var items []NewsItem
	for _, it := range feed.Channel.Items {
		title := strings.TrimSpace(html.UnescapeString(it.Title))
		if title == "" {
			continue
		}
		items = append(items, NewsItem{
			Title:   title,
			Source:  src,
			PubDate: strings.TrimSpace(it.PubDate),
		})
		if len(items) >= limit {
			break
		}
	}
	return items
}
