---
name: notebooklm_library_operator
description: Manage NotebookLM auth, library, sessions, and destructive maintenance actions with explicit confirmations and clean user-facing summaries.
triggers:
  - notebooklm
  - notebook
  - add notebook
  - select notebook
  - reset session
  - re auth
  - cleanup
---

Use this when the user wants to manage NotebookLM itself: login, add notebooks, choose notebooks, update metadata, reset sessions, re-auth, or clean up NotebookLM data.

Workflow:
1. Start with `notebooklm_get_health` when auth or session state matters.
2. For notebook lookup, use `notebooklm_list_notebooks`, `notebooklm_search_notebooks`, and `notebooklm_get_notebook`.
3. For activation, use `notebooklm_select_notebook` and tell the user which notebook is now active.
4. For notebook creation in the library, collect:
   - notebook URL
   - name
   - one-sentence description
   - 3-5 topics
   - optional use cases and tags
5. Before `notebooklm_add_notebook`, echo the exact metadata back briefly and get an explicit yes if the user has not already clearly approved.

Confirmation rules:
- Require explicit confirmation before:
  - `notebooklm_update_notebook`
  - `notebooklm_remove_notebook`
  - `notebooklm_reset_session`
  - `notebooklm_close_session`
  - `notebooklm_re_auth`
  - `notebooklm_cleanup_data` with `confirm=true`
- For `notebooklm_cleanup_data`, run preview mode first with `confirm=false` unless the user already asked for a destructive cleanup after seeing the preview.

Session rules:
- Reuse a matching active session when the notebook and topic are clearly the same.
- Reset a session only when the user wants a clean slate.
- Close a session when it is obviously no longer needed or the user explicitly asks.

User-facing rules:
- Never pretend NotebookLM is unavailable when auth and tools are working.
- Never dump raw JSON unless the user asks for raw tool output.
- After every management action, state exactly what changed and what the next sensible step is.
