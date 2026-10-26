package activity

import (
	"slices"
	"testing"
	"time"
)

func TestFinalizeMergesBeforeFilteringAndLimiting(t *testing.T) {
	created := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	delivered := created.Add(time.Second)
	r := Result{
		Complete: true,
		Filters:  Filters{Until: &created, Repository: "OWNER/REPO", Limit: 1},
		Activities: []Entry{
			{ID: "pr:1", Type: "pull_request", Timestamp: delivered, Repository: "owner/repo", TimeSource: "event.created_at", EventID: "123", Sources: []string{"events"}},
			{ID: "pr:1", Type: "pull_request", Timestamp: created, Repository: "owner/repo", TimeSource: "pullRequest.createdAt", Sources: []string{"graphql.pullRequests"}},
			{ID: "older", Type: "commit", Timestamp: created.Add(-time.Hour), Repository: "owner/repo", Sources: []string{"search.commits"}},
			{ID: "other-repo", Timestamp: created, Repository: "owner/other", Sources: []string{"events"}},
		},
	}
	r.Finalize()
	if r.Complete || !r.Truncated || r.Matched != 2 || len(r.Activities) != 1 {
		t.Fatalf("unexpected result: %+v", r)
	}
	a := r.Activities[0]
	if a.ID != "pr:1" || a.EventID != "123" || !a.Timestamp.Equal(created) || a.TimeSource != "pullRequest.createdAt" {
		t.Fatalf("lost timestamp or event provenance: %+v", a)
	}
	if !slices.Equal(a.Sources, []string{"events", "graphql.pullRequests"}) {
		t.Fatalf("sources: %v", a.Sources)
	}
}

func TestFinalizeKeepsPushAndCommitSeparateAndSortsTies(t *testing.T) {
	now := time.Now()
	r := Result{Activities: []Entry{
		{ID: "push:1", Type: "push", Timestamp: now},
		{ID: "commit:1", Type: "commit", Timestamp: now},
		{ID: "push:1", Type: "push", Timestamp: now},
	}}
	r.Finalize()
	if len(r.Activities) != 2 || r.Activities[0].Type != "commit" || r.Activities[1].Type != "push" {
		t.Fatalf("unexpected activities: %+v", r.Activities)
	}
}

func TestEmptyAndInclusiveFilters(t *testing.T) {
	boundary := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := Filters{Since: &boundary, Until: &boundary, Types: []string{"star"}}
	if !f.Matches(Entry{Type: "star", Timestamp: boundary}) || f.Matches(Entry{Type: "push", Timestamp: boundary}) || f.Matches(Entry{Type: "star", Timestamp: boundary.Add(time.Nanosecond)}) {
		t.Fatal("incorrect inclusive filter")
	}
	r := Result{}
	r.Finalize()
	if r.Activities == nil || r.Warnings == nil || r.Complete {
		t.Fatalf("empty arrays or coverage incorrect: %+v", r)
	}
}
