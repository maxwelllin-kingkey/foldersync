package app

import "streaming-cdn-sync/internal/engine"

// Sync is the running sync engine, nil while not syncing (no room, or stopped).
func (r *Runner) Sync() *engine.Engine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.engine
}

// ChangeLive edits and saves the settings without restarting the engine:
// the caller changes the running engine to match (a phone choosing files of
// a room's folder).
func (r *Runner) ChangeLive(edit func(*Config) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.moving != nil && r.moving.Active {
		return errMoving
	}
	next := r.config.clone()
	if err := edit(next); err != nil {
		return err
	}
	if err := next.Save(r.dir); err != nil {
		return err
	}
	r.config = next
	return nil
}
