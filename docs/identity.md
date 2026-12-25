# How Baton looks and speaks

A baton passes from one runner to the next, in a marked place, and nobody drops it. Everything here comes from that.

## The mark

A hollow tube in two halves, black and white, on track red with faint lanes. Files: [assets/baton.svg](../assets/baton.svg) for the app icon, and `internal/server/site/icon*` for browsers. Below 24 pixels the lanes go away. Do not turn it, recolour it or put it on another background.

In a terminal the mark is `━━━━`, the first half red.

## The conversations

Baton looks like the messenger you already know, and stays behind what people say. What is on the screen has a reason to be there: when an ordinary messenger has no such thing, AI at work has to be the reason.

- Every size, distance and colour comes from the few at the top of [app.css](../internal/server/site/app.css). Add none.
- Letters, their size, corners, buttons and how a page arrives are those of the device, so that it belongs there: 17 pixels on an iPhone or whatever the person chose in its settings, 16 on Android, 14 on a computer. Nothing is smaller than 11.
- Blue is for what you can press and for “seen”, red for what is new to you, grey for what is said beside a message. What you wrote stands on the right, in the colour of the track at dusk. Colour is never the only sign.
- Each person has one colour, the same for everyone who looks. It follows the order in which people joined.
- Things move only to say where they came from, for less than half a second, and not at all for those who asked their device for less movement.
- In the light and in the dark alike, text has a contrast of at least 4.5 to 1.

The banner and the drawings here use [Archivo](https://github.com/Omnibus-Type/Archivo), wide and heavy.

## Words

- Say who did what: “Alex asks you”, not “New question received”.
- Every screen says what to do next, also when something went wrong.
- Put a sentence the reader can say to their AI wherever that is the next step.
- No exclamation marks, no “oops”, no word the reader has to look up.
- Chinese is written, not translated: say what a colleague would say.
