package storage

import (
	"cmp"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/time/rate"
)

// Costs in Google Drive "quota units" (Drive API usage limits, model for
// projects created from May 2026; older projects count requests instead, for
// which these are conservative).
const (
	costRead     = 5   // about.get
	costWrite    = 50  // files.create (upload), files.delete
	costDownload = 200 // files.get with alt=media
	costList     = 100 // files.list (per page; see guarded.List)
)

// ErrEgressLimit means today's download volume reached the configured cap
// (kept below Google's 1 TB/day/project billing threshold).
var ErrEgressLimit = errors.New("daily Drive download limit reached")

// Limits bounds Pinakes' use of the Google project. Zero values take defaults.
type Limits struct {
	ProjectUnitsPerMin  float64 // default 500,000 (half of Google's 1,000,000)
	AccountUnitsPerMin  float64 // default 162,500 (half of Google's 325,000 per user)
	DailyEgressBytes    int64   // default 900 GiB; negative disables the cap
	DownloadsPerAccount int     // concurrent downloads per account, default 4
	BreakerFailures     int     // consecutive transient failures that open the circuit, default 5
	BreakerOpen         time.Duration
	RetryBudget         time.Duration // total time spent retrying one call, default 45 s
}

func (l Limits) withDefaults() Limits {
	l.ProjectUnitsPerMin = cmp.Or(l.ProjectUnitsPerMin, 500_000)
	l.AccountUnitsPerMin = cmp.Or(l.AccountUnitsPerMin, 162_500)
	l.DailyEgressBytes = cmp.Or(l.DailyEgressBytes, 900<<30)
	l.DownloadsPerAccount = cmp.Or(l.DownloadsPerAccount, 4)
	l.BreakerFailures = cmp.Or(l.BreakerFailures, 5)
	l.BreakerOpen = cmp.Or(l.BreakerOpen, time.Minute)
	l.RetryBudget = cmp.Or(l.RetryBudget, 45*time.Second)
	return l
}

// accountState is the per-account part of the guard.
type accountState struct {
	limiter   *rate.Limiter
	downloads chan struct{}
	failures  int
	openUntil time.Time
	metrics   OpMetrics
}

// OpMetrics counts Drive API use since the process started.
type OpMetrics struct {
	Calls       int64            `json:"calls"`
	Errors      int64            `json:"errors"`
	ErrorsBy    map[string]int64 `json:"errorsByClass,omitempty"`
	Retries     int64            `json:"retries"`
	Units       int64            `json:"quotaUnits"`
	BytesDown   int64            `json:"bytesDownloaded"`
	BytesUp     int64            `json:"bytesUploaded"`
	LatencyMsMx int64            `json:"maxLatencyMs"`
}

func (m *OpMetrics) observe(cost int, err error, took time.Duration) {
	m.Calls++
	m.Units += int64(cost)
	if ms := took.Milliseconds(); ms > m.LatencyMsMx {
		m.LatencyMsMx = ms
	}
	if err != nil {
		m.Errors++
		if m.ErrorsBy == nil {
			m.ErrorsBy = map[string]int64{}
		}
		m.ErrorsBy[drive.Class(err)]++
	}
}

type guards struct {
	once     sync.Once
	wake     chan struct{} // RunJobs wake-ups
	limits   Limits
	project  *rate.Limiter
	mu       sync.Mutex
	accounts map[bson.ObjectID]*accountState
	total    OpMetrics
	started  time.Time
}

func (e *Engine) g() *guards {
	e.guard.once.Do(func() {
		e.guard.limits = e.Limits.withDefaults()
		e.guard.project = rate.NewLimiter(rate.Limit(e.guard.limits.ProjectUnitsPerMin/60), 20_000)
		e.guard.accounts = map[bson.ObjectID]*accountState{}
		e.guard.started = time.Now()
		e.guard.wake = make(chan struct{}, 1)
	})
	return &e.guard
}

func (g *guards) account(id bson.ObjectID) *accountState {
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.accounts[id]
	if a == nil {
		a = &accountState{
			limiter:   rate.NewLimiter(rate.Limit(g.limits.AccountUnitsPerMin/60), 10_000),
			downloads: make(chan struct{}, g.limits.DownloadsPerAccount),
		}
		g.accounts[id] = a
	}
	return a
}

