#!/bin/sh
set -eu

# Only interpolate values that are safe inside Nginx directives and JSON.
case "${API_UPSTREAM:-}" in
  ''|*[!a-zA-Z0-9.:-]*) echo "API_UPSTREAM must be a hostname and port" >&2; exit 1 ;;
esac
case "${GOOGLE_OAUTH_CLIENT_ID:-}" in
  *[!a-zA-Z0-9._-]*) echo "Invalid GOOGLE_OAUTH_CLIENT_ID" >&2; exit 1 ;;
esac

envsubst '${API_UPSTREAM} ${GOOGLE_OAUTH_CLIENT_ID}' \
  < /etc/nginx/noroadleft.conf.template > /tmp/noroadleft.conf
exec nginx -c /tmp/noroadleft.conf -g 'daemon off;'
