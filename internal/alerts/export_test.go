package alerts

import "context"

// DeliverResources runs the delivery of the resource alerts, for the tests.
func DeliverResources(ctx context.Context, w *Watcher) error { return w.deliverResources(ctx) }
