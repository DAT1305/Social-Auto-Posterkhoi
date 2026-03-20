import asyncio
import json
import logging
import os
from dataclasses import dataclass
from typing import Dict, List

import httpx
from telethon import TelegramClient, events
from telethon.errors import SessionPasswordNeededError


logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("telegram-source-collector")


@dataclass
class SourceRule:
    source_ref: str
    source_chat_name: str
    source_chat_type: str
    target_channel_id: str
    enabled: bool
    rewrite_prompt: str


class BackendClient:
    def __init__(self, base_url: str, api_key: str) -> None:
        self.base_url = base_url.rstrip("/")
        self.headers = {"Authorization": f"Bearer {api_key}"}
        self.client = httpx.AsyncClient(timeout=30.0, headers=self.headers)

    async def fetch_rules(self) -> List[SourceRule]:
        resp = await self.client.get(f"{self.base_url}/internal/telegram-source/rules")
        resp.raise_for_status()
        data = resp.json()
        return [SourceRule(**item) for item in data.get("rules", []) if item.get("enabled")]

    async def publish_event(
        self,
        source_chat_id: str,
        source_chat_name: str,
        source_chat_type: str,
        source_message_id: int,
        text: str,
        image_refs: List[str],
    ) -> None:
        payload = {
            "source_chat_id": source_chat_id,
            "source_chat_name": source_chat_name,
            "source_chat_type": source_chat_type,
            "source_message_id": source_message_id,
            "text": text,
            "image_refs": image_refs,
        }
        resp = await self.client.post(f"{self.base_url}/internal/telegram-source/events", json=payload)
        resp.raise_for_status()


class Collector:
    def __init__(self) -> None:
        self.api_id = int(os.environ["TG_API_ID"])
        self.api_hash = os.environ["TG_API_HASH"]
        self.phone = os.environ.get("TG_PHONE", "").strip()
        self.session_path = os.environ.get("TG_SESSION_PATH", "./telegram-source.session")
        self.backend = BackendClient(
            os.environ.get("BACKEND_BASE_URL", "http://127.0.0.1:18081"),
            os.environ["SOURCE_INGEST_API_KEY"],
        )
        self.refresh_interval = int(os.environ.get("RULE_REFRESH_SECONDS", "60"))
        self.client = TelegramClient(self.session_path, self.api_id, self.api_hash)
        self.entity_to_source_ref: Dict[int, str] = {}

    async def start(self) -> None:
        await self.client.connect()
        if not await self.client.is_user_authorized():
            if not self.phone:
                raise RuntimeError("TG_PHONE is required when the Telethon session is not already authorized")
            await self.client.send_code_request(self.phone)
            code = input("Telegram login code: ").strip()
            try:
                await self.client.sign_in(self.phone, code)
            except SessionPasswordNeededError:
                password = input("Telegram 2FA password: ").strip()
                await self.client.sign_in(password=password)

        await self.refresh_rules()
        self.client.add_event_handler(self.on_new_message, events.NewMessage())
        asyncio.create_task(self.refresh_loop())
        log.info("collector started")
        await self.client.run_until_disconnected()

    async def refresh_loop(self) -> None:
        while True:
            try:
                await self.refresh_rules()
            except Exception as exc:
                log.exception("failed to refresh rules: %s", exc)
            await asyncio.sleep(self.refresh_interval)

    async def refresh_rules(self) -> None:
        rules = await self.backend.fetch_rules()
        entity_map: Dict[int, str] = {}
        for rule in rules:
            source_ref = normalize_source_ref(rule.source_ref)
            if not source_ref:
                continue
            try:
                entity = await self.client.get_entity(source_ref)
            except Exception as exc:
                log.warning("cannot resolve source %s: %s", source_ref, exc)
                continue
            entity_map[int(entity.id)] = rule.source_ref
        self.entity_to_source_ref = entity_map
        log.info("watching %d Telegram sources", len(self.entity_to_source_ref))

    async def on_new_message(self, event: events.NewMessage.Event) -> None:
        chat = await event.get_chat()
        if chat is None:
            return

        chat_id = int(getattr(chat, "id", 0))
        source_ref = self.entity_to_source_ref.get(chat_id)
        if not source_ref:
            return

        text = (event.raw_text or "").strip()
        source_chat_name = getattr(chat, "title", "") or getattr(chat, "username", "") or ""
        source_chat_type = infer_chat_type(chat)

        # Media repost from MTProto to Bot API is not handled yet; keep text-first ingestion.
        image_refs: List[str] = []

        try:
            await self.backend.publish_event(
                source_chat_id=source_ref,
                source_chat_name=source_chat_name,
                source_chat_type=source_chat_type,
                source_message_id=int(event.id),
                text=text,
                image_refs=image_refs,
            )
            log.info("forwarded source message %s from %s", event.id, source_ref)
        except Exception as exc:
            log.exception("failed to forward source message: %s", exc)


def normalize_source_ref(value: str) -> str:
    raw = (value or "").strip()
    if not raw:
        return ""
    if raw.startswith("https://t.me/"):
        raw = raw.replace("https://t.me/", "@", 1)
    if raw.startswith("http://t.me/"):
        raw = raw.replace("http://t.me/", "@", 1)
    if raw.startswith("t.me/"):
        raw = raw.replace("t.me/", "@", 1)
    return raw


def infer_chat_type(chat) -> str:
    class_name = chat.__class__.__name__.lower()
    if "channel" in class_name:
        return "channel"
    if "chat" in class_name:
        return "group"
    return "telegram"


if __name__ == "__main__":
    asyncio.run(Collector().start())
