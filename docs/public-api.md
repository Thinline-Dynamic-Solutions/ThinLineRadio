# Public API (user-scoped)

ThinLine Radio exposes a **user-scoped** REST API under `/api/public/v1/*`. It is separate from uploader **API keys** used for call ingest (`/api/call-upload`, etc.).

Access is granted by a server owner in **Admin → Users → Public API**. Users with access mint their own keys from the console **API** button (next to Admin when enabled).

## Auth

Send the key on every request via header only (query-string keys are rejected so secrets do not appear in logs):

```http
Authorization: Bearer tlr_…
```

or:

```http
X-API-Key: tlr_…
```

Keys are stored as SHA-256 hashes. The plaintext secret is shown **once** at creation.

Data responses are filtered with the same system/talkgroup access as the user’s account (`userHasAccess`), and follow the user’s plan: transcripts are held back by the same delay as the user’s live audio, and transcripts and alert webhooks are off when the user’s group has those features turned off.

## Capabilities

| Capability | Endpoints |
|------------|-----------|
| **Health** | `GET /health`, `/health/live`, `/health/systems`, `/health/systems/{systemRef}` |
| **Transcripts** | `GET /transcripts`, `/transcripts/{callId}` |
| **Alert webhooks** | Outbound destinations + `CRUD /webhooks` |
| **Audio** | `GET /calls/{id}/audio`. Off by default, so transcript-only keys can't download recordings. |

Key and webhook management (`/keys`, `/webhooks`) requires public API enabled and the user’s signed-in session PIN (`Authorization: Bearer <pin>`), which the console API dialog sends. `tlr_…` keys can’t mint keys or change webhooks, so a leaked key can be revoked without it having created others.

## Health (Uptime Kuma)

### Monitor setup

1. Create a public API key with the **Health** capability.
2. In Uptime Kuma, add an **HTTP(s)** monitor:
   - URL: `https://your-host/api/public/v1/health`
   - Method: `GET`
   - Headers: `Authorization: Bearer tlr_your_key_here`
3. Expect **200** when ready, **503** when degraded (JSON body includes `status` and `reasons`).

Liveness-only probe:

```bash
curl -fsS -H "Authorization: Bearer tlr_…" \
  https://your-host/api/public/v1/health/live
```

Systems last-call / volume summary (scoped to systems you can hear):

```bash
curl -fsS -H "Authorization: Bearer tlr_…" \
  https://your-host/api/public/v1/health/systems
```

### No-auth alternative

The existing open probe `GET /api/ready` remains available for hosts that prefer uptime checks without issuing keys.

## Transcripts

```bash
curl -fsS -H "Authorization: Bearer tlr_…" \
  "https://your-host/api/public/v1/transcripts?limit=50"

curl -fsS -H "Authorization: Bearer tlr_…" \
  https://your-host/api/public/v1/transcripts/12345
```

Optional query filters (when listing): `systemId` (system ref), `systemRefs` and `talkgroupRefs` (comma-separated lists of refs, e.g. `systemRefs=4076,21019&talkgroupRefs=101,102`), `dateFrom` / `dateTo` (Unix milliseconds, inclusive), `search` (text match), `order` (`desc` default, or `asc` to read a time window oldest-first), `limit` (max 200), `offset`.

Each transcript includes `callId`, `systemId` / `talkgroupId` (internal IDs), `systemRef` / `talkgroupRef` (the IDs your radio system uses), their labels, `units`: the unit IDs heard on the call, sorted and without duplicates (empty when the recorder sent none), and `toneSetIds`: the tone sets that fired on the call (see `/tonesets`).

## Reference data

These need the **Transcripts** grant and only return systems and talkgroups the key's user can access. All accept `systemRef` or `systemRefs=a,b`.

```bash
# Tone sets: id, label and tones, with the talkgroup they belong to.
# Downstream URLs and API keys are never returned.
curl -fsS -H "Authorization: Bearer tlr_…" \
  "https://your-host/api/public/v1/tonesets?systemRefs=21019"

# Unit labels set on each system: unitRef (or unitFrom–unitTo range) → label.
curl -fsS -H "Authorization: Bearer tlr_…" \
  "https://your-host/api/public/v1/units?systemRefs=4076"
```

## Single call lookup

```bash
curl -fsS -H "Authorization: Bearer tlr_…" \
  https://your-host/api/public/v1/calls/12345
```

Returns the call's refs and labels, `timestamp`, `transcript` (empty if the call was never transcribed, unlike `/transcripts/{id}` which returns 404), `transcriptionStatus`, `units`, `hasTones`, `toneSets` (`[{id, label}]` that fired), the raw `toneSequence` when tones were detected, `hasAudio` and `duration` (seconds; `0` when unknown). No audio bytes. The same access and delay rules as transcripts apply.

## Call audio

Needs the **Audio** grant.

```bash
# The stored recording, as-is
curl -fsS -OJ -H "Authorization: Bearer tlr_…" \
  https://your-host/api/public/v1/calls/12345/audio

# Converted to 16-bit mono WAV (original sample rate), through ffmpeg
curl -fsS -OJ -H "Authorization: Bearer tlr_…" \
  "https://your-host/api/public/v1/calls/12345/audio?format=wav"
```

Returns the audio with its `Content-Type` (for example `audio/mpeg`) and `Content-Disposition: attachment; filename="call-12345.mp3"`. `format` is `original` (the default) or `wav`.

The same access and delay rules as transcripts apply: a call the key's user can't access, or one still inside the listener delay, returns `404`, the same as a call that doesn't exist. Each download is logged with the key and call ID.

Audio downloads have their own limit of **30 per minute per key**, on top of the general limit; over it returns `429` with `Retry-After`.

## Alert webhooks (outbound)

When **Alert webhooks** is granted, configure destinations in the console API dialog (`CRUD /api/public/v1/webhooks`). On alert push (same path as FCM), ThinLine posts a normalized payload asynchronously.

### Payload shape

```json
{
  "source": "thinline-radio",
  "severity": "info|warning|critical",
  "message": "SYSTEM / TG — Station 1",
  "timestamp": 1710000000000,
  "metadata": {
    "host": "https://scanner.example.com",
    "systemRef": 1,
    "systemLabel": "...",
    "talkgroupRef": 2,
    "talkgroupLabel": "...",
    "alertType": "tone",
    "callId": 123,
    "units": [1201, 4410]
  },
  "transcription": "..."
}
```

### Destination types

| Type | Notes |
|------|--------|
| `slack` | `https://hooks.slack.com/…` only; Slack message JSON |
| `discord` | `https://discord.com` / `discordapp.com` webhook URLs; `content` field |
| `email` | Uses the server email provider; always sends to the user’s **verified account email** (arbitrary addresses are rejected) |
| `pagerduty` | Events API v2; put routing key in `secret` |
| `custom` | Raw JSON POST to an `https://` URL; private/loopback/LAN/CGNAT targets are refused at dial time; optional `secret` sent as `X-Webhook-Secret` |

### Slack example

1. Create an Incoming Webhook in Slack.
2. Add destination: `destinationType=slack`, `url=<webhook url>`.
3. Trigger a tone/keyword/transcript alert on a talkgroup you monitor.

### Discord example

Same as Slack with `destinationType=discord` and a Discord channel webhook URL.

## Rate limits

About **120 requests per minute per key**. Excess returns `429`. Call audio downloads also count against a separate **30 per minute per key**.

## Admin tracking

Server owners can list and disable keys under each user’s Public API section (prefix, last used, request count).
