package probe

import "time"

// certWarnBefore is how close to expiry a cert can get before it counts as DEGRADED.
const certWarnBefore = 14 * 24 * time.Hour

// fromCert works out what a cert's expiry date means for the site, as of now.
func fromCert(expiry, now time.Time) (Status, Reason) {
	if expiry.Sub(now) <= certWarnBefore {
		return StatusDegraded, ReasonCertExpiring
	}
	return StatusUp, ""
}
