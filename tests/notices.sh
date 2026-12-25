#!/usr/bin/env bash
# Writes THIRD_PARTY_NOTICES.txt: the licenses of everything that ends up in the
# program. With check it only says whether the file is up to date.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
for os in linux darwin windows; do
  GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}	{{.Version}}	{{.Dir}}{{end}}{{end}}' ./cmd/binnenkern
done | sort -u > "$work/modules"
{
  echo "Binnenkern itself is under the MIT License, see LICENSE. The program also contains"
  echo "the open source modules below. Each comes with its own license."
  while IFS=$'\t' read -r path version dir; do
    printf '\n%s\n%s %s\n' "================================================================================" "$path" "$version"
    found=
    for file in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE* "$dir"/PATENTS; do
      [[ -f "$file" ]] || continue
      found=yes; printf '\n'; tr -d '\r' < "$file"
    done
    # Some modules contain files of others under a second license.
    more=$( (grep -rl --include='*.go' --include='*.s' 'SPDX-License-Identifier: BSD-3-Clause' "$dir" || true) | sort)
    if [[ -n "$more" ]]; then
      printf '\nSome files of this module are under the BSD-3-Clause license:\n\n'
      while IFS= read -r file; do grep -hiE 'copyright' "$file" | grep -viE 'SPDX-License|above copyright|copyright (holder|owner|notice)' | sed 's|^[/* ]*||' || true; done <<< "$more" | tr -d '\r' | sort -u
      [[ ! -f "$dir/LICENSES/BSD-3-Clause.txt" ]] || { echo; cat "$dir/LICENSES/BSD-3-Clause.txt"; }
    fi
    [[ -n "$found" ]] || { echo "$path has no license" >&2; exit 1; }
  done < "$work/modules"
} > "$work/notices"
if [[ "${1:-}" == check ]]; then
  diff -q "$work/notices" THIRD_PARTY_NOTICES.txt >/dev/null || { echo "Run bash tests/notices.sh and commit THIRD_PARTY_NOTICES.txt" >&2; exit 1; }
else
  cp "$work/notices" THIRD_PARTY_NOTICES.txt
fi
