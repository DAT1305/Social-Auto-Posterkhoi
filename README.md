# Social Auto Poster

<div align="center">
  <img src="./assets/avata.png" alt="Social Auto Poster Avatar" width="120" />

  <h3>AI-powered cross-posting, rewriting, scheduling, and publishing for Telegram and Facebook</h3>

  <p>
    Track source channels, rewrite content with your own agent, schedule posts automatically,
    and publish to Telegram chats or Facebook Pages from a VPS-friendly Go backend.
  </p>

  <p>
    <a href="#features">Features</a> |
    <a href="#quick-start">Quick Start</a> |
    <a href="#release-install">Release Install</a> |
    <a href="#project-structure">Project Structure</a> |
    <a href="#roadmap">Roadmap</a> |
    <a href="#license">License</a>
  </p>

  <p>
    <img alt="Go" src="https://img.shields.io/badge/Go-1.24+-00ADD8?logo=go&logoColor=white">
    <img alt="Postgres" src="https://img.shields.io/badge/Postgres-17-4169E1?logo=postgresql&logoColor=white">
    <img alt="Telegram" src="https://img.shields.io/badge/Telegram-Bot%20%2B%20Telethon-26A5E4?logo=telegram&logoColor=white">
    <img alt="Facebook" src="https://img.shields.io/badge/Facebook-Graph%20API-1877F2?logo=facebook&logoColor=white">
    <img alt="License" src="https://img.shields.io/badge/License-MIT-green.svg">
  </p>
</div>

<p align="center">
  <img src="./image.jpeg" alt="Social Auto Poster Hero" width="100%" />
</p>

## Features

**Social Auto Poster** is an automation backend for teams that want to:

- monitor Telegram channels or groups
- rewrite content through an OpenAI-compatible agent
- enrich posts with workspace-specific skills and tone rules
- schedule or mirror posts automatically
- publish to Telegram destinations and Facebook Pages

It is designed for Ubuntu VPS deployment, while still being practical to develop and test locally on Windows.

### AI Content Operations

- OpenAI-compatible agent integration with custom `base_url`, `api_key`, and `model`
- skill loading from local [`skills`](./skills) for tone, compliance, and workflow behavior
- tool-calling for Telegram ops, web research, scheduling, destination selection, and Facebook actions
- long-term chat memory stored in Postgres

### Telegram Automation

- Telegram admin bot for natural-language operations and fallback commands
- Bot API publishing to groups, chats, and channels
- Telethon operator for:
  - joining public channels and groups
  - listing dialogs
  - reading latest posts
  - searching messages
  - leaving chats
- Telethon source collector for tracking external public Telegram sources

### Facebook Automation

- Facebook Page publishing through Graph API
- Facebook Page photo posting support
- Facebook Page post listing and commenting support
- optional Facebook personal publishing bridge hook for browser automation

### Scheduling and Reliability

- Postgres-backed scheduled posts, targets, jobs, and agent runs
- worker-safe scheduler with lock tokens and retry handling
- idempotent publish flow to avoid duplicates
- source event dedupe for mirrored Telegram posts

### Live Research

- bundled web operator for:
  - news search
  - web search
  - article fetching
  - readable content extraction
- useful for "find latest content and turn it into a post" workflows

## How It Works

```mermaid
flowchart LR
    A[Telegram Sources / Web Sources] --> B[Source Collector / Web Search]
    B --> C[Agent Rewrite + Skills]
    C --> D[Scheduler]
    D --> E[Telegram Publisher]
    D --> F[Facebook Page Publisher]
    D --> G[Facebook Personal Bridge]
    H[Telegram Admin Bot] --> C
    H --> D
```

## Core Workflows

### 1. Track and Repost from Telegram

- follow a public Telegram source with Telethon
- detect each new post
- rewrite it in your own style
- publish it to:
  - another Telegram chat or channel
  - a Facebook Page

### 2. Generate Fresh Posts from the Web

- ask the agent to search for the latest content
- fetch article bodies
- rewrite them with your style packs
- schedule or publish directly

### 3. Operate Everything from Telegram

Use the Telegram bot to:

- connect destinations
- inspect channels and dialogs
- mirror sources
- schedule posts
- comment on Facebook Page posts
- manage skills and memory

## Quick Start

### Requirements

- Go `1.24+`
- PostgreSQL
- Telegram bot token
- OpenAI-compatible agent endpoint
- optional:
  - Telethon API credentials
  - Facebook Graph API Page tokens

### 1. Clone and Configure

```bash
git clone https://github.com/your-org/social-auto-poster.git
cd social-auto-poster
cp .env.example .env
```

Fill the required values in [`.env.example`](./.env.example), then put your real values in `.env`.

### 2. Prepare the Database

Apply the schema:

```bash
psql "$DATABASE_URL" -f db/schema.sql
```

### 3. Start the Main Service

```bash
go run ./cmd/autocontentd
```

### 4. Optional Operators

Run the web operator if you want live web or news research:

```bash
go run ./cmd/weboperator
```

Run the NotebookLM operator if you want grounded research from NotebookLM through MCP:

```bash
cd workers/notebooklm_operator
npm install
node main.mjs
```

Run the Telegram source collector if you want to mirror public Telegram channels or groups:

```bash
python workers/telegram_source_collector/main.py
```

## Environment

The project uses two config files:

