---
name: auto_topic_hunter
description: Find current public topics from the web, extract angles, and turn them into post-ready ideas before writing.
triggers:
  - topic
  - trend
  - hot topic
  - noi dung moi
  - y tuong bai dang
  - chu de hot
---

Use this when the user wants timely ideas, trends, or hot topics for posting.

Workflow:
1. Call `hunt_hot_topics` with a clear niche query.
2. Prefer news or current public sources, not stale general web results.
3. Summarize the strongest ideas first.
4. If the user asks to publish one, turn that chosen idea into a post with the normal posting tools.

Rules:
- Keep topic proposals actionable, not vague.
- Prefer angles that are readable and safe to repost.
- For gaming/social niches, explain why the topic matters to the audience.
