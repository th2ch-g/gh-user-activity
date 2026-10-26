package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
)

func TestParseInterspersedFlagsAndDates(t *testing.T) {
	opts, err := parse([]string{"--deep", "https://github.com/Alice/?tab=repositories", "--since", "2026-01-02T09:00:00+09:00", "--until=2026-01-02", "--repo", "Owner/Repo", "--type", "push,commit", "--limit", "2"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if opts.user != "Alice" || !opts.deep || opts.filters.Limit != 2 || opts.filters.Since.Format(time.RFC3339) != "2026-01-02T00:00:00Z" || opts.filters.Until.Format(time.RFC3339Nano) != "2026-01-02T23:59:59.999999999Z" {
		t.Fatalf("unexpected options: %+v", opts)
	}
}

func TestBotAndNativeEventTypeInputs(t *testing.T) {
	opts, err := parse([]string{"github-actions[bot]", "--type", "PushEvent,PullRequestEvent,FutureEvent"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if opts.user != "github-actions[bot]" || !opts.filters.Wants("push") || !opts.filters.Wants("pull_request") || !opts.filters.Wants("FutureEvent") {
		t.Fatalf("unexpected normalization: %+v", opts)
	}
}

func TestInvalidArgumentsNeverInitializeClient(t *testing.T) {
	cases := [][]string{
		{}, {"alice", "bob"}, {"owner/repo"}, {"https://example.com/alice"},
		{"https://github.com@evil.example/alice"}, {"https://github.com/alice/repo"},
		{"alice", "--since", "yesterday"}, {"alice", "--since", "2026-02-30"},
		{"alice", "--since", "2026-02-01", "--until", "2026-01-01"},
		{"alice", "--limit=-1"}, {"alice", "--format=xml"}, {"alice", "--type=typo"},
		{"alice", "--repo=owner/.."}, {"alice", "--unknown"}, {"alice", "--since"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout bytes.Buffer
			err := run(context.Background(), args, &stdout, io.Discard, func() (collector, error) {
				t.Fatal("client initialized for invalid arguments")
				return nil, nil
			})
			if err == nil || stdout.Len() != 0 {
				t.Fatalf("err=%v, stdout=%q", err, stdout.String())
			}
		})
	}
}

func TestHelpWithoutAuthentication(t *testing.T) {
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"alice", "--help"}, io.Discard, &stderr, func() (collector, error) {
		t.Fatal("help initialized client")
		return nil, nil
	})
	if err != nil || !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("help: %v %s", err, stderr.String())
	}
}

type fakeCollector struct {
	err error
}

func (f fakeCollector) Collect(_ context.Context, _ string, _ bool, _ activity.Filters, progress io.Writer) (activity.Result, error) {
	io.WriteString(progress, "progress\n")
	result := activity.Result{User: "alice", Warnings: []string{"search truncated"}}
	result.Finalize()
	return result, f.err
}

func TestQuietPreservesWarningsAndFailureWritesNoReport(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		var apiErr error
		if fail {
			apiErr = errors.New("second page failed")
		}
		err := run(context.Background(), []string{"alice", "--quiet"}, &stdout, &stderr, func() (collector, error) { return fakeCollector{apiErr}, nil })
		if fail {
			if !errors.Is(err, apiErr) || stdout.Len() != 0 {
				t.Fatalf("partial report escaped on error: %v %s", err, stdout.String())
			}
			continue
		}
		var result activity.Result
		if err != nil || json.Unmarshal(stdout.Bytes(), &result) != nil || result.User != "alice" {
			t.Fatalf("JSON output: %v %s", err, stdout.String())
		}
		if strings.Contains(stderr.String(), "progress") || !strings.Contains(stderr.String(), "warning: search truncated") {
			t.Fatalf("stderr: %s", stderr.String())
		}
	}
}

func TestTSVPreservesColumnsAndRemovesControlCharacters(t *testing.T) {
	var output bytes.Buffer
	err := writeTSV(&output, []activity.Entry{{Timestamp: time.Now(), Title: "a\tb\nc\x1b[31m", Sources: []string{"events", "rest.reviews"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(output.String(), '\x1b') || strings.Count(output.String(), "\n") != 2 {
		t.Fatalf("unsafe or multiline output: %q", output.String())
	}
	r := csv.NewReader(&output)
	r.Comma = '\t'
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 2 || len(rows[1]) != 10 || rows[1][5] != "a b c[31m" {
		t.Fatalf("TSV: %v %v", rows, err)
	}
}
