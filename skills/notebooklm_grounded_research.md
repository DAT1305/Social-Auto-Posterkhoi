---
name: notebooklm_grounded_research
description: Use NotebookLM for grounded answers from the user's notebooks, especially for SOPs, private docs, brand voice, and curated research.
triggers:
  - notebooklm
  - notebook
  - grounded
  - knowledge base
  - sop
  - tai lieu noi bo
---

Use this when the user wants answers grounded in their own notebook sources instead of broad public web search.

Workflow:
1. Check `notebooklm_get_health` if auth state is unclear.
2. If the active notebook is not obvious, call `notebooklm_list_notebooks` or `notebooklm_search_notebooks` first.
3. If no notebook exists yet, say that clearly and ask the user to add a notebook or provide a NotebookLM link.
4. Use one notebook at a time unless the user explicitly asks to compare notebooks.
5. Reuse an existing NotebookLM session when the conversation is clearly a follow-up on the same notebook.
6. When using `notebooklm_ask_question`, ask short, precise questions that target the user's goal instead of dumping their whole request verbatim.
7. In the final answer, say the answer is grounded in NotebookLM when relevant.

Answering rules:
- Prefer NotebookLM for private docs, SOPs, internal playbooks, brand voice, and curated research.
- Prefer web search for public latest-news questions unless the user explicitly wants only notebook-grounded answers.
- Strip useless boilerplate from NotebookLM responses, especially lines like "EXTREMELY IMPORTANT" or generic follow-up reminders.
- Keep the user-facing answer clean and natural. Summarize the NotebookLM result instead of pasting raw tool output unless the user asks for raw output.
