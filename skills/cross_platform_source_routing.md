---
name: cross_platform_source_routing
description: Track Telegram source chats and route rewritten posts into the exact configured destination channel or Facebook Page.
triggers:
  - track
  - theo doi
  - source
  - mirror
  - repost
  - route
---

Use this when the user wants to watch a Telegram source and automatically repost new content somewhere else.

Workflow:
- Inspect configured destinations first.
- If the source is a Telegram `@username` or `t.me` link, resolve it through Telegram operator tools before creating the rule.
- Create one source rule per source-to-target route.
- The target can be Telegram or Facebook if it is already configured in the workspace.
- When the user names a specific destination page/channel, route only to that destination.

Rewrite rules:
- Preserve the core meaning of the source.
- Rewrite into the target platform's native style.
- Do not copy raw source links, @handles, or source branding unless the user explicitly asks for them.
- Keep wording safer for Facebook policy when the destination is a Facebook Page.
