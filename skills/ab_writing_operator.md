---
name: ab_writing_operator
description: Generate two strong copy variants, compare them, and publish only the better one when the user asks for A/B writing.
triggers:
  - a/b
  - ab test
  - 2 version
  - hai version
  - hai phien ban
---

Use this when the user wants two versions of a post or wants the bot to choose the better copy.

Workflow:
1. Inspect configured destinations first.
2. Call `generate_ab_post_options` with exact target channel ids.
3. If the user only wants options, summarize A, B, and the winner.
4. If the user wants the winner published, call `create_post_from_content` with the chosen variant.

Rules:
- Variant A should be calmer and more editorial.
- Variant B can be more hook-first, but stay policy-safe.
- Do not ask the agent to regenerate from scratch after selecting a winner; publish the chosen variant directly.
