# How It Works

Subsoxy is a reverse proxy. Every request goes to the upstream Subsonic server unless a hook handles it. Three things happen alongside the proxying:

1. **Learning**: Scrobbles become play and skip events that update each song's statistics.
2. **Syncing**: Each user's library is mirrored into a local SQLite database.
3. **Shuffling**: `/rest/getRandomSongs` is answered locally from that data.

All data is kept per user. Each user has their own songs, events and statistics (see [Multi-user isolation](#multi-user-isolation)).

## Play and skip detection

Only `/rest/scrobble` and `/rest/reportPlayback` affect tracking, and both are still forwarded. `/rest/stream` is forwarded untouched, so a client that preloads tracks doesn't produce fake skips.

To see what a client reports, look for `Playback request` lines in the log (info level): one for each `scrobble`, `reportPlayback` (OpenSubsonic's playing/paused/stopped report, see below) and `getNowPlaying`, with the client name, user, and the parameters that matter (`id`, `time` as `scrobble_time`, `submission`, with `true (default)` when the client leaves it out, `state`, `positionMs`, `ignoreScrobble`, ...). `handled=true` means subsoxy acts on it. Credentials are never logged.

For each of a user's players, told apart by the client name in the `c` parameter, Subsoxy remembers the last scrobble it saw, so playing on two devices at once doesn't make each look like it skips the other's songs. When a new scrobble arrives:

| Situation | Result |
|-----------|--------|
| `submission=true` (or no `submission` parameter, which the Subsonic API treats as `true`) | Recorded as a **play**, at the time given by the `time` parameter if the client sent one. The song becomes the user's "last played" track |
| `submission=true` again for the same song, within half its duration (1 minute if unknown) | Ignored, so client retries don't count twice. Later, it's the song played again (e.g. on repeat) and counts as another play |
| Previous scrobble was `submission=false`, the new one is a different song, and less than 2× the previous song's duration has passed | Previous song recorded as a **skip** |
| Same as above, but more than 2× the duration has passed | No skip. The user probably paused or stopped |
| Previous song's duration is unknown | The cut-off is 1 hour (`MaxSkipTimeoutHours`) instead of 2× duration |
| Same song scrobbled again | Status updated, never counted as a skip |

**Which clock.** The time between two scrobbles of a player (for skips and for duplicate submissions) is measured by the client's own clock when both carry a `time` parameter, and by when they arrived otherwise. A client that queues scrobbles while offline and delivers them later with their `time` (Voidweaver does) is then judged as if they had arrived on time: a song skipped while offline counts as a skip, a song paused overnight before the next one doesn't, and a submission retried hours later with the same `time` is still a duplicate. A skewed client clock cancels out. Arrival decides:

- when either scrobble has no `time`, so a client that sends none, or sends it only with submissions, works as before;
- when a `time` isn't plausible: more than an hour ahead of the server's clock (`ClientTimeMaxAhead`) or more than 30 days old (`ClientTimeMaxAge`), e.g. seconds or microseconds instead of milliseconds;
- when the client times go backwards (two devices with the same client name, or scrobbles delivered out of order).

A skip measured by the client's clock is recorded at the `time` of the scrobble that followed it, when the next song started (now if that's in the future); otherwise it's recorded now.

**Client requirements:** this works because the client sends a "now playing" scrobble (`submission=false`) when a track starts, and a `submission=true` scrobble once its play threshold is reached. [Voidweaver](https://github.com/syeo66/voidweaver) does both for every track, and queues and retries scrobbles while offline. With a client that only sends `submission=true`, plays are still counted but skips are never detected. When a skip is detected also depends on the client's scrobble threshold. In Voidweaver that's configurable: a minimum play time or percentage, whichever comes first.

**`reportPlayback`.** Some clients don't send a "now playing" scrobble, but report each song with OpenSubsonic's `reportPlayback` instead and scrobble only plays. [Lumae](https://github.com/rendyhd/lumae) does: `state=playing` when a song starts and every minute or so, `paused`, `stopped`, all with `ignoreScrobble=true`, and one scrobble without `submission` once a song is half played. So a `reportPlayback` with `state=playing` or `starting` for a song that isn't the player's last one counts as that song's "now playing", and the rules above apply: a song stopped before its scrobble is a skip once the next one starts. A report for the same song (a resume, a position update, or a client like Voidweaver that sent "now playing" itself and reports only pauses) changes nothing, so it can't turn a play back into a pending song. `paused` and `stopped` are ignored: Lumae sends a `stopped` with the previous song's position when the next one starts. Reports carry no `time`, so the gap is measured by arrival, and they aren't sent offline, so Lumae's offline skips aren't seen. Plays are only counted from scrobbles, also for a report with `ignoreScrobble=false`.

A scrobble can name several songs (repeated `id`, each with an optional matching `time`), for example plays a client queued while offline. Each one is handled in turn. A play is recorded at its `time`, or now if that's in the future.

Recording an event updates the song's `play_count`/`skip_count`, its `last_played`/`last_skipped` timestamp (which only moves forward, even for an event delivered late), and its decayed counters.

### Decayed counters

Raw counts treat a play from three years ago the same as one from yesterday. So each song also stores `adjusted_plays` and `adjusted_skips`, which lose half their value every 180 days (`AdjustedHalfLife`), plus `adjusted_at`, the time they were last brought up to date:

```
value now = stored value × 0.5^((now − adjusted_at) / 180 days)
```

On each event the stored counters are decayed to the event's time and the event adds 1. An event delivered late (an offline play) is decayed by its own age instead, so it counts for what it would have been worth had it arrived on time. Decay depends only on time, so a song skipped years ago and not heard since recovers on its own.

| Age of an event | Counts as |
|-----------------|-----------|
| today | 1.0 |
| 6 months | 0.5 |
| 1 year | 0.25 |
| 2 years | 0.06 |
| 100 | 100 | ≈20.0 |

The shuffle uses these adjusted values, not the raw counts.

## Weighted shuffle

### Eligibility

A song can only be picked if it was neither played **nor** skipped in the last 14 days (`TwoWeekReplayThreshold`). If fewer songs are eligible than requested, the remaining places are filled with recently heard songs, least recently heard first, after all the weighted picks. The response is only shorter than requested when the library (or the filter below) has fewer songs than that.

### Filters

`genre`, `fromYear` and `toYear` are applied before weighting, to the shuffle and to the fallback alike:

- `genre` matches the song's genre, ignoring case. Songs synced before genres were stored get theirs on the next library sync.
- `fromYear` and `toYear` are inclusive, and either can be left out. A range given newest first (`fromYear=1989&toYear=1980`) means the same years. Songs without a year are left out whenever a year is given.
- `musicFolderId` can't be applied locally, since songs aren't stored with their folder. Such requests are forwarded to upstream, which answers with a plain random selection.

### Weight factors

Each eligible song gets a weight that's the product of four factors:

```
weight = time × play_skip × artist × similarity
```

| Factor | Range | What it does |
|--------|-------|--------------|
| **time** | 0.5–2.0, or 4.0 | Based on whichever is newer, `last_played` or `last_skipped`. Never presented: **4.0**. Songs from the last 14 days aren't picked anyway, so the weight starts at 0.5 on day 14 and rises linearly to about 1.08 on day 30. Older: `1 + min(days/365, 1)`, up to 2.0 |
| **play_skip** | 0.2–1.8, or 1.5 | Bayesian play ratio from the song's adjusted counts (see below). No history: **1.5** |
| **artist** | 0.5–1.5 | The same Bayesian ratio, using the sum of adjusted counts over all the artist's songs. Unknown artist: 1.0 |
| **similarity** | 1.0–1.5 | `1 + 0.5 × score`, where `score` (0–1) is how acoustically close the song is to the current reference track. 1.0 when similarity is unavailable |

A song that has never been played gets 4.0 × 1.5 × artist × similarity, which puts discovery well ahead of familiar songs.

### Bayesian play ratio

A song with 1 play and 0 skips shouldn't count as a "100% play" song. Subsoxy smooths the ratio using a Beta-Binomial posterior:

```
ratio  = (adjusted_plays + α) / (adjusted_plays + adjusted_skips + α + β)
weight = min + ratio × (max − min)
```

The priors α and β are **empirical**, computed from the songs (or artists, for the artist factor) the user has played or skipped. Songs never heard are left out, since in a large library they would dilute the averages until every user got the same flat prior:

- **Mean** α / (α + β): the user's overall play ratio, (plays + 2) / (plays + skips + 4). The +2/+4 nudges it toward 0.5, so a user with no skips yet still leaves room for skips.
- **Strength** α + β: the average number of adjusted events per heard song (or artist), kept between 2 and 10 (`MinPriorStrength`, `MaxPriorStrength`). The prior then carries about as much evidence as a typical song, and a song's own history soon outweighs it.

A user who skips 80% of what they hear therefore starts every song at a ratio near 0.2. With no history yet the priors default to α = β = 2.0. Priors are cached per user.

### Selection and acoustic chaining

Songs are drawn one at a time by weighted random selection, without replacement. The similarity factor is relative to a moving reference track:

1. The first reference is the user's last played track.
2. After every 5 picks (`SimilarityChainStep`), the most recent pick becomes the new reference.

The queue drifts gradually instead of jumping between moods. Similarity scores come from the upstream `/rest/getSonicSimilarTracks` endpoint, which is provided by the AudioMuse-AI-NV plugin (Navidrome v0.62+, OpenSubsonic `sonicSimilarity` extension). Results are cached for 5 minutes, and concurrent lookups for the same track are deduplicated. If the endpoint is missing or fails, the similarity factor is 1.0 and nothing else changes.

Since the client waits for these lookups, they are bounded:

- One shuffle makes at most 20 lookups (`MaxSimilarityLookups`, cached ones included) and waits for them for 5s in all (`SimilarityLookupBudget`). After that the remaining picks keep the reference they have, so with the 5-pick step the reference stops moving after about 100 picks.
- Failed lookups are cached like successful ones. After 3 failures in a row (`SimilarSongsFailureThreshold`), for example because the plugin isn't installed, no lookups are made for 5 minutes (`SimilarSongsFailureBackoff`). Then lookups are tried again: if the first one fails too, the next pause starts at once. The pause applies to all users. A track the upstream server doesn't know (Subsonic error 70) only means it has no similar songs and doesn't count as a failure; neither do rejected credentials (errors 40 and 41), which only concern one user. The error 70 mapping comes from the Subsonic spec and hasn't been checked against a Navidrome with and without the plugin.

### Smooth order

With `-audiomuse-url` set, the songs picked for a `getRandomSongs` request are sent to AudioMuse-AI's `POST /api/recording_search/smart_fade`, which returns the same songs in an order where each one flows into the next. AudioMuse-AI documents that the first song stays first (subsoxy doesn't enforce it), and that songs without a neural fingerprint come last. Only the order changes: which songs are picked is still decided by the weights.

The call has to be quick, because the client is waiting for it:

- It gives up after 3 seconds. After any failure (HTTP error, timeout, unreadable answer) no request is made for 30 seconds, so an AudioMuse-AI that is down doesn't slow down every shuffle.
- Lists with fewer than 3 or more than 200 songs are left in the weighted order.
- The answer is only used if it can't lose songs: ids it leaves out are appended, ids it invents or repeats are dropped.
- On any failure the weighted order is returned, as without AudioMuse-AI.

This uses AudioMuse-AI's own API token and its song ids, which are the upstream server's ids.

#### Fade points

AudioMuse-AI also says where each song should start and end when it's mixed into the next (`fade_in_seconds`, `fade_out_seconds`). subsoxy passes them on to the client as two attributes of each `song` that aren't part of the Subsonic API, in seconds from the start of the file (XML attributes or JSON numbers, e.g. `smartFadeIn="4" smartFadeOut="115"`):

- `smartFadeIn`: where the song starts. `0` for the first song.
- `smartFadeOut`: where it ends; the client fades into the next song shortly before. The last song's is its end.

Both are there or neither: a song AudioMuse-AI has no times for (no neural fingerprint, `null` in its answer), a song it left out, times that don't make sense (a start before the file or an end not after the start) and every answer that wasn't put in a smooth order (no AudioMuse-AI, a failure, a list too short or too long) have none, and the client plays the song whole. Clients that don't know the attributes ignore them.

### Streaming the library

Selection runs as an exponential race. Each eligible song gets a random clock that runs at the speed of its weight, and songs are picked in the order their clocks finish. That gives exactly the same odds as drawing one song at a time in proportion to weight, and it lets the library be read in 1,000-row batches while only the requested number of songs is kept in memory. All other songs finish later at their base weight, so they can only overtake when the similarity factor speeds them up. Those songs are loaded from the database when they become similar. Every song in the library is weighted, whatever its size.

Rough timings: about 2 ms for 1k songs, about 40 ms for 10k, about 0.9 s for 50k.

### Request and response

```bash
curl "http://localhost:8080/rest/getRandomSongs?u=alice&p=secret&size=50&f=json"
```

- `size`: defaults to 50, and zero or negative values also get 50. Larger values than 10,000 are served as 10,000. A value that isn't an integer returns a Subsonic error (code 0).
- `f`: `xml` (the default, as in the Subsonic API, also used for unknown values), `json`, or `jsonp` with a `callback` function name. JSONP with a missing or invalid `callback` (anything but JavaScript identifiers joined by dots, up to 100 characters) is forwarded to upstream.
- Until the user's library has been synced (no songs stored for them yet, e.g. right after their first request), the request is forwarded to upstream, which answers with its own random songs.
- Each song is a Subsonic `Child` with `id`, `isDir`, `title`, `type` (`music`) and, when known, `artist`, `album`, `duration`, `track`, `discNumber`, `year`, `genre`, `coverArt`, `albumId`, `artistId`, `suffix`, `contentType`, `bitRate` and `size`. You can pass `coverArt` straight to the upstream `/rest/getCoverArt`. Songs synced before these fields existed get them on the next library sync. Subsoxy's own play statistics aren't included.

## Library sync

Subsoxy doesn't need any upstream credentials of its own. It learns them from client requests:

1. A `/rest/*` request with `u` + `p` or `u` + `t` + `s` is validated against upstream `/rest/ping`. For forwarded requests this runs in the background, limited by `-credential-workers`. It's skipped when upstream already confirmed that user's credentials within the last hour, or when every worker is busy, so forwarding never waits on it. A secret upstream rejected is refused for 5 minutes without asking again. For `getRandomSongs` and `scrobble` it runs before Subsoxy handles the request (see [Security](security.md)).
2. If the user is **new**, a sync of that user's library starts right away.
3. After that, every known user is re-synced **hourly**, one after another with a 2s pause between users so the upstream server isn't overloaded. A user whose sync is still running is skipped. If upstream rejects a user's stored credentials during a sync (Subsonic error 40, e.g. after a password change), they're dropped and the user isn't synced again until a client sends credentials upstream accepts, which counts as new and starts a sync right away.

A sync pages through all songs with `search3` and an empty query, 500 songs per request. For a library of about 4,000 songs on Navidrome that's 9 requests instead of about 600. If the server can't list its library that way, the sync falls back to walking it: `getMusicFolders` → `getIndexes` → `getMusicDirectory` for each artist and every folder below it, however deep (album, disc, ...). That happens when the server returns no songs, ignores `songOffset`, or answers the first page with an error or something that isn't Subsonic. An empty search result is never taken to mean an empty library. A request that gets no answer at all (timeout, connection error), or any failure after the first page, fails the sync instead, to be retried at the next cycle. Walking would cost a request per folder and likely meet the same trouble. The result is then diffed against the local copy:

- New songs are inserted.
- Existing songs are updated only when the title, artist, album, duration or cover art changed. Play and skip history is kept.
- Songs no longer on the upstream server are deleted from `songs`, along with their play and skip history. A song whose ID changes upstream (in Navidrome, e.g. after its file is moved or renamed) therefore starts over as unheard. If any folder, artist or album couldn't be fetched, nothing is deleted in that sync, so an upstream hiccup can't wipe play counts. A complete fetch that would delete more than half of a user's stored songs is held back too, since that more likely means upstream answered wrongly (a permission change, a misconfigured music folder) than that the music is gone. It is applied once a sync at least 30 minutes later (`MassDeletionConfirmDelay`) still sees it. Each sync request gives up after 30s, so a stalled upstream server can't block later syncs.

Each sync logs added, updated, unchanged and deleted counts per user.

## Multi-user isolation

- `/rest/getRandomSongs` and `/debug` need the `u` parameter. If it's missing, `getRandomSongs` returns a Subsonic error (code 10, `Required parameter is missing: u`) and `/debug` returns HTTP 400 `Missing user parameter`.
- The `songs` table is keyed on `(id, user_id)`, and every query filters by `user_id`.
- Shuffle state (last played track, last scrobble, cached priors, similarity cache) is keyed by user and protected by a mutex.
- One user's plays and skips never affect another user's shuffle.
