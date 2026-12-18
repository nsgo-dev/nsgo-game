package assetcheck

import (
	"path"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

// projectSchedules tracks declared event IDs across schedule files under one project root.
type projectSchedules struct {
	eventIDs map[string]string // event ID -> file that declared it
}

// checkSchedule parses and validates a schedule.yaml (or *.schedule.yaml) file,
// reporting unknown zones, invalid times, end-before-start windows, and overlapping
// event IDs within the file or across schedule files in the same project.
func (c *checker) checkSchedule(p string) {
	c.report.Schedules++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	s, err := schedule.Load(data)
	if err != nil {
		if le, ok := loaderr.As(err); ok {
			msg := le.Problem
			if le.Field != "" {
				msg = le.Field + ": " + msg
			}
			c.problemAt(p, le.Line, le.Column, "%s", msg)
			return
		}
		c.yamlError(p, data, err)
		return
	}

	root := c.projectRoot(path.Dir(p))
	ps := c.schedulesByRoot[root]
	if ps == nil {
		ps = &projectSchedules{eventIDs: make(map[string]string, len(s.Events))}
		c.schedulesByRoot[root] = ps
	}
	for i, ev := range s.Events {
		if prev, dup := ps.eventIDs[ev.ID]; dup {
			line, col := loaderr.FindField(data, loaderr.Path("events", i, "id"))
			c.problemAt(p, line, col, "event id %q already declared in %s", ev.ID, prev)
			continue
		}
		ps.eventIDs[ev.ID] = p
	}
}