// provider returns the account's client wrapped in rate limits, retries,
// a circuit breaker, download bounds and metrics.
func (e *Engine) provider(ctx context.Context, id bson.ObjectID) (drive.Provider, error) {
	p, err := e.Drives.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &guarded{e: e, id: id, p: p}, nil
}

type guarded struct {
	e  *Engine
	id bson.ObjectID
	p  drive.Provider
}

var _ drive.Provider = (*guarded)(nil)

type noRetryKey struct{}

// WithoutRetries marks background work (GC, quota refresh) that retries on
// its own schedule, so the guard does not hold a worker for the retry budget.
func WithoutRetries(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRetryKey{}, true)
}

// backoff is Google's recommended truncated exponential backoff with jitter.
func backoff(attempt int) time.Duration {
	d := min(time.Duration(1<<attempt)*time.Second, 32*time.Second)
	return d + time.Duration(rand.Int64N(int64(time.Second)))
}

// call runs fn under the account's limits. Idempotent calls are retried on
// transient errors and rate limits, within the retry budget.
func (gp *guarded) call(ctx context.Context, cost int, idempotent bool, fn func(context.Context) error) error {
	g, a := gp.e.g(), gp.e.g().account(gp.id)
	if ctx.Value(noRetryKey{}) != nil {
		idempotent = false
	}
	deadline := time.Now().Add(g.limits.RetryBudget)
	for attempt := 0; ; attempt++ {
		g.mu.Lock()
		open := a.openUntil.After(time.Now())
		g.mu.Unlock()
		if open {
			return drive.ErrUnavailable // fail fast while the circuit is open
		}
		if err := a.limiter.WaitN(ctx, cost); err != nil {
			return err
		}
		if err := g.project.WaitN(ctx, cost); err != nil {
			return err
		}
		start := time.Now()
		err := fn(ctx)
		gp.record(cost, err, time.Since(start), attempt > 0)
		if err == nil {
			return nil
		}
		transient := errors.Is(err, drive.ErrUnavailable) || errors.Is(err, drive.ErrRateLimited)
		wait := backoff(attempt)
		if !idempotent || !transient || ctx.Err() != nil || time.Now().Add(wait).After(deadline) {
			return err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// record updates metrics and the circuit breaker.
func (gp *guarded) record(cost int, err error, took time.Duration, retry bool) {
	g := gp.e.g()
	a := g.account(gp.id)
	g.mu.Lock()
	a.metrics.observe(cost, err, took)
	g.total.observe(cost, err, took)
	if retry {
		a.metrics.Retries++
		g.total.Retries++
	}
	var opened time.Time
	recovered := false
	switch {
	case err == nil:
		recovered = a.failures >= g.limits.BreakerFailures
		a.failures = 0
	case errors.Is(err, drive.ErrUnavailable):
		a.failures++
		if a.failures >= g.limits.BreakerFailures {
			a.openUntil = time.Now().Add(g.limits.BreakerOpen)
			opened = a.openUntil
		}
	}
	g.mu.Unlock()
	ctx := context.Background()
	if !opened.IsZero() {
		_ = gp.e.Store.SetDriveUnavailable(ctx, gp.id, opened)
	}
	if recovered {
		_ = gp.e.Store.NoteDriveSuccess(ctx, gp.id, time.Now().UTC())
	}
}

func (gp *guarded) Upload(ctx context.Context, name string, r io.Reader, size int64) (string, error) {
	var id string
	cost := costWrite * int(max(1, (size+16<<20-1)/(16<<20))) // the resumable upload sends 16 MiB pieces
	err := gp.call(ctx, cost, false, func(ctx context.Context) (err error) {
		id, err = gp.p.Upload(ctx, name, r, size)
		return err
	})
	if err == nil {
		gp.addBytes(0, size)
	}
	return id, err
}

func (gp *guarded) Download(ctx context.Context, id string) (io.ReadCloser, error) {
	return gp.open(ctx, func(ctx context.Context) (io.ReadCloser, error) { return gp.p.Download(ctx, id) })
}

func (gp *guarded) DownloadRange(ctx context.Context, id string, off, n int64) (io.ReadCloser, error) {
	return gp.open(ctx, func(ctx context.Context) (io.ReadCloser, error) { return gp.p.DownloadRange(ctx, id, off, n) })
}

// open bounds concurrent downloads per account and meters egress; the slot is
// held until the body is closed.
func (gp *guarded) open(ctx context.Context, fn func(context.Context) (io.ReadCloser, error)) (io.ReadCloser, error) {
	if err := gp.e.checkEgress(ctx); err != nil {
		return nil, err
	}
	a := gp.e.g().account(gp.id)
	select {
	case a.downloads <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var rc io.ReadCloser
	err := gp.call(ctx, costDownload, true, func(ctx context.Context) (err error) {
		rc, err = fn(ctx)
		return err
	})
	if err != nil {
		<-a.downloads
		return nil, err
	}
	return &meteredBody{ReadCloser: rc, gp: gp, slot: a.downloads}, nil
}

type meteredBody struct {
	io.ReadCloser
	gp     *guarded
	slot   chan struct{}
	n      int64
	closed bool
}

func (m *meteredBody) Read(p []byte) (int, error) {
	n, err := m.ReadCloser.Read(p)
	m.n += int64(n)
	return n, err
}

func (m *meteredBody) Close() error {
	err := m.ReadCloser.Close()
	if !m.closed {
		m.closed = true
		<-m.slot
		m.gp.addBytes(m.n, 0)
		m.gp.e.addEgress(m.n)
	}
	return err
}

func (gp *guarded) addBytes(down, up int64) {
	g := gp.e.g()
	a := g.account(gp.id)
	g.mu.Lock()
	a.metrics.BytesDown += down
	a.metrics.BytesUp += up
	g.total.BytesDown += down
	g.total.BytesUp += up
	g.mu.Unlock()
}

func (gp *guarded) Delete(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return gp.call(ctx, costWrite, true, func(ctx context.Context) error { return gp.p.Delete(ctx, id) })
}

func (gp *guarded) Quota(ctx context.Context) (drive.Quota, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var q drive.Quota
	err := gp.call(ctx, costRead, true, func(ctx context.Context) (err error) {
		q, err = gp.p.Quota(ctx)
		return err
	})
	return q, err
}

func (gp *guarded) MD5(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var sum string
	err := gp.call(ctx, costRead, true, func(ctx context.Context) (err error) {
		sum, err = gp.p.MD5(ctx, id)
		return err
	})
	return sum, err
}

// List charges one page; the provider pages internally. shortcut: a folder of
// n objects costs 100*ceil(n/1000) units, negligible next to the limits.
func (gp *guarded) List(ctx context.Context) ([]drive.Object, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out []drive.Object
	err := gp.call(ctx, costList, true, func(ctx context.Context) (err error) {
		out, err = gp.p.List(ctx)
		return err
	})
	return out, err
}

// --- Daily egress budget ------------------------------------------------------

func today() string { return time.Now().UTC().Format("2006-01-02") }

func (e *Engine) checkEgress(ctx context.Context) error {
	limit := e.g().limits.DailyEgressBytes
	if limit < 0 {
		return nil
	}
	used, err := e.Store.Egress(ctx, today())
	if err != nil {
		return err
	}
	if used >= limit {
		return ErrEgressLimit
	}
	return nil
}

func (e *Engine) addEgress(n int64) {
	if n > 0 {
		_ = e.Store.AddEgress(context.Background(), today(), n)
	}
}

// Metrics is a snapshot for the Owner dashboard.
type Metrics struct {
	Since            time.Time            `json:"since"`
	Total            OpMetrics            `json:"total"`
	Drives           map[string]OpMetrics `json:"drives"`
	EgressToday      int64                `json:"egressToday"`
	EgressDailyLimit int64                `json:"egressDailyLimit"`
	Limits           Limits               `json:"limits"`
}

func (e *Engine) Metrics(ctx context.Context) Metrics {
	g := e.g()
	g.mu.Lock()
	m := Metrics{Since: g.started, Total: g.total, Drives: map[string]OpMetrics{}, Limits: g.limits, EgressDailyLimit: g.limits.DailyEgressBytes}
	for id, a := range g.accounts {
		m.Drives[id.Hex()] = a.metrics
	}
	g.mu.Unlock()
	m.EgressToday, _ = e.Store.Egress(ctx, today())
	return m
}
