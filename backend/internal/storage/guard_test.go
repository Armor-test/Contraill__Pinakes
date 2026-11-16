package storage

import (
	"bytes"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Contraill/Pinakes/backend/internal/drive"
	"github.com/Contraill/Pinakes/backend/internal/store"
)

func TestGuardRetriesTransientDownloadErrors(t *testing.T) {
	v := newEnv(t)
	f := v.upload(t, "x", randomBytes(1000))
	var calls atomic.Int32
	v.fake.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpDownload && calls.Add(1) <= 2 {
			return drive.ErrUnavailable // two blips, then Google answers
		}
		return nil
	}
	if _, err := v.download(f); err != nil {
		t.Fatalf("transient errors must be retried: %v", err)
	}
	m := v.e.Metrics(ctx)
	if m.Total.Retries != 2 || m.Total.ErrorsBy["unavailable"] != 2 {
		t.Fatalf("metrics: %+v", m.Total)
	}
	if m.Total.Units < costDownload*3+costWrite {
		t.Fatalf("quota units not counted: %d", m.Total.Units)
	}
}

func TestGuardCircuitBreakerOpensAndRecovers(t *testing.T) {
	v := newEnv(t)
	v.e.Limits = Limits{BreakerFailures: 3, BreakerOpen: 200 * time.Millisecond, RetryBudget: time.Millisecond}
	var calls atomic.Int32
	v.fake.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpQuota {
			calls.Add(1)
			return drive.ErrUnavailable
		}
		return nil
	}
	for range 3 {
		_ = v.e.RefreshQuota(ctx, v.drive)
	}
	if err := v.e.RefreshQuota(ctx, v.drive); !errors.Is(err, drive.ErrUnavailable) || calls.Load() != 3 {
		t.Fatalf("open circuit must fail fast without calling Google: err=%v calls=%d", err, calls.Load())
	}
	d, _ := v.e.Store.Drive(ctx, v.drive)
	d.Describe(time.Now())
	if d.Status != store.StatusUnavailable {
		t.Fatalf("status = %s", d.Status)
	}
	if err := v.putOne(t, "blocked", randomBytes(10)); !errors.Is(err, ErrPoolFull) {
		t.Fatalf("an unavailable account must not receive new chunks: %v", err)
	}

	time.Sleep(250 * time.Millisecond) // half-open
	v.fake.Fault = nil
	if err := v.e.RefreshQuota(ctx, v.drive); err != nil {
		t.Fatal(err)
	}
	d, _ = v.e.Store.Drive(ctx, v.drive)
	d.Describe(time.Now())
	if d.Status != store.StatusHealthy {
		t.Fatalf("after recovery: %s", d.Status)
	}
}

func TestDailyEgressLimit(t *testing.T) {
	v := newEnv(t)
	v.e.Limits = Limits{DailyEgressBytes: 1500}
	f := v.upload(t, "x", randomBytes(1000))
	if _, err := v.download(f); err != nil { // ~1 KB of egress
		t.Fatal(err)
	}
	if _, err := v.download(f); err != nil { // still under 1500 when it starts
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := v.e.Download(ctx, f, &out); !errors.Is(err, ErrEgressLimit) {
		t.Fatalf("over the daily cap: %v", err)
	}
	if m := v.e.Metrics(ctx); m.EgressToday < 2000 || m.EgressDailyLimit != 1500 {
		t.Fatalf("egress metrics: %d / %d", m.EgressToday, m.EgressDailyLimit)
	}
}

func TestGCDoesNotSitInRetries(t *testing.T) {
	v := newEnv(t)
	f := v.upload(t, "x", randomBytes(100))
	_ = v.e.Store.DeleteEntry(ctx, v.owner.ID, f.ID)
	v.fake.Fault = func(op drive.Op, _, _ string) error {
		if op == drive.OpDelete {
			return drive.ErrRateLimited
		}
		return nil
	}
	start := time.Now()
	if err := v.e.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("GC spent %s retrying instead of leaving it to the next run", took)
	}
}
