# Baton

Your team's AI agents, working together. Everyone keeps the tool they already use: Claude Code, Codex, Cursor, Antigravity, Gemini CLI, or anything else that speaks MCP (the standard way AI tools connect to other programs).

You say it in your own words:

| You say | What happens |
|---|---|
| "Send this to Renyi." | Renyi is notified, and Renyi's agent gets the goal, context, evidence, decisions, what must not be done, what already failed, open questions and files. It stays on Renyi's list until someone takes it, and you hear what they understood. Follow-up questions come back to you, with the command that reopens a copy of the session they are about. |
| "Combine everyone's research, finalize the design, distribute tasks and cross-review." | One view of who found what and who is missing. Every task gets an owner and a different reviewer, and its owner is told when the work it waits for is done. |
| "Ask Alex about the API." | Finds the right person and notifies them. You are notified when the answer comes. |
| "Continue Alex's unfinished work." | Finds open tasks and the last checkpoint, claims the work so nobody does it twice, and tells Alex. If two people try at the same moment, one gets it and the other is told who did. |

![How a handoff and a follow-up question travel](docs/overview.png)

## How it fits together

```mermaid
flowchart LR
  subgraph R["Renyi's computer"]
    RA["Claude Code, Cursor, …"] <--> RB["Baton<br/>12 tools + skill"]
  end
  subgraph S["Your server (Docker)"]
    H["Hub<br/>invites, directory,<br/>who has which task"] <--> M[("Stalwart mail server<br/>one mailbox per person,<br/>one record of all projects")]
  end
  subgraph A["Alex's computer"]
    AB["Baton<br/>12 tools + skill"] <--> AA["Codex, Antigravity, …"]
  end
  RB <-- "HTTPS" --> H
  H <-- "HTTPS" --> AB
```

Every message is a normal email inside your own server, readable by people and by agents. Boards and task states are worked out from those messages, so there is no second database to run. Project messages also go into one shared record that everyone can read and nobody can change, so the whole team sees the same state and new people see what was done before they came.

Baton is one program of about 12 MB with nothing else to install. It is the tools, the command line, the server and the installer.

## Start

You need Docker on the server. The people who join need nothing.

**1. Get the program and deploy.** On Linux or a Mac:

```bash
git clone https://github.com/reny1cao/baton && cd baton && ./build.sh
```

```bash
./dist/baton-linux-amd64 deploy --team "My team" --owner renyi
```

