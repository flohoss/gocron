#!/bin/sh
set -eu

cd "$(dirname "$0")/../.."

export E2E_CONFIG=config/config.example.yaml
export APP_VERSION="$(git describe --tags --abbrev=0 2>/dev/null || echo dev)"

compose() {
	docker compose -f compose.yml -f compose.e2e.yml --profile test "$@"
}

teardown() {
	compose down --remove-orphans >/dev/null 2>&1 || true
}

openapi_backup=$(mktemp)
cp web/openapi.json "$openapi_backup"

restore_openapi() {
	cp "$openapi_backup" web/openapi.json
	rm -f "$openapi_backup"
}

trap 'teardown; restore_openapi' EXIT
teardown

compose run --rm -v "$PWD/assets:/assets" -e SCREENSHOTS=1 --entrypoint sh e2e -c '
	set -eu
	cypress run --browser chrome

	ffmpeg=$(find /root/.cache/Cypress -type f -name ffmpeg | head -n 1)
	if [ -z "$ffmpeg" ]; then
		echo "bundled ffmpeg not found in the Cypress cache" >&2
		exit 1
	fi

	staging=$(mktemp -d)
	trap "rm -rf \"$staging\"" EXIT

	for png in screenshots/*/*.png; do
		name=$(basename "$png" .png)
		"$ffmpeg" -nostdin -hide_banner -loglevel error -y -i "$png" -c:v libwebp -quality 90 "$staging/$name.webp"
	done

	cp "$staging"/*.webp /assets/
'
