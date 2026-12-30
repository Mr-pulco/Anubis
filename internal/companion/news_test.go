package companion

import (
	"context"
	"testing"
	"time"
)

func TestNewsFetcherDisabledByDefault(t *testing.T) {
	nf := NewNewsFetcher()
	if nf.IsEnabled() {
		t.Fatal("NewsFetcher doit être désactivé par défaut")
	}
	if _, ok := nf.PickHeadline(context.Background()); ok {
		t.Fatal("ne doit rien retourner quand désactivé")
	}
	nf.SetEnabled(true)
	if !nf.IsEnabled() {
		t.Fatal("devrait être activé")
	}
	srcs := nf.SetSources([]string{"https://korben.info/feed", "ftp://invalide", "https://korben.info/feed"})
	if len(srcs) != 1 || srcs[0] != "https://korben.info/feed" {
		t.Fatalf("filtrage sources inattendu: %+v", srcs)
	}
}

func TestYouTubeAtomAndNormalize(t *testing.T) {
	atomXML := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns="http://www.w3.org/2005/Atom">
  <title>Micode</title>
  <entry>
    <id>yt:video:abc123XYZ</id>
    <title>Comment j'ai piraté ce système</title>
    <published>2026-12-30T09:00:00+00:00</published>
    <author><name>Micode</name></author>
  </entry>
</feed>`
	items := parseFeedBytes([]byte(atomXML), 5)
	if len(items) != 1 {
		t.Fatalf("attendu 1 vidéo, obtenu %d", len(items))
	}
	if !items[0].IsVideo || items[0].Author != "Micode" || items[0].ID != "yt:video:abc123XYZ" {
		t.Fatalf("parsing Atom YouTube incorrect: %+v", items[0])
	}
	if items[0].Title != "Comment j'ai piraté ce système" {
		t.Fatalf("titre incorrect: %q", items[0].Title)
	}

	nf := NewNewsFetcher()
	srcs := nf.SetSources([]string{
		"https://www.youtube.com/channel/UC2-p3g7s5aB9cD1eF3gH5iJ",
		"UC9-p3g7s5aB9cD1eF3gH5iK",
	})
	if len(srcs) != 2 ||
		srcs[0] != "https://www.youtube.com/feeds/videos.xml?channel_id=UC2-p3g7s5aB9cD1eF3gH5iJ" ||
		srcs[1] != "https://www.youtube.com/feeds/videos.xml?channel_id=UC9-p3g7s5aB9cD1eF3gH5iK" {
		t.Fatalf("normalisation YouTube incorrecte: %+v", srcs)
	}
	if !NeedsInternetLookup("donne moi les infos du jour") || NeedsInternetLookup("compile ce code Go") {
		t.Fatal("détection NeedsInternetLookup incorrecte")
	}
	if got := extractNewsTopic("donne moi les infos sur l'intelligence artificielle"); got != "l'intelligence artificielle" && got != "intelligence artificielle" {
		t.Fatalf("extractNewsTopic inattendu: %q", got)
	}
}

func TestNewsFetcherLiveOptional(t *testing.T) {
	if testing.Short() {
		t.Skip("skip live RSS in -short")
	}
	nf := NewNewsFetcher()
	nf.SetEnabled(true)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	it, ok := nf.PickHeadline(ctx)
	if !ok || it.Title == "" {
		t.Skip("RSS inaccessible dans cet environnement")
	}
	t.Logf("News: [%s] %s", it.Source, it.Title)
}
