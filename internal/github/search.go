package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

type searchResponse[T any] struct {
	Total      int  `json:"total_count"`
	Incomplete bool `json:"incomplete_results"`
	Items      []T  `json:"items"`
}

func search[T any](ctx context.Context, c *Client, endpoint, query, sort string) ([]T, bool, []string, error) {
	values := url.Values{"q": {query}, "per_page": {"100"}, "sort": {sort}, "order": {"desc"}}
	path := "search/" + endpoint + "?" + values.Encode()
	var all []T
	limited, incomplete := false, false
	seen := map[string]bool{}
	for path != "" {
		if seen[path] {
			return nil, false, nil, fmt.Errorf("GitHub search repeated a page")
		}
		seen[path] = true
		var page searchResponse[T]
		headers, err := c.request(ctx, http.MethodGet, path, "", nil, &page)
		if err != nil {
			return nil, false, nil, err
		}
		limited = limited || page.Total > 1000
		incomplete = incomplete || page.Incomplete
		all = append(all, page.Items...)
		if len(all) >= 1000 {
			all = all[:1000]
			break
		}
		path, err = c.nextPage(headers.Get("Link"))
		if err != nil {
			return nil, false, nil, err
		}
	}
	var warnings []string
	if limited {
		warnings = append(warnings, fmt.Sprintf("search/%s has more than 1000 matches; only the first 1000 are available. Narrow --repo%s.", endpoint, searchHint(endpoint)))
	}
	if incomplete {
		warnings = append(warnings, "search/"+endpoint+" reported incomplete_results=true; some records may be missing.")
	}
	return all, limited, warnings, nil
}

func searchHint(endpoint string) string {
	if endpoint == "commits" {
		return " or --since/--until"
	}
	return " (date filters apply to review submission time, not PR discovery)"
}

type commit struct {
	SHA        string `json:"sha"`
	HTMLURL    string `json:"html_url"`
	Author     *User  `json:"author"`
	Repository struct {
		FullName string `json:"full_name"`
		Private  bool   `json:"private"`
	} `json:"repository"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}

func (c *Client) commits(ctx context.Context, user User, filters activity.Filters) ([]activity.Entry, bool, []string, error) {
	query := "author:" + user.Login + " is:public"
	if filters.Repository != "" {
		query += " repo:" + filters.Repository
	}
	if filters.Since != nil {
		query += " author-date:>=" + filters.Since.UTC().Format(time.RFC3339)
	}
	if filters.Until != nil {
		query += " author-date:<=" + filters.Until.UTC().Format(time.RFC3339)
	}
	items, capped, warnings, err := search[commit](ctx, c, "commits", query, "author-date")
	if err != nil {
		return nil, false, nil, err
	}
	entries := make([]activity.Entry, 0, len(items))
	for _, item := range items {
		if item.Repository.Private || item.Author == nil || item.Author.ID != user.ID {
			continue
		}
		if item.SHA == "" || item.Repository.FullName == "" || item.Commit.Author.Date.IsZero() {
			return nil, false, nil, fmt.Errorf("GitHub returned a commit without a SHA, repository, or author date")
		}
		title, _, _ := strings.Cut(item.Commit.Message, "\n")
		entries = append(entries, activity.Entry{
			ID:   "commit:" + strings.ToLower(item.Repository.FullName) + ":" + item.SHA,
			Type: "commit", Action: "authored", Timestamp: item.Commit.Author.Date.UTC(),
			TimeSource: "commit.author.date", Repository: item.Repository.FullName,
			Actor: user.Login, URL: item.HTMLURL, Title: title, SHA: item.SHA,
			Sources: []string{"search.commits"},
		})
	}
	return entries, capped, warnings, nil
}

type pullRequestMatch struct {
	Number        int    `json:"number"`
	Title         string `json:"title"`
	RepositoryURL string `json:"repository_url"`
	PullRequest   *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
}

type review struct {
	HTMLURL     string    `json:"html_url"`
	User        *User     `json:"user"`
	SubmittedAt time.Time `json:"submitted_at"`
	State       string    `json:"state"`
}

func (c *Client) reviews(ctx context.Context, user User, filters activity.Filters) ([]activity.Entry, bool, []string, error) {
	query := "is:pr is:public reviewed-by:" + user.Login
	if filters.Repository != "" {
		query += " repo:" + filters.Repository
	}
	prs, capped, warnings, err := search[pullRequestMatch](ctx, c, "issues", query, "updated")
	if err != nil {
		return nil, false, nil, err
	}
	var entries []activity.Entry
	seen := map[string]bool{}
	for _, pr := range prs {
		if pr.PullRequest == nil || pr.Number <= 0 {
			return nil, false, nil, fmt.Errorf("GitHub review search returned a non-PR record")
		}
		u, err := url.Parse(pr.RepositoryURL)
		base, _ := url.Parse(c.baseURL)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || !strings.HasPrefix(u.Path, "/repos/") {
			return nil, false, nil, fmt.Errorf("GitHub returned an invalid repository URL")
		}
		repo := strings.TrimPrefix(u.Path, "/repos/")
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, false, nil, fmt.Errorf("GitHub returned an invalid repository name")
		}
		path := "repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]) + "/pulls/" + strconv.Itoa(pr.Number) + "/reviews?per_page=100"
		if seen[path] {
			continue
		}
		seen[path] = true
		items, _, err := list[review](ctx, c, path, "", 0)
		if err != nil {
			return nil, false, nil, err
		}
		for _, item := range items {
			if item.User == nil || item.User.ID != user.ID || item.State == "PENDING" || item.SubmittedAt.IsZero() {
				continue
			}
			if item.HTMLURL == "" {
				return nil, false, nil, fmt.Errorf("GitHub returned a submitted review without a URL")
			}
			entries = append(entries, activity.Entry{
				ID: "review:" + item.HTMLURL + ":submitted", Type: "review", Action: "submitted",
				Timestamp: item.SubmittedAt.UTC(), TimeSource: "review.submitted_at",
				Repository: repo, Actor: user.Login, URL: item.HTMLURL, Title: pr.Title,
				Sources: []string{"rest.reviews"},
			})
		}
	}
	return entries, capped, warnings, nil
}