- [`.env.example`](./.env.example): safe template for setup
- `.env`: real runtime values for your machine or VPS

Main config groups:

- `APP_*`, `DATABASE_URL`, workspace defaults
- `AGENT_*`, `AGENT_SKILLS_DIR`
- `TELEGRAM_BOT_TOKEN`, `TELEGRAM_POLL_INTERVAL`
- `TG_*`, `TELEGRAM_OPS_*`, `SOURCE_INGEST_API_KEY`
- `WEB_OPERATOR_*`
- `NOTEBOOKLM_OPERATOR_*`, `NOTEBOOKLM_MCP_*`
- `FACEBOOK_GRAPH_BASE_URL`, `FACEBOOK_PAGE_TOKEN_*`
- `FACEBOOK_AUTOMATION_*`
- scheduler and publisher tuning values

## Release Install

If you want a prebuilt Ubuntu-friendly bundle instead of running Go directly:

### Build the release bundle

On the maintainer machine:

```powershell
pwsh ./scripts/release/build-release.ps1
```

This creates:

- `.dist/social-auto-poster-ubuntu-amd64-<version>/social-auto-poster`
- `.dist/social-auto-poster-ubuntu-amd64-<version>/social-auto-poster-ubuntu-amd64-<version>.tar.gz`

### Install on Ubuntu VPS

1. Upload and extract the release bundle
2. Run:

```bash
cd social-auto-poster
sudo bash ./scripts/release/install-ubuntu.sh
```

The installer will:

- place the app under `/opt/social-auto-poster`
- create Python venvs and install Telegram worker dependencies
- install NotebookLM operator dependencies with `npm`
- install `systemd` unit files
- create `/opt/social-auto-poster/app.env` from `.env.example` if it does not exist

Then:

```bash
sudo nano /opt/social-auto-poster/app.env
psql "$DATABASE_URL" -f /opt/social-auto-poster/current/db/schema.sql
sudo systemctl enable --now social-auto-poster.service
```

## Telegram Commands

The bot supports natural-language chat, but these fallback commands are also available:

- `/health`
- `/workspace`
- `/skills`
- `/system_skills`
- `/skill_installer <skill_name>`
- `/skill_creator <name> | <description> | <instructions>`
- `/channels`
- `/memory`
- `/remember <text>`
- `/forget_memory`
- `/queue`
- `/schedule <brief>`
- `/connect_telegram <name> <chat_id>`
- `/mirror_here <source_chat_id_or_ref> [rewrite_prompt]`
- `/mirror_to <source_chat_id_or_ref> <target_channel_id> [rewrite_prompt]`
- `/source_to <source_ref> <target_channel_id> [rewrite_prompt]`
- `/leave_telegram <ref>`
- `/mirrors`
- `/connect_facebook_page <name> <target_id> <token_env_key>`
- `/connect_facebook_group <name> <target_id> <token_env_key>`
- `/connect_facebook_personal <name> <profile_id>`
- `/facebook_posts <channel_id> [limit]`
- `/facebook_comment_latest <channel_id> <message>`
- `/retry <job_id>`
- `/cancel <post_id>`

## Project Structure

```text
.
|-- assets/                        Brand assets used in the README
|-- cmd/
|   |-- autocontentd/              Main service entrypoint
|   `-- weboperator/               Web and news search operator
|-- db/
|   `-- schema.sql                 Database schema
|-- internal/
|   |-- agent/                     Agent client and skills loader
|   |-- facebookops/               Facebook Page read and comment operations
|   |-- httpapi/                   Internal ingest APIs
|   |-- notebooklmops/             NotebookLM MCP operator client
|   |-- publisher/                 Telegram and Facebook publishers
|   |-- scheduler/                 Job polling, locking, retries
|   |-- service/                   Main orchestration and chat logic
|   |-- store/                     Postgres persistence
|   |-- telegrambot/               Telegram admin bot
|   |-- telegramops/               Telegram operator client
|   `-- websearch/                 Web operator client
|-- scripts/dev/                   Local development helpers
|-- skills/                        Project-level agent skills
`-- workers/
    |-- notebooklm_operator/       NotebookLM MCP HTTP bridge
    |-- telegram_operator/         Telethon operator service
    `-- telegram_source_collector/ External Telegram source watcher
```

## Deployment Notes

For a VPS setup, the typical production shape is:

- `autocontentd` under `systemd`
- `weboperator` under `systemd`
- `notebooklm_operator` under `systemd` if you want NotebookLM-backed grounded research
- `telegram_operator` under `systemd`
- `telegram_source_collector` under `systemd` if you need Telegram source tracking
- PostgreSQL locally or on a managed instance

For Facebook profile posting, deploy a separate browser automation bridge and point `FACEBOOK_AUTOMATION_BASE_URL` at it.

## Roadmap

- richer media reposting for Telegram source mirrors
- stronger Facebook source ingestion beyond publish and comment flows
- repeat schedules with cron-style expressions
- Docker and Compose deployment presets
- multi-workspace admin dashboard

## Contributing

Issues and pull requests are welcome.

If you contribute, prefer:

- focused pull requests
- reproducible bug reports
- clear environment assumptions
- tests for scheduler, service, or provider logic when behavior changes

## Security Notes

- keep `.env` out of Git
- rotate any token that has been exposed during testing
- avoid committing real Telegram, Facebook, or agent credentials

## License

This project is licensed under the [MIT License](./LICENSE).
