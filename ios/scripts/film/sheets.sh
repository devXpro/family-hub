#!/bin/bash
# Cuts the sheets and the tables of a film out of its run's log (.github/workflows/ios-film.yml).
#   sheets.sh <run id> <out folder>      needs gh; read the repository from the folder it runs in
set -euo pipefail
run=$1
out=$2
bom=$(printf '\357\273\277') # GitHub puts one in front of a line here and there
mkdir -p "$out"
: > "$out/table.md"
gh run view "$run" --json jobs --jq '.jobs[] | select(.name | startswith("film-")) | .databaseId' | while read -r job; do
  gh api "repos/{owner}/{repo}/actions/jobs/$job/logs" | LC_ALL=C sed -E "s/^($bom)?[0-9T:.-]+Z //" | tr -d '\r' | awk -v out="$out" '
    /^FILMSHEET BEGIN / { name = $3; file = out "/" name ".b64"; printf "" > file; next }
    /^FILMSHEET END /   { close(file); system("base64 -D -i \"" file "\" -o \"" out "/" name ".jpg\" && rm \"" file "\""); file = ""; next }
    /^FILMTABLE BEGIN/  { table = 1; next }
    /^FILMTABLE END/    { table = 0; next }
    file != ""          { print > file; next }
    table               { print >> (out "/table.md"); next }
    /^FILM /            { print }'
done
