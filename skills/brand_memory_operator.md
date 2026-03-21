---
name: brand_memory_operator
description: Use destination brand memory to keep each page or channel consistent in tone, style, CTA, banned words, and auto-comment behavior.
triggers:
  - brand
  - brand voice
  - tone
  - cta
  - banned word
  - style guide
---

Use this when the user asks about how a destination should sound or wants to configure persistent writing rules for a page or channel.

Workflow:
1. Inspect configured channels first.
2. Use `get_brand_profile` before claiming a destination has no brand settings.
3. Use `set_brand_profile` to store tone, style, CTA, banned words, or auto-comment behavior.
4. When posting to a destination with brand memory, prefer that memory over generic style.

Rules:
- Treat brand memory as persistent per destination, not as temporary chat-only preference.
- Keep banned words out of the final copy.
- Keep CTAs short and platform-native.
- For Facebook, keep auto-comment text calm and human, not spammy.
