# How Baton looks and speaks

A baton passes from one runner to the next, in a marked place, and nobody drops it. Everything here comes from that.

## The mark

A hollow tube in two halves, black and white, on track red with faint lanes. Files: [assets/baton.svg](../assets/baton.svg) for the app icon, and `internal/server/site/icon*` for browsers. Below 24 pixels the lanes go away. Do not turn it, recolour it or put it on another background.

In a terminal the mark is `━━━━`, the first half red.

## The lane

A lane shows where work is. Left is its owner, right is its reviewer, and the baton has the colours of both. It lies crooked when someone is stuck, stands in the last part when it is up for review, and the lane turns green when it is done. Use it only for work that really moves, never as decoration.

## Colours

| | Light | Dark | For |
|---|---|---|---|
| Track red | `#cc3a22` | `#cc3a22` | The mark, and the one button that matters most on a page |
| Red as text | `#b8321c` | `#ff8a70` | Counts, what is off limits, what went wrong |
| Ink | `#181412` | `#f5f1ee` | Text |
| Green | `#176039` | `#6fcf97` | Done, connected, sent. Nothing else |

Each person has one colour, the same on the pages, in the terminal and for everyone who looks. It follows the order in which people joined. Colour is never the only sign: there are always initials, a name or a word as well.

## Type

[Archivo](https://github.com/Omnibus-Type/Archivo), wide and heavy for headings, normal for text. Chinese uses the letters of the device. Nothing is smaller than 13 pixels.

## Words

- Say who did what: “Alex asks you”, not “New question received”.
- Every screen says what to do next, also when something went wrong.
- Put a sentence the reader can say to their AI wherever that is the next step.
- No exclamation marks, no “oops”, no word the reader has to look up.
- Chinese is written, not translated: say what a colleague would say.
