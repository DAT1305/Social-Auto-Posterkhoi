# Telegram Source Collector

This worker uses a Telegram user account via MTProto to monitor public channels/groups owned by other people, then forwards new messages to the Go backend for rewrite and repost.

## Environment

- `TG_API_ID`
- `TG_API_HASH`
- `TG_PHONE` optional if the session file is already authorized
- `TG_SESSION_PATH` optional, default `./telegram-source.session`
- `BACKEND_BASE_URL` optional, default `http://127.0.0.1:18081`
- `SOURCE_INGEST_API_KEY` must match the Go service
- `RULE_REFRESH_SECONDS` optional, default `60`

## How rules work

Create mirror rules in the Go app using a source ref the worker can resolve:

- `@publicchannel`
- `t.me/publicchannel`
- numeric id if known

The worker polls `/internal/telegram-source/rules`, resolves each source ref with Telethon, listens for new messages, then POSTs them to `/internal/telegram-source/events`.

## Run

```bash
pip install -r requirements.txt
python main.py
```

On first run, Telethon asks for the login code and optionally the 2FA password.

If you already have a valid session file, point `TG_SESSION_PATH` to it and you can skip the login flow.

Example for your current workspace:

```bash
TG_SESSION_PATH=E:\tools\autocontentuploadai\your_telethon.session
```

## Current limitation

This v1 collector is text-first. It does not yet download MTProto media and re-upload it through the bot publisher, so mirrored reposts from external sources will mainly rewrite and repost text/captions.
