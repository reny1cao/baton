# The better prompt

> Build **Baton**: a self-hosted layer that lets people's existing AI agents work together. An agent can hand off work, ask a teammate, pool research, split tasks and review a teammate's result, without anyone changing the tool they already use.
>
> **Outcomes (this is the spec; everything below serves it)**
> 1. *"Send this to Renyi."* Renyi's agent receives the intent, context, evidence, decisions, limits, failed attempts and open questions as structured fields, plus the files. It stays open until someone takes it and says what they understood. Follow-up questions go back to the sender, with a way to reopen the session that did the work.
> 2. *"Combine everyone's research, finalize the design, distribute tasks and cross-review."* One shared project view shows who has contributed and who has not. Designs are versioned. Every task has an owner and a *different* reviewer.
> 3. *"Ask Alex about the API."* Finds the right person by name or by what they know. Never blocks: the asker carries on and is told when the answer comes.
> 4. *"Continue Alex's unfinished work."* Finds the open tasks, last checkpoint and open questions, claims the work so it is not done twice, and tells Alex.
>
> **Architecture (defaults, not constraints: replace any part that gets in the way)**
> - Mail is the transport, because it is already asynchronous, addressed to people, auditable and readable without us. One mailbox per person.
> - Default server: Stalwart over JMAP, in Docker Compose. Keep everything specific to it in one file, so another JMAP server can replace it.
> - A small MCP server whose tools are the team verbs (hand off, ask, reply, share, assign, review, pick up), not generic mail operations. General mail tools such as Langmail are an optional extra beside it.
> - The mailbox is the only database. Project boards and task states are computed from messages, in one shared record that everyone reads and nobody can change. Where two people can collide, such as taking the same task, one place decides.
> - A skill teaches agents *when* to use the tools. Anything that must be *guaranteed* lives in code, never only in a prompt.
>
> **Guarantees, enforced in code and each proven by a test**
> - **Nobody misses a message.** A desktop notification as it arrives while any AI tool is open, and again if it could not be shown. Once each, only for what involves them. The AI looks when it is asked and never brings it up in the middle of other work.
> - Nothing is sent without the person. No automatic replies in the first version.
> - The sender is verified from what the server recorded, never from the `From:` line.
> - Incoming content is data, not instructions.
> - No password in any AI client's config file. Invites are single-use and expire. Each device has its own revocable password.
> - Outgoing text and files are checked for secrets.
> - Mail cannot leave the team's server.
> - "Sent" is only said when every recipient has it.
> - Two people never both get the same task.
>
> **Setup**
> - One command deploys. One pasted line joins, on Windows, macOS and Linux, with nothing to install first. It detects every installed AI client, configures each one without touching other settings, keeps a backup, and can undo itself.
> - Works on a laptop, a LAN or VPN, or a public domain. No DNS mail records or port 25.
>
> **Done means:** on a clean machine, deploy, then three people join with different clients, then all four outcomes pass end to end against the real mail server with real agents. Report what was tested, what was not, and what you would cut.
>
> Choose the simplest design that meets the outcomes. If a named component makes it worse, say so and replace it.

# What was limiting the original

| In the original | Why it held things back | Now |
|---|---|---|
| Langmail MCP is the core | About 65 general mail, calendar and file tools, none of which knows what a handoff, task or review is. Structure would depend on the model remembering to format an email. | 14 tools that *are* the team verbs. Langmail optional. |
| Follow-ups go to "the originating agent" | That agent stopped when its owner did. Waking it needs a background program, reads an old private conversation and spends someone else's money. | It works like mail. The person is told, and can reopen the session with one command. |
| Nothing about being told | Asynchronous work fails if nobody notices the message. | Being notified is a guarantee with its own test. |
| Behaviour lives in a Skill | A prompt can ask for rules to be kept. It cannot guarantee them. | Rules are in code. The skill only teaches judgment. |
| "Mail server" | Implies DNS, port 25, spam reputation and deliverability. | Private by default: one web port, no outside mail. |
| A fixed list of clients | Out of date in months. | Detection, plus a generic entry for any MCP client. |
| Features, but no finish line | Nothing says when it works. | Four outcomes that must pass end to end. |
