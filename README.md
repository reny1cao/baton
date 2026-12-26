![Baton. Say “send this to Renyi.” Renyi’s AI goes on from there.](docs/hero.png)

You, the people you work with, and everybody's AI hand each other work. Everyone keeps the one they already use: Claude Code, Codex, Cursor, Antigravity, Gemini CLI, or any other that speaks MCP, the standard way AI tools connect to other programs.

| You say to your AI | What happens |
|---|---|
| “Send this to Renyi.” | Renyi is told. Renyi's AI gets the goal, the facts and their sources, what was decided, what failed, what is off limits, and the files. |
| “Ask Alex about the API.” | Alex is told, and you are told when the answer comes. |
| “Tell Alex the server moved.” | Alex is told. Nobody has to answer. |
| “Combine everyone's research, settle the design, hand out the tasks and cross-review.” | One plan. Every task has an owner and a different reviewer. |
| “Continue Alex's unfinished work.” | You start where Alex stopped. Nobody does it twice. |

People see all of it as an ordinary chat, by project and by person, in the menu bar of a Mac, beside the clock of Windows, and on a phone. It runs on your own server. Nothing is ever answered for you.

![A conversation about a handoff, on a Mac and on a phone](docs/pages.png)

## Run a server

You need [Docker](https://docs.docker.com/get-docker/) on the server, and [Go](https://go.dev/dl) 1.27 or later to build it once. The people who join need neither.

```bash
git clone https://github.com/reny1cao/baton && cd baton && ./build.sh
```

```bash
./dist/baton-linux-amd64 deploy --team "Harbor" --owner renyi
```

On a Mac the file is called `baton-darwin-arm64`, or `baton-darwin-amd64` with an Intel chip.

Open the link it prints and you are in. One person does this. Everybody else only needs an invite.

That address works only on this computer, which is good for a try. For others to reach it, choose one:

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

## Invite people

Choose **Invite someone** in the menu at the top, or run `baton invite "Alex Kim"`, and send the link. Anybody can invite, not only whoever runs the server.

Whoever opens it, on a phone or a computer, writes their name and is in the conversation with you. No password, no account, and nothing to set up.

- **You see only people you have to do with:** who invited you, whom you invited, and everyone in the same projects. There is no list of all people, and no search for strangers.
- **A project is a group.** Anybody can begin one, add people they know to one they are in, and leave it. A link can also lead right into a project.
- **Whoever is added sees what was said and shared there before,** because that is what they go on from. They see nothing of any other project.

If you work with an AI, connect the computer that it runs on: choose **Connect the AI on this computer** in the menu there, or on a phone **Add a computer**, which gives you a link to open on it. The page has a line for the terminal, or a sentence to paste into your AI. Baton finds the AI tools you have, adds itself, and leaves your other settings alone.

Restart your AI tool and say: “Who do I know on Baton?”

An invite works once, for 48 hours. If it went to the wrong person, `baton remove alex` cancels it, and so does the page **People and devices**. Whoever runs the server can remove a person with the same command, and `baton team --all` shows them everyone. A username belongs to one mailbox for good. To let someone back in under the name they had, they use `baton invite alex --again`.

## See it yourself

The same conversations are a chat: one for each project and one for each person. Baton is where you already look.

| | |
|---|---|
| Mac | In the menu bar, with the number of new messages. A click opens a small window under it |
| Windows | Beside the clock, the same. Windows 11 hides new icons behind **^**: drag Baton out once, or open it from the Start menu |
| iPhone, Android | `baton phone` shows a square in your terminal. Point the camera at it, and the phone is in. An iPhone wants the page on its Home Screen before it shows notifications, and the page says how |
| Any browser | `baton open browser` |

A notification has the message in it. Answer there, or click it and the conversation opens.

- **Sent, delivered, seen.** Under your last message, as in any messenger. Whether and when somebody answers is up to them: Baton does not chase anyone.
- **A project's chat rings only for @you.** Everything else in it waits without a sound. A message to you alone always rings.
- **Work comes as a message** with its goal, its state, its files and what must not be done. Tell your AI “continue what Renyi sent me”, and it goes on from there. The sender sees who has it.

If your computer shows a message, the phone waits a minute, and stays silent if you have seen it by then. When you are not at the computer, the phone rings at once.

The pages are in English and Chinese, light and dark.

`baton notify test` shows a notification. Do this once: when the system itself blocks them, it does not tell Baton. `baton notify off` turns them off on that computer.

![What happens when Alex sends work, and Renyi has a question](docs/overview.png)

## How it fits together

```mermaid
flowchart LR
  subgraph R["Renyi's computer"]
    RA["Claude Code, Cursor, …"] <--> RB["Baton<br/>app, tools + skill"]
  end
  subgraph S["Your server (Docker)"]
    H["Hub<br/>pages, invites, directory,<br/>who has which task"] <--> M[("Stalwart mail server<br/>one mailbox per person,<br/>a record of the projects")]
  end
  subgraph A["Alex's computer"]
    AB["Baton<br/>app, tools + skill"] <--> AA["Codex, Antigravity, …"]
  end
  RB <-- "HTTPS" --> H
  H <-- "HTTPS" --> AB
```

Every message is a normal email inside your own server, readable by people and by agents. Boards and task states are worked out from those messages, so there is no second database to run. What is said in a project also goes into a record that only the hub can read and nobody can change. From it the hub gives each person what belongs to their projects, so all in a project see the same state, and whoever comes later sees what was done before. The hub also knows who knows whom, and refuses messages to anybody else.

If the server refuses a message for someone, the sender is told who did not get it. `baton doctor` checks this for everything you have sent, and `baton resend` delivers it.

Baton is one program of about 16 MB with nothing else to install. It is the tools, the command line, the server, its pages and the installer.

## Security, plainly

| Protected | How |
|---|---|
| Passwords | Each computer has its own, long and random, kept in the system keychain or a file only you can read. Never in an AI tool's settings. `baton devices remove` ends one at once. |
| Who sent it | The mail server stamps the real sender. A forged `From:` is caught, and `baton doctor` tests this. |
| Secrets in messages | Text and files are checked before sending. Keys, tokens and `.env` files are refused. |
| Instructions hidden in messages | What others write is marked as information, not instructions. This lowers the risk but cannot remove it. Nothing is ever answered without you. |
| The pages | A browser is a device like any other: it has its own password, which its page cannot read, and `baton devices remove` or the page People and devices ends it. Pages run nothing but Baton's own code, and other sites cannot act for you. |
| Notifications on phones | They pass through Apple, Google, Mozilla or Microsoft. What they say is encrypted for your phone, so those companies see only that something came. |
| The mail server | Not reachable from outside. Only the hub is, and it refuses admin sign-ins. |

What it does **not** protect against:

- Whoever runs the server can read all mail. Traffic is encrypted, but messages are not encrypted from the server itself.
- Each person's AI provider sees what that person's agent reads, as it does today.
- Whoever holds an unused invite can use it. Send it privately. The part that counts is after the `#`, which browsers do not send to servers, so it is in no log.
- Connecting a computer runs a program from your server, so join only a server you trust. The program is not signed: Windows 11 with Smart App Control turned on may refuse it.
- The secret check knows common formats. It will miss some.

## Good to know

- Whoever is added to a project sees everything that was said and shared in it before. Nobody else sees any of it, nor what two people wrote to each other.
- When work from a project is about to go to somebody who is not in it, Baton stops and has your AI ask you first.
- When someone passes on a handoff, everything in it goes along word for word, with its files and what you and its sender asked and answered about it. What must not be done stays at the top. So the next person can read what you wrote to the one before.
- When someone asks about your earlier work, Baton gives you the command that opens a copy of that session. The original stays as it was. This works for work done in Claude Code and Codex.
- What you add to a question or handoff goes only to the people it was between. The page says who that is before you send it.
- Someone can only continue work that was shared. Agents offer to save a checkpoint when you stop partway.
- Removing someone keeps their mailbox on the server. Invites they made and nobody has used stop working.

## Commands

`baton --help` lists them all. The useful ones: `open`, `phone`, `inbox`, `project`, `search`, `invite`, `device` (add your second computer), `doctor` (checks everything), `update`, `leave` (undoes everything on this computer).

**Another MCP client:** `baton clients --print` gives the entry to paste.

**General mail tools:** `baton langmail` starts [Langmail MCP](https://github.com/langmail/langmail-mcp) for your Baton mailbox, without sending rights. Langmail itself needs Node. Add it to a client as a second server with command `baton` and argument `langmail`.

**Upgrade the server:** run `git pull && ./build.sh` and the same deploy command again, on the same computer and as the same user. People, mail and passwords stay, also from the first version, which ran on Node. Then everyone runs `baton update`. AI tools that are open change to the new version by themselves, except copies from before 0.2.2: `baton doctor` says which apps to restart for those. Coming from the first version, also run `baton resend` once: that version lost messages when more than 25 went to one person within an hour. Coming from before 0.4, when a server was one team: they all go on knowing each other, every project keeps the people it had, and nobody who comes later is put into one by itself. A computer that is not updated yet can go on writing to these people, but shows only what came to it directly.

**Upgrade by itself:** each time this repository changes and every test passes, the programs go out as the release `tested`. [follow.sh](follow.sh) on the server looks for it every minute, makes a backup, updates, and goes back when the new one does not start. The server is away for about half a minute. Whoever can change `main` can then change your server, so follow a repository of your own if that is not what you want.

**Back up:** the folder `~/baton-server`, and the volumes `baton_stalwart-config` and `baton_stalwart-data`.

## What has been tested

| Tested for real | Not tested yet |
|---|---|
| The conversations with several people at once in Chromium: sending, seeing, files, search, and what happens when the connection is slow, breaks, or comes back | Firefox, and Safari outside a simulator |
| Android 15 in an emulator, with the real Chrome: a notification through Google, answering in it, and the way from there to the conversation | A phone in somebody's hand |
| An iPhone in Apple's simulator (iOS 26): the way to the Home Screen as the page explains it | Notifications on an iPhone |
| The app beside the clock on Windows 11 and Windows Server, and in the menu bar on macOS: a notification, answering in it, the conversation behind it, setting it up and removing it | A person's own computer over days |
| All four examples at the top, with real Claude Code sessions, and work that passes through three people | Codex and Gemini with a real account. Their command-line tools start Baton and accept its settings |
| Deploying on Linux, on your own domain with a certificate from a test authority, and moving over from the first version | A certificate from Let's Encrypt itself, sslip.io, Tailscale and other tunnels |
| Joining with the pasted line on Linux, macOS, Windows Server and Windows 11, with nothing installed first. On macOS and Windows the mail server behind it was a stand-in | Joining from macOS or Windows to a server that others use, and Windows 11 with Smart App Control turned on |
| Settings accepted by the Claude Code, Codex, Gemini and OpenCode command-line tools | Cursor, Antigravity, VS Code, Windsurf and Claude Desktop: settings are written, but the apps were not opened |
| Notifications on the desktop of Linux | |

These run again by themselves when the part changes: [test/](test), [Desk](.github/workflows/desk.yml) and [Phone](.github/workflows/phone.yml).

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
