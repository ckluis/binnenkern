#!/usr/bin/env bash
# Documents with lines on a disposable local PostgreSQL database.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
for name in TestDocumentLines TestChosenLines TestPeriodsAndLocks TestLists TestPrintsAndFollowUps TestDues TestPlaces TestImports TestInbox TestDiscussions TestCapture TestFiles TestMail TestSchedules TestPlansAndWeeks TestClocksAndIncomingMail TestMaking TestTraces TestSpreads TestPeople TestSaveAndRun TestPrices TestLinePrices TestCreditHolds TestKeptValues TestAskSuppliers TestApprovalLimits TestNoLimits TestSalesFigures TestCashAhead TestBudgetsHold TestBudgetsOfSomeDocuments TestSharedAmounts TestSharesAreBooked TestFrozenFieldOfAnAction TestErrorsInWords TestActionCopiesAValue TestDocumentsOfAParty TestSmallForm TestAccounts TestAccountKeys TestAccountAttacks TestAccountLock TestAccountCookies TestAccountsAndIdentities TestAccountSettings TestAccountsOfAProvider; do
  scratch_db lines
  export BK_LINES_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable"
  BK_ACCOUNTS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_FIGURES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PRICES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_THEN_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PEOPLE_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_SPREADS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_TRACES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_MAKING_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_CLOCKS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PLANS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_SCHEDULES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_FILES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_MAIL_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_TALK_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_CAPTURE_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_INBOX_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_IMPORT_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_DUES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PLACES_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PRINTS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_LISTS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" BK_PERIODS_TEST_DATABASE="$BK_LINES_TEST_DATABASE" go test -race -count=1 -run "^$name\$" -v ./framework
  drop_db
done
