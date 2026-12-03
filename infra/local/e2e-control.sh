#!/usr/bin/env sh
# Host-side control of the e2e stack, run in the background by `make e2e-run` for one run.
#
# The containerised Playwright runner cannot (and must not) control containers: no engine socket is
# mounted into it. When a scenario needs a real restart or the API's own logs, it writes a request
# file into the run folder's control/ directory (a host bind mount); this loop performs the action
# with the e2e Compose project and writes the answer next to it. Only a fixed allow-list of actions on
# a fixed allow-list of services exists: the runner can ask, never command.
#
#   control/<id>.request   one line: <action> [service ...]
#   control/<id>.done      written when finished: the exit status, then any message
#
# Actions: restart | stop | start (services: api, api-peer, and s3 — the chunk storage, for the
# outage scenarios), logs (writes logs/containers/api.log with the logs of api and api-peer, oldest
# first).
#
# Usage: e2e-control.sh <run-folder>   (the Compose command comes from $E2E_COMPOSE_CMD)
set -u
RUN="${1:?run folder}"
CONTROL="$RUN/control"
COMPOSE="${E2E_COMPOSE_CMD:?E2E_COMPOSE_CMD}"
ALLOWED_SERVICES="api api-peer s3"
mkdir -p "$CONTROL" "$RUN/logs/containers"

allowed() {
  for wanted in "$@"; do
    case " $ALLOWED_SERVICES " in *" $wanted "*) ;; *) return 1 ;; esac
  done
  [ "$#" -gt 0 ]
}

perform() {
  action="$1"; shift
  case "$action" in
    restart|stop|start)
      allowed "$@" || { echo "refused: services must be among: $ALLOWED_SERVICES"; return 2; }
      if [ "$action" = "start" ]; then
        # shellcheck disable=SC2086
        $COMPOSE start "$@"
      else
        # shellcheck disable=SC2086
        $COMPOSE "$action" -t 15 "$@"
      fi
      ;;
    logs)
      # shellcheck disable=SC2086
      $COMPOSE logs --no-color --no-log-prefix api api-peer > "$RUN/logs/containers/api.log" 2>&1
      ;;
    *)
      echo "refused: unknown action $action"; return 2 ;;
  esac
}

while :; do
  for request in "$CONTROL"/*.request; do
    [ -f "$request" ] || continue
    id="${request%.request}"
    # shellcheck disable=SC2046
    set -- $(head -n 1 "$request")
    rm -f "$request"
    echo "e2e-control: $*"
    output="$(perform "$@" 2>&1)"; status=$?
    printf '%s\n%s\n' "$status" "$output" > "$id.done.tmp" && mv "$id.done.tmp" "$id.done"
  done
  [ -f "$CONTROL/.stop" ] && exit 0
  sleep 0.5
done
