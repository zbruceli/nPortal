# nPortal brand

## The idea

The mark is a lowercase **n** drawn as an arch, so it reads as both the letter and a doorway: the portal. Inside it sits one teal dot, a live node. It's the same green dot that means "Mining" in the app, so the logo and the product use one signal.

The wordmark is drawn as paths with the same round-ended monoline stroke, so it looks identical everywhere and doesn't depend on any installed or licensed font.

## Files

| File | Use |
|---|---|
| `nportal-mark.svg` | App icon, favicon, avatars. Works down to 16 px. |
| `nportal-logo.svg` | Mark and wordmark, for light backgrounds. |
| `nportal-logo-dark.svg` | Mark and wordmark, for dark backgrounds. |
| `nportal-wordmark.svg` | Wordmark only. It uses `currentColor`, so it takes the surrounding text color. |
| `social-preview.png` | 1280×640 image for GitHub's social preview and link cards. Its source is `social-preview.html`. |

The app icons in `web/` (`favicon.svg`, `apple-touch-icon.png`, `icon-192.png`, `icon-512.png`) and the copies in `docs/` are generated. After changing a source file, run:

```bash
./brand/render.sh
```

It needs Google Chrome; set `CHROME=/path/to/chrome` if Chrome is somewhere else.

To use the social image on GitHub, go to the repository's Settings → General → Social preview and upload `brand/social-preview.png`.

## Colors

| Name | Hex | Use |
|---|---|---|
| Ink | `#0F1B2D` | Mark tile, text, primary buttons |
| Relay blue | `#2457E6` | Links, charts, focus |
| Node teal | `#13B38A` | The live dot; healthy status only |
| Paper | `#F4F6F9` | Page background |
| Slate | `#5B6878` | Secondary text |
| Line | `#DCE2EA` | Dividers |

Amber `#D49A1A` marks warnings. Red is reserved for nodes that are actually down, and is never used as a background.

## Usage

- Keep clear space around the logo of at least half the mark's height.
- Use the dark-background logo on anything darker than Slate. Its tile is lifted to `#1C2D47` so the edge stays visible.
- Don't recolor the dot, put the mark on a busy photo, or set "nPortal" in another typeface as a logo. In running text, write it as nPortal, with a lowercase n.
