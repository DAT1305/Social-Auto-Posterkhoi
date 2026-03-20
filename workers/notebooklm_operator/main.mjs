import http from 'node:http';
import process from 'node:process';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

const host = process.env.NOTEBOOKLM_OPERATOR_HOST || '127.0.0.1';
const port = Number(process.env.NOTEBOOKLM_OPERATOR_PORT || '18120');
const apiKey = (process.env.NOTEBOOKLM_OPERATOR_API_KEY || '').trim();
const mcpCommand = process.env.NOTEBOOKLM_MCP_COMMAND || 'npx';
const mcpArgs = parseArgs(process.env.NOTEBOOKLM_MCP_ARGS || '-y notebooklm-mcp@latest');

class NotebookLMBridge {
  constructor() {
    this.client = null;
    this.transport = null;
    this.connecting = null;
    this.queue = Promise.resolve();
  }

  async ensureConnected() {
    if (this.client) {
      return this.client;
    }
    if (this.connecting) {
      return this.connecting;
    }
    this.connecting = this.connect();
    try {
      return await this.connecting;
    } finally {
      this.connecting = null;
    }
  }

  async connect() {
    this.transport = new StdioClientTransport({
      command: mcpCommand,
      args: mcpArgs,
      env: process.env,
    });
    this.client = new Client({ name: 'social-auto-poster-notebooklm', version: '0.1.0' }, { capabilities: {} });
    await this.client.connect(this.transport);
    return this.client;
  }

  async runExclusive(fn) {
    const next = this.queue.then(fn, fn);
    this.queue = next.catch(() => {});
    return next;
  }

  async listTools() {
    return this.runExclusive(async () => {
      const client = await this.ensureConnected();
      const response = await client.listTools();
      return (response.tools || []).map((tool) => ({
        name: tool.name,
        description: tool.description,
        input_schema: tool.inputSchema || {},
      }));
    });
  }

  async callTool(name, args = {}) {
    return this.runExclusive(async () => {
      const client = await this.ensureConnected();
      const response = await client.callTool({ name, arguments: args });
      const text = extractText(response);
      return {
        name,
        text,
        json: tryParseJSON(text),
      };
    });
  }

  async close() {
    if (this.client) {
      try {
        await this.client.close();
      } catch {}
    }
    this.client = null;
    this.transport = null;
  }
}

const bridge = new NotebookLMBridge();

const server = http.createServer(async (req, res) => {
  try {
    if (!authorized(req)) {
      return writeJSON(res, 401, { error: 'unauthorized' });
    }

    if (req.method === 'GET' && req.url === '/healthz') {
      try {
        const health = await bridge.callTool('get_health', {});
        return writeJSON(res, 200, {
          status: 'ok',
          mcp_command: mcpCommand,
          mcp_args: mcpArgs,
          notebooklm: health.json || { text: health.text },
        });
      } catch (error) {
        return writeJSON(res, 503, { status: 'error', error: error.message });
      }
    }

    if (req.method === 'GET' && req.url === '/tools') {
      const tools = await bridge.listTools();
      return writeJSON(res, 200, { tools });
    }

    if (req.method === 'POST' && req.url === '/call') {
      const payload = await readJSON(req);
      const name = typeof payload?.name === 'string' ? payload.name.trim() : '';
      const args = isPlainObject(payload?.arguments) ? payload.arguments : {};
      if (!name) {
        return writeJSON(res, 400, { error: 'name is required' });
      }
      const result = await bridge.callTool(name, args);
      return writeJSON(res, 200, result);
    }

    return writeJSON(res, 404, { error: 'not found' });
  } catch (error) {
    return writeJSON(res, 500, { error: error.message || String(error) });
  }
});

server.listen(port, host, () => {
  process.stdout.write(`notebooklm operator listening on http://${host}:${port}\n`);
});

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, async () => {
    await bridge.close();
    server.close(() => process.exit(0));
  });
}

function parseArgs(value) {
  const trimmed = String(value || '').trim();
  if (!trimmed) {
    return ['-y', 'notebooklm-mcp@latest'];
  }
  return trimmed.match(/(?:[^\s"]+|"[^"]*")+/g).map((part) => part.replace(/^"(.*)"$/, '$1'));
}

function authorized(req) {
  if (!apiKey) {
    return true;
  }
  return (req.headers.authorization || '').trim() === `Bearer ${apiKey}`;
}

function writeJSON(res, status, payload) {
  res.statusCode = status;
  res.setHeader('Content-Type', 'application/json');
  res.end(JSON.stringify(payload));
}

async function readJSON(req) {
  const chunks = [];
  for await (const chunk of req) {
    chunks.push(chunk);
  }
  if (chunks.length === 0) {
    return {};
  }
  return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

function extractText(response) {
  const content = Array.isArray(response?.content) ? response.content : [];
  const texts = [];
  for (const item of content) {
    if (item && item.type === 'text' && typeof item.text === 'string') {
      texts.push(item.text);
    }
  }
  return texts.join('\n').trim();
}

function tryParseJSON(text) {
  const trimmed = String(text || '').trim();
  if (!trimmed) {
    return null;
  }
  try {
    return JSON.parse(trimmed);
  } catch {
    return null;
  }
}

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}
