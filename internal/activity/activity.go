package activity

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

var Types = []string{
	"commit", "commit_comment", "create", "delete", "discussion", "fork",
	"issue", "issue_comment", "member", "public", "pull_request", "push",
	"release", "review", "review_comment", "star", "wiki",
}

var eventKinds = map[string]string{
	"PushEvent": "push", "IssuesEvent": "issue", "PullRequestEvent": "pull_request",
	"IssueCommentEvent": "issue_comment", "PullRequestReviewEvent": "review",
	"PullRequestReviewCommentEvent": "review_comment", "CommitCommentEvent": "commit_comment",
	"WatchEvent": "star", "ForkEvent": "fork", "CreateEvent": "create",
	"DeleteEvent": "delete", "ReleaseEvent": "release", "PublicEvent": "public",
	"MemberEvent": "member", "GollumEvent": "wiki", "DiscussionEvent": "discussion",
}

func EventKind(name string) string {
	if kind, ok := eventKinds[name]; ok {
		return kind
	}
	return name
}

type Entry struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Action     string    `json:"action,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	TimeSource string    `json:"timeSource"`
	Repository string    `json:"repository"`
	Actor      string    `json:"actor"`
	URL        string    `json:"url,omitempty"`
	Title      string    `json:"title,omitempty"`
	Ref        string    `json:"ref,omitempty"`
	SHA        string    `json:"sha,omitempty"`
	EventID    string    `json:"eventId,omitempty"`
	Sources    []string  `json:"sources"`
}

type Filters struct {
	Since      *time.Time `json:"since,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	Types      []string   `json:"types,omitempty"`
	Repository string     `json:"repository,omitempty"`
	Limit      int        `json:"limit,omitempty"`
}

type Source struct {
	Name         string     `json:"name"`
	Fetched      int        `json:"fetched"`
	Oldest       *time.Time `json:"oldest,omitempty"`
	Newest       *time.Time `json:"newest,omitempty"`
	LimitReached bool       `json:"limitReached"`
}

type Result struct {
	User       string   `json:"user"`
	ID         int64    `json:"id"`
	Mode       string   `json:"mode"`
	Activities []Entry  `json:"activities"`
	Sources    []Source `json:"sources"`
	Filters    Filters  `json:"filters"`
	Matched    int      `json:"matched"`
	Truncated  bool     `json:"truncated"`
	Warnings   []string `json:"warnings"`
	Complete   bool     `json:"complete"`
}

func (r *Result) AddSource(name string, entries []Entry, limitReached bool) {
	source := Source{Name: name, Fetched: len(entries), LimitReached: limitReached}
	for _, entry := range entries {
		t := entry.Timestamp.UTC()
		if source.Oldest == nil || t.Before(*source.Oldest) {
			source.Oldest = &t
		}
		if source.Newest == nil || t.After(*source.Newest) {
			source.Newest = &t
		}
	}
	r.Sources = append(r.Sources, source)
	r.Activities = append(r.Activities, entries...)
}

func (f Filters) Wants(kind string) bool {
	return len(f.Types) == 0 || slices.Contains(f.Types, kind)
}

func (f Filters) Matches(e Entry) bool {
	return (f.Since == nil || !e.Timestamp.Before(*f.Since)) &&
		(f.Until == nil || !e.Timestamp.After(*f.Until)) &&
		f.Wants(e.Type) &&
		(f.Repository == "" || strings.EqualFold(f.Repository, e.Repository))
}

func (r *Result) Finalize() {
	positions := make(map[string]int)
	merged := make([]Entry, 0, len(r.Activities))
	for _, entry := range r.Activities {
		entry.Timestamp = entry.Timestamp.UTC()
		if i, ok := positions[entry.ID]; ok {
			existing := &merged[i]
			sources := append(slices.Clone(existing.Sources), entry.Sources...)
			// Object timestamps describe creation more precisely than feed delivery.
			if existing.TimeSource == "event.created_at" && entry.TimeSource != "event.created_at" {
				eventID := existing.EventID
				*existing = entry
				existing.EventID = eventID
			}
			slices.Sort(sources)
			existing.Sources = slices.Compact(sources)
			continue
		}
		positions[entry.ID] = len(merged)
		merged = append(merged, entry)
	}
	r.Activities = make([]Entry, 0, len(merged))
	for _, entry := range merged {
		if r.Filters.Matches(entry) {
			r.Activities = append(r.Activities, entry)
		}
	}
	slices.SortFunc(r.Activities, func(a, b Entry) int {
		if c := b.Timestamp.Compare(a.Timestamp); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	r.Matched = len(r.Activities)
	if r.Filters.Limit > 0 && len(r.Activities) > r.Filters.Limit {
		r.Activities = r.Activities[:r.Filters.Limit]
		r.Truncated = true
	}
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	r.Complete = false
}

func ObjectID(kind, repository string, number int, action string) string {
	return kind + ":" + strings.ToLower(repository) + "#" + strconv.Itoa(number) + ":" + action
}
