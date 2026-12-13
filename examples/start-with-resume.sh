#!/bin/sh
# Example opencode launcher used as opencode.cmd in config.json:
#   "cmd": ["/usr/local/bin/start-with-resume.sh"]
# It starts a fresh session, seeding the first prompt with the resume context
# that claude-cage puts into $CAGE_RESUME_FILE.
set -eu

RESUME="${CAGE_RESUME_FILE:-}"
REGION="${CAGE_REGION:-unknown}"

if [ -s "$RESUME" ]; then
  exec opencode run "$(cat "$RESUME")"
fi

exec opencode run "Новая сессия (регион ${REGION}). Продолжай работу; проверь состояние файлов на диске."
