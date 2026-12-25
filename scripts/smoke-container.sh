#!/usr/bin/env bash
# Runs an image read-only, without any temporary directory, and uses the commands on a filled SQLite database.
set -euo pipefail

image=$1 port=${2:-8080}
base=http://127.0.0.1:$port
work=$(mktemp -d) id='' second='' volume=''
cleanup() {
  if [[ -n "$id" ]]; then docker rm -f "$id" >/dev/null; fi
  if [[ -n "$second" ]]; then docker rm -f "$second" >/dev/null; fi
  if [[ -n "$volume" ]]; then docker volume rm -f "$volume" >/dev/null; fi
  rm -rf "$work"
}
trap cleanup EXIT
id=$(docker run -d --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /data:rw,uid=65532,gid=65532,mode=0700 -p "127.0.0.1:$port:8080" "$image")
volume=$(docker volume create) # Docker selects the name, so no other volume can have it

# Docker gives a new named volume the owner of /data in the image, so the server can create its database there.
second=$(docker run -d --read-only --cap-drop ALL --security-opt no-new-privileges -v "$volume:/data" "$image")

curl --retry 8 --retry-connrefused --retry-all-errors --fail "$base/readyz"

cp testdata/snapshot.txt "$work/scan.txt"
seq -f 'synthetic filler line %g' 14000 >>"$work/scan.txt"
report=''
for _ in {1..25}; do
  report=$(curl -fsS -o /dev/null -w '%{redirect_url}' -F "start=@$work/scan.txt" "$base/upload")
done
curl -fsS -o /dev/null "$report"
curl -fsS -o /dev/null -c "$work/cookies" -d login=admin -d password=admin "$base/sign-in"
curl -fsS -o "$work/reports.html" -b "$work/cookies" "$base/admin/reports?owner=none"
grep -q 'Public link' "$work/reports.html"

# expect runs a command in the container and checks its output.
expect() {
  local want=$1 out
  shift
  out=$(docker exec "$container" packtrace "$@" 2>&1) || { echo "$1 failed: $out" >&2; exit 1; }
  grep -qE "$want" <<<"$out" || { echo "$1 printed: $out" >&2; exit 1; }
}
container=$id
expect 'under 30 days +25 +25 ' stats --data /data
expect ' 25 reports' backup --data /data --out /data/backup.db
expect ' 25 reports' restore --data /data/restored --from /data/backup.db --yes
expect ' 25 reports' retention --data /data --older-than 1ms --yes
expect 'under 30 days +25 +0 ' stats --data /data
expect 'under 30 days +25 +25 ' stats --data /data/restored
curl -fsS -o /dev/null "$report"
curl -fsS -o /dev/null -b "$work/cookies" "$base/"
container=$second
expect 'Accounts: 1' stats --data /data
echo "The commands work without a temporary directory."
