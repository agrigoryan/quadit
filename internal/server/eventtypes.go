package server

// The event types the feed carries, and GET /api/v1/events/types.

// eventTypeRoutes is the route that lists the event types.
func (s *Server) eventTypeRoutes() []route {
	return []route{
		{"GET /api/v1/events/types", s.public(func(x *c) error { return x.ok(map[string]any{"types": eventTypes}) }), "Every event type the feed can carry.", "", "describe"},
	}
}

// eventTypes lists the kinds of event the feed carries, for pickers in
// webhook and rule forms. A family can be chosen whole as "task.*". A test
// holds the list to the types the engine writes
// (TestEventTypesAreTheOnesTheEngineWrites).
var eventTypes = []string{
	"task.created", "task.updated", "task.moved_out", "task.restored", "task.related", "task.deleted",
	"message.created", "message.updated", "message.deleted",
	"decision.opened", "decision.picked", "decision.unclear", "decision.closed", "decision.updated", "decision.deleted", "decision.restored",
	"attachment.created", "attachment.deleted", "attachment.restored", "relation.created", "relation.deleted", "link.created", "link.updated", "link.deleted",
	"project.created", "project.updated", "project.deleted", "status.created", "status.updated", "status.deleted",
	"label.created", "label.updated", "label.deleted", "emoji.created", "emoji.deleted", "emoji.restored",
	"epic.created", "epic.updated", "epic.deleted", "epic.restored", "milestone.created", "milestone.updated", "milestone.deleted", "milestone.restored",
	"cycle.created", "cycle.updated", "cycle.deleted", "cycle.restored", "view.created", "view.updated", "view.deleted",
	"template.created", "template.updated", "template.deleted", "preference.created", "preference.updated", "preference.deleted",
	"member.created", "member.updated", "workspace.updated", "workspace.deleted",
	"doc.created", "doc.updated", "doc.edited", "doc.deleted", "doc.restored", "doc.unshared", "version.created",
	"property.created", "property.updated", "property.deleted", "dbview.created", "dbview.updated", "dbview.deleted",
	"run.created", "run.updated", "session.fresh", "resource.created", "resource.deleted", "claim.created", "claim.updated",
	"webhook.created", "webhook.updated", "webhook.deleted", "rule.created", "rule.updated", "rule.deleted",
	"schedule.created", "schedule.updated", "schedule.deleted",
	"improvement.created", "improvement.updated", "try.created", "try.updated",
	"integration.created", "integration.updated", "integration.deleted", "secret.created", "secret.updated", "secret.deleted", "source.created", "source.updated", "source.deleted",
	"notification.created", "notification.updated", "notification.deleted",
}
