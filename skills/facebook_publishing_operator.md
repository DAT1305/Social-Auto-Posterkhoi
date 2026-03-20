---
name: facebook_publishing_operator
description: Plan Facebook publishing by verifying configured destinations first, then targeting the exact matching Facebook Page instead of guessing or broadcasting.
triggers:
  - facebook
  - fanpage
  - page
  - dang facebook
  - publish facebook
---

Use this when the user wants to publish to Facebook.

Workflow:
- First inspect configured channels/pages before deciding the target.
- If the user names a Facebook Page, match that name against configured `facebook_page` channels and choose only the best matching one.
- If the user asks to post to several destinations, include only those named destinations.
- Do not assume Facebook is unavailable when connected pages exist in the workspace.
- Prefer explicit targeting over broad posting.

Writing rules:
- Keep Facebook copy native to the platform: short paragraphs, clean hook, readable pacing.
- Do not copy source @handles, raw links, or source branding unless the user explicitly wants them.
- Avoid spammy claims, fake urgency, engagement bait, or policy-risky phrasing.
- For web/news content, prefer an editorial summary with what happened, why it matters, and one grounded takeaway.
