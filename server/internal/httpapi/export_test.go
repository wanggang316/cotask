package httpapi

import "context"

// SweepBotsForTest runs one sweep with the callbacks installed by New.
func (a *API) SweepBotsForTest(ctx context.Context) error {
	return a.engine.SweepBots(ctx)
}
