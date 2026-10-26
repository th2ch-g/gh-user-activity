package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

func fixtureClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Client{http: server.Client(), baseURL: server.URL + "/"}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Error(err)
	}
}

func TestCollectDeepPaginationPublicScopeAndMerge(t *testing.T) {
	var client *Client
	commentPages := 0
	client = fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/alice":
			io.WriteString(w, `{"login":"Alice","id":7,"type":"User"}`)
		case "/users/Alice/events/public":
			pr := `{"id":"e1","type":"PullRequestEvent","created_at":"2026-01-02T00:00:01Z","public":true,"actor":{"id":7,"login":"Alice"},"repo":{"name":"acme/tool"},"payload":{"action":"opened","number":1,"pull_request":{"number":1,"title":"Fix","html_url":"https://github.com/acme/tool/pull/1"}}}`
			if r.URL.Query().Get("page") == "2" {
				io.WriteString(w, "["+pr+"]")
				return
			}
			w.Header().Set("Link", "<"+client.baseURL+`users/Alice/events/public?page=2>; rel="next"`)
			io.WriteString(w, "["+pr+`,{"id":"private","type":"PushEvent","created_at":"2026-01-02T00:00:00Z","public":false,"actor":{"id":7},"repo":{"name":"acme/secret"}},{"id":"other","type":"PushEvent","created_at":"2026-01-02T00:00:00Z","public":true,"actor":{"id":9},"repo":{"name":"acme/tool"}}]`)
		case "/search/commits":
			if !strings.Contains(r.URL.Query().Get("q"), "is:public") {
				t.Error("commit search did not constrain visibility")
			}
			io.WriteString(w, `{"total_count":1,"incomplete_results":false,"items":[{"sha":"abc","html_url":"https://github.com/acme/tool/commit/abc","author":{"id":7},"repository":{"full_name":"acme/tool","private":false},"commit":{"author":{"date":"2026-01-01T00:00:00Z"},"message":"Fix\n\nMore details"}}]}`)
		case "/search/issues":
			if !strings.Contains(r.URL.Query().Get("q"), "reviewed-by:Alice") {
				t.Error("incorrect review discovery")
			}
			writeJSON(t, w, map[string]any{"total_count": 1, "items": []any{map[string]any{"number": 1, "title": "Fix", "repository_url": client.baseURL + "repos/acme/tool", "pull_request": map[string]any{"url": client.baseURL + "repos/acme/tool/pulls/1"}}}})
		case "/repos/acme/tool/pulls/1/reviews":
			io.WriteString(w, `[{"html_url":"https://github.com/acme/tool/pull/1#pullrequestreview-1","user":{"id":7},"submitted_at":"2026-01-03T00:00:00Z","state":"APPROVED"},{"html_url":"https://github.com/acme/tool/pull/1#pullrequestreview-2","user":{"id":7},"submitted_at":"2026-01-04T00:00:00Z","state":"DISMISSED"},{"user":{"id":7},"state":"PENDING"},{"user":{"id":9},"submitted_at":"2026-01-03T00:00:00Z","state":"COMMENTED"}]`)
		case "/graphql":
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if r.Method != http.MethodPost || body.Variables["login"] != "Alice" {
				t.Error("incorrect GraphQL request")
			}
			field := "issues"
			number, targetURL := 8, "https://github.com/acme/tool/issues/8"
			pageInfo := map[string]any{"hasNextPage": false, "endCursor": nil}
			if strings.Contains(body.Query, "pullRequests(") {
				field, number, targetURL = "pullRequests", 1, "https://github.com/acme/tool/pull/1"
			}
			if strings.Contains(body.Query, "issueComments(") {
				commentPages++
				field, targetURL = "issueComments", "https://github.com/acme/tool/issues/8#issuecomment-1"
				if body.Variables["cursor"] == nil {
					pageInfo = map[string]any{"hasNextPage": true, "endCursor": "more"}
				} else {
					if body.Variables["cursor"] != "more" {
						t.Error("pagination cursor not forwarded")
					}
					writeJSON(t, w, map[string]any{"data": map[string]any{"user": map[string]any{field: map[string]any{"nodes": []any{}, "pageInfo": pageInfo}}}})
					return
				}
			}
			nodes := []any{
				map[string]any{"number": number, "title": "Fix", "url": targetURL, "createdAt": "2026-01-02T00:00:00Z", "author": map[string]any{"login": "Alice"}, "repository": map[string]any{"nameWithOwner": "acme/tool", "isPrivate": false}},
				map[string]any{"number": 99, "url": "private", "createdAt": "2026-01-01T00:00:00Z", "author": map[string]any{"login": "Alice"}, "repository": map[string]any{"nameWithOwner": "acme/secret", "isPrivate": true}},
				map[string]any{"number": 100, "url": "other", "createdAt": "2026-01-01T00:00:00Z", "author": map[string]any{"login": "Other"}, "repository": map[string]any{"nameWithOwner": "acme/tool", "isPrivate": false}},
			}
			writeJSON(t, w, map[string]any{"data": map[string]any{"user": map[string]any{field: map[string]any{"nodes": nodes, "pageInfo": pageInfo}}}})
		case "/users/Alice/starred":
			if r.Header.Get("Accept") != "application/vnd.github.star+json" {
				t.Error("missing star timestamp media type")
			}
			io.WriteString(w, `[{"starred_at":"2026-01-05T00:00:00Z","repo":{"full_name":"acme/tool","private":false,"html_url":"https://github.com/acme/tool"}},{"starred_at":"2026-01-05T00:00:00Z","repo":{"full_name":"acme/secret","private":true}}]`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	})
	result, err := client.Collect(context.Background(), "alice", true, activity.Filters{}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if result.Complete || result.Truncated || result.User != "Alice" || len(result.Sources) != 7 || len(result.Activities) != 7 || commentPages != 2 {
		t.Fatalf("unexpected report: %+v; comment pages=%d", result, commentPages)
	}
	for _, a := range result.Activities {
		if a.Repository != "acme/tool" || a.Actor != "Alice" {
			t.Fatalf("private or other-actor record: %+v", a)
		}
		if a.Type == "pull_request" && (a.Timestamp.Second() != 0 || a.EventID != "e1" || !slices.Equal(a.Sources, []string{"events", "graphql.pullRequests"})) {
			t.Fatalf("duplicate merge failed: %+v", a)
		}
	}
}

