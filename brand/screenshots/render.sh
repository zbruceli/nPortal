#!/bin/sh
# Render the README screenshots from the real UI (web/) fed with invented demo data (mock.js).
# Usage: ./brand/screenshots/render.sh   (needs Google Chrome and python3; set CHROME=... if needed)
# To look at the demo in a browser instead: ./brand/screenshots/render.sh serve
set -e
cd "$(dirname "$0")"
OUT=$PWD
CHROME=${CHROME:-"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
PORT=${PORT:-8099}
TMP=$(mktemp -d)
trap 'kill $SERVER 2>/dev/null; rm -rf "$TMP"' EXIT

cp ../../web/* "$TMP/"
cp mock.js "$TMP/"
V=$(date +%s)  # cache-bust so a browser never shows stale CSS/JS from an earlier run
sed -e 's|<script src="theme.js"></script>|<script src="mock.js"></script><script src="theme.js"></script>|' \
    -e "s|style.css\"|style.css?v=$V\"|; s|app.js\"|app.js?v=$V\"|; s|theme.js\"|theme.js?v=$V\"|" ../../web/index.html > "$TMP/index.html"

if [ "$1" = serve ]; then
  echo "Demo at http://127.0.0.1:$PORT/  (Ctrl-C to stop)"
  exec python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$TMP"
fi
python3 -m http.server "$PORT" --bind 127.0.0.1 --directory "$TMP" >/dev/null 2>&1 &
SERVER=$!
sleep 1

shot() { # route width height out.png theme
  "$CHROME" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
    --virtual-time-budget=4000 --window-size="$2,$3" --screenshot="$OUT/$4" \
    "http://127.0.0.1:$PORT/?theme=$5#$1" >/dev/null 2>&1
}

for t in light dark; do
  shot /            1280 1430 "dashboard-$t.png" $t
  shot /node/n3     1280 1200 "node-$t.png" $t
  shot /wallet/main 1280 1100 "wallet-$t.png" $t
  # Headless Chrome won't make a window narrower than ~500 px, so frame the phone view and crop it.
  printf '<body style="margin:0"><iframe src="index.html?theme=%s#/" width="390" height="1020" style="border:0;display:block;margin:0 auto"></iframe></body>' $t > "$TMP/phone.html"
  "$CHROME" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
    --virtual-time-budget=4000 --window-size=600,1020 --screenshot="$OUT/phone-$t.png" \
    "http://127.0.0.1:$PORT/phone.html" >/dev/null 2>&1
  sips --cropToHeightWidth 2040 780 "$OUT/phone-$t.png" >/dev/null
done
echo "Rendered into brand/screenshots/"
