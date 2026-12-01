// Package importer holds the import and export commands: the database side
// of backend/importengine. See docs/plans/import-engine.md.
package importer

import "snap-rq/backend/importengine"

// engine holds no state besides its formats, so one serves every command.
var engine = importengine.New()
