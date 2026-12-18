package scheduler

// roster tracks which version of each monitor is live. A name alone can't
// tell an old check from a new one after an edit: when the old check comes
// back, the scheduler would see a live monitor with that name and queue it
// again, leaving two copies. So every add or edit gets a new generation
// number, and anything carrying an older one is stale.
type roster struct {
	live map[string]version
	last uint64 // the newest generation handed out
}

type version struct {
	mon Monitor
	gen uint64
}

// update makes list the live monitors. It returns an entry, without a run
// time, for every monitor that's new or changed; unchanged ones keep their
// generation, so their queued entries and running checks stay valid.
func (r *roster) update(list []Monitor) []entry {
	live := make(map[string]version, len(list))
	var fresh []entry
	for _, m := range list {
		if v, ok := r.live[m.Name]; ok && v.mon == m {
			live[m.Name] = v
			continue
		}
		r.last++
		live[m.Name] = version{m, r.last}
		fresh = append(fresh, entry{mon: m, gen: r.last})
	}
	r.live = live
	return fresh
}

// current reports whether e belongs to the live version of its monitor.
func (r *roster) current(e entry) bool {
	v, ok := r.live[e.mon.Name]
	return ok && v.gen == e.gen
}
