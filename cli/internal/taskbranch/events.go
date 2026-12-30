package taskbranch

import (
	"github.com/elevenetc/clarity/cli/internal/doc"
	"github.com/elevenetc/clarity/cli/internal/events"
)

// record adds a git operation to the task log. The operation already happened, so a failure to log it is ignored.
func record(dir, action string, fields doc.Doc) {
	event := doc.Copy(fields)
	event["kind"], event["action"] = "git", action
	_ = events.Record(dir, event)
}
