# Visual design

![Grid view](images/grid.png)

## The idea

A rill is a small stream. In the list view, one runs down the left edge and shows the state of your reading:

| You see | It means |
|---|---|
| Flowing water | Unread articles |
| A thin, dry bed | Articles you have read |
| A bend towards an article | It is open |
| An orange pebble | It is starred |

This is the one expressive element. Everything around it stays quiet. Think twice before adding decoration that does not carry information.

`streamPath` in `web/src/lib/rows.ts` draws it, one piece per row. Screen readers get the same facts as text.

## Colours

Defined once in `web/src/app.css`, for light and dark.

| Name | Light | Dark | Use |
|---|---|---|---|
| `chalk` | `#F8FAF7` | `#142725` | Reading surfaces |
| `bank` | `#E4EBE4` | `#0F1F1D` | Sidebar, cards |
| `bank-deep` | `#D3DED4` | `#213A36` | Buttons, selection |
| `bed` | `#B3C1B7` | `#3B5650` | Borders, the dry stream |
| `ink`, `ink-soft` | `#16302C`, `#4B635D` | `#DDE8E2`, `#9AB2AA` | Text |
| `water` | `#0B7393` | `#5BC0DB` | Unread, links, focus |
| `kingfisher` | `#BF4F14` | `#F0915A` | Stars, and nothing else |
| `danger` | `#A32638` | `#F28B97` | Errors, deleting |

## Type

- **Schibsted Grotesk** for the interface. It was drawn for news sites.
- **Literata** for articles. It was drawn for reading books on screens, and downloads only when an article is opened.

Both are included in the app, so nothing loads from a font service. Other scripts use the device's own fonts.

## Layout

| Width | Shown |
|---|---|
| Up to 1023 px | One thing at a time; feeds in a drawer |
| 1024 to 1279 px | List and article; feeds in a drawer |
| From 1280 px | Feeds, list and article |

## Ground rules

- Everything works with a keyboard and has a visible focus ring.
- State is never shown by colour alone.
- Motion only answers something the reader did, and respects the reduced-motion setting.
- New articles are offered with a button. The list never moves on its own.
- An empty screen says what to do next.
