import asyncio
import json
import logging
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

from telethon import TelegramClient
from telethon.errors import FloodWaitError, SessionPasswordNeededError
from telethon.tl.functions.channels import JoinChannelRequest


logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("telegram-operator")


API_ID = int(os.environ["TG_API_ID"])
API_HASH = os.environ["TG_API_HASH"]
SESSION_PATH = os.environ.get("TG_SESSION_PATH", "./telegram-operator.session")
PHONE = os.environ.get("TG_PHONE", "").strip()
API_KEY = os.environ.get("TELEGRAM_OPS_API_KEY", "")
HOST = os.environ.get("TELEGRAM_OPS_HOST", "127.0.0.1")
PORT = int(os.environ.get("TELEGRAM_OPS_PORT", "18100"))


def ensure_authorized(client: TelegramClient) -> None:
    async def _inner() -> None:
        await client.connect()
        if not await client.is_user_authorized():
            if not PHONE:
                raise RuntimeError("TG_PHONE is required when the Telethon session is not already authorized")
            await client.send_code_request(PHONE)
            code = input("Telegram login code: ").strip()
            try:
                await client.sign_in(PHONE, code)
            except SessionPasswordNeededError:
                password = input("Telegram 2FA password: ").strip()
                await client.sign_in(password=password)
        await client.disconnect()

    asyncio.run(_inner())


def with_client(coro_factory):
    async def _runner():
        client = TelegramClient(SESSION_PATH, API_ID, API_HASH)
        await client.connect()
        if not await client.is_user_authorized():
            raise RuntimeError("Telethon session is not authorized")
        try:
            return await coro_factory(client)
        finally:
            await client.disconnect()

    return asyncio.run(_runner())


def normalize_ref(value: str) -> str:
    raw = (value or "").strip()
    if raw.startswith("https://t.me/"):
        return raw.replace("https://t.me/", "@", 1)
    if raw.startswith("http://t.me/"):
        return raw.replace("http://t.me/", "@", 1)
    if raw.startswith("t.me/"):
        return raw.replace("t.me/", "@", 1)
    return raw


def dialog_payload(entity) -> dict:
    title = getattr(entity, "title", "") or getattr(entity, "first_name", "") or ""
    username = getattr(entity, "username", "") or ""
    entity_id = int(getattr(entity, "id", 0))
    ref = f"@{username}" if username else str(entity_id)
    entity_type = entity.__class__.__name__.lower()
    if "channel" in entity_type:
        kind = "channel"
    elif "chat" in entity_type:
        kind = "group"
    elif "user" in entity_type:
        kind = "user"
    else:
        kind = "telegram"
    return {
        "id": entity_id,
        "ref": ref,
        "title": title,
        "username": username,
        "type": kind,
    }


def message_payload(message) -> dict:
    return {
        "id": int(message.id),
        "text": (message.message or "").strip(),
        "date": message.date.isoformat() if message.date else "",
    }


