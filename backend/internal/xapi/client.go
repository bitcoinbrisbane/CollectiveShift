// Package xapi reads posts from the X API v2 recent-search endpoint.
//
// X bills per post read (pay-per-use since Feb 2026), so the worker queries a curated
// influencer list rather than the firehose, and caps reads per run.
package xapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	BaseURL     string
	BearerToken string
	HTTP        *http.Client
}

func New(bearer string) *Client {
	return &Client{BaseURL: "https://api.x.com/2", BearerToken: bearer, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type Post struct {
	ID             string
	AuthorID       string
	AuthorHandle   string
	AuthorFollower int
	Text           string
	CreatedAt      time.Time
	Likes, Reposts int
	Replies        int
}

type searchResponse struct {
	Data []struct {
		ID            string    `json:"id"`
		Text          string    `json:"text"`
		AuthorID      string    `json:"author_id"`
		CreatedAt     time.Time `json:"created_at"`
		PublicMetrics struct {
			Likes   int `json:"like_count"`
			Reposts int `json:"retweet_count"`
			Replies int `json:"reply_count"`
		} `json:"public_metrics"`
	} `json:"data"`
	Includes struct {
		Users []struct {
			ID            string `json:"id"`
			Username      string `json:"username"`
			PublicMetrics struct {
				Followers int `json:"followers_count"`
			} `json:"public_metrics"`
		} `json:"users"`
	} `json:"includes"`
	Meta struct {
		NextToken string `json:"next_token"`
		NewestID  string `json:"newest_id"`
	} `json:"meta"`
}

// BuildInfluencerQuery builds "(from:a OR from:b ...) -is:retweet" queries, each within X's
// 512-char query limit.
func BuildInfluencerQuery(handles []string) []string {
	const suffix = ") -is:retweet lang:en"
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, "("+strings.Join(cur, " OR ")+suffix)
			cur = nil
		}
	}
	for _, h := range handles {
		term := "from:" + strings.TrimPrefix(h, "@")
		if len("("+strings.Join(append(cur, term), " OR ")+suffix) > 512 {
			flush()
		}
		cur = append(cur, term)
	}
	flush()
	return out
}

// Search returns posts newer than sinceID, reading at most maxReads posts.
func (c *Client) Search(ctx context.Context, query, sinceID string, maxReads int) ([]Post, string, error) {
	var posts []Post
	newest := sinceID
	next := ""
	for len(posts) < maxReads {
		page := min(100, max(10, maxReads-len(posts)))
		q := url.Values{
			"query":        {query},
			"max_results":  {strconv.Itoa(page)},
			"tweet.fields": {"created_at,public_metrics,author_id"},
			"expansions":   {"author_id"},
			"user.fields":  {"username,public_metrics"},
		}
		if sinceID != "" {
			q.Set("since_id", sinceID)
		}
		if next != "" {
			q.Set("next_token", next)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/tweets/search/recent?"+q.Encode(), nil)
		if err != nil {
			return nil, newest, err
		}
		req.Header.Set("Authorization", "Bearer "+c.BearerToken)
		res, err := c.HTTP.Do(req)
		if err != nil {
			return nil, newest, err
		}
		var sr searchResponse
		err = json.NewDecoder(res.Body).Decode(&sr)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return posts, newest, fmt.Errorf("x api: status %d", res.StatusCode)
		}
		if err != nil {
			return posts, newest, err
		}
		users := map[string]struct {
			handle    string
			followers int
		}{}
		for _, u := range sr.Includes.Users {
			users[u.ID] = struct {
				handle    string
				followers int
			}{u.Username, u.PublicMetrics.Followers}
		}
		for _, d := range sr.Data {
			u := users[d.AuthorID]
			posts = append(posts, Post{
				ID: d.ID, AuthorID: d.AuthorID, AuthorHandle: u.handle, AuthorFollower: u.followers,
				Text: d.Text, CreatedAt: d.CreatedAt,
				Likes: d.PublicMetrics.Likes, Reposts: d.PublicMetrics.Reposts, Replies: d.PublicMetrics.Replies,
			})
		}
		if newest == sinceID && sr.Meta.NewestID != "" {
			newest = sr.Meta.NewestID
		}
		if sr.Meta.NextToken == "" {
			break
		}
		next = sr.Meta.NextToken
	}
	return posts, newest, nil
}
