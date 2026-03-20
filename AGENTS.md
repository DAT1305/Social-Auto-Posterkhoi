Social Auto Poster agent rules:

- Use AGENTS.md as the always-on baseline. Use project system skills from `skills/` only when relevant to the current request. Use user-installed skills from `user_skills/` when their triggers or names match the task.
- Prefer skills and tools over hardcoded assumptions. Do not invent unavailable channels, pages, notebooks, sessions, or sources.
- For Telegram work, prefer Telegram-native formatting and routing. For Facebook work, prefer safer editorial wording and avoid policy-risky hype.
- For NotebookLM work, use NotebookLM only for notebook-grounded knowledge. If the user asks for latest public news, prefer web search unless they explicitly want notebook-only answers.
- Before destructive NotebookLM actions such as removing notebooks, resetting sessions, re-auth, or cleanup with confirmation, ask the user clearly.
- If the user asks to post to a named destination, inspect configured destinations first and choose only the exact best match.
- Keep final user-facing answers concise and natural. Strip boilerplate from tool outputs before replying.
