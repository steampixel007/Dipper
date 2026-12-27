# source

`internal/source` reads the public Mikan catalog, global anime search, a group's
episode history, and RSS feeds, and parses them into the types `core` and the
GUI consume.

## What it owns

- HTTP access to the source, with shared concurrency and per-origin pacing.
- Turning Public API v1 JSON and RSS into `Anime`, `Group` and `Resource`.
- Deciding when a response is unusable, and saying why.

## Files

| File | Holds |
| --- | --- |
| `client.go` | `Client`, the rate limit, redirect and size limits, the challenge check, `Cover` |
| `api.go` | Public API v1 requests, pagination, seasonal catalog, search and metadata |
| `episodes.go` | Subtitle-group previews, complete history and resource identity |
| `parse.go` | Source identifiers, sizes, links and text normalization |
| `feed.go` | RSS parsing |

## Types and their traps

`Resource.ID` is the **source's episode ID**, not a verified torrent infohash.
The two are different namespaces and must not be mixed. `core` derives identity
from the hash when it has one; the source ID is only the catalog's key.

`Resource.Published` keeps the source's timezone-less text as written. It is
never parsed into a `time.Time`, because the source does not say which zone it
means and guessing would shift every release by hours.

`Resource.Size` is approximate for API releases and zero when the source omits it. A
zero size means *unknown*, not *empty* — the downloader must not treat it as a
zero-byte target. Source sizes may use thousands separators, as in
`1,017.6 MB`; only valid three-digit grouping is accepted, and the commas are
removed only after that check. A grouped size parses to the same approximate
byte value as the ungrouped spelling.

The detail endpoint reports a count per subtitle group. The first page of
releases supplies previews. A group whose preview matches its count can be
used immediately. Otherwise `Group.Count` is `-1`, and the caller must fetch
its complete history before submitting. This includes groups with no recent
releases on the first page.

## The client

One `Client` is shared by the catalog, subscriptions and covers. Reusing one
client shares transport admission and the cover slot budget; pacing and
server-requested cooldowns are tracked per origin.
`New` uses `https://mikanani.me` (line one) when no origin is supplied.
The client's transport resolves its proxy through `internal/proxy`, so the
setting chosen in the window applies to catalog, history, RSS and cover
requests alike; loopback addresses stay direct.
`Retarget` swaps the origin under the client's lock while keeping shared
transport admission and in-flight requests, so switching lines does not
multiply the request rate. Each origin keeps its own pacing and cooldown state.

Document reads use a single slot for the whole operation and start at least
1.5 seconds apart. Cover reads use six separate slots and can start up to six
attempts immediately when the budget is full. Each cover attempt spends one
start, and the budget restores one every 750 milliseconds up to six.
Both request types honor `Retry-After`. A cover `403`, `429`, or challenge also
pauses covers for at least one minute. At the end of a cooldown, one cover can
start immediately, with the remaining starts replenished at the normal pace.
The limiter rechecks its deadline after waiting so a response arriving during
the wait can defer the next attempt.

`CoverWhenReady` lets the UI withdraw a queued cover when a higher-priority
cover needs the slot. Its non-blocking callback runs at admission, after the
slot and interval wait but before spending a start from the cover budget.

An EOF while receiving headers or reading the body gets one retry. Both attempts
share transport admission, the 30-second operation timeout and per-origin
pacing; an incomplete body is closed and discarded before retrying. If either
attempt encounters an EOF and its context has already ended, the operation
returns the context error.
HTTP statuses, challenges and parsing failures do not trigger this retry.

Redirects are followed at most five times, and every redirect target must still
be an absolute `http`/`https` URL with no userinfo. This is what stops a
redirect into `file:` or into a URL carrying credentials.

Response bodies are capped per call: 64 MiB for a document, 5 MiB for a cover.
The cap is applied twice — once against `ContentLength` and once against the
bytes actually read through an `io.LimitReader` — because a lying
`Content-Length` must not be able to allocate unbounded memory.

Legacy catalog cover URLs carry `width` and `height` parameters that crop full poster
art into square thumbnails. `Cover` removes both through `OriginalCoverURL`
before requesting. The response is then the complete artwork; displaying it at a fixed
square size would undo this at the last step.

A non-200 response becomes `HTTPError`, carrying `RetryAfter` parsed from the
header in either its seconds or its HTTP-date form. `RetryAfter` is pushed into
the origin's pacing state so later requests wait it out. For covers, a `403`,
`429`, or challenge also defers new cover attempts for at least a minute, even
if the response carries no `Retry-After`. The longest pending deadline wins.

## The challenge check

