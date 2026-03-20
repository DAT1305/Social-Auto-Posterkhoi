# NotebookLM Operator

This worker exposes the third-party `notebooklm-mcp` server over simple local HTTP so the Go app can use NotebookLM-backed tools.

## Env

- `NOTEBOOKLM_OPERATOR_HOST` default `127.0.0.1`
- `NOTEBOOKLM_OPERATOR_PORT` default `18120`
- `NOTEBOOKLM_OPERATOR_API_KEY` optional bearer token
- `NOTEBOOKLM_MCP_COMMAND` default `npx`
- `NOTEBOOKLM_MCP_ARGS` default `-y notebooklm-mcp@latest`

## Run

```bash
npm install
node main.mjs
```

## Endpoints

- `GET /healthz`
- `GET /tools`
- `POST /call`

`POST /call` body:

```json
{
  "name": "get_health",
  "arguments": {}
}
```
