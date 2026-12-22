# Working on Binnenkern

Start with a small example that shows the behavior across interfaces. Keep business vocabulary in the application. If a new rule is expressible through an existing catalog definition, change the definition and add a regression case. A framework change should work with more than one application.

Use Go 1.25 or newer. Run these from the repository root on a machine with a race-enabled Go toolchain and Node for the browser helpers.

```sh
go vet ./...
go test -race -count=1 ./...
bash tests/starter.sh
node --test tests/*.test.mjs
```

For tenant or persistence changes, use an isolated local PostgreSQL test cluster with create-database access. The scripts create and remove disposable databases.

```sh
bash tests/fleet.sh
bash tests/product.sh
bash tests/observe.sh
bash tests/restore.sh
```

Include the expected behavior, smallest reproducer, impacted permissions, migration and rollback notes, and evidence from the relevant tests. Keep personal records and credentials out of fixtures. Use the [private reporting guidance](SECURITY.md) for sensitive findings. Refresh the [release snapshot](docs/GUIDE.md#release-checklist-for-the-project-index) when public behavior changes.

Run the combined release checks with an isolated test cluster available on loopback.

```sh
bash tests/launch.sh --postgres
```

Without the flag, the script skips the database suites. GitHub runs both for every push to `main` and every pull request. Start the workflow by hand with a number of days to run it with the clock moved ahead. The module path is github.com/ckluis/binnenkern. For a new release, verify the license, private reporting channel, installed binary, static page and clean upgrade before tagging.