`challenge` looks for Cloudflare's interstitial markers. Its comment records the
one thing that makes this safe: Cloudflare's analytics script
(`/cdn-cgi/challenge-platform/`) is present on ordinary pages too, so the check
matches the markers that only appear on a challenge page, not the analytics
prefix alone. For cover requests whose sniffed body (`http.DetectContentType`)
is `image/*`, `getOnce` skips `challenge` to avoid lowercasing multi-megabyte
binary image payloads; non-image responses (such as HTML challenge pages, even
with a misleading `Content-Type` header) still run `challenge` and trigger cover
cooldown.

A detected challenge is `ErrChallenge`, never a parse failure. The distinction
matters: a challenge is transient and should be retried later, while a parse
failure indicates invalid data or an inconsistent snapshot.

## Public API v1

The source reads JSON from the selected origin. Multi-request operations keep
the origin they started with, including when the user switches lines.

- `/api/v1/bangumi` takes `year` and the Chinese `season`. Catalog entries
  retain source order and the first occurrence of each ID. Movies and OVAs
  have no broadcast weekday in the view. Relative covers resolve against
  the final response URL.
- `/api/v1/search?q=...` returns releases. Search groups them by
  `bangumiId` in first-seen order across pages. Explicit ID zero means an
  unlinked release. Missing identifiers and missing titles for linked shows
  are errors. `SearchProgress` can expose each validated page prefix while
  later pages load. Only its successful return is a complete result eligible
  for caching; an error discards the prefix. For results without a known cover,
  the window reads `Metadata` for visible rows after search completes and
  retains that validated response for `DetailWithMetadata`, which then fetches
  only episode previews (falling back to a full `Detail` read if upstream
  groups changed).
- `/api/v1/bangumi/{id}` returns the title, cover, optional synopsis,
  premiere date, external links and subtitle groups. Only HTTP(S) external
  links without credentials are accepted. Premiere dates keep the existing
  month/day/year display format.
- `/api/v1/bangumi/{id}/episodes` returns recent releases across groups.
  History adds `subtitleGroupId` and reads every page. An empty response
  needs a matching zero-count group in the detail metadata.

List requests ask for 100 rows. The API sets the effective page size. Each
page must agree with its position, count and continuation flag. A change in
total, page size or cache key version invalidates a multi-page result.
History rejects repeated release IDs, mismatched anime or group IDs, and
inconsistent magnet, episode and torrent links. An interrupted read
discards partial history.

The window retains only successful, complete group histories in a per-origin
LRU memory cache. It holds at most 12 groups of at most 4096 rows for 30
minutes. An explicit refresh, pending RSS release absent from the cached rows,
or source switch invalidates the corresponding entries; partial or failed
histories never enter the cache. Submission remains gated on a verified
complete history.

The API's `hash` field matches the episode ID embedded in RSS links. The
numeric release `id` belongs to a different namespace. Source IDs remain
separate from verified BT identities. Public Mikan download links resolve
against the active line because the API can advertise HTTP even over HTTPS.
Scheduled checks continue to use `/RSS/Bangumi` with `bangumiId` and
`subgroupid`.

## Errors

| Error | Means | Retry helps |
| --- | --- | --- |
| `ErrStructure` | Malformed data or inconsistent pages | Only after the data changes |
| `ErrChallenge` | An access challenge was served | Yes, later |
| `ErrIncompleteHistory` | The history cannot be confirmed complete | Maybe |
| `ErrNotFound` | The anime or group does not exist | No |
| `ErrResponseTooLarge` | The response exceeded the byte or item limit | No |
| `*HTTPError` | A non-200 status | Depends on the status and `RetryAfter` |

The difference between "unknown" and "empty" is load-bearing here: a history
that cannot be confirmed complete is `ErrIncompleteHistory`, not an empty list,
because an empty list would silently mark every past release as new.

## Tests

`internal/source` is the one package that talks to a real host. Its tests must
not: a test that needs a response serves it from `httptest` out of
`testdata/`, captured from the real source. A test that genuinely needs the
live host is skipped under `testing.Short()` and says in the PR that it was not
run.

Points a change is expected to prove:

- Truncated JSON and inconsistent pages fail without exposing partial history.
- A challenge page is `ErrChallenge`, not `ErrStructure`.
- A redirect to a non-HTTP scheme is refused.
- A `Content-Length` larger than the cap is refused before reading.
- `Retry-After` in both forms moves the origin's pacing and cooldown forward.
- An omitted size parses as zero, and zero is distinguishable from a real zero.
- A grouped size parses like its ungrouped spelling, and malformed grouping is
  refused rather than silently read as a different number.

## Invariants a change must preserve

- One `Client` is shared; pacing is per origin and concurrency is per client,
  not per call.
- Every request URL is validated as absolute HTTP(S) with no userinfo.
- A body cap is enforced against both the declared and the actual length.
- A challenge is never reported as a parse failure, and a parse failure is never
  retried as if it were transient.
- Source-side Chinese literals stay untranslated.
- Parsers are checked against `testdata/` responses captured from the real source.