class Handler(BaseHTTPRequestHandler):
    server_version = "TelegramOperator/1.0"

    def do_GET(self):
        if not self.authorized():
            self.write_json(401, {"error": "unauthorized"})
            return

        parsed = urlparse(self.path)
        if parsed.path == "/healthz":
            self.write_json(200, {"status": "ok"})
            return
        if parsed.path == "/dialogs":
            params = parse_qs(parsed.query)
            limit = int(params.get("limit", ["20"])[0])
            try:
                dialogs = with_client(lambda client: self._list_dialogs(client, limit))
                self.write_json(200, {"dialogs": dialogs})
            except Exception as exc:
                self.write_json(500, {"error": str(exc)})
            return

        self.write_json(404, {"error": "not found", "path": self.path})

    def do_POST(self):
        if not self.authorized():
            self.write_json(401, {"error": "unauthorized"})
            return

        parsed = urlparse(self.path)
        path = (parsed.path or "").rstrip("/") or "/"
        body = self.read_json()
        if body is None:
            self.write_json(400, {"error": "invalid json"})
            return

        try:
            if path == "/resolve":
                ref = normalize_ref(body.get("ref", ""))
                dialog = with_client(lambda client: self._resolve_chat(client, ref))
                self.write_json(200, dialog)
                return
            if path == "/join":
                ref = normalize_ref(body.get("ref", ""))
                dialog = with_client(lambda client: self._join_chat(client, ref))
                self.write_json(200, dialog)
                return
            if path == "/leave":
                ref = normalize_ref(body.get("ref", ""))
                dialog = with_client(lambda client: self._leave_chat(client, ref))
                self.write_json(200, dialog)
                return
            if path == "/latest":
                ref = normalize_ref(body.get("ref", ""))
                limit = int(body.get("limit", 5))
                messages = with_client(lambda client: self._latest_messages(client, ref, limit))
                self.write_json(200, {"messages": messages})
                return
            if path == "/search":
                ref = normalize_ref(body.get("ref", ""))
                query = (body.get("query", "") or "").strip()
                limit = int(body.get("limit", 10))
                messages = with_client(lambda client: self._search_messages(client, ref, query, limit))
                self.write_json(200, {"messages": messages})
                return
        except FloodWaitError as exc:
            self.write_json(429, {"error": f"telegram flood wait {exc.seconds}s"})
            return
        except Exception as exc:
            self.write_json(500, {"error": str(exc)})
            return

        self.write_json(404, {"error": "not found", "path": self.path, "normalized_path": path})

    async def _list_dialogs(self, client: TelegramClient, limit: int):
        dialogs = []
        async for dialog in client.iter_dialogs(limit=limit):
            dialogs.append(dialog_payload(dialog.entity))
        return dialogs

    async def _resolve_chat(self, client: TelegramClient, ref: str):
        entity = await client.get_entity(ref)
        return dialog_payload(entity)

    async def _join_chat(self, client: TelegramClient, ref: str):
        entity = await client.get_entity(ref)
        join_error = None
        if ref.startswith("@") or getattr(entity, "username", None):
            try:
                await client(JoinChannelRequest(entity))
            except Exception as exc:
                join_error = exc
        if not await self._is_in_dialogs(client, int(getattr(entity, "id", 0))):
            if join_error is not None:
                raise join_error
            raise RuntimeError(f"join could not be verified for {ref}; chat is still not present in dialogs")
        return dialog_payload(entity)

    async def _leave_chat(self, client: TelegramClient, ref: str):
        entity = await client.get_entity(ref)
        try:
            await client.delete_dialog(entity)
        except Exception:
            pass
        return dialog_payload(entity)

    async def _latest_messages(self, client: TelegramClient, ref: str, limit: int):
        entity = await client.get_entity(ref)
        messages = []
        async for msg in client.iter_messages(entity, limit=limit):
            messages.append(message_payload(msg))
        return messages

    async def _search_messages(self, client: TelegramClient, ref: str, query: str, limit: int):
        entity = await client.get_entity(ref)
        messages = []
        async for msg in client.iter_messages(entity, search=query, limit=limit):
            messages.append(message_payload(msg))
        return messages

    async def _is_in_dialogs(self, client: TelegramClient, entity_id: int) -> bool:
        async for dialog in client.iter_dialogs():
            if int(getattr(dialog.entity, "id", 0)) == entity_id:
                return True
        return False

    def authorized(self) -> bool:
        if not API_KEY:
            return True
        return self.headers.get("Authorization", "").strip() == f"Bearer {API_KEY}"

    def read_json(self):
        length = int(self.headers.get("Content-Length", "0"))
        try:
            return json.loads(self.rfile.read(length) if length > 0 else b"{}")
        except json.JSONDecodeError:
            return None

    def write_json(self, status: int, payload: dict):
        raw = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, fmt: str, *args):
        log.info("%s - %s", self.address_string(), fmt % args)


if __name__ == "__main__":
    ensure_authorized(TelegramClient(SESSION_PATH, API_ID, API_HASH))
    server = ThreadingHTTPServer((HOST, PORT), Handler)
    log.info("telegram operator listening on http://%s:%s", HOST, PORT)
    server.serve_forever()
