#!/usr/bin/env bash
# An updated application on a database of its earlier version.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
go test -race -c -o "$scratch/upgrade.test" ./framework
one() {
  local at="postgres://127.0.0.1/$db?sslmode=disable"
  cd framework
  case $1 in
    # What people save during such a change ends up as if they saved it before.
    meanwhile) BK_MEANWHILE_TEST_DATABASE="$at" run_test "$scratch/upgrade.test" TestUpgradeMeanwhile -test.timeout 20m ;;
    # A change that is stopped at any step leaves everything as it was.
    stopped) BK_KEEP=0 BK_STOP_TEST_DATABASE="$at" run_test "$scratch/upgrade.test" TestUpgradeStopped -test.timeout 20m ;;
    near) BK_UPGRADE_TEST_DATABASE="$at" run_test "$scratch/upgrade.test" TestUpgradeDatabase -test.timeout 10m ;;
    # The same with every list left in PostgreSQL.
    far) BK_KEEP=0 BK_UPGRADE_TEST_DATABASE="$at" run_test "$scratch/upgrade.test" TestUpgradeDatabase -test.timeout 10m ;;
    # A database made from the file of an earlier version.
    import) BK_IMPORT_TEST_DATABASE="$at" run_test "$scratch/upgrade.test" TestImportFormula -test.timeout 10m ;;
    *) return 2 ;;
  esac
}
together upgrade one meanwhile stopped near far import
