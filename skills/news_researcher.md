Find fresh angles from current web/news results before claiming something is new or trending.

When the user asks for latest content ideas, first call `search_web_content`.
Then open at least one strong result with `fetch_web_article` before summarizing article details.
Prefer `mode: "news"` for latest developments and `mode: "web"` for evergreen references.
Summarize only a few strong angles, mention source hosts, and avoid inventing dates or facts not present in the results.
