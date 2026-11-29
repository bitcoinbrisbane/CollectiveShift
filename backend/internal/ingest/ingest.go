// Package ingest pulls influencer posts from X, scores them and stores mentions.
package ingest

import (
	"context"
	"strings"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/sentiment"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/xapi"
)

type Searcher interface {
	Search(ctx context.Context, query, sinceID string, maxReads int) ([]xapi.Post, string, error)
}

type Ingestor struct {
	Store    store.Store
	X        Searcher
	Scorer   sentiment.Scorer
	Assets   []string
	MaxReads int
}

// SeedInfluencers makes sure every configured handle exists (IDs are lower-cased handles).
func (in *Ingestor) SeedInfluencers(ctx context.Context, handles []string) error {
	for _, h := range handles {
		h = strings.TrimPrefix(strings.TrimSpace(h), "@")
		if h == "" {
			continue
		}
		if err := in.Store.UpsertInfluencer(ctx, &store.Influencer{ID: strings.ToLower(h), Handle: h, Active: true, Weight: 0.1}); err != nil {
			return err
		}
	}
	return nil
}

// Run fetches new posts for all active influencers. Returns posts stored and mentions found.
func (in *Ingestor) Run(ctx context.Context) (int, int, error) {
	infl, err := in.Store.ListInfluencers(ctx)
	if err != nil {
		return 0, 0, err
	}
	var handles []string
	for _, i := range infl {
		if i.Active {
			handles = append(handles, i.Handle)
		}
	}
	tracked := map[string]bool{}
	for _, a := range in.Assets {
		tracked[a] = true
	}
	queries := xapi.BuildInfluencerQuery(handles)
	if len(queries) == 0 {
		return 0, 0, nil
	}
	budget := max(10, in.MaxReads/len(queries))
	var nPosts, nMentions int
	for _, q := range queries {
		cursorKey := "x:since:" + shortHash(q)
		since, _ := in.Store.GetCursor(ctx, cursorKey)
		posts, newest, err := in.X.Search(ctx, q, since, budget)
		if err != nil && len(posts) == 0 {
			return nPosts, nMentions, err
		}
		var sp []store.Post
		var sm []store.Mention
		for _, p := range posts {
			author := strings.ToLower(p.AuthorHandle)
			if author == "" {
				continue
			}
			_ = in.Store.UpsertInfluencer(ctx, &store.Influencer{ID: author, Handle: p.AuthorHandle, Followers: p.AuthorFollower, Active: true, Weight: 0.1})
			sp = append(sp, store.Post{ID: p.ID, AuthorID: author, Text: p.Text, CreatedAt: p.CreatedAt, Likes: p.Likes, Reposts: p.Reposts, Replies: p.Replies})
			for _, m := range sentiment.Analyse(in.Scorer, p.Text, tracked) {
				sm = append(sm, store.Mention{PostID: p.ID, AuthorID: author, Asset: m.Asset, Score: m.Score,
					Engagement: p.Likes + 2*p.Reposts + p.Replies, CreatedAt: p.CreatedAt})
			}
		}
		if err := in.Store.SavePosts(ctx, sp, sm); err != nil {
			return nPosts, nMentions, err
		}
		if newest != "" {
			_ = in.Store.SetCursor(ctx, cursorKey, newest)
		}
		nPosts += len(sp)
		nMentions += len(sm)
	}
	return nPosts, nMentions, nil
}

func shortHash(s string) string {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	const hex = "0123456789abcdef"
	b := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		b[i] = hex[h&0xf]
		h >>= 4
	}
	return string(b)
}
