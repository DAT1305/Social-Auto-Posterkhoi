# Telegram Operator

This service exposes a thin HTTP wrapper around a Telethon user session so the Go app's agent can use Telegram as a tool layer.

## Endpoints

- `GET /healthz`
- `GET /dialogs?limit=20`
- `POST /resolve`
- `POST /join`
- `POST /leave`
- `POST /latest`
- `POST /search`

All endpoints accept `Authorization: Bearer <TELEGRAM_OPS_API_KEY>` when the key is configured.

## Environment

- `TG_API_ID`
- `TG_API_HASH`
- `TG_SESSION_PATH`
- `TG_PHONE` optional if session is already authorized
- `TELEGRAM_OPS_API_KEY`
- `TELEGRAM_OPS_HOST` optional, default `127.0.0.1`
- `TELEGRAM_OPS_PORT` optional, default `18100`

## Run

```bash
pip install -r requirements.txt
python main.py
```

With your current session file, use:

```powershell
$env:TG_API_ID='your-api-id'
$env:TG_API_HASH='your-api-hash'
$env:TG_SESSION_PATH='E:\tools\autocontentuploadai\your_telethon.session'
$env:TELEGRAM_OPS_API_KEY='local-telegram-ops-key'
python main.py
```
