package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
)

type Client struct {
	http    *http.Client
	baseURL string
}

type User struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
	Type  string `json:"type"`
}

func New() (*Client, error) {
	httpClient, err := api.NewHTTPClient(api.ClientOptions{
		Host:    "github.com",
		Headers: map[string]string{"X-GitHub-Api-Version": "2026-03-10"},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize GitHub client (run gh auth login): %w", err)
	}
	return &Client{http: httpClient, baseURL: "https://api.github.com/"}, nil
}

func (c *Client) request(ctx context.Context, method, path, accept string, body any, out any) (http.Header, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := api.HandleHTTPError(resp)
		detail := ""
		if remaining := resp.Header.Get("X-RateLimit-Remaining"); remaining == "0" {
			detail = "; API quota exhausted, reset Unix time=" + resp.Header.Get("X-RateLimit-Reset")
		}
		if retry := resp.Header.Get("Retry-After"); retry != "" {
			detail += "; Retry-After=" + retry
		}
		return nil, fmt.Errorf("%s %s: %w%s", method, path, err, detail)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return resp.Header, nil
}

func (c *Client) user(ctx context.Context, login string) (User, error) {
	var user User
	_, err := c.request(ctx, http.MethodGet, "users/"+url.PathEscape(login), "", nil, &user)
	if err != nil {
		return user, err
	}
	if user.Login == "" || user.ID == 0 {
		return user, fmt.Errorf("GitHub returned an invalid user")
	}
	if user.Type == "Organization" {
		return user, fmt.Errorf("%s is an organization; expected a user account", login)
	}
	return user, nil
}

var linkPattern = regexp.MustCompile(`<([^>]+)>;\s*rel="([^"]+)"`)

func (c *Client) nextPage(link string) (string, error) {
	base, _ := url.Parse(c.baseURL)
	for _, match := range linkPattern.FindAllStringSubmatch(link, -1) {
		if !slices.Contains(strings.Fields(match[2]), "next") {
			continue
		}
		u, err := url.Parse(match[1])
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "" {
			return "", fmt.Errorf("invalid GitHub pagination URL")
		}
		return strings.TrimPrefix(u.EscapedPath(), "/") + "?" + u.RawQuery, nil
	}
	return "", nil
}

func list[T any](ctx context.Context, c *Client, path, accept string, maximum int) ([]T, bool, error) {
	var all []T
	seen := map[string]bool{}
	for path != "" {
		if seen[path] {
			return nil, false, fmt.Errorf("GitHub pagination repeated a page")
		}
		seen[path] = true
		var page []T
		headers, err := c.request(ctx, http.MethodGet, path, accept, nil, &page)
		if err != nil {
			return nil, false, err
		}
		all = append(all, page...)
		if maximum > 0 && len(all) >= maximum {
			return all[:maximum], true, nil
		}
		path, err = c.nextPage(headers.Get("Link"))
		if err != nil {
			return nil, false, err
		}
	}
	return all, false, nil
}
