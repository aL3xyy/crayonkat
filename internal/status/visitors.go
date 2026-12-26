package status

import (
	"bytes"
	"compress/gzip"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// shareFor is how long strangers get the same finished page. The checks are
// at least seconds apart, so nobody notices.
const shareFor = time.Second

// shared is a page that's the same for every stranger. With many monitors it
// has a few MB, and someone who opens a lot of connections and reads slowly
// would otherwise make CrayonKat keep one for each of them.
type shared struct {
	mu          sync.Mutex
	made        time.Time
	page, small []byte // small is the compressed one, nil until someone wants it.
}

func (s *shared) serve(w http.ResponseWriter, r *http.Request, build func() ([]byte, error)) {
	page, err := s.get(takesGzip(r), build)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	sendTo(w, r, page)
}

func (s *shared) get(gzipped bool, build func() ([]byte, error)) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.page == nil || time.Since(s.made) >= shareFor {
		page, err := build()
		if err != nil {
			return nil, err
		}
		s.page, s.small, s.made = page, nil, time.Now()
	}
	if !gzipped {
		return s.page, nil
	}
	if s.small == nil {
		s.small = compress(s.page)
	}
	return s.small, nil
}

// sendTo sends a page that's already in the form r takes.
func sendTo(w http.ResponseWriter, r *http.Request, page []byte) {
	w.Header().Add("Vary", "Accept-Encoding") // For caches in between.
	if takesGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
	}
	send(w, page, http.StatusOK)
}

// takesGzip says if r should get a compressed page. On the same computer that
// only costs time. A proxy there passes it on, so it gets one.
func takesGzip(r *http.Request) bool {
	if fromLoopback(r) {
		return false
	}
	for form := range strings.SplitSeq(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		name, params, _ := strings.Cut(form, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(params)), "q=")
		weight, err := strconv.ParseFloat(q, 64)
		return !ok || err != nil || weight > 0 // q=0 means "not this one".
	}
	return false
}

func compress(page []byte) []byte {
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed) // Only a wrong level is an error.
	_, _ = z.Write(page)                              // A bytes.Buffer never fails.
	_ = z.Close()
	return buf.Bytes()
}

// ownName refuses requests from other websites that pointed their name at this
// machine (DNS rebinding). The browser takes the page for theirs then, and
// their script can read it. That only works on CrayonKat's own port, so a name
// with another port comes from a proxy in front and is fine. An address can't
// be pointed anywhere.
//
// It's only for a server that nobody but this machine can reach.
func ownName(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if own, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && namedHere(r.Host, own.Port) {
			w.Header().Set("Server", "CrayonKat")
			http.Error(w, "CrayonKat doesn't open under this name. Use http://127.0.0.1:"+strconv.Itoa(own.Port)+" instead.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// namedHere reports whether host is a name with this port that someone else can
// have. localhost and the names under it always mean this machine.
func namedHere(host string, port int) bool {
	name, p, err := net.SplitHostPort(host)
	if err != nil {
		name, p = strings.Trim(host, "[]"), "80" // Browsers leave that one out.
	}
	local := strings.HasSuffix("."+strings.ToLower(strings.TrimSuffix(name, ".")), ".localhost")
	return p == strconv.Itoa(port) && !local && net.ParseIP(name) == nil
}

// noBody refuses to open a page for a request that comes with a body. No
// browser sends one. The server would wait for it before it sends the page, and
// keep the page in memory until then, for each one who announces a body and
// never sends it.
func noBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.ContentLength != 0 {
			// So it doesn't wait for this one either, and hangs up.
			w.Header().Set("Connection", "close")
			_ = http.NewResponseController(w).SetReadDeadline(time.Unix(1, 0))
			http.Error(w, "a request for a page has no body", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}
