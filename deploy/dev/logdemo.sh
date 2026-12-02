#!/bin/sh
# Replays testdata/logs/*.log forever with fresh timestamps, so the dev UI
# always has recent errors and tracebacks. Only the leading timestamp of each
# line is rewritten; continuation lines (tracebacks) pass through unchanged.
# Note: Loki deduplicates identical lines within the same second, so the
# replayed events are not guaranteed to all appear twice in one burst.
LOGDIR=${LOGDIR:-/logs}
INTERVAL=${INTERVAL:-20}

while true; do
  iso=$(date -u '+%Y-%m-%d %H:%M:%S')
  slash=$(date -u '+%Y/%m/%d %H:%M:%S')
  clf=$(date -u '+%d/%b/%Y:%H:%M:%S')
  redis=$(date -u '+%d %b %Y %H:%M:%S')
  for f in "$LOGDIR"/*.log; do
    sed -E \
      -e "s|^([[]?)[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}|\1$iso|" \
      -e "s|^[0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}|$slash|" \
      -e "s|[[][0-9]{2}/[A-Za-z]{3}/[0-9]{4}:[0-9]{2}:[0-9]{2}:[0-9]{2} |[$clf |" \
      -e "s|^([0-9]+:[A-Z] )[0-9]{2} [A-Za-z]{3} [0-9]{4} [0-9]{2}:[0-9]{2}:[0-9]{2}|\1$redis|" \
      "$f"
  done
  sleep "$INTERVAL"
done
