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
