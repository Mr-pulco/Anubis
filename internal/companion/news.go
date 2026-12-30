package companion

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// NewsItem représente un titre d'actualité ou une nouvelle vidéo YouTube.
type NewsItem struct {
	ID      string `json:"id,omitempty"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	Author  string `json:"author,omitempty"`
	PubDate string `json:"pub_date"`
	IsVideo bool   `json:"is_video,omitempty"`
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

type atomFeed struct {
	Title   string `xml:"title"`
	Entries []struct {
		ID        string `xml:"id"`
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Author    struct {
			Name string `xml:"name"`
		} `xml:"author"`
	} `xml:"entry"`
}

var (
	reYTChannelPath = regexp.MustCompile(`/channel/(UC[a-zA-Z0-9_-]{20,})`)
	reYTExternalID  = regexp.MustCompile(`"(?:externalId|browseId)"\s*:\s*"(UC[a-zA-Z0-9_-]{20,})"`)
	reYTFeedLink    = regexp.MustCompile(`channel_id=(UC[a-zA-Z0-9_-]{20,})`)
	reRSSLinkTag    = regexp.MustCompile(`(?is)<link[^>]+rel=["'][^"']*alternate[^"']*["'][^>]+type=["']application/(?:rss|atom)\+xml["'][^>]+href=["']([^"']+)["']`)
	reRSSLinkTagAlt = regexp.MustCompile(`(?is)<link[^>]+href=["']([^"']+)["'][^>]+type=["']application/(?:rss|atom)\+xml["']`)
)

var defaultFeedURLs = []string{
	"https://www.francetvinfo.fr/titres.rss",
	"https://news.google.com/rss?hl=fr&gl=FR&ceid=FR:fr",
	"https://www.numerama.com/feed/",
}

// NewsFetcher récupère les actualités récentes en français via RSS et les vidéos YouTube via Atom.
type NewsFetcher struct {
	mu          sync.Mutex
	enabled     bool
	sources     []string
	storePath   string
	cachedAt    time.Time
	items       []NewsItem
	seenVideos  map[string]bool
	lastYTPoll  time.Time
	pendingVids []NewsItem
	client      *http.Client
	rng         *rand.Rand
}

func NewNewsFetcher() *NewsFetcher {
	srcs := make([]string, len(defaultFeedURLs))
	copy(srcs, defaultFeedURLs)
	return &NewsFetcher{
		sources:    srcs,
		seenVideos: make(map[string]bool),
		client:     &http.Client{Timeout: 5 * time.Second},
		rng:        rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// SetStorePath configure un fichier JSON pour persister les sources RSS/YouTube entre redémarrages.
func (n *NewsFetcher) SetStorePath(path string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.storePath = path
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved struct {
		Enabled    *bool    `json:"enabled"`
		Sources    []string `json:"sources"`
		SeenVideos []string `json:"seen_videos"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return
	}
	if saved.Enabled != nil {
		n.enabled = *saved.Enabled
	}
	if len(saved.Sources) > 0 {
		n.sources = saved.Sources
	}
	if n.seenVideos == nil {
		n.seenVideos = make(map[string]bool)
	}
	for _, id := range saved.SeenVideos {
		if id != "" {
			n.seenVideos[id] = true
		}
	}
}

func (n *NewsFetcher) saveLocked() {
	if n.storePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(n.storePath), 0o755)
	seen := make([]string, 0, len(n.seenVideos))
	for id := range n.seenVideos {
		seen = append(seen, id)
		if len(seen) >= 200 {
			break
		}
	}
	b, err := json.MarshalIndent(map[string]any{
		"enabled":     n.enabled,
		"sources":     n.sources,
		"seen_videos": seen,
	}, "", "  ")
	if err == nil {
		_ = os.WriteFile(n.storePath, b, 0o644)
	}
}

func (n *NewsFetcher) SetEnabled(on bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.enabled = on
	n.saveLocked()
}

func (n *NewsFetcher) IsEnabled() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.enabled
}

// Sources retourne la liste des URLs RSS configurées.
func (n *NewsFetcher) Sources() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]string, len(n.sources))
	copy(out, n.sources)
	return out
}

// SetSources met à jour la liste des URLs RSS/YouTube (http/https ou @handle) et vide le cache.
func (n *NewsFetcher) SetSources(urls []string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	var clean []string
	seen := make(map[string]bool)
	for _, raw := range urls {
		u := n.normalizeSourceURL(ctx, raw)
		if u == "" || seen[u] {
			continue
		}
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			continue
		}
		seen[u] = true
		clean = append(clean, u)
		if len(clean) >= 20 {
			break
		}
	}
	if len(clean) == 0 {
		clean = append(clean, defaultFeedURLs...)
	}

	n.mu.Lock()
	n.sources = clean
	n.cachedAt = time.Time{}
	n.lastYTPoll = time.Time{}
	n.items = nil
	n.pendingVids = nil
	n.saveLocked()
	n.mu.Unlock()
	return clean
}

// normalizeSourceURL convertit les handles/URLs YouTube (@nom, /channel/UC...) en flux Atom YouTube.
func (n *NewsFetcher) normalizeSourceURL(ctx context.Context, raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "@") && !strings.ContainsAny(u, " \t\r\n/") {
		u = "https://www.youtube.com/" + u
	} else if strings.HasPrefix(u, "UC") && len(u) >= 22 && !strings.ContainsAny(u, " \t\r\n/:") {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + u
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Host)
	if strings.Contains(host, "youtube.com") || strings.Contains(host, "youtu.be") {
		if resolved := n.resolveYouTubeFeedURL(ctx, u); resolved != "" {
			return resolved
		}
		return u
	}
	lowerPath := strings.ToLower(parsed.Path)
	if !strings.Contains(lowerPath, "rss") && !strings.Contains(lowerPath, "feed") && !strings.HasSuffix(lowerPath, ".xml") {
		if discovered := n.discoverRSSFeedURL(ctx, u); discovered != "" {
			return discovered
		}
	}
	return u
}

func (n *NewsFetcher) discoverRSSFeedURL(ctx context.Context, pageURL string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AnubisCompanion/1.0")
	resp, err := n.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return ""
	}
	var href string
	if m := reRSSLinkTag.FindSubmatch(body); len(m) == 2 {
		href = string(m[1])
	} else if m := reRSSLinkTagAlt.FindSubmatch(body); len(m) == 2 {
		href = string(m[1])
	}
	if href == "" {
		return ""
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(html.UnescapeString(strings.TrimSpace(href)))
	if err != nil {
		return ""
	}
	return base.ResolveReference(ref).String()
}

func (n *NewsFetcher) resolveYouTubeFeedURL(ctx context.Context, rawURL string) string {
	if strings.Contains(rawURL, "youtube.com/feeds/videos.xml") {
		return rawURL
	}
	if m := reYTChannelPath.FindStringSubmatch(rawURL); len(m) == 2 {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + m[1]
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AnubisCompanion/1.0")
	req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9")
	resp, err := n.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return ""
	}
	if m := reYTFeedLink.FindSubmatch(body); len(m) == 2 {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + string(m[1])
	}
	if m := reYTExternalID.FindSubmatch(body); len(m) == 2 {
		return "https://www.youtube.com/feeds/videos.xml?channel_id=" + string(m[1])
	}
	return ""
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
	urls := n.Sources()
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

// NeedsInternetLookup détecte si le message demande des actualités, infos ou vidéos récentes.
func NeedsInternetLookup(msg string) bool {
	low := strings.ToLower(msg)
	keywords := []string{
		"info", "infos", "actualit", "actu", "actus", "news", "nouvelle",
		"vidéo", "video", "youtube", "youtubeur", "chaîne", "chaine",
		"article", "rss", "site", "quoi de neuf", "aujourd'hui", "semaine",
		"dernière", "dernier", "sorti", "internet", "web", "google", "cherche sur",
	}
	for _, kw := range keywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// FetchContextForQuery récupère les flux configurés (et complète via Google News si besoin).
func (n *NewsFetcher) FetchContextForQuery(ctx context.Context, query string) []NewsItem {
	n.mu.Lock()
	on := n.enabled
	fresh := time.Since(n.cachedAt) < 3*time.Minute && len(n.items) > 0
	var pool []NewsItem
	if fresh {
		pool = append(pool, n.items...)
	}
	n.mu.Unlock()

	if !on {
		return nil
	}
	if !fresh {
		items := n.fetchFeeds(ctx)
		if len(items) > 0 {
			n.mu.Lock()
			n.items = items
			n.cachedAt = time.Now()
			n.mu.Unlock()
			pool = items
		}
	}

	seen := make(map[string]bool)
	var out []NewsItem
	for _, it := range pool {
		if seen[it.Title] {
			continue
		}
		seen[it.Title] = true
		out = append(out, it)
		if len(out) >= 12 {
			break
		}
	}

	// Si l'utilisateur demande un sujet précis, complète avec Google News FR.
	topic := extractNewsTopic(query)
	if topic != "" {
		for _, it := range n.SearchNews(ctx, topic) {
			if seen[it.Title] {
				continue
			}
			seen[it.Title] = true
			out = append(out, it)
			if len(out) >= 16 {
				break
			}
		}
	}
	return out
}

func extractNewsTopic(query string) string {
	stop := map[string]bool{
		"les": true, "des": true, "une": true, "sur": true, "dans": true,
		"pour": true, "avec": true, "que": true, "qui": true, "quoi": true,
		"est": true, "sont": true, "donne": true, "moi": true, "dis": true,
		"infos": true, "info": true, "actualites": true, "actualités": true,
		"actu": true, "actus": true, "news": true, "nouvelles": true,
		"internet": true, "sites": true, "site": true, "aujourd": true, "hui": true,
		"semaine": true, "jour": true, "chercher": true, "cherche": true, "regarde": true,
		"youtube": true, "video": true, "videos": true, "vidéo": true, "vidéos": true,
	}
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return r == ' ' || r == '\'' || r == '?' || r == '!' || r == ',' || r == '.' || r == ':'
	})
	var kept []string
	for _, f := range fields {
		if len(f) >= 3 && !stop[f] {
			kept = append(kept, f)
		}
	}
	if len(kept) == 0 || len(kept) > 6 {
		return ""
	}
	return strings.Join(kept, " ")
}

// PopNewVideo détecte et retourne une nouvelle vidéo YouTube non encore annoncée.
func (n *NewsFetcher) PopNewVideo(ctx context.Context) (NewsItem, bool) {
	n.mu.Lock()
	if !n.enabled {
		n.mu.Unlock()
		return NewsItem{}, false
	}
	if len(n.pendingVids) > 0 {
		vid := n.pendingVids[0]
		n.pendingVids = n.pendingVids[1:]
		n.mu.Unlock()
		return vid, true
	}
	shouldPoll := time.Since(n.lastYTPoll) >= 3*time.Minute
	n.mu.Unlock()

	if !shouldPoll {
		return NewsItem{}, false
	}

	var ytURLs []string
	for _, u := range n.Sources() {
		if strings.Contains(u, "youtube.com/feeds/videos.xml") {
			ytURLs = append(ytURLs, u)
		}
	}
	n.mu.Lock()
	n.lastYTPoll = time.Now()
	n.mu.Unlock()

	if len(ytURLs) == 0 {
		return NewsItem{}, false
	}

	var fetched []NewsItem
	for _, u := range ytURLs {
		fetched = append(fetched, n.fetchOneRSS(ctx, u, 3)...)
	}
	if len(fetched) == 0 {
		return NewsItem{}, false
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	hadSeen := len(n.seenVideos) > 0
	cutoff := time.Now().Add(-24 * time.Hour)
	added := false
	for _, it := range fetched {
		if !it.IsVideo || it.ID == "" || n.seenVideos[it.ID] {
			continue
		}
		n.seenVideos[it.ID] = true
		added = true
		// Au tout premier démarrage sans historique, on n'annonce que les vidéos sorties < 24h.
		if !hadSeen {
			if pub, err := time.Parse(time.RFC3339, it.PubDate); err != nil || pub.Before(cutoff) {
				continue
			}
		}
		n.pendingVids = append(n.pendingVids, it)
	}
	if added {
		n.saveLocked()
	}
	if len(n.pendingVids) == 0 {
		return NewsItem{}, false
	}
	vid := n.pendingVids[0]
	n.pendingVids = n.pendingVids[1:]
	return vid, true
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
	return parseFeedBytes(body, limit)
}

func parseFeedBytes(body []byte, limit int) []NewsItem {
	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err == nil && len(feed.Channel.Items) > 0 {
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

	var atom atomFeed
	if err := xml.Unmarshal(body, &atom); err != nil || len(atom.Entries) == 0 {
		return nil
	}
	feedTitle := strings.TrimSpace(html.UnescapeString(atom.Title))
	var items []NewsItem
	for _, entry := range atom.Entries {
		title := strings.TrimSpace(html.UnescapeString(entry.Title))
		if title == "" {
			continue
		}
		author := strings.TrimSpace(html.UnescapeString(entry.Author.Name))
		if author == "" {
			author = feedTitle
		}
		src := author
		if len(src) > 32 {
			src = src[:32]
		}
		isVideo := strings.HasPrefix(entry.ID, "yt:video:")
		items = append(items, NewsItem{
			ID:      strings.TrimSpace(entry.ID),
			Title:   title,
			Source:  src,
			Author:  author,
			PubDate: strings.TrimSpace(entry.Published),
			IsVideo: isVideo,
		})
		if len(items) >= limit {
			break
		}
	}
	return items
}
