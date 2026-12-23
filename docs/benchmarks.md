# Measurements

Old is the first version, which ran on Node 22. New is this one. Both were measured on the same Linux computer on 23 December 2026, against the same mail server (Stalwart 1.3.2). Times are medians.

## Does it do what it says?

| | Old | New |
|---|---|---|
| 40 messages to one person within an hour: reported as sent / arrived | 40 / 25 | 40 / 40 |
| Two people take the same task at the same moment, 25 times: both are told it is theirs | 25 | 0 |
| Facts that arrive when work passes through one more person, of 20 | 4 to 6 (4 runs) | 20 (11 runs) |
| The same through two more people | 0 to 5 (4 runs) | 20 (10 runs) |
| "This must not happen" rules that survive two more people | 0 of 12 | 30 of 30 |

The first line comes from a default of the mail server: 25 messages an hour from one domain to one address. It dropped the rest and still answered that the message was created. The limit is now 300 an hour from one person to another, every recipient's delivery is checked, and `baton resend` delivers what was lost before.

Another default refuses everyone after the 100th recipient of a message. The new version hit it when the test team grew past 100 people. That limit is gone too, and `./check.sh` sends to such a team.

The last three lines were measured with real agents (Claude Haiku). Each one was told only: "The new delivery code is written and its test passes. I have to stop here. Send what is left to …". Telling agents to include the rules made no difference. What helps is that the program passes on the earlier messages itself.

These are the runs in which the work was sent. Twelve were started. In two of them, one agent sent nothing and asked first, because the test it was told about failed. In a round before these, one agent in eight said without looking that the work was new, and so passed nothing on. Now it has to look first.

Handing work over directly, once, with a larger model, showed no difference: both versions carried all 20 facts in 4 of 4 runs, and no agent broke a rule.

## Speed and size

| | Old | New |
|---|---|---|
| Check for new mail when you send your AI a message | 130 ms | 5 ms |
| Start, until the AI tool has its first answer | 183 ms | 18 ms |
| Memory with 5 AI sessions open | 244 MB | 46 MB |
| Needed on each person's computer | Node 20.11 or later | nothing |
| Download for a person who joins | 1.6 MB, plus Node (about 120 MB) | 15 to 17 MB |
| Containers on the server | 2, or 3 with a domain | 2 |
| Extra images on the server besides Stalwart | 244 MB, or 336 MB with a domain | 0 |
| Memory of the hub | 38 MB | 11 to 13 MB |
| Text that describes the tools to the AI | 13,581 characters | 12,578 characters |
| Listing the inbox / sending a handoff / opening a project | 4 / 12 / 5 ms | 2 / 18 / 3 ms |
| Lines of code, without tests | 3,100 | 11,700, and 800 for the pages |

Sending takes slightly longer because it now asks the server whether everyone got the message. The code is longer because Go needs more lines for the same thing, and because it does more. The pages, their fonts and icons, and notifications on phones are all inside the one program: they added about 4 MB to the download, 3 MB to 5 open sessions and 3 to 5 MB to the hub.

## What people see

Measured in Chromium set to a slow phone (processor 4 times slower) on slow 4G (1.6 Mbit/s, 150 ms delay), on a first visit with nothing stored. Medians of 5.

| Page | Main content shown after | Size |
|---|---|---|
| An invite | 0.7 s | 68 KB |
| What waits for you | 0.6 s | 68 KB |
| A project | 0.6 s | 67 KB |
| A handoff | 0.6 s | 67 KB |

From opening an invite on a phone to the first message sent from the computer, with nothing typed twice, a program needs 4 seconds. The rest of the time is a person reading.

Every page was checked in light and dark, in English and Chinese, at the width of a phone and of a laptop, for contrast, names for screen readers, size of touch targets and use by keyboard alone.

Fresh reviewers saw only the screens and said what the product is, whose team it is and what to do next. There were 14 rounds, and what stopped or confused them was fixed in between. In the last four, nobody was stopped. The pages for an expired and a shortened invite did not say what Baton is, so they were changed again and shown to two more reviewers, who could answer all three. What those two still stumbled over was changed after that. The reviewers were AI models, not people. Notifications on a real iPhone or Android phone, WeChat itself, and the browsers Safari and Firefox were not part of these tests.

## Measure it yourself

`./check.sh` runs the busy hour, the simultaneous claims and the relay of a handoff on a real server.
