#!/usr/bin/env bash
set -euo pipefail

# Replace this script with your real screenshot capture (for example Playwright
# output written to dist/.playwright/screenshots/<app>/<device>/<state>.png).
png='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl2nS8AAAAASUVORK5CYII='
for device in desktop-chrome mobile-chrome; do
  mkdir -p "dist/.playwright/screenshots/consumer-web/${device}"
  printf '%s' "$png" | base64 -d > "dist/.playwright/screenshots/consumer-web/${device}/ready.png"
done
