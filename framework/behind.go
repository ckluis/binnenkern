package binnenkern

// Behind lists what the application folder defines and this database does not
// have yet. Pages come from the folder, so a page that needs such a field fails
// until the database is migrated.
func (a *Engine) Behind() []string {
	if a.db == nil {
		return nil
	}
	s, err := definitions(a.opt.Dir)
	if err != nil {
		return nil
	}
	s.Config.expand()
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []string{}
	for _, r := range s.Model {
		old := a.resource(r.Route)
		if old == nil {
			out = append(out, r.Route)
			continue
		}
		for _, f := range r.Fields {
			if old.field(f.Name) == nil {
				out = append(out, f.Name)
			}
		}
	}
	for name := range s.Config.Actions {
		if _, ok := a.config.Actions[name]; !ok {
			out = append(out, name)
		}
	}
	return out
}
