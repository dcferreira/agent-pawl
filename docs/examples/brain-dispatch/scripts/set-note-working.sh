#!/usr/bin/env bash
# Mark the worker note status: working; fix the attach: line if stale.
set -euo pipefail
note=~/Obsidian/vault/workers/${PAWL_SLUG}.md
# sed to a temp file and mv back, not `sed -i`: GNU and BSD (macOS) sed
# disagree on -i's argument, so no single `sed -i` spelling runs on both.
sed 's/^status: .*/status: working/' "$note" > "$note.tmp" && mv "$note.tmp" "$note"
if grep -q '^attach:' "$note"; then
  sed "s|^attach:.*|attach: ${PAWL_ATTACH}|" "$note" > "$note.tmp" && mv "$note.tmp" "$note"
else
  echo "attach: ${PAWL_ATTACH}" >> "$note"
fi
