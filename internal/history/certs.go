package history

import (
	"context"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// certLimits are how many days before a certificate runs out people are told,
// tightest first. The last one is probe.CertWarnBefore, where the pages turn
// amber.
var certLimits = []int{1, 3, 7, 14}

// certLimit returns the tightest limit that was passed, 0 for none. A site
// that's added with 5 days left gets one warning, not one for 14 and one for 7.
func certLimit(left time.Duration) int {
	for _, days := range certLimits {
		if left <= time.Duration(days)*24*time.Hour {
			return days
		}
	}
	return 0
}

// SiteID tells sites apart. It stays the same when one is renamed.
type SiteID struct{ row *row }

// CertEvent says that a certificate is about to run out, or that the last
// event about this site doesn't count anymore.
type CertEvent struct {
	Site   SiteID
	Name   string // The site's name at the time.
	Expiry time.Time
	Days   int // The limit it passed, 0 when there's nothing to warn about.
}

// certs is what's known about a site's certificates. A site can have more than
// one, when several servers answer for it.
type certs struct {
	warned map[int64]int // The last limit that was sent, by expiry in Unix seconds.
	event  CertEvent     // The last one, Days is 0 if there was none.
}

// OnCert calls fn when a certificate passes a limit that nobody was told
// about, and when that's over. A warning that didn't go out before a restart
// comes again with the first check after it.
//
// The rules for fn are the same as for OnOutage.
func (w *Writer) OnCert(fn func(CertEvent)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onCert = fn
}

// CertWarned notes that a warning went out, so it isn't repeated.
func (w *Writer) CertWarned(ev CertEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c, expiry := &ev.Site.row.certs, ev.Expiry.Unix()
	if c.warned == nil {
		c.warned = make(map[int64]int)
	}
	c.warned[expiry] = ev.Days
	w.changes = append(w.changes, certWarned{ev.Site.row, expiry, ev.Days})
}

// trackCert looks at the certificate a check found. The caller holds w.mu.
func (w *Writer) trackCert(r *row, name string, res probe.Result, at time.Time) {
	if res.CertExpiry.IsZero() {
		return
	}
	ev := CertEvent{Site: SiteID{r}, Name: name}
	expiry := res.CertExpiry.Unix()
	days := certLimit(res.CertExpiry.Sub(at))
	if told := r.certs.warned[expiry]; days != 0 && (told == 0 || days < told) {
		// Through Unix, so equal dates are equal with == and in local time.
		ev.Expiry, ev.Days = time.Unix(expiry, 0), days
	}
	w.setCert(r, ev)
}

// setCert passes ev on if it says something new.
func (w *Writer) setCert(r *row, ev CertEvent) {
	last := r.certs.event
	if ev == last || ev.Days == 0 && last.Days == 0 {
		return
	}
	r.certs.event = ev
	w.onCert(ev)
}

type certWarned struct {
	row    *row
	expiry int64
	days   int
}

func (c certWarned) save(ctx context.Context, tx *changeTx) error {
	// The site can be gone by now, if it was removed and another one was
	// renamed onto it.
	_, err := tx.ExecContext(ctx, `INSERT INTO cert_warnings (monitor_id, expiry, days)
		SELECT id, ?2, ?3 FROM monitors WHERE id = ?1
		ON CONFLICT DO UPDATE SET days = excluded.days`, tx.id(c.row), c.expiry, c.days)
	return err
}

// certWarnings returns the last limit that was sent, by monitor id and expiry.
// Certificates that ran out are left out.
func (d *DB) certWarnings(ctx context.Context, now time.Time) (map[int64]map[int64]int, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT monitor_id, expiry, days FROM cert_warnings WHERE expiry > ?`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := make(map[int64]map[int64]int)
	for rows.Next() {
		var id, expiry int64
		var days int
		if err := rows.Scan(&id, &expiry, &days); err != nil {
			return nil, err
		}
		if all[id] == nil {
			all[id] = make(map[int64]int)
		}
		all[id][expiry] = days
	}
	return all, rows.Err()
}
