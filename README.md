# gh-user-activity

`gh user-activity` lists a GitHub user's public activity in chronological order,
newest first. It is a companion to
[`gh-user-history`](https://github.com/th2ch-g/gh-user-history),
[`gh-repo-history`](https://github.com/th2ch-g/gh-repo-history), and
[`gh-email-get`](https://github.com/th2ch-g/gh-email-get).

Recent activity comes from GitHub's Events API. With `--deep`, the command also
collects older commits, issues, pull requests, comments, reviews, and current
stars through GitHub's REST and GraphQL APIs. It uses no external archives or
scraping.

Output is formatted JSON on stdout, suitable for piping into `jq` and other
tools. Progress messages and warnings go to stderr. `complete` is always `false`:
GitHub does not expose a complete account activity log.

## Installation

From a published release:

```sh
gh extension install th2ch-g/gh-user-activity
```

To upgrade later:

```sh
gh extension upgrade user-activity
```

For local development, install Go at the version specified in `go.mod` or newer,
then run from this checkout:

```sh
make install
```

GitHub CLI must already be authenticated:

```sh
gh auth status
```

## Usage

```sh
gh user-activity USERNAME
gh user-activity https://github.com/USERNAME
gh user-activity USERNAME --deep
gh user-activity USERNAME --since 2026-01-01 --until 2026-01-31
gh user-activity USERNAME --type push,pull_request,review --format tsv
gh user-activity USERNAME --deep --type commit --repo OWNER/REPOSITORY
gh user-activity USERNAME --quiet | jq '.activities[] | {timestamp, type, repository}'
```

Accepted inputs are a username, `github.com/USERNAME`, or a GitHub profile URL.
Profile URLs may include a trailing slash or a query such as `?tab=repositories`.
Repository URLs and organization accounts are rejected. Flags work before or
after the username. Bot logins such as `github-actions[bot]` are also accepted.

### Example

Illustrative output for a single push:

```json
{
  "user": "octocat",
  "id": 583231,
  "mode": "recent",
  "activities": [
    {
      "id": "event:12345",
      "type": "push",
      "action": "pushed",
      "timestamp": "2026-01-02T12:00:00Z",
      "timeSource": "event.created_at",
      "repository": "octocat/Hello-World",
      "actor": "octocat",
      "url": "https://github.com/octocat/Hello-World",
      "ref": "refs/heads/main",
      "eventId": "12345",
      "sources": ["events"]
    }
  ],
  "sources": [
    {
      "name": "events",
      "fetched": 1,
      "oldest": "2026-01-02T12:00:00Z",
      "newest": "2026-01-02T12:00:00Z",
      "limitReached": false
    }
  ],
  "filters": {},
  "matched": 1,
  "truncated": false,
  "warnings": [],
  "complete": false
}
```

## Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--deep` | `false` | Supplement the event feed with older records still available through GitHub APIs. |
| `--since` | unset | Inclusive lower bound, as `YYYY-MM-DD` or RFC3339. |
| `--until` | unset | Inclusive upper bound. A date includes the whole UTC day. |
| `--type` | all | Comma-separated activity types, listed below. |
| `--repo` | all | Filter by `OWNER/REPOSITORY`, case-insensitively. |
| `--limit` | `0` | Return at most this many newest matching entries. `0` means no output limit. |
| `--format` | `json` | `json` or `tsv`. |
| `--quiet` | `false` | Suppress progress messages; warnings remain on stderr. |

`--help` prints usage and exits without making API requests.

Types: `commit`, `commit_comment`, `create`, `delete`, `discussion`, `fork`,
`issue`, `issue_comment`, `member`, `public`, `pull_request`, `push`, `release`,
`review`, `review_comment`, `star`, and `wiki`. Native names such as `PushEvent`
are accepted as aliases. Unknown future event types retain their original GitHub
names, which can also be passed to `--type`.

Date-only inputs use UTC. RFC3339 inputs may specify an offset; output timestamps
are normalized to UTC. `--limit` limits output after collection and filtering;
it does not reduce API work. With `--deep`, `--type` skips unrelated backfill
sources, and `--repo` narrows commit and review discovery searches.

## How it works

1. Resolve the current login and stable numeric account ID with `GET /users/{user}`.
2. Read `GET /users/{user}/events/public`, following pagination up to 300 events.
   Keep public events whose actor ID matches the target account.
3. With `--deep`, query the applicable sources below.
4. Merge duplicate object-creation records, preserve their sources, apply filters,
   and sort newest first. Equal timestamps are ordered by activity ID.

| Source | Backfilled records | Scope |
| --- | --- | --- |
| `search.commits` | Commits attributed to the user | Public commit search, at most 1,000 matches per invocation. |
| `graphql.issues` | Issues opened by the user | Paginated user issue connection. |
| `graphql.pullRequests` | PRs opened by the user | Paginated user PR connection. |
| `graphql.issueComments` | Issue comments and PR conversation comments | Paginated user comment connection; inline review comments are separate. |
| `rest.reviews` | Submitted PR reviews | Find public PRs with `reviewed-by:USER`, then paginate their reviews and keep the target user's submissions. Discovery is capped at 1,000 PRs. |
| `rest.starred` | Star creation timestamps | Repositories the user currently stars, using the `application/vnd.github.star+json` media type. |

Private repositories are excluded, including when the authenticated account can
access them. Other event types remain available only through the recent feed.

An issue or PR opening, comment creation, or review submission found through both
the feed and backfill becomes one entry with both sources. The object timestamp
is preferred, and `eventId` retains the feed event ID. Stars are merged only when
repository and timestamp agree, so a later re-star is not merged with an older
star. Pushes and commits remain separate: a push can contain several commits and
can be performed by someone other than their author.

## Output

| Field | Meaning |
| --- | --- |
| `activities` | Matching activity entries, newest first. Empty results use `[]`. |
| `activities[].timestamp` | UTC time, interpreted according to `timeSource`. |
| `activities[].timeSource` | The timestamp field used: for example `event.created_at`, `commit.author.date`, or `review.submitted_at`. |
| `activities[].sources` | APIs that supplied the entry. |
| `sources` | Per-source count and observed date range, before output filtering and deduplication. These ranges do not imply continuous coverage. |
| `sources[].limitReached` | Whether a known retrieval ceiling was reached or exceeded. |
| `filters` | Applied filters, including normalized time bounds. |
| `matched` | Entries remaining after merging and filtering, before `--limit`. |
| `truncated` | Whether `--limit` omitted matching entries. |
| `warnings` | Search truncation and other reported coverage limitations. |
| `complete` | Always `false`, even when every requested API page succeeds. |

TSV includes a header and these columns: `timestamp`, `type`, `action`,
`repository`, `actor`, `title`, `url`, `sources`, `timeSource`, and `id`.
Control characters are removed and embedded tabs/newlines become spaces. TSV
contains activity rows only; use JSON to retain coverage metadata.

API, authentication, decoding, and pagination failures exit nonzero without
writing a partial report to stdout. Known search caps instead produce warnings
and a successful, explicitly incomplete report. Output write failures also exit
nonzero.

## Limitations

- The [Events API](https://docs.github.com/en/rest/activity/events) documents a
  window of **30 days and at most 300 events**. Very active accounts can exhaust
  the count limit much sooner. Occasional older responses are not a retention
  guarantee. Feed delivery can lag by up to six hours.
- `--deep` reconstructs available records, not a complete historical event feed.
  It cannot recover deleted records, unstar operations, browsing history, or
  inaccessible private activity. Old PR close/reopen/merge actions and inline
  review comments are not backfilled.
- [Search](https://docs.github.com/en/rest/search/search) returns at most 1,000
  matches and may report `incomplete_results`. These conditions are surfaced in
  `warnings`. Narrow commit date ranges or use `--repo` to reduce search scope.
  Review date filters apply to submissions; they do not narrow PR discovery.
- Commit timestamps come from Git author metadata. They are not push timestamps
  or proof of who operated an account. Search indexing and GitHub's author
  attribution determine which commits are visible.
- Review backfill records submission time, not the later time a review was
  dismissed or changed. It does not infer the merger from a PR's author.
- A private profile or unavailable objects may reduce visible results. An empty
  result does not prove that the account was inactive.
- GitHub.com user accounts are supported; organization-wide feeds and GitHub
  Enterprise hosts are outside the current scope.

## Authentication and rate limits

Uses the credentials GitHub CLI already has through
[`go-gh`](https://github.com/cli/go-gh). No separate token is needed, and the
extension makes read-only API requests. REST and GraphQL quotas apply separately;
search also has a stricter per-minute limit. Deep review collection can require
many requests. Quota and HTTP failures are reported rather than silently skipped.
Each request has a 30-second timeout; Ctrl-C cancels collection.

## Development

```sh
make build       # produces ./gh-user-activity
make test        # runs offline tests
make check       # checks formatting, vets, tests, and builds
make install     # installs as a gh extension from this checkout
make help        # lists all targets
```

The CI workflow runs formatting checks, `go vet`, `go test -race`, and `go build`.
Tests use local HTTP fixtures and do not require credentials or network access.
Generated binaries, coverage files, and release artifacts are ignored by Git.

## Releasing

Push a version tag to run `.github/workflows/release.yml`:

```sh
git tag v0.1.0
git push origin v0.1.0
```

The workflow validates the tagged source and uses
[`cli/gh-extension-precompile`](https://github.com/cli/gh-extension-precompile)
to publish binaries for supported platforms. `gh extension install` selects the
matching release asset. A tag alone is not an installable binary release.

To rebuild an existing tag, run the release workflow manually:

```sh
gh workflow run release.yml --ref main -f tag=v0.1.0
gh release view v0.1.0 --json assets --jq '.assets[].name'
```

## License

MIT. See `LICENSE`.