func TestSearchStopsAtCeilingAndReportsIncompleteResults(t *testing.T) {
	requests := 0
	var client *Client
	client = fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		w.Header().Set("Link", fmt.Sprintf(`<%ssearch/commits?page=%d>; rel="next"`, client.baseURL, page+1))
		writeJSON(t, w, searchResponse[int]{Total: 1200, Incomplete: true, Items: make([]int, 100)})
	})
	items, capped, warnings, err := search[int](context.Background(), client, "commits", "author:alice", "author-date")
	if err != nil || len(items) != 1000 || !capped || len(warnings) != 2 || requests != 10 {
		t.Fatalf("items=%d capped=%v warnings=%v requests=%d err=%v", len(items), capped, warnings, requests, err)
	}
}

func TestPaginationRejectsForeignHostAndCycles(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		var client *Client
		requests := 0
		client = fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
			requests++
			next := client.baseURL + "items?page=1"
			if foreign {
				next = "https://example.invalid/steal"
			}
			w.Header().Set("Link", "<"+next+`>; rel="next"`)
			io.WriteString(w, "[]")
		})
		_, _, err := list[int](context.Background(), client, "items?page=1", "", 0)
		if err == nil || requests != 1 {
			t.Fatalf("foreign=%v requests=%d err=%v", foreign, requests, err)
		}
	}
}

func TestGraphQLErrorsAndBrokenCursorsFail(t *testing.T) {
	for _, response := range []string{
		`{"data":{"user":{"issues":{"nodes":[]}}},"errors":[{"message":"rate limited"}]}`,
		`{"data":{"user":null}}`,
		`{"data":{"user":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":""}}}}}`,
	} {
		client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, response) })
		if _, err := client.objects(context.Background(), User{Login: "alice"}, "issues", "issue", activity.Filters{}); err == nil {
			t.Fatalf("accepted broken response: %s", response)
		}
	}
}

func TestRateLimitErrorContainsRetryInformation(t *testing.T) {
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "123456")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"message":"API rate limit exceeded"}`)
	})
	_, err := client.user(context.Background(), "alice")
	if err == nil || !strings.Contains(err.Error(), "123456") || !strings.Contains(err.Error(), "Retry-After=60") {
		t.Fatalf("unhelpful rate-limit error: %v", err)
	}
}

func TestEventNormalizationPreservesSemantics(t *testing.T) {
	cases := []struct{ eventType, payload, kind, action, suffix string }{
		{"PushEvent", `{"ref":"refs/heads/main","before":"aaa","head":"bbb"}`, "push", "pushed", "/compare/aaa...bbb"},
		{"PullRequestEvent", `{"action":"closed","number":1,"pull_request":{"merged":true}}`, "pull_request", "merged", "/pull/1"},
		{"PullRequestReviewEvent", `{"action":"created","review":{"html_url":"https://github.com/acme/tool/pull/1#pullrequestreview-1"}}`, "review", "submitted", "#pullrequestreview-1"},
		{"WatchEvent", `{"action":"started"}`, "star", "starred", "/acme/tool"},
		{"DeleteEvent", `{"ref":"old","ref_type":"branch"}`, "delete", "deleted", "/acme/tool"},
		{"FutureEvent", `{"action":"new"}`, "FutureEvent", "new", "/acme/tool"},
	}
	for _, tc := range cases {
		t.Run(tc.eventType, func(t *testing.T) {
			var e event
			data := fmt.Sprintf(`{"id":"1","type":%q,"created_at":"2026-01-01T09:00:00+09:00","public":true,"actor":{"id":7,"login":"alice"},"repo":{"name":"acme/tool"},"payload":%s}`, tc.eventType, tc.payload)
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				t.Fatal(err)
			}
			a := normalizeEvent(e)
			if a.Type != tc.kind || a.Action != tc.action || !strings.HasSuffix(a.URL, tc.suffix) || a.Timestamp.Location() != time.UTC {
				t.Fatalf("normalization: %+v", a)
			}
		})
	}
}
