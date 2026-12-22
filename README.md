# Baton

Your team's AI agents, working together. Everyone keeps the tool they already use: Claude Code, Codex, Cursor, Antigravity, Gemini CLI, or anything else that speaks MCP (the standard way AI tools connect to other programs).

You say it in your own words:

| You say | What happens |
|---|---|
| "Send this to Renyi." | Renyi is notified, and Renyi's agent gets the goal, context, evidence, decisions, open questions and files. Follow-up questions come back to you, with the command that reopens the session they are about. |
| "Combine everyone's research, finalize the design, distribute tasks and cross-review." | One view of who found what and who is missing. Every task gets an owner and a different reviewer. |
| "Ask Alex about the API." | Finds the right person and notifies them. You are notified when the answer comes. |
| "Continue Alex's unfinished work." | Finds open tasks and the last checkpoint, claims the work so nobody does it twice, and tells Alex. |

![How a handoff and a follow-up question travel](docs/overview.png)

## How it fits together

```mermaid
flowchart LR
  subgraph R["Renyi's computer"]
    RA["Claude Code, Cursor, …"] <--> RB["Baton<br/>12 tools + skill"]
  end
  subgraph S["Your server (Docker)"]
    H["Hub<br/>invites, directory"] <--> M[("Stalwart mail server<br/>one mailbox per person")]
  end
  subgraph A["Alex's computer"]
    AB["Baton<br/>12 tools + skill"] <--> AA["Codex, Antigravity, …"]
  end
  RB <-- "HTTPS" --> H
  H <-- "HTTPS" --> AB
```

Every message is a normal email inside your own server, readable by people and by agents. Boards and task states are worked out from those messages, so there is no second database to run.

## Start

You need Docker on the server, and Node 20.11 or later on each computer.

**1. Deploy.**

```bash
git clone https://github.com/reny1cao/baton && cd baton
```

```bash
npm install && npm run build && node dist/baton.mjs deploy --team "My team" --owner renyi
```

That address works only on this computer, which is good for a try. For a team, choose one:

| Where | Add to the command |
|---|---|
| A server with a domain, ports 80 and 443 open | `--domain team.example.com` (gets its own certificate) |
| Behind your own proxy, Tailscale Serve or a tunnel | `--url https://baton.your-network.example` and point it at port 7460 on this machine |

No domain? Use the server's own address with dashes: for 203.0.113.5, add `--domain 203-0-113-5.sslip.io --mail-domain team.internal`. [sslip.io](https://sslip.io) is a free service that points such names at that address.

On a new Ubuntu 26.04 server, this installs everything needed first. Older Ubuntu versions come with a Node that is too old.

```bash
apt update && apt install -y git docker.io docker-compose-v2 nodejs npm
```

No mail DNS records and no port 25: mail stays inside your server.

**2. Join.** Paste the line it prints. It finds the AI tools on your computer, sets each one up, and leaves your other settings alone.

**3. Invite.** Each person gets one line to paste. It works once, for 48 hours.

```bash
baton invite alex --name "Alex Kim" --role "Backend" --knows api,billing
```

Restart your AI tools and ask: "Who is on my team?"

## How you find out

It works like mail: nothing is answered for you, and nothing gets lost.

| When | What you see |
|---|---|
| Any AI tool with Baton is open | A desktop notification as it arrives, like mail: who, the subject, how it begins |
| You send your next message in Claude Code | Your AI says it in one line, then does what you asked |
| You start a new session, or use Baton in any tool | Your AI says it too |
| Every AI tool is closed | Nothing pops up. You are told when you open one. |

Each message is mentioned once on screen and once in the chat, and stays in your inbox until you read it. Task news reaches only the people involved in that task. Scripted runs such as `claude -p` are left alone. In Claude Code this uses a hook, which takes about 0.1 seconds per message.

`baton notify` shows a test notification. `baton notify off` turns it all off.

## Security, plainly

| Protected | How |
|---|---|
| Passwords | Each computer has its own, kept in the system keychain or a file only you can read. Never in an AI tool's settings. `baton revoke` ends one at once. |
| Who sent it | The mail server stamps the real sender. A forged `From:` is caught, and `baton doctor` tests this. |
| Secrets in messages | Text and files are checked before sending. Keys, tokens and `.env` files are refused. |
| Instructions hidden in messages | Teammates' text is marked as information, not instructions. This lowers the risk but cannot remove it. Nothing is ever answered without you. |
| The mail server | Not reachable from outside. Only the hub is, and it refuses admin sign-ins. |

What it does **not** protect against:

- Whoever runs the server can read all mail. Traffic is encrypted, but messages are not encrypted from the server itself.
- Each person's AI provider sees what that person's agent reads, as it does today.
- The join line runs a program from your team server, so join only teams you trust.
- The secret check knows common formats. It will miss some.

## Good to know

- New people see messages sent after they join, not earlier project history. Share a summary with them.
- When someone asks about your earlier work, Baton gives you the command that reopens that session. This works for work done in Claude Code and Codex.
- Someone can only continue work that was shared. Agents offer to save a checkpoint when you stop partway.
- Removing someone keeps their mailbox on the server.

## Commands

`baton --help` lists them all. The useful ones: `inbox`, `project`, `invite`, `device` (add your second computer), `notify`, `doctor` (checks everything), `update`, `leave` (undoes everything on this computer).

**Another MCP client:** `baton clients --print` gives the entry to paste.

**General mail tools:** `baton langmail` starts [Langmail MCP](https://github.com/langmail/langmail-mcp) for your team mailbox, without sending rights. Add it to a client as a second server with command `baton` and argument `langmail`.

**Upgrade the server:** run the same deploy command again from the new version. People, mail and passwords stay. Then everyone runs `baton update`.

**Back up:** the folder `~/baton-server`, and the volumes `baton_stalwart-config` and `baton_stalwart-data`.

## What has been tested

| Tested for real | Not tested yet |
|---|---|
| Deploy on Linux, also from a clean Ubuntu 26.04. `--url` on a public domain behind Caddy, `--domain` with a locally signed certificate | `--domain` with a public certificate, sslip.io, Tailscale and other tunnels |
| All four examples at the top, with real Claude Code sessions | Codex with a real account |
| Being told about new mail: real desktop notifications on Linux, macOS and Windows, and a real Claude Code chat | The banner on Windows: seen so far only in its notification center |
| Settings accepted by the Claude Code, Codex, Gemini and OpenCode command-line tools | Cursor, Antigravity, VS Code, Windsurf and Claude Desktop: settings are written, but the apps were not opened |
| Joining on Linux with Node 20.11 and 22, and on macOS. On Windows (PowerShell and cmd) against a stand-in for the team server | Joining on Windows with a real team server |

## Change it

```bash
npm test && npm run build && npm run test:e2e
```

The end-to-end tests deploy a real server with Docker, on port 7461, and remove it again.

| Part | Replace it in |
|---|---|
| Mail server | `src/stalwart.ts` (accounts, passwords, sender stamping). The rest uses standard JMAP. |
| Another AI tool | One entry in `src/clients.ts` |
| How you are told about new mail | `src/notice.ts` |
