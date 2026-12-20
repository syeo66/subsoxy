# Subsoxy

A Go proxy that sits between your music client and a Subsonic-compatible server (Subsonic, Navidrome, …) and adds a personalized shuffle, play/skip tracking, and per-user listening history. Every other request is forwarded unchanged, so existing clients keep working.

> **Note:** Subsoxy is meant to be used with [Voidweaver](https://github.com/syeo66/voidweaver), a Flutter music player for Android, in front of [Navidrome](https://www.navidrome.org/). Other Subsonic clients and servers can work, but that setup isn't the focus. In particular, skip detection depends on the client sending a "now playing" scrobble when each track starts (see [How it works](docs/how-it-works.md#play-and-skip-detection)).

## Features

- **Smart shuffle**: `/rest/getRandomSongs` returns weighted picks instead of uniformly random ones. The weights favor songs you play over songs you skip, give unheard songs a boost, and learn which artists you like.
- **Two-week replay prevention**: Songs you played or skipped in the last 14 days are left out, unless there aren't enough other songs. Then the ones you heard longest ago fill the rest.
- **Filters**: `genre`, `fromYear` and `toYear` work as in the Subsonic API.
- **Acoustic flow**: If the upstream server provides AudioMuse-AI similarity (`getSonicSimilarTracks`), songs that sound like what you just played get a boost.
- **Smooth order** (optional): With an [AudioMuse-AI](https://github.com/NeptuneHub/AudioMuse-AI) server configured, the songs of a random list are re-ordered so each flows into the next (smart fade, AudioMuse-AI v3.7.2+), with the points where a client can fade from one into the next (`smartFadeIn`/`smartFadeOut`).
- **Play/skip tracking**: Plays and skips are worked out from scrobbles, with checks for duplicate submissions and long pauses.
- **Multi-user**: Every user has their own library copy, history and preferences.
- **Library sync**: The library syncs as soon as a new user's credentials are first seen, and again every hour after that.
- **Hardening**: Credentials are encrypted in memory, and the proxy has rate limiting, input sanitization, security headers and CORS.

## Quick start

```bash
go build -o subsoxy
./subsoxy -upstream http://my-subsonic-server:4533 -port 8080
```

Point your client at `http://localhost:8080` instead of the Subsonic server. On your first request Subsoxy checks your credentials against the upstream server, syncs your library in the background, and starts learning from your scrobbles.

For a local run that loads `.env` through [dotenvx](https://dotenvx.com), use `./start_server.sh`.

## Recommended setup

```
Voidweaver ──HTTPS──▶ reverse proxy ──▶ subsoxy (:8080) ──▶ Navidrome (:4533)
```

1. **Navidrome**: run it as usual.
2. **Subsoxy**: run it as a Docker container next to Navidrome, built from the included `Dockerfile` (a `captain-definition` for CapRover is included too). Set `UPSTREAM_URL` to Navidrome's address (e.g. `http://navidrome:4533`). Set `DB_PATH` to a file on a mounted volume so listening history survives restarts.
3. **Reverse proxy**: Subsoxy only speaks plain HTTP and Voidweaver only connects over HTTPS, so put Caddy, nginx, Traefik or similar with a valid certificate in front of Subsoxy. Set `TRUSTED_PROXIES` to the proxy's address (or its Docker network range), so rate limiting can tell clients apart.
4. **Voidweaver**: log in with the reverse proxy's HTTPS URL and your Navidrome username and password.

To get acoustic similarity in the shuffle, also install the AudioMuse-AI plugin in Navidrome. To get the smooth order, also set `AUDIOMUSE_URL` and `AUDIOMUSE_TOKEN` (see [Configuration](docs/configuration.md#audiomuse-ai)).

## Enhanced endpoints

| Endpoint | Behavior |
|----------|----------|
| `/rest/getRandomSongs` | Answered by Subsoxy with a weighted shuffle (XML by default, JSON or JSONP, includes `coverArt`), in a smooth order when AudioMuse-AI is configured. Requests with `musicFolderId`, and requests from users whose library hasn't been synced yet, are forwarded |
| `/rest/scrobble` | Records plays and skips, then forwards to the upstream server |
| `/rest/reportPlayback` | A song reported playing counts as its "now playing" for skip detection, for clients that don't scrobble it (e.g. Lumae), then forwards |
| `/debug` | HTML view of per-song weights (only with `-debug-mode`) |
| `/healthz` | `200 ok` while the database answers, `503` otherwise. Not forwarded, rate limited or logged. Used by the Docker `HEALTHCHECK` |
| everything else | Forwarded unchanged |

## Documentation

| Guide | Contents |
|-------|----------|
| [Configuration](docs/configuration.md) | All flags and environment variables, validation rules, tuning |
| [How it works](docs/how-it-works.md) | Shuffle algorithm, skip detection, library sync, multi-user isolation |
| [Architecture](docs/architecture.md) | Packages, request flow, database schema, error handling |
| [Security](docs/security.md) | Credential handling, input validation, rate limiting, headers |
| [Development](docs/development.md) | Building, testing, debug UI, adding hooks |
| [Troubleshooting](docs/troubleshooting.md) | Common errors and how to fix them |

## License

MIT, see [LICENSE](LICENSE).
