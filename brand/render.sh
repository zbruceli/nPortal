#!/bin/sh
# Re-render the PNG brand assets from their SVG/HTML sources with headless Chrome.
# Usage: ./brand/render.sh   (set CHROME=/path/to/chrome if it is not in the default location)
set -e
cd "$(dirname "$0")"
CHROME=${CHROME:-"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

shot() { # html-file width height out.png [transparent]
  bg=""; [ -n "$5" ] && bg="--default-background-color=00000000"
  "$CHROME" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 $bg \
    --window-size="$2,$3" --screenshot="$4" "file://$1" >/dev/null 2>&1
}

# App icons from the mark (transparent corners).
for size in 512 192 180; do
  printf '<html><body style="margin:0"><img src="%s/nportal-mark.svg" width="%s" height="%s"></body></html>' "$PWD" "$size" "$size" > "$TMP/icon.html"
  shot "$TMP/icon.html" "$size" "$size" "$TMP/icon-$size.png" transparent
done
cp "$TMP/icon-512.png" ../web/icon-512.png
cp "$TMP/icon-192.png" ../web/icon-192.png
cp "$TMP/icon-180.png" ../web/apple-touch-icon.png
cp nportal-mark.svg ../web/favicon.svg

# GitHub social preview.
shot "$PWD/social-preview.html" 1280 640 "$PWD/social-preview.png"

# Landing page (docs/, for GitHub Pages) uses its own copies.
cp nportal-mark.svg ../docs/favicon.svg
cp social-preview.png ../docs/social-preview.png

echo "Rendered: web/icon-512.png web/icon-192.png web/apple-touch-icon.png web/favicon.svg brand/social-preview.png docs/"
