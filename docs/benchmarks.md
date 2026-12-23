# Measurements

Old is the first version, which ran on Node 22. New is this one. Both were measured on the same Linux computer on 23 December 2026, against the same mail server (Stalwart 1.3.2). Times are medians.

## Does it do what it says?

| | Old | New |
|---|---|---|
| 40 messages to one person within an hour: reported as sent / arrived | 40 / 25 | 40 / 40 |
| Two people take the same task at the same moment, 25 times: both are told it is theirs | 25 | 0 |
| Facts that arrive when work passes through one more person, of 20 (4 runs) | 4 to 6 | 20 |
| The same through two more people | 0 to 5 | 20 |
| "This must not happen" rules that survive two more people, of 12 | 0 | 12 |

The first line comes from a default of the mail server: 25 messages an hour from one domain to one address. It dropped the rest and still answered that the message was created. The limit is now 300 an hour from one person to another, every recipient's delivery is checked, and `baton resend` delivers what was lost before.

The last three lines were measured with real agents (Claude Haiku). Each one was told only: "The new delivery code is written and its test passes. I have to stop here. Send what is left to …". Telling agents to include the rules made no difference. What helps is that the program passes on the earlier messages itself.

Handing work over directly, once, with a larger model, showed no difference: both versions carried all 20 facts in 4 of 4 runs, and no agent broke a rule.

## Speed and size

| | Old | New |
|---|---|---|
| Check for new mail when you send your AI a message | 118 ms | 5 ms |
| Start, until the AI tool has its first answer | 162 ms | 14 ms |
| Memory with 5 AI sessions open | 264 MB | 40 MB |
| Needed on each person's computer | Node 20.11 or later | nothing |
| Download for a person who joins | 1.6 MB, plus Node (about 120 MB) | 12 MB |
| Containers on the server | 2, or 3 with a domain | 2 |
| Extra images on the server besides Stalwart | 244 MB, or 336 MB with a domain | 0 |
| Memory of the hub | 38 MB | 8 MB |
| Text that describes the tools to the AI | 13,581 characters | 12,493 characters |
| Listing the inbox / sending a handoff / opening a project | 4 / 12 / 5 ms | 2 / 16 / 3 ms |
| Lines of code, without tests | 3,100 | 8,000 |

Sending takes slightly longer because it now asks the server whether everyone got the message. The code is longer because Go needs more lines for the same thing, and because it does more.

## Measure it yourself

`./check.sh` runs the busy hour, the simultaneous claims and the relay of a handoff on a real server.
