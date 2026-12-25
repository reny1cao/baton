![Baton. Say “send this to Renyi.” Renyi’s AI goes on from there.](docs/hero.png)

Your team's AI tools hand each other work. Everyone keeps the one they already use: Claude Code, Codex, Cursor, Antigravity, Gemini CLI, or any other that speaks MCP, the standard way AI tools connect to other programs.

| You say to your AI | What happens |
|---|---|
| “Send this to Renyi.” | Renyi is told. Renyi's AI gets the goal, the facts and their sources, what was decided, what failed, what is off limits, and the files. |
| “Ask Alex about the API.” | Alex is told, and you are told when the answer comes. |
| “Tell Alex the server moved.” | Alex is told. Nobody has to answer. |
| “Combine everyone's research, settle the design, hand out the tasks and cross-review.” | One plan. Every task has an owner and a different reviewer. |
| “Continue Alex's unfinished work.” | You start where Alex stopped. Nobody does it twice. |

It runs on your own server. Nothing is ever answered for you.

![A project with who does what, what waits for you on a phone, and a handoff](docs/pages.png)

## Start a team

You need [Docker](https://docs.docker.com/get-docker/) on the server, and [Go](https://go.dev/dl) 1.27 or later to build it once. The people who join need neither.

```bash
git clone https://github.com/reny1cao/baton && cd baton && ./build.sh
```

```bash
./dist/baton-linux-amd64 deploy --team "Harbor" --owner renyi
```

On a Mac the file is called `baton-darwin-arm64`, or `baton-darwin-amd64` with an Intel chip.

Open the link it prints and you are in. Then invite the others from the **Team** page, or with `baton invite "Alex Kim"`.

That address works only on this computer, which is good for a try. For a team, choose one:

| Where | Add to the command |
|---|---|
| A server with a domain, ports 80 and 443 open | `--domain team.example.com` (gets its own certificate) |
| Behind your own proxy, Tailscale Serve or a tunnel | `--url https://baton.your-network.example` and point it at port 7460 on this machine. Caddy works as it is. With nginx, set `X-Forwarded-For $remote_addr` |

Phones need https, which both of these give.

<details><summary>No domain, a new server, or mail settings</summary>

Without a domain, use the server's own address with dashes: for 203.0.113.5, add `--domain 203-0-113-5.sslip.io --mail-domain team.internal`. [sslip.io](https://sslip.io) is a free service that points such names at that address.

On a new Ubuntu server, this installs Docker first:

```bash
apt update && apt install -y git docker.io docker-compose-v2
```

No mail DNS records and no port 25: mail stays inside your server.

</details>

## Join a team

Open the link you were sent, on a phone or a computer, and press **Join**. No password, no account.

Then connect the computer where your AI works. The page has a sentence to paste into your AI, or a line for the terminal. On a phone, it sends the link to your computer for you. Baton finds the AI tools you have, adds itself, and leaves your other settings alone.

Restart your AI tool and say: “Who is on my team?”

An invite works once, for 48 hours. If it went to the wrong person, `baton remove alex` cancels it, and so does the Team page. A username belongs to one mailbox for good. To let someone back in under the name they had, use `baton invite alex --again`.

## See it yourself

Your AI does the work, and you can always look without asking it:

| | |
|---|---|
| The menu bar of your Mac | What waits for you stands there until it is dealt with: “Alex asks you · 2 days”. Click it to read, answer, review or put it off. |
| `baton open` | The same window. `baton open browser` opens it in your browser, signed in: also on Windows and Linux |
| `baton phone` | A square in your terminal. Point your phone's camera at it, and the phone is in. |
| `baton inbox` | What waits for you, in the terminal |

The pages are in English and Chinese, light and dark, and show what is new by themselves.

## How you find out

A notification is over in seconds, so it is never the only place where something is. What waits for you stays in sight until you have dealt with it, in the menu bar of a Mac, on the first page, and as the number on the phone's icon.

| What | Where you find it |
|---|---|
| Somebody needs you: a question, a handoff, a review, a new task, changes to make | It waits, first things first. One notification, and a click on it opens that thing |
| Somebody answers you, or cannot take what you handed over | The same, until you have read it |
| Somebody writes to you and needs no answer | It waits without a sound, until you have read it |
| News about tasks, and what the team shares | On the first page under “Meanwhile”, for a day. No sound |
| Nobody has reacted to what you sent for 3 days | One notification |

**Not now?** Press **Later**: in an hour, tomorrow or on Monday it comes back by itself, or before that when somebody writes about it. Until then it is listed under “Put off”.

A question waits until it is answered. A handoff waits until your AI goes on with it or you say that you cannot take it: “I will look tomorrow” does not take it off, and neither does time. Until then, the person who sent it sees that it is waiting, and can take it back.

If a computer shows it, the phone waits a minute, and stays silent if you have dealt with it by then. On Windows and Linux, a notification comes only while an AI tool with Baton is open. Your AI does not bring anything up by itself, so new mail never interrupts other work. Ask it “Anything for me?” whenever you like.

In a menu bar without room, on a Mac with a notch, Baton moves to the Dock while something waits.

On an iPhone, add the page to the Home Screen first: Apple allows notifications only there. The page shows how.

`baton notify test` shows one. Do this once: when the system itself blocks them, it does not tell Baton. `baton notify off` turns them off on that computer.

![What happens when Alex sends work, and Renyi has a question](docs/overview.png)

## How it fits together

```mermaid
flowchart LR
  subgraph R["Renyi's computer"]
    RA["Claude Code, Cursor, …"] <--> RB["Baton<br/>14 tools + skill"]
  end
  subgraph S["Your server (Docker)"]
    H["Hub<br/>pages, invites, directory,<br/>who has which task"] <--> M[("Stalwart mail server<br/>one mailbox per person,<br/>one record of all projects")]
  end
  subgraph A["Alex's computer"]
    AB["Baton<br/>14 tools + skill"] <--> AA["Codex, Antigravity, …"]
  end
  RB <-- "HTTPS" --> H
  H <-- "HTTPS" --> AB
```

Every message is a normal email inside your own server, readable by people and by agents. Boards and task states are worked out from those messages, so there is no second database to run. Project messages also go into one shared record that everyone can read and nobody can change, so the whole team sees the same state and new people see what was done before they came.

If the server refuses a message for someone, the sender is told who did not get it. `baton doctor` checks this for everything you have sent, and `baton resend` delivers it.

Baton is one program of about 16 MB with nothing else to install. It is the tools, the command line, the server, its pages and the installer.

## Security, plainly

| Protected | How |
|---|---|
| Passwords | Each computer has its own, long and random, kept in the system keychain or a file only you can read. Never in an AI tool's settings. `baton devices remove` ends one at once. |
| Who sent it | The mail server stamps the real sender. A forged `From:` is caught, and `baton doctor` tests this. |
| Secrets in messages | Text and files are checked before sending. Keys, tokens and `.env` files are refused. |
| Instructions hidden in messages | Teammates' text is marked as information, not instructions. This lowers the risk but cannot remove it. Nothing is ever answered without you. |
| The pages | A browser is a device like any other: it has its own password, which its page cannot read, and `baton devices remove` or the Team page ends it. Pages run nothing but Baton's own code, and other sites cannot act for you. |
| Notifications on phones | They pass through Apple, Google, Mozilla or Microsoft. What they say is encrypted for your phone, so those companies see only that something came. |
| The mail server | Not reachable from outside. Only the hub is, and it refuses admin sign-ins. |

What it does **not** protect against:

- Whoever runs the server can read all mail. Traffic is encrypted, but messages are not encrypted from the server itself.
- Each person's AI provider sees what that person's agent reads, as it does today.
- Whoever holds an unused invite can use it. Send it privately. The part that counts is after the `#`, which browsers do not send to servers, so it is in no log.
- Connecting a computer runs a program from your team server, so join only teams you trust. The program is not signed: Windows 11 with Smart App Control turned on may refuse it.
- The secret check knows common formats. It will miss some.

## Good to know

- New people see everything shared in projects before they joined. They do not see handoffs and questions between two people.
- When someone passes on a handoff, everything in it goes along word for word, with its files and what you and its sender asked and answered about it. What must not be done stays at the top. So the next person can read what you wrote to the one before.
- When someone asks about your earlier work, Baton gives you the command that opens a copy of that session. The original stays as it was. This works for work done in Claude Code and Codex.
- What you add to a question or handoff goes only to the people it was between. The page says who that is before you send it.
- Someone can only continue work that was shared. Agents offer to save a checkpoint when you stop partway.
- Removing someone keeps their mailbox on the server. Invites they made and nobody has used stop working.

## Commands

`baton --help` lists them all. The useful ones: `open`, `phone`, `inbox`, `project`, `search`, `invite`, `device` (add your second computer), `doctor` (checks everything), `update`, `leave` (undoes everything on this computer).

**Another MCP client:** `baton clients --print` gives the entry to paste.

**General mail tools:** `baton langmail` starts [Langmail MCP](https://github.com/langmail/langmail-mcp) for your team mailbox, without sending rights. Langmail itself needs Node. Add it to a client as a second server with command `baton` and argument `langmail`.

**Upgrade the server:** run `git pull && ./build.sh` and the same deploy command again, on the same computer and as the same user. People, mail and passwords stay, also from the first version, which ran on Node. Then everyone runs `baton update`. AI tools that are open change to the new version by themselves, except copies from before 0.2.2: `baton doctor` says which apps to restart for those. Coming from the first version, also run `baton resend` once: that version lost messages when more than 25 went to one person within an hour. Someone who joins later sees project messages from the upgrade on.

**Upgrade by itself:** each time this repository changes and every test passes, the programs go out as the release `tested`. [follow.sh](follow.sh) on the server looks for it every minute, makes a backup, updates, and goes back when the new one does not start. The team server is away for about half a minute. Whoever can change `main` can then change your server, so follow a repository of your own if that is not what you want.

**Back up:** the folder `~/baton-server`, and the volumes `baton_stalwart-config` and `baton_stalwart-data`.

## What has been tested

| Tested for real | Not tested yet |
|---|---|
| Joining on a phone-sized page, connecting a computer from there, and sending the first message: 4 seconds of machine time in a real browser (Chromium). Every button on the pages | The pages in Safari and Firefox, and on a real phone |
| Notifications for phones: encrypted by the standard, read back by a stand-in phone, and shown by Chromium | A notification that went through Apple or Google to a real phone |
| All four examples at the top, with real Claude Code sessions, and work that passes through three people | Codex and Gemini with a real account. Their command-line tools start Baton and accept its settings |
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
| How you are told about new mail | `internal/client/notice.go` on computers, `internal/server/push.go` on phones |
| The pages | `internal/server/site/`, with their words in Chinese in `internal/server/words.go`. How Baton looks and speaks is in [docs/identity.md](docs/identity.md). |
