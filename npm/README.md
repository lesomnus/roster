# @lesomnus/roster

For the **page** of an app built on [roster](https://github.com/lesomnus/roster):
the picture of somebody with no photo, the same one in every app, and the
descriptors of what the app's own server answers about the person signed in.

```sh
npm install @lesomnus/roster
```

| import | what | needs |
| --- | --- | --- |
| `@lesomnus/roster` | the picture of somebody with no photo, from roster's identifier for them | nothing |
| `@lesomnus/roster/react` | `Identicon` and `HolderAvatar` | `react` |
| `@lesomnus/roster/rstr` | the descriptors of `HolderService`, `EmailService` and `ApiKeyService`, for the page's client of its own server | `@bufbuild/protobuf` |

`react` and `@bufbuild/protobuf` are optional peers, and there is no other
dependency.

## The picture

```ts
import { identicon, identiconBox, identiconSvg } from "@lesomnus/roster";

identiconSvg(sub, 24); // a whole <svg>, as text; with no size, CSS says it

const v = identicon(sub); // to draw it yourself, in a box of identiconBox
v.path; //        the `d` of one path
v.fill; //        "hsl(32 52% 46%)", or "currentColor" for nobody
v.fillOpacity; // 1, or 0.35 for nobody
```

**Give it roster's identifier for somebody**: the `sub` of their token, which is
`Holder.id`, as text or as bytes. Not a name or an address, which change, and not
your own identifier for your row: two apps that did would draw two faces for one
person. Whatever is not roster's identifier is the neutral mark, the same for
everybody, and nothing throws.

## In React

```tsx
import { HolderAvatar, Identicon } from "@lesomnus/roster/react";

<HolderAvatar id={sub} src={photo} size={32} label="Erin" />
<HolderAvatar id={app.id} shape="app" size={32} />
<Identicon id={sub} size={32} />
```

`HolderAvatar` is the photo at `src`, and the pattern where there is none or the
photo does not load, also where a server wrote the page and the photo failed
before React attached; a new `src` is tried again. A person is a circle, the
default, and an app a rounded square. With no `size` it is the whole of what holds
it. A `label` is its accessible name; with none it is decoration, and hidden from
assistive technology.

**The pattern has no ground**: what is behind it shows through between the cells,
so a box that wants one gives itself a background.

It asks nothing of anybody: no RPC, no router, no store, no context, and no
stylesheet to import.

## Asking your own server

roster's Go package `relay` is what an app registers on its own server, so that
the page asks who the person signed in is, and which keys they have for the app,
**at the app's own origin**. No page calls roster itself. Make the client with
your own transport:

```ts
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { type Holder, HolderService, PortraitSize } from "@lesomnus/roster/rstr";

const transport = createConnectTransport({ baseUrl: "/" });
const holders = createClient(HolderService, transport);

const me = await holders.get({}); // their name, and whether there is a picture
```

**The page has the person's identifier before it asks anything.** The app's own
answer about its session says it, the `sub` the server signed them in by. So the
pattern is drawn at once, and a page can tell that somebody else has signed in
from another tab, and ask again instead of drawing the last person's name. `get`
is then the name and the rest.

**Ask `portrait` only where `me.portrait?.variants.length` is not zero, and draw
the pattern otherwise.** The row refers to each file of the picture by its digest,
with its size and its sides, and holds nothing of the image; somebody with none
has no variants, and asking anyway is a 404 in the browser's console that no code
of the page's can keep out of it. A digest is what a page keeps a picture by: the
same digest is the same bytes. The row may be ten minutes old, so a picture taken
away since is `NotFound`, which is the pattern again.

`portrait` answers the bytes and `HolderAvatar` takes a `src`, so the page makes an
address of them, and lets go of it:

```ts
async function photoOf(me: Holder): Promise<string | undefined> {
	if (!me.portrait?.variants.length) return undefined;
	try {
		const { image, mediaType } = await holders.portrait({ size: PortraitSize.SMALL });
		return URL.createObjectURL(new Blob([image.slice()], { type: mediaType }));
	} catch (err) {
		if (ConnectError.from(err).code === Code.NotFound) return undefined;
		throw err;
	}
}

const src = await photoOf(me); // <HolderAvatar id={me.id} src={src} size={32} />

// When the picture changes, or the page lets go of it:
if (src) URL.revokeObjectURL(src);
```

The three are roster's own services, whole. An app's server answers these methods
of them, and **every other method of the three is `Unimplemented` there**:

| | |
| --- | --- |
| `HolderService` | `Get`, `Portrait` |
| `EmailService` | `List` |
| `ApiKeyService` | `Get`, `List`, `Revoke` |

Making a key is none of the three: `relay`'s `Minting` is two plain HTTP requests
the app mounts under a path of its own, and a page posts JSON to them.

### Which version

**One that was released at or before the commit of roster your server is built
on**, so that the page asks for nothing the server has not heard of. npm records
the commit each version was built from:

```sh
npm view @lesomnus/roster@<version> gitHead
```

and, for a version the repository's workflow staged, in its signed provenance.

## The picture's specification

This is the whole of it, for drawing the same picture in another language. It does
not change: once two apps draw it, a change to it changes everybody's face. A new
look would be a new function.
[`identicon.vectors.json`](https://github.com/lesomnus/roster/blob/main/npm/src/identicon.vectors.json)
is fixed identifiers with what each one draws, to hold another implementation to.

**From what.** roster's identifier for somebody and nothing else: sixteen bytes,
or their text, which is thirty-two hexadecimal digits in any case, with the four
dashes of a UUID (after the 8th, 12th, 16th and 20th digit) or with none.

**The hash.** `h` is FNV-1a over the sixteen bytes in order, in thirty-two bits:

```
h = 2166136261
for each byte:  h = ((h XOR byte) * 16777619) mod 2^32
```

**The cells** are the low fifteen bits of `h`: five rows of three columns,
mirrored to five. The cell at column `x` and row `y`, both counted from 0 at the
top left, is on where bit `y*3 + min(x, 4-x)` is 1, bit 0 being the lowest. Where
none of the fifteen is on, or all are, the fifteen are `0x5295` instead.

**The hue** is the upper sixteen bits of `h`, modulo 360. It is taken from `h`
whether or not the cells were replaced.

**Drawn** in a box of 28 by 28, with no ground, as one path filled
`hsl(<hue> 52% 46%)`. A cell is a square of 4 by 4, and the grid's top left corner
is at (4, 4). Each of a cell's four corners is rounded, by 1, where both edges that
meet at it are open -- the cell beside each of the two edges is off, or outside the
grid -- and square otherwise.

The path is the cells that are on, row by row and each row from the left, one
after another with nothing between them. Each is walked clockwise from the middle
of its top edge:

| | where either is on | else |
| --- | --- | --- |
| begin | `M{6+4x} {4+4y}` | |
| top right: the cell above, or to the right | `h2v2` | `h1q1 0 1 1v1` |
| bottom right: to the right, or below | `v2h-2` | `v1q0 1-1 1h-1` |
| bottom left: below, or to the left | `h-2v-2` | `h-1q-1 0-1-1v-1` |
| top left: to the left, or above | `v-2h2z` | `v-1q0-1 1-1h1z` |

**Nobody.** Whatever is not sixteen bytes -- nothing, an empty string, a number --
is the neutral mark: the cells `0x5295`, no hue, filled `currentColor` at an
opacity of 0.35. It is not an error.

## What is not in it

- **Clients for the rest of roster.** No app's page calls roster: its server does,
  and the page asks its server.
- **Labels, and helpers for a name or a handle.** Each is a line in an app, and
  how somebody is written on a page is that page's.
- **Choosing a photo's size and keeping it.** Where a photo is, and how long it is
  kept, is the app's; roster's own console has its own, for its own pages.
- **Signing in, and watching a session.** That is
  [payday](https://github.com/lesomnus/payday)'s, whose server's half an app has
  already.

## Working on it

It lives in `npm/` of roster's repository. What `rstr` exports is copied from
`ts/gen/`, which roster's generator writes, and is not committed again:

```sh
npm ci
npm run check && npm test && npm run build
```

How it is released is in
[docs/development.md](https://github.com/lesomnus/roster/blob/main/docs/development.md).
