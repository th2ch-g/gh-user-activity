package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

type node struct {
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	URL        string    `json:"url"`
	CreatedAt  time.Time `json:"createdAt"`
	Author     *User     `json:"author"`
	Repository *struct {
		NameWithOwner string `json:"nameWithOwner"`
		IsPrivate     bool   `json:"isPrivate"`
	} `json:"repository"`
}

func (c *Client) objects(ctx context.Context, user User, field, kind string, filters activity.Filters) ([]activity.Entry, error) {
	selection := "number title"
	order := ", orderBy: {field: CREATED_AT, direction: DESC}"
	action, timeSource := "opened", "issue.createdAt"
	if kind == "pull_request" {
		timeSource = "pullRequest.createdAt"
	}
	if kind == "issue_comment" {
		selection, order, action, timeSource = "", "", "created", "comment.createdAt"
	}
	query := fmt.Sprintf(`query($login: String!, $cursor: String) {
  user(login: $login) {
    %s(first: 100, after: $cursor%s) {
      nodes { %s url createdAt author { login } repository { nameWithOwner isPrivate } }
      pageInfo { hasNextPage endCursor }
    }
  }
}`, field, order, selection)
	var cursor *string
	seen := map[string]bool{}
	var entries []activity.Entry
	for {
		var response struct {
			Data struct {
				User map[string]json.RawMessage `json:"user"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		body := map[string]any{"query": query, "variables": map[string]any{"login": user.Login, "cursor": cursor}}
		if _, err := c.request(ctx, http.MethodPost, "graphql", "", body, &response); err != nil {
			return nil, err
		}
		if len(response.Errors) > 0 {
			return nil, fmt.Errorf("GraphQL %s: %s", field, response.Errors[0].Message)
		}
		if response.Data.User == nil || response.Data.User[field] == nil {
			return nil, fmt.Errorf("GraphQL returned no user or %s connection", field)
		}
		var connection struct {
			Nodes    []node `json:"nodes"`
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
		}
		if err := json.Unmarshal(response.Data.User[field], &connection); err != nil {
			return nil, err
		}
		for _, item := range connection.Nodes {
			if item.Repository == nil || item.Repository.IsPrivate || item.Author == nil || !strings.EqualFold(item.Author.Login, user.Login) {
				continue
			}
			if item.URL == "" || item.CreatedAt.IsZero() || item.Repository.NameWithOwner == "" {
				return nil, fmt.Errorf("GraphQL returned a %s without a URL, date, or repository", kind)
			}
			id := activity.ObjectID(kind, item.Repository.NameWithOwner, item.Number, action)
			if kind == "issue_comment" {
				id = "issue_comment:" + item.URL + ":created"
			} else if item.Number <= 0 {
				return nil, fmt.Errorf("GraphQL returned a %s without a number", kind)
			}
			entries = append(entries, activity.Entry{
				ID: id, Type: kind, Action: action, Timestamp: item.CreatedAt.UTC(),
				TimeSource: timeSource, Repository: item.Repository.NameWithOwner,
				Actor: user.Login, URL: item.URL, Title: item.Title,
				Sources: []string{"graphql." + field},
			})
		}
		if !connection.PageInfo.HasNextPage {
			break
		}
		// Only these two connections are ordered by creation time.
		if kind != "issue_comment" && filters.Since != nil && len(connection.Nodes) > 0 {
			last := connection.Nodes[len(connection.Nodes)-1]
			if !last.CreatedAt.IsZero() && last.CreatedAt.Before(*filters.Since) {
				break
			}
		}
		next := connection.PageInfo.EndCursor
		if next == "" || seen[next] {
			return nil, fmt.Errorf("GraphQL %s returned an empty or repeated pagination cursor", field)
		}
		seen[next] = true
		cursor = &next
	}
	return entries, nil
}

type starred struct {
	StarredAt time.Time `json:"starred_at"`
	Repo      struct {
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
		Private  bool   `json:"private"`
	} `json:"repo"`
}

func (c *Client) stars(ctx context.Context, user User) ([]activity.Entry, error) {
	items, _, err := list[starred](ctx, c, "users/"+url.PathEscape(user.Login)+"/starred?per_page=100&sort=created&direction=desc", "application/vnd.github.star+json", 0)
	if err != nil {
		return nil, err
	}
	entries := make([]activity.Entry, 0, len(items))
	for _, item := range items {
		if item.Repo.Private {
			continue
		}
		if item.StarredAt.IsZero() || item.Repo.FullName == "" {
			return nil, fmt.Errorf("GitHub returned a star without a timestamp or repository")
		}
		entries = append(entries, activity.Entry{
			ID: starID(item.Repo.FullName, item.StarredAt), Type: "star", Action: "starred",
			Timestamp: item.StarredAt.UTC(), TimeSource: "star.starred_at",
			Repository: item.Repo.FullName, Actor: user.Login, URL: item.Repo.HTMLURL,
			Sources: []string{"rest.starred"},
		})
	}
	return entries, nil
}
