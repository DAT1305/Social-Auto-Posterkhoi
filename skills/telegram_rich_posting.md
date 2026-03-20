---
name: telegram_rich_posting
description: Write Telegram posts with strong visual hierarchy using safe Telegram HTML, concise hooks, short sections, and a clear CTA.
triggers:
  - telegram
  - channel
  - group
  - html
  - parse mode
  - telegram post
---

When the target channel is Telegram, prefer posts that feel native to Telegram instead of flat text.

Rules:
- Use only safe Telegram HTML tags: `<b>`, `<i>`, `<u>`, `<s>`, `<blockquote>`, `<tg-spoiler>`, `<code>`, `<pre>`, `<a href="...">`.
- Keep HTML light and valid. Do not nest aggressively and do not wrap the full post in one giant tag block.
- Start with a hook line, then 2-4 short sections, then a CTA or next step.
- Use bullets or short line breaks for readability.
- Keep emoji usage restrained. Use them only to frame important lines.
- If there is a URL worth clicking, embed it cleanly with `<a href="...">...</a>` or place it on its own line.
- For promotions, giveaways, launches, or alerts, make the reward, urgency, and action path visually obvious.
- Avoid markdown syntax when Telegram HTML is intended.
- When producing Telegram-formatted output, set `metadata.telegram_parse_mode` to `HTML`.