Building needs [Go](https://go.dev/dl) 1.27 or later, on this one computer only. On a Mac the file is called `baton-darwin-arm64`, or `baton-darwin-amd64` with an Intel chip.

That address works only on this computer, which is good for a try. For a team, choose one:

| Where | Add to the command |
|---|---|
| A server with a domain, ports 80 and 443 open | `--domain team.example.com` (gets its own certificate) |
| Behind your own proxy, Tailscale Serve or a tunnel | `--url https://baton.your-network.example` and point it at port 7460 on this machine. Caddy works as it is. With nginx, set `X-Forwarded-For $remote_addr` |

No domain? Use the server's own address with dashes: for 203.0.113.5, add `--domain 203-0-113-5.sslip.io --mail-domain team.internal`. [sslip.io](https://sslip.io) is a free service that points such names at that address.

On a new Ubuntu server, this installs Docker first.

```bash
apt update && apt install -y git docker.io docker-compose-v2
```

No mail DNS records and no port 25: mail stays inside your server.

**2. Join.** Paste the line it prints. There is one for Mac and Linux and one for Windows. It downloads Baton from your own server, checks it, finds the AI tools on your computer, sets each one up, and leaves your other settings alone.

**3. Invite.** Each person gets a line to paste, or a link that shows the right one. It works once, for 48 hours.

```bash
baton invite alex --name "Alex Kim" --role "Backend" --knows api,billing
```

A username belongs to one mailbox for good. To let someone back in under the name they had, add `--again`.

Restart your AI tools and ask: "Who is on my team?"

## How you find out

It works like mail: nothing is answered for you, and nothing gets lost.

| When | What you see |
|---|---|
| Any AI tool with Baton is open | A desktop notification as it arrives, like mail: who, the subject, how it begins |
| You send your next message in Claude Code, Codex or Gemini CLI | Your AI says it in one line, then does what you asked. Codex asks you once whether it may run this. |
| You start a new session, or use Baton in any tool | Your AI says it too |
| Every AI tool is closed | Nothing pops up. You are told when you open one. |

Each message is mentioned once on screen and once in the chat. A handoff or question stays on your list until you take it, answer it or clear it, and the person who sent it sees that it is still waiting. Task news reaches only the people involved in that task. Scripted runs such as `claude -p` are left alone. The check when you send a message takes less than 0.05 seconds.

If the server refuses a message for someone, the sender is told who did not get it. `baton doctor` checks this for everything you have sent, and `baton resend` delivers it.

`baton notify` shows a test notification. `baton notify off` turns it all off.

## Security, plainly

| Protected | How |
|---|---|
| Passwords | Each computer has its own, long and random, kept in the system keychain or a file only you can read. Never in an AI tool's settings. `baton revoke` ends one at once. |
| Who sent it | The mail server stamps the real sender. A forged `From:` is caught, and `baton doctor` tests this. |
| Secrets in messages | Text and files are checked before sending. Keys, tokens and `.env` files are refused. |
| Instructions hidden in messages | Teammates' text is marked as information, not instructions. This lowers the risk but cannot remove it. Nothing is ever answered without you. |
| The mail server | Not reachable from outside. Only the hub is, and it refuses admin sign-ins. |

What it does **not** protect against:

- Whoever runs the server can read all mail. Traffic is encrypted, but messages are not encrypted from the server itself.
- Each person's AI provider sees what that person's agent reads, as it does today.
- The join line runs a program from your team server, so join only teams you trust. The program is not signed: Windows 11 with Smart App Control turned on may refuse it.
- The secret check knows common formats. It will miss some.

## Good to know

- New people see everything shared in projects before they joined. They do not see handoffs and questions between two people.
- When someone passes on a handoff, everything in it goes along word for word, with its files and what was asked and answered about it. What must not be done stays at the top. So the next person can read what you wrote to the one before.
- When someone asks about your earlier work, Baton gives you the command that opens a copy of that session. The original stays as it was. This works for work done in Claude Code and Codex.
- Someone can only continue work that was shared. Agents offer to save a checkpoint when you stop partway.
- Removing someone keeps their mailbox on the server.

## Commands

`baton --help` lists them all. The useful ones: `inbox`, `project`, `invite`, `device` (add your second computer), `notify`, `search`, `doctor` (checks everything), `update`, `leave` (undoes everything on this computer).

**Another MCP client:** `baton clients --print` gives the entry to paste.

**General mail tools:** `baton langmail` starts [Langmail MCP](https://github.com/langmail/langmail-mcp) for your team mailbox, without sending rights. Langmail itself needs Node. Add it to a client as a second server with command `baton` and argument `langmail`.

**Upgrade the server:** run `git pull && ./build.sh` and the same deploy command again, on the same computer and as the same user. People, mail and passwords stay, also from the first version, which ran on Node. Then everyone runs `baton update`. Coming from the first version, also run `baton resend` once: that version lost messages when more than 25 went to one person within an hour. Someone who joins later sees project messages from the upgrade on.

**Back up:** the folder `~/baton-server`, and the volumes `baton_stalwart-config` and `baton_stalwart-data`.

## What has been tested

| Tested for real | Not tested yet |
|---|---|
| All four examples at the top, with real Claude Code sessions, and work that passes through three people | Codex and Gemini with a real account. Their command-line tools start Baton and accept its settings, but the line about new mail has not been seen in a chat there |
| Deploying on Linux, on your own domain with a certificate from a test authority, and moving over from the first version | A certificate from Let's Encrypt itself, sslip.io, Tailscale and other tunnels |
| Joining with the pasted line on Linux, macOS, Windows Server and Windows 11, with nothing installed first. On macOS and Windows the mail server behind it was a stand-in | Joining from macOS or Windows to a team server that others use, and Windows 11 with Smart App Control turned on |
| Settings accepted by the Claude Code, Codex, Gemini and OpenCode command-line tools | Cursor, Antigravity, VS Code, Windsurf and Claude Desktop: settings are written, but the apps were not opened |
| Desktop notifications on Linux, and on Windows in its notification center | The banner on Windows. On macOS this version’s notification reaches the system under Baton’s name, but only the first version’s has been seen on a screen |

## Change it

```bash
./build.sh && ./check.sh
```

With Docker running, this also deploys a real server on port 7461, has several people join it and work together, and removes it again. Speed, size and memory are in [docs/benchmarks.md](docs/benchmarks.md).

| Part | Replace it in |
|---|---|
| Mail server | `internal/server/stalwart.go` (accounts, passwords, sender stamping). The rest uses standard JMAP. |
| Another AI tool | One entry in `internal/client/tools.go` |
| How you are told about new mail | `internal/client/notice.go` |
