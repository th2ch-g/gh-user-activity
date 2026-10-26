package github

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

type object struct {
	ID      int64  `json:"id"`
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Name    string `json:"name"`
	TagName string `json:"tag_name"`
	Merged  bool   `json:"merged"`
}

type event struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Public    bool      `json:"public"`
	Actor     User      `json:"actor"`
	Repo      struct {
		Name string `json:"name"`
	} `json:"repo"`
	Payload struct {
		Action      string `json:"action"`
		Ref         string `json:"ref"`
		RefType     string `json:"ref_type"`
		Head        string `json:"head"`
		Before      string `json:"before"`
		Number      int    `json:"number"`
		Issue       object `json:"issue"`
		PullRequest object `json:"pull_request"`
		Comment     object `json:"comment"`
		Review      object `json:"review"`
		Release     object `json:"release"`
		Discussion  object `json:"discussion"`
		Forkee      struct {
			FullName string `json:"full_name"`
			HTMLURL  string `json:"html_url"`
		} `json:"forkee"`
	} `json:"payload"`
}

func (c *Client) events(ctx context.Context, user User) ([]activity.Entry, bool, error) {
	items, capped, err := list[event](ctx, c, "users/"+url.PathEscape(user.Login)+"/events/public?per_page=100", "", 300)
	if err != nil {
		return nil, false, err
	}
	entries := make([]activity.Entry, 0, len(items))
	for _, item := range items {
		if !item.Public || item.Actor.ID != user.ID {
			continue
		}
		if item.ID == "" || item.CreatedAt.IsZero() || item.Repo.Name == "" {
			return nil, false, fmt.Errorf("GitHub returned an event without an ID, timestamp, or repository")
		}
		entries = append(entries, normalizeEvent(item))
	}
	return entries, capped, nil
}

func normalizeEvent(e event) activity.Entry {
	p := e.Payload
	kind := activity.EventKind(e.Type)
	a := activity.Entry{
		ID: "event:" + e.ID, EventID: e.ID, Type: kind, Action: p.Action,
		Timestamp: e.CreatedAt.UTC(), TimeSource: "event.created_at",
		Repository: e.Repo.Name, Actor: e.Actor.Login,
		URL: "https://github.com/" + e.Repo.Name, Sources: []string{"events"},
	}
	switch kind {
	case "push":
		a.Action, a.Ref, a.SHA = "pushed", p.Ref, p.Head
		if p.Head != "" && p.Before != "" && strings.Trim(p.Before, "0") != "" {
			a.URL += "/compare/" + p.Before + "..." + p.Head
		} else if p.Head != "" {
			a.URL += "/commit/" + p.Head
		}
	case "issue", "pull_request":
		obj := p.Issue
		if kind == "pull_request" {
			obj = p.PullRequest
			if obj.Number == 0 {
				obj.Number = p.Number
			}
			if a.Action == "closed" && obj.Merged {
				a.Action = "merged"
			}
		}
		a.Title = obj.Title
		if obj.HTMLURL != "" {
			a.URL = obj.HTMLURL
		} else if obj.Number > 0 {
			segment := "/issues/"
			if kind == "pull_request" {
				segment = "/pull/"
			}
			a.URL += segment + strconv.Itoa(obj.Number)
		}
		if a.Action == "opened" && obj.Number > 0 {
			a.ID = activity.ObjectID(kind, a.Repository, obj.Number, a.Action)
		}
	case "issue_comment", "review_comment", "commit_comment", "review":
		obj := p.Comment
		if kind == "review" {
			obj = p.Review
			if a.Action == "created" {
				a.Action = "submitted"
			}
		}
		if obj.HTMLURL != "" {
			a.URL = obj.HTMLURL
			if a.Action == "created" || a.Action == "submitted" {
				a.ID = kind + ":" + obj.HTMLURL + ":" + a.Action
			}
		}
		a.Title = p.Issue.Title
		if a.Title == "" {
			a.Title = p.PullRequest.Title
		}
	case "star":
		a.Action = "starred"
		a.ID = starID(a.Repository, a.Timestamp)
	case "fork":
		a.Action = "forked"
		a.Title = p.Forkee.FullName
		if p.Forkee.HTMLURL != "" {
			a.URL = p.Forkee.HTMLURL
		}
	case "create", "delete":
		a.Action = "created"
		if kind == "delete" {
			a.Action = "deleted"
		}
		a.Ref, a.Title = p.Ref, p.RefType
	case "release":
		a.Title = p.Release.Name
		if a.Title == "" {
			a.Title = p.Release.TagName
		}
		if p.Release.HTMLURL != "" {
			a.URL = p.Release.HTMLURL
		}
	case "discussion":
		a.Title = p.Discussion.Title
		if p.Discussion.HTMLURL != "" {
			a.URL = p.Discussion.HTMLURL
		}
	case "public":
		a.Action = "made_public"
	}
	return a
}

func starID(repository string, timestamp time.Time) string {
	return "star:" + strings.ToLower(repository) + ":" + timestamp.UTC().Format(time.RFC3339Nano)
}
