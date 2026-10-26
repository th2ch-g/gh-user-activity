package github

import (
	"context"
	"fmt"
	"io"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

func (c *Client) Collect(ctx context.Context, login string, deep bool, filters activity.Filters, progress io.Writer) (activity.Result, error) {
	result := activity.Result{Mode: "recent", Filters: filters}
	user, err := c.user(ctx, login)
	if err != nil {
		return result, err
	}
	result.User, result.ID = user.Login, user.ID
	fmt.Fprintf(progress, "fetching public events for %s...\n", user.Login)
	entries, capped, err := c.events(ctx, user)
	if err != nil {
		return result, fmt.Errorf("events: %w", err)
	}
	result.AddSource("events", entries, capped)
	if capped {
		result.Warnings = append(result.Warnings, "Events API reached its 300-event ceiling; older events may be missing.")
	}
	if deep {
		result.Mode = "deep"
		tasks := []struct {
			kind string
			name string
			run  func() ([]activity.Entry, bool, []string, error)
		}{
			{"commit", "search.commits", func() ([]activity.Entry, bool, []string, error) {
				return c.commits(ctx, user, filters)
			}},
			{"issue", "graphql.issues", func() ([]activity.Entry, bool, []string, error) {
				items, err := c.objects(ctx, user, "issues", "issue", filters)
				return items, false, nil, err
			}},
			{"pull_request", "graphql.pullRequests", func() ([]activity.Entry, bool, []string, error) {
				items, err := c.objects(ctx, user, "pullRequests", "pull_request", filters)
				return items, false, nil, err
			}},
			{"issue_comment", "graphql.issueComments", func() ([]activity.Entry, bool, []string, error) {
				items, err := c.objects(ctx, user, "issueComments", "issue_comment", filters)
				return items, false, nil, err
			}},
			{"review", "rest.reviews", func() ([]activity.Entry, bool, []string, error) {
				return c.reviews(ctx, user, filters)
			}},
			{"star", "rest.starred", func() ([]activity.Entry, bool, []string, error) {
				items, err := c.stars(ctx, user)
				return items, false, nil, err
			}},
		}
		for _, task := range tasks {
			if !filters.Wants(task.kind) {
				continue
			}
			fmt.Fprintf(progress, "backfilling %s...\n", task.name)
			items, limited, warnings, err := task.run()
			if err != nil {
				return result, fmt.Errorf("%s: %w", task.name, err)
			}
			result.AddSource(task.name, items, limited)
			result.Warnings = append(result.Warnings, warnings...)
		}
	}
	result.Finalize()
	fmt.Fprintf(progress, "%d matching activities; returning %d\n", result.Matched, len(result.Activities))
	return result, nil
}
