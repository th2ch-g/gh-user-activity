package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/th2ch-g/gh-user-activity/internal/activity"
	"github.com/th2ch-g/gh-user-activity/internal/github"
)

type options struct {
	user    string
	deep    bool
	quiet   bool
	format  string
	filters activity.Filters
}

type collector interface {
	Collect(context.Context, string, bool, activity.Filters, io.Writer) (activity.Result, error)
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return run(ctx, args, stdout, stderr, func() (collector, error) { return github.New() })
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, factory func() (collector, error)) error {
	opts, err := parse(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	client, err := factory()
	if err != nil {
		return err
	}
	progress := stderr
	if opts.quiet {
		progress = io.Discard
	}
	result, err := client.Collect(ctx, opts.user, opts.deep, opts.filters, progress)
	if err != nil {
		return err
	}
	for _, warning := range result.Warnings {
		fmt.Fprintln(stderr, "warning:", warning)
	}
	if opts.format == "tsv" {
		return writeTSV(stdout, result.Activities)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(result)
}

func parse(args []string, stderr io.Writer) (options, error) {
	var opts options
	var since, until, types string
	fs := flag.NewFlagSet("gh-user-activity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&opts.deep, "deep", false, "backfill public commits, issues, PRs, comments, reviews, and current stars")
	fs.BoolVar(&opts.quiet, "quiet", false, "suppress progress messages on stderr")
	fs.StringVar(&opts.format, "format", "json", "output format: json or tsv")
	fs.StringVar(&since, "since", "", "inclusive lower bound: YYYY-MM-DD or RFC3339")
	fs.StringVar(&until, "until", "", "inclusive upper bound; a date includes that entire UTC day")
	fs.StringVar(&types, "type", "", "comma-separated activity types")
	fs.StringVar(&opts.filters.Repository, "repo", "", "filter by OWNER/REPOSITORY")
	fs.IntVar(&opts.filters.Limit, "limit", 0, "return at most N newest matching activities (0 means no output limit)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: gh user-activity [flags] <username-or-profile-url>")
		fmt.Fprintln(stderr, "\nFlags may appear before or after the username.")
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "\nTypes: "+strings.Join(activity.Types, ", "))
		fmt.Fprintln(stderr, "\nUses GitHub.com APIs only. Historical coverage is always incomplete.")
	}
	ordered, err := intersperse(args, fs)
	if err != nil {
		return opts, err
	}
	if err := fs.Parse(ordered); err != nil {
		return opts, err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return opts, fmt.Errorf("expected exactly one username or profile URL")
	}
	opts.user, err = resolveUser(fs.Arg(0))
	if err != nil {
		return opts, err
	}
	if opts.format != "json" && opts.format != "tsv" {
		return opts, fmt.Errorf("--format must be json or tsv")
	}
	if opts.filters.Limit < 0 {
		return opts, fmt.Errorf("--limit must be nonnegative")
	}
	if opts.filters.Repository != "" {
		parts := strings.Split(opts.filters.Repository, "/")
		if len(parts) != 2 || !validUser(parts[0]) || !repoPattern.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." {
			return opts, fmt.Errorf("--repo must be OWNER/REPOSITORY")
		}
	}
	if since != "" {
		opts.filters.Since, err = parseDate(since, false)
		if err != nil {
			return opts, fmt.Errorf("--since: %w", err)
		}
	}
	if until != "" {
		opts.filters.Until, err = parseDate(until, true)
		if err != nil {
			return opts, fmt.Errorf("--until: %w", err)
		}
	}
	if opts.filters.Since != nil && opts.filters.Until != nil && opts.filters.Since.After(*opts.filters.Until) {
		return opts, fmt.Errorf("--since must not be later than --until")
	}
	if types != "" {
		for _, value := range strings.Split(types, ",") {
			kind := activity.EventKind(strings.TrimSpace(value))
			if !slices.Contains(activity.Types, kind) && !eventTypePattern.MatchString(kind) {
				return opts, fmt.Errorf("unknown activity type %q; see --help", kind)
			}
			opts.filters.Types = append(opts.filters.Types, kind)
		}
		slices.Sort(opts.filters.Types)
		opts.filters.Types = slices.Compact(opts.filters.Types)
	}
	return opts, nil
}

func intersperse(args []string, fs *flag.FlagSet) ([]string, error) {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			if name == "help" || name == "h" {
				return []string{"-help"}, nil
			}
			return nil, fmt.Errorf("unknown flag: %s", arg)
		}
		flags = append(flags, arg)
		boolean, isBoolean := f.Value.(interface{ IsBoolFlag() bool })
		if !hasValue && !(isBoolean && boolean.IsBoolFlag()) {
			i++
			if i == len(args) {
				return nil, fmt.Errorf("flag %s requires a value", arg)
			}
			flags = append(flags, args[i])
		}
	}
	return append(append(flags, "--"), positional...), nil
}

var (
	userPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoPattern      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	eventTypePattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*Event$`)
)

func validUser(value string) bool {
	value = strings.TrimSuffix(value, "[bot]")
	return userPattern.MatchString(value) && !strings.HasSuffix(value, "-") && !strings.Contains(value, "--")
}

func resolveUser(input string) (string, error) {
	value := strings.TrimSpace(input)
	if strings.HasPrefix(strings.ToLower(value), "github.com/") {
		value = "https://" + value
	}
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, "github.com") || u.User != nil {
			return "", fmt.Errorf("expected a github.com profile URL")
		}
		value = strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
	}
	if !validUser(value) {
		return "", fmt.Errorf("expected a GitHub username or profile URL, got %q", input)
	}
	return value, nil
}

func parseDate(value string, endOfDay bool) (*time.Time, error) {
	t, err := time.Parse(time.DateOnly, value)
	if err == nil {
		if endOfDay {
			t = t.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		return &t, nil
	}
	t, err = time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil, fmt.Errorf("expected YYYY-MM-DD or RFC3339, got %q", value)
	}
	t = t.UTC()
	return &t, nil
}

func writeTSV(out io.Writer, entries []activity.Entry) error {
	w := csv.NewWriter(out)
	w.Comma = '\t'
	if err := w.Write([]string{"timestamp", "type", "action", "repository", "actor", "title", "url", "sources", "timeSource", "id"}); err != nil {
		return err
	}
	for _, entry := range entries {
		fields := []string{
			entry.Timestamp.UTC().Format(time.RFC3339Nano), entry.Type, entry.Action,
			entry.Repository, entry.Actor, entry.Title, entry.URL,
			strings.Join(entry.Sources, ","), entry.TimeSource, entry.ID,
		}
		for i := range fields {
			fields[i] = cleanCell(fields[i])
		}
		if err := w.Write(fields); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func cleanCell(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}
