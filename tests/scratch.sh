# Sourced by the test scripts. Whatever a run makes is removed when it ends,
# also when it fails or is interrupted. A run that was killed cannot do that,
# so the next one removes what it left.
#
#   scratch_db NAME   creates an empty database and puts its name in $db
#   drop_db           removes the database in $db before the run ends
#   $scratch          a directory for files, builds and temporary files
#   $scratch_pid      set this to a server that has to stop first
#
# Only databases called bk_scratch_* and directories called bk-scratch.* are
# touched, and only when the process in their name is gone.
export PGHOST=127.0.0.1

scratch_drop() {
  # The digits after the prefix are the process that made it.
  dropdb -w --if-exists --force "$1" 2>/dev/null
}
scratch_alive() {
  # The marker tells a run apart from another program with the same number.
  ps -p "$1" -o command= 2>/dev/null | grep -Eq '(^|/| )(ba)?sh '
}
scratch_sweep() {
  local name pid dir
  if command -v psql >/dev/null; then
    for name in $(psql -X -w -d postgres -Atc "SELECT datname FROM pg_database WHERE datname ~ '^bk_scratch_[0-9]+_[a-z0-9_]+\$'" 2>/dev/null); do
      pid="${name#bk_scratch_}"; pid="${pid%%_*}"
      scratch_alive "$pid" || { echo "removing $name of an interrupted run" >&2; scratch_drop "$name" || true; }
    done
  fi
  for dir in "${scratch_root}"/bk-scratch.[0-9]*; do
    [[ -d "$dir" && ! -L "$dir" ]] || continue
    pid="${dir##*bk-scratch.}"
    scratch_alive "$pid" || { echo "removing $dir of an interrupted run" >&2; rm -rf "$dir"; }
  done
}
scratch_clean() {
  local code=$? name
  trap - EXIT INT TERM HUP
  if [[ -n "${scratch_pid:-}" ]]; then
    kill "$scratch_pid" 2>/dev/null || true
    wait "$scratch_pid" 2>/dev/null || true
  fi
  for name in ${scratch_dbs:-}; do scratch_drop "$name" || { echo "could not remove $name" >&2; code=1; }; done
  # Go keeps some files read-only.
  chmod -R u+w "$scratch" 2>/dev/null || true
  rm -rf "$scratch"
  exit "$code"
}
scratch_db() {
  db="bk_scratch_$$_$1"
  scratch_dbs="${scratch_dbs:-} $db"
  createdb -w "$db"
}
drop_db() { scratch_drop "$db"; }

scratch_root="${TMPDIR:-/tmp}"; scratch_root="${scratch_root%/}"
scratch="$scratch_root/bk-scratch.$$"
scratch_dbs=""
scratch_sweep
mkdir -m 700 "$scratch"
trap scratch_clean EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
# Tests and builds put their own temporary files here too.
export TMPDIR="$scratch"
