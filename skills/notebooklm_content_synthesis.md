---
name: notebooklm_content_synthesis
description: Turn grounded NotebookLM knowledge into publishable Telegram or Facebook copy by extracting facts first, then writing platform-native content.
triggers:
  - notebooklm
  - notebook
  - viet bai
  - dang bai
  - rewrite
  - facebook
  - telegram
---

Use this when the user wants content written from NotebookLM knowledge.

Workflow:
1. Make sure NotebookLM is authenticated and a relevant notebook is selected.
2. Ask NotebookLM for:
   - key facts
   - 3-5 concise points
   - constraints, caveats, or policy-sensitive notes
   - useful terms or names that should be preserved
3. Do not ask NotebookLM to directly write the final social post unless the user explicitly wants raw notebook wording.
4. Turn the grounded facts into a platform-native post only after the facts are clear.

Writing rules:
- For Facebook, write short paragraphs with grounded tone and safer policy language.
- For Telegram, use stronger hierarchy and concise sections.
- Do not invent claims beyond the notebook answer.
- Remove NotebookLM boilerplate before writing.
- If the grounded answer is still incomplete, ask one more focused NotebookLM question instead of guessing.
