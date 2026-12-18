package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestLiveSpeedPollInterval(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dashboard bool
		health    bool
		hover     bool
		want      time.Duration
	}{
		{"dashboard", true, false, false, time.Second},
		{"hover preview", false, false, true, 4 * time.Second},
		{"dashboard takes precedence over hover", true, false, true, time.Second},
		{"health view", true, true, false, 0},
		{"hidden", false, false, false, 0},
	} {
		if got := liveSpeedPollInterval(tc.dashboard, tc.health, tc.hover); got != tc.want {
			t.Errorf("%s: interval = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestLocalRefreshModesOnlyRescanRequestedData(t *testing.T) {
	originalMonthly, originalTPS := localRefreshLoadMonthly, localRefreshLoadTPS
	t.Cleanup(func() {
		localRefreshLoadMonthly = originalMonthly
		localRefreshLoadTPS = originalTPS
	})

	var monthlyCalls, tpsCalls atomic.Int32
	localRefreshLoadMonthly = func(time.Time) { monthlyCalls.Add(1) }
	localRefreshLoadTPS = func(time.Time) { tpsCalls.Add(1) }

	runLocalRefreshWork(false)
	if monthlyCalls.Load() != 0 || tpsCalls.Load() != 1 {
		t.Fatalf("live-only refresh called monthly=%d tps=%d, want 0 and 1", monthlyCalls.Load(), tpsCalls.Load())
	}

	runLocalRefreshWork(true)
	if monthlyCalls.Load() != 1 || tpsCalls.Load() != 2 {
		t.Fatalf("full refresh called monthly=%d tps=%d, want 1 and 2", monthlyCalls.Load(), tpsCalls.Load())
	}
}
