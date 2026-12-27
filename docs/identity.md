# How Baton looks and speaks

A baton passes from one runner to the next, in a marked place, and nobody drops it. Everything here comes from that.

## The mark

Two partners, orange `#ff7a2e` and purple `#3a1c94`, who share one border. Where one ends, the other begins, and each has its own eyes. Files: [assets/baton.svg](../assets/baton.svg) for the app icon, and `internal/server/site/icon*` for browsers. Below 32 pixels the eyes stand on whole pixels. In one colour, for the menu bar and a phone's status bar, the upper partner is half as strong. Do not turn it, recolour it or leave out the eyes; only beside a number, where they would be cut, are they gone.

In a terminal the mark is `━━━━`, the first half red.

## The conversations

Baton looks like the messenger you already know, and stays behind what people say. What is on the screen has a reason to be there: when an ordinary messenger has no such thing, AI at work has to be the reason.

- Every size, distance and colour comes from the few at the top of [app.css](../internal/server/site/app.css). Add none.
- Letters, their size, corners, buttons and how a page arrives are those of the device, so that it belongs there: 17 pixels on an iPhone or whatever the person chose in its settings, 16 on Android, 14 on a computer. Nothing is smaller than 11.
- Blue is for what you can press and for “seen”, red for what is new to you, grey for what is said beside a message. What you wrote stands on the right, in a light orange. Colour is never the only sign.
- Each person has one face, the same for everyone who looks: a shape that comes up from below, with two eyes. They get one when they join, the first that is free, and can choose another. No two people have the same, and it stays when others leave. The first 24 people all have different shapes, and 288 can come before a face is there twice. The name beside it says who it is, so it has no letters. Their name has the colour of the face.
- A person is round. A project is a square with up to three of its people close together, under a colour of its own, so that two projects of the same people look different.
- The faces are drawn in [app.js](../internal/server/site/app.js). A new shape has to be known by its outline at 26 pixels and must not remind anybody of something bad: nothing green on top of a head, no pointed hood, no tombstone, no animal that is an insult somewhere.
- Things move only to say where they came from, for less than half a second, and not at all for those who asked their device for less movement.
- In the light and in the dark alike, text has a contrast of at least 4.5 to 1.

The banner and the drawings here use [Archivo](https://github.com/Omnibus-Type/Archivo), wide and heavy.

## Words

- Say who did what: “Alex asks you”, not “New question received”.
- Every screen says what to do next, also when something went wrong.
- Put a sentence the reader can say to their AI wherever that is the next step.
- No exclamation marks, no “oops”, no word the reader has to look up.
- Chinese is written, not translated: say what a colleague would say.
