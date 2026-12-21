// Package apps provides the CLI starter. Only these public fixtures are built
// into the binary, never a user's local .data, extra files or catalog key.
package apps

import "embed"

//go:embed reading/app.json reading/registry.json reading/seed.json reading/examples.json reading/components/book-author.html reading/components/book-card.html reading/pages/books.html reading/public/guide.css
var Starter embed.FS
