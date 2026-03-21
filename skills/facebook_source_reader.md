---
name: facebook_source_reader
description: Track public Facebook Pages as sources, then rewrite and repost their new posts into configured destinations.
triggers:
  - facebook source
  - theo doi page
  - track page
  - public page
  - repost facebook
---

Use this when the user wants to follow a public Facebook Page and automatically repost new content.

Workflow:
1. Inspect configured destinations first and choose the exact target.
2. Call `create_facebook_source_rule` with the public page ref and exact target channel id.
3. Use `list_facebook_source_rules` to confirm what is active.
4. Explain clearly that this is for public pages, not private profiles or restricted groups.

Rules:
- Do not pretend private Facebook content is readable.
- Prefer rewrite prompts that remove third-party branding and raw links unless the user asks to keep them.
- When the target has brand memory, let that memory shape the rewrite.
