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

This is the one expressive element, and the strongest color on the page. Everything around it stays quiet: a selected feed or article gets a soft tint of the accent (`water-pale`), never the full color. Think twice before adding decoration that does not carry information.

`streamPath` in `web/src/lib/rows.ts` draws it, one piece per row. Screen readers get the same facts as text.

## Logo

A "D" with a stream running through it. The left bank uses the text color, the right one the accent color.

| File | Use |
|---|---|
| `web/src/lib/components/Logo.svelte` | In the app; follows the theme and accent |
| `web/src/lib/components/Welcome.svelte` | The same shape at window height, beside the login and setup forms |
| `web/static/favicon.svg` | Browser tab; follows the device's light or dark setting |
| `web/static/icon.svg`, `icon-192.png`, `icon-512.png` | Installed app. The PNGs are drawn from the SVG without its rounded corners, because devices add their own |

Keep the gap open and the shape flat: no outlines, gradients or shadows.

## Colors

Defined in `web/src/app.css`.

| Name | Dark | Light | Use |
|---|---|---|---|
| `chalk` | `#17181C` | `#FBFBFC` | Reading surfaces |
| `bank` | `#101114` | `#EEEFF2` | Sidebar, cards |
| `bank-deep` | `#282A31` | `#DDDFE5` | Quiet buttons, hover |
| `bed` | `#484B56` | `#B7BAC5` | Borders, the dry stream |
| `ink`, `ink-soft` | `#E9EAEE`, `#A3A6B1` | `#1B1C21`, `#555863` | Text |
| `water` | `#6CB2FF` | `#1C62C4` | The accent: unread articles, links, main buttons, whatever is selected, focus. These are the defaults |
| `kingfisher` | `#F5945C` | `#BF4F14` | Stars, and nothing else |
| `danger` | `#FF8F9C` | `#A32638` | Errors, deleting |

Dark is the default. The greys are neutral on purpose, so that the accent and the articles bring the color.

### Accent color

Readers can pick another accent under Settings. It is saved with their account. `web/src/lib/accent.ts` changes its lightness until it is readable on each theme's backgrounds: a contrast of at least 4.5 in light and 6 in dark. If you change `chalk` or `bank`, update the values there too; `web/tests/accent.test.ts` fails if a color is no longer readable. The default accent has hand-picked values for both themes.

The presets leave out orange, because it means "starred".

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

Settings are a window over the app from 768 px, and fill the screen below that.

## Controls

- A choice between a few options is a `Segments` switch that shows all of them. Do not use an icon that changes meaning when clicked.
- Icons stand alone only when they are widely known, such as search, close or share. Others get words next to them where there is room.
- Settings that change how things look show the result: the theme choices are small drawings of the app in that theme (`data-theme` works on any element), and sample text follows the text options.
- Feeds show their site's icon in the sidebar and beside their name in lists. A light tile behind it keeps dark icons visible in the dark theme. Sites without an icon get a letter on a neutral tile, so the names stay lined up.
- In the grid, pictures fill the space the text leaves. A card without a picture uses a larger headline.

## Ground rules

- Everything works with a keyboard and has a visible focus ring.
- State is never shown by color alone.
- Motion only answers something the reader did, and respects the reduced-motion setting.
- New articles are offered with a button. The list never moves on its own.
- An empty screen says what to do next.
