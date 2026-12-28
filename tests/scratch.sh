# Sourced by the test scripts. Whatever a run makes is removed when it ends,
# also when it fails or is interrupted. A run that was killed cannot do that,
# so the next one removes what it left.
#
#   scratch_db NAME   creates an empty database and puts its name in $db
#   drop_db           removes the database in $db before the run ends
#   $scratch          a directory for files, builds and temporary files
#   $scratch_pid      set this to a server that has to stop first
#   together LABEL COMMAND NAME...
#                     runs "COMMAND NAME" for every name, each with an empty
#                     database of its own in $db. BK_TOGETHER says how many run
#                     next to each other, and without it they run one by one.
#   in_order FIRST ALL
#                     the names in ALL, starting with those that are in FIRST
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
    # Several of them when tests run together.
    kill $scratch_pid 2>/dev/null || true
    wait $scratch_pid 2>/dev/null || true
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

# Makes a file that only one of several processes can make. The mkdir of some
# systems tells two of them that they made the same directory.
scratch_claim() { (set -o noclobber; : >"$1") 2>/dev/null; }

# One of the runners of together. Whoever claims a name first has it, so a
# runner that is ready takes the next one.
scratch_runner() {
  local command=$1 name out="$scratch/together/out.$2" job="" code began
  shift 2
  trap 'kill $job 2>/dev/null; exit 143' TERM
  for name; do
    scratch_claim "$scratch/together/$name.taken" || continue
    began=$SECONDS
    # Without a clean database the test does not count.
    if scratch_drop "$db" && createdb -w "$db" >"$out" 2>&1; then
      "$command" "$name" >"$out" 2>&1 & job=$!
      code=0; wait "$job" || code=$?
      job=""
    else
      code=1
    fi
    # What a test says stays in one piece.
    until scratch_claim "$scratch/together/.speaks"; do sleep .05; done
    cat "$out"
    [[ $code == 0 ]] || echo "FAILED $name with $code after $((SECONDS - began)) seconds"
    rm -f "$scratch/together/.speaks"
    if [[ $code == 0 ]]; then touch "$scratch/together/$name.passed"; fi
  done
  scratch_drop "$db"
}
together() {
  local label=$1 command=$2 most=${BK_TOGETHER:-1} n name wrong=""
  shift 2
  [[ $most =~ ^[1-9]$ ]] || { echo "BK_TOGETHER is a number from 1 to 9" >&2; return 2; }
  [[ $# -gt 0 ]] || { echo "no names to run" >&2; return 2; }
  rm -rf "$scratch/together"
  mkdir "$scratch/together"
  for ((n = 1; n <= most; n++)); do
    db="bk_scratch_$$_${label}_$n"
    scratch_dbs="${scratch_dbs:-} $db"
    scratch_runner "$command" "$n" "$@" &
    scratch_pid="${scratch_pid:-} $!"
  done
  wait $scratch_pid || true
  scratch_pid=""
  # Every name has to have passed. A runner that stopped halfway shows here too.
  for name; do [[ -e "$scratch/together/$name.passed" ]] || wrong="$wrong $name"; done
  if [[ -n "$wrong" ]]; then echo "FAILED:$wrong"; return 1; fi
  echo "all $# passed"
}
in_order() {
  local name
  for name in $1; do case " $2 " in *" $name "*) echo "$name" ;; esac; done
  for name in $2; do case " $1 " in *" $name "*) ;; *) echo "$name" ;; esac; done
}
# Runs one test of a compiled test program by its name. A name that no test has
# is a mistake, not a test that passes. So is a test that skips itself, for
# example without its database, unless its name is in $may_skip.
run_test() {
  local program=$1 name=$2 out="$scratch/run.$db" code=0 job
  shift 2
  "$program" -test.count=1 -test.run "^$name\$" -test.v "$@" >"$out" 2>&1 & job=$!
  trap "kill $job 2>/dev/null; exit 143" TERM
  wait "$job" || code=$?
  cat "$out"
  if [[ $code == 0 ]] && ! grep -q -e "^--- PASS: $name " "$out"; then
    case " ${may_skip:-} " in
      *" $name "*) ;;
      *) echo "$name did not run: no test has that name, or it skipped itself"; code=1 ;;
    esac
  fi
  return "$code"
}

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
